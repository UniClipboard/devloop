package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"time"
)

type roleEndpoint struct {
	Socket string
	UID    int
}

// Issue and repository are already pinned by the service profile. Provision
// the exact review candidate after Gate 2, before permitting review.
type rolePolicy struct {
	PR, CheckRevision      int
	Head, Base, Gate2      string
	Owner                  string
	Generation, Attempt    int
	Implementation, Review roleEndpoint
}

func (p rolePolicy) configured() bool {
	return p.Owner != "" && p.Generation > 0 && p.Attempt > 0 && p.Implementation.UID > 0 && p.Review.UID > 0 &&
		filepath.IsAbs(p.Implementation.Socket) && filepath.IsAbs(p.Review.Socket) && p.Implementation.Socket != p.Review.Socket
}
func (p rolePolicy) valid(v snapshot, c Config) bool {
	expiry, err := time.Parse(time.RFC3339, v.State.Until)
	k := v.State.Candidate
	review := currentReview(c, v) && p.PR == k.PR && p.CheckRevision == v.CheckRevision && p.Head == k.Head && p.Base == k.Base && p.Gate2 == v.State.Observations["2"].SHA256
	return err == nil && expiry.After(time.Now()) && v.Number == c.Issue && !v.Changed &&
		v.State.Owner == p.Owner && v.State.Generation == p.Generation && v.Attempt == p.Attempt && v.State.Independent &&
		v.Policy.Gate3Mode == "independent" && (v.State.Phase == "in-progress" || review)
}

func (p rolePolicy) bindReview(db *sql.DB) bool {
	data, err := json.Marshal(p)
	if err != nil {
		return false
	}
	if _, err = db.Exec("CREATE TABLE IF NOT EXISTS role_review(id INTEGER PRIMARY KEY, grant TEXT NOT NULL); INSERT OR IGNORE INTO role_review VALUES(1,?)", string(data)); err != nil {
		return false
	}
	var saved string
	return db.QueryRow("SELECT grant FROM role_review WHERE id=1").Scan(&saved) == nil && saved == string(data)
}

type roleGrant struct {
	Config
	Role      string
	SignerUID int
}
type roleResult struct {
	Receipt       Receipt
	Reply, Result string
}

func authorizedPeer(conn *net.UnixConn, uid int) bool {
	raw, err := conn.SyscallConn()
	if err != nil {
		return false
	}
	ok := false
	err = raw.Control(func(fd uintptr) { id, e := peerUID(int(fd)); ok = e == nil && id == uid })
	return err == nil && ok
}

// The wire request is a single fixed-size operation and digest. No argv,
// paths, credentials, session selectors, prompts or verdicts are accepted.
func roleRequest(start bool, key, msg string) string {
	op := "read"
	if start {
		op = "open"
	}
	return op + " " + fingerprint(key+"\x00"+msg) + "\n"
}

func serveRole(path, state string) error {
	denied := errors.New("invalid role")
	var g roleGrant
	data, err := os.ReadFile(path)
	if err != nil || json.Unmarshal(data, &g) != nil || g.Roles == nil || !g.Roles.configured() || g.SignerUID <= 0 ||
		g.Backend != "orca" || g.OrcaVerifier == nil || len(g.CLI) != 1 || !filepath.IsAbs(g.CLI[0]) ||
		!filepath.IsAbs(g.OrcaVerifier.CLI) || g.Agent == g.Verifier || g.Workspace == g.OrcaVerifier.Workspace ||
		g.Repository <= 0 || g.Issue <= 0 || g.Name == "" || state == "" || os.Getenv("DEVLOOP_GATE_KEY") != "" || os.Getenv("DEVLOOP_CHECK_TOKEN_FILE") != "" || os.Getenv("REPO_BOT_TOKEN") != "" {
		return denied
	}
	ep := g.Roles.Implementation
	if g.Role == "review" {
		ep = g.Roles.Review
	} else if g.Role != "implement" {
		return denied
	}
	if !g.Roles.installed(path, g.SignerUID, g.CLI[0], g.OrcaVerifier.CLI) || ep.UID != os.Geteuid() {
		return denied
	}
	db, err := sql.Open("sqlite", state)
	if err != nil {
		return err
	}
	defer db.Close()
	ln, err := net.ListenUnix("unix", &net.UnixAddr{Name: ep.Socket, Net: "unix"})
	if err != nil {
		return err
	}
	defer ln.Close()
	if err = os.Chmod(ep.Socket, 0660); err != nil {
		return err
	}
	for {
		conn, err := ln.AcceptUnix()
		if err != nil {
			return err
		}
		g.handle(conn, db)
		conn.Close()
	}
}
func (g roleGrant) handle(conn *net.UnixConn, db *sql.DB) {
	if !authorizedPeer(conn, g.SignerUID) {
		return
	}
	conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	data, err := io.ReadAll(io.LimitReader(conn, 71))
	if err != nil || len(data) != 70 || (string(data[:5]) != "open " && string(data[:5]) != "read ") {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	c := g.Config
	var v snapshot
	if !repositoryAccess(ctx, c, false) || policy(ctx, c, &v, "gate-status", strconv.Itoa(c.Issue)) != nil || !c.Roles.valid(v, c) {
		return
	}
	c.Roles = nil
	task := fmt.Sprintf("%s issue #%d generation %d", c.Name, c.Issue, v.State.Generation)
	key := fmt.Sprintf("%d:%d:%d:implement:%d", c.Repository, c.Issue, v.State.Generation, v.Attempt)
	msg := implementationMessage(v, task)
	start := string(data[:4]) == "open"
	if g.Role == "review" {
		k := v.State.Candidate
		if !currentReview(c, v) || v.State.Observations["3"].Result == "blocked" {
			return
		}
		key = fmt.Sprintf("%d:%d:%d:verify", c.Repository, c.Issue, v.CheckRevision)
		c.Agent, c.CLI, c.Workspace, c.checkoutHead = c.Verifier, []string{c.OrcaVerifier.CLI}, c.OrcaVerifier.Workspace, k.Head
		parts, err := reviewParts(ctx, v, task, key)
		if err != nil {
			return
		}
		msg = ""
		for _, part := range parts {
			if part.render(ctx, c) != nil {
				return
			}
			if string(data) == roleRequest(start, part.key, part.msg) {
				key, msg = part.key, part.msg
				break
			}
		}
		if msg == "" {
			return
		}
	} else {
		if start && v.State.Phase != "in-progress" {
			return
		}
		c.Agent = c.agentForTier(v.Policy.AgentTier)
		if c.Agent == c.Verifier {
			return
		}
	}
	if g.Role != "review" {
		msg, err = repositoryPrompt(ctx, c, "implementer", msg)
	}
	if err != nil || string(data) != roleRequest(start, key, msg) {
		return
	}
	r, err := managedOrca(ctx, db, c, key, v.Title, msg, start)
	if err != nil {
		return
	}
	response := roleResult{Receipt: r}
	if !start {
		response.Result, _ = c.executor().completed(ctx, &r, msg, &response.Reply)
	}
	conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
	json.NewEncoder(conn).Encode(response)
}
func roleCall(ctx context.Context, c Config, key, msg string, start bool) (out roleResult, err error) {
	ep := c.Roles.Implementation
	if c.checkoutHead != "" {
		ep = c.Roles.Review
	}
	link, err := (&net.Dialer{}).DialContext(ctx, "unix", ep.Socket)
	if err != nil {
		return out, err
	}
	defer link.Close()
	conn := link.(*net.UnixConn)
	if !authorizedPeer(conn, ep.UID) {
		return out, errors.New("wrong role UID")
	}
	deadline := time.Now().Add(95 * time.Second)
	if end, ok := ctx.Deadline(); ok && end.Before(deadline) {
		deadline = end
	}
	conn.SetDeadline(deadline)
	if _, err = io.WriteString(conn, roleRequest(start, key, msg)); err != nil {
		return out, err
	}
	if err = conn.CloseWrite(); err != nil {
		return out, err
	}
	raw, err := io.ReadAll(io.LimitReader(conn, 1<<20))
	if err != nil || json.Unmarshal(raw, &out) != nil {
		return out, errors.New("role denied")
	}
	return out, nil
}
func sameBinding(a, b Receipt) bool {
	return a.Mode == b.Mode && a.PromptDigest == b.PromptDigest && a.Key == b.Key && a.StartBinding == b.StartBinding && a.StartBinding == a.chatBinding() &&
		b.StartBinding == b.chatBinding() && a.UserTurnID == b.UserTurnID && a.UserTurnID != ""
}
func remoteReservation(ctx context.Context, db *sql.DB, c Config, key, msg string, start bool) (Receipt, error) {
	var r Receipt
	if _, err := db.Exec("CREATE TABLE IF NOT EXISTS orca_gates(job TEXT PRIMARY KEY, receipt TEXT NOT NULL)"); err != nil {
		return r, err
	}
	var raw string
	err := db.QueryRow("SELECT receipt FROM orca_gates WHERE job=?", key).Scan(&raw)
	if err == sql.ErrNoRows && start {
		res, e := roleCall(ctx, c, key, msg, true)
		if e != nil {
			return r, e
		}
		data, _ := json.Marshal(res.Receipt)
		raw = string(data)
		err = nil
	} else if err != nil {
		return r, err
	}
	if json.Unmarshal([]byte(raw), &r) != nil || r.Mode != "gates" || r.Key != key || r.PromptDigest != fingerprint(msg) || r.Reason != "request_accepted" || r.SessionID == "" || r.WorktreeID == "" || r.WorktreeIdentity == "" || !sameBinding(r, r) {
		return Receipt{}, errors.New("invalid role binding")
	}
	if _, err = db.Exec("INSERT OR IGNORE INTO orca_gates VALUES(?,?)", key, raw); err == nil {
		err = db.QueryRow("SELECT receipt FROM orca_gates WHERE job=? AND receipt=?", key, raw).Scan(&raw)
	}
	return r, err
}
