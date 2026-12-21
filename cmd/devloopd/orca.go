package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

type orcaBackend struct{ Config }

// The local CLI discovers the running app via HOME. Never inherit a parent
// session, pairing code, provider credentials or GitHub environment.
func (b orcaBackend) call(ctx context.Context, out any, args ...string) bool {
	return b.callWithReceipt(ctx, out, nil, args...)
}

type orcaSend struct {
	requestID         string
	started, accepted bool
}

// Only an explicit mutation request ID can be used for a receipt replay.
// The outer JSON envelope ID identifies a CLI call, not a chat submission.
func (b orcaBackend) callWithReceipt(ctx context.Context, out any, send *orcaSend, args ...string) bool {
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, b.CLI[0], append(args, "--environment", "local", "--json")...)
	cmd.Env = []string{"HOME=" + os.Getenv("HOME"), "PATH=" + os.Getenv("PATH")}
	cmd.WaitDelay = time.Second
	var buf limited
	cmd.Stdout = &buf
	var envelope struct {
		OK     bool
		Result json.RawMessage
		Error  struct {
			RequestID string
			Details   struct{ RequestID string }
		}
	}
	err := cmd.Run()
	if send != nil {
		send.started = cmd.Process != nil
	}
	// Only an explicit wait timeout has usable nonzero command output.
	timedOut := len(args) >= 2 && args[0] == "agent" && args[1] == "wait" && cmd.ProcessState != nil && cmd.ProcessState.ExitCode() == 2
	if buf.overflow || json.Unmarshal(buf.data.Bytes(), &envelope) != nil {
		return false
	}
	if !envelope.OK {
		if send != nil {
			send.requestID = envelope.Error.Details.RequestID
			if send.requestID == "" {
				send.requestID = envelope.Error.RequestID
			}
		}
		return false
	}
	if (err != nil && !timedOut) || string(envelope.Result) == "null" || json.Unmarshal(envelope.Result, out) != nil {
		return false
	}
	if timedOut {
		w, ok := out.(*orcaWait)
		return ok && w.Status == "timed_out"
	}
	return true
}

type orcaTree struct {
	ID, RepoID, HostID, ProjectID, DisplayName, Head, Path string
	ParentWorktreeID                                       string
	IsMainWorktree                                         bool
	Identity                                               struct{ Key string }
}

func orcaTitle(number int, subject string) string {
	return strings.TrimSpace(fmt.Sprintf("#%d %s", number, strings.TrimSpace(subject)))
}

func treeName(r Receipt) string { return fmt.Sprintf("devloop-%x", sha256.Sum256([]byte(r.Key)))[:28] }

func (b orcaBackend) validTree(t orcaTree, r Receipt) bool {
	return (b.checkoutHead == "" || t.Head == b.checkoutHead) && t.HostID == "local" && t.RepoID == b.Workspace && strings.EqualFold(t.ProjectID, "github:"+b.Name) && !t.IsMainWorktree && strings.HasPrefix(t.ID, b.Workspace+"::") && strings.HasPrefix(t.Identity.Key, "wt2:local:") && (filepath.Base(t.Path) == treeName(r) || t.DisplayName == treeName(r))
}

func (b orcaBackend) catalog(ctx context.Context) ([]orcaTree, bool) {
	var list struct {
		Worktrees  []orcaTree
		Truncated  *bool
		TotalCount int
	}
	if !b.call(ctx, &list, "worktree", "list", "--repo", "id:"+b.Workspace, "--limit", "100") || list.Truncated == nil || *list.Truncated || len(list.Worktrees) == 0 || len(list.Worktrees) != list.TotalCount {
		return nil, false
	}
	for _, t := range list.Worktrees {
		if t.HostID != "local" || t.RepoID != b.Workspace || !strings.EqualFold(t.ProjectID, "github:"+b.Name) {
			return nil, false
		}
	}
	return list.Worktrees, true
}

// The launcher runs in DEVLOOP_HOME. Resolve Git operations against the
// configured Orca repository without changing the process working directory.
func (b orcaBackend) repositoryDir(ctx context.Context) string {
	trees, ok := b.catalog(ctx)
	if !ok {
		return ""
	}
	var dir string
	for _, t := range trees {
		if t.IsMainWorktree {
			if dir != "" || !filepath.IsAbs(t.Path) {
				return ""
			}
			dir = t.Path
		}
	}
	return dir
}

func (b orcaBackend) matches(ctx context.Context, r Receipt) (int, bool) {
	trees, ok := b.catalog(ctx)
	if !ok {
		return 0, false
	}
	n := 0
	for _, t := range trees {
		if filepath.Base(t.Path) == treeName(r) || t.DisplayName == treeName(r) {
			if !b.validTree(t, r) || r.WorktreeID != "" && (t.ID != r.WorktreeID || t.Identity.Key != r.WorktreeIdentity ||
				r.ParentWorktreeID != "" && t.ParentWorktreeID != r.ParentWorktreeID) {
				return 0, false
			}
			if b.checkoutHead != "" {
				if t.Path == "" {
					return 0, false
				}
				git := func(args ...string) (string, error) {
					cmd := exec.CommandContext(ctx, "git", append([]string{"--no-optional-locks", "-c", "core.fsmonitor=false", "-c", "core.hooksPath=/dev/null", "-C", t.Path}, args...)...)
					cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + os.Getenv("HOME")}
					data, err := cmd.Output()
					return strings.TrimSpace(string(data)), err
				}
				if head, err := git("rev-parse", "HEAD"); err != nil || head != b.checkoutHead {
					return 0, false
				}
				if dirty, err := git("status", "--porcelain", "--untracked-files=all", "--ignored"); err != nil || dirty != "" {
					return 0, false
				}
			}
			n++
		}
	}
	return n, true
}

type orcaHistory struct {
	OrcaSessionID, Agent, Kind, Source, State string
	Limited                                   *bool
	Entries                                   []struct{ Kind, Role, Text, State string }
}

func (b orcaBackend) read(ctx context.Context, r Receipt, limit string) (orcaHistory, bool) {
	var h orcaHistory
	ok := b.call(ctx, &h, "agent", "read", "orca_session_id:"+r.SessionID, "--limit", limit) && h.OrcaSessionID == r.SessionID && h.Agent == b.Agent && h.Kind == "chat" && h.Source == "chat" && h.Limited != nil && h.Entries != nil
	return h, ok
}

func (b orcaBackend) unique(ctx context.Context, r Receipt, blank bool) bool {
	state := "done"
	if blank {
		state = ""
	}
	return b.inState(ctx, r, state)
}

func (b orcaBackend) inState(ctx context.Context, r Receipt, state string) bool {
	blank := state == ""
	if n, ok := b.matches(ctx, r); !ok || n != 1 {
		return false
	}
	var list struct {
		Truncated *bool
		Agents    []struct{ OrcaSessionID, Agent, Kind, WorktreeID, HostID, State string }
	}
	if !b.call(ctx, &list, "agent", "list", "--worktree", "identity:"+r.WorktreeIdentity) || list.Truncated == nil || *list.Truncated || list.Agents == nil {
		return false
	}
	// The local catalog omits a structured chat until its first message.
	if blank && len(list.Agents) == 0 {
		return true
	}
	if r.SessionID == "" || (blank || r.Mode != "dispatch" || r.StartBinding != r.chatBinding()) && len(list.Agents) != 1 {
		return false
	}
	found := false
	for _, a := range list.Agents {
		if a.OrcaSessionID != r.SessionID {
			continue
		}
		if found || a.Agent != b.Agent || a.Kind != "chat" || a.WorktreeID != r.WorktreeID || a.HostID != "local" || (!blank && a.State != state) {
			return false
		}
		found = true
	}
	return found
}

// A ready checkpoint proves that the next mutation has not started. Consume
// it with a conditional write before the call. Never replay an uncertain step.
func (b orcaBackend) launch(ctx context.Context, r *Receipt, msg string, repo bool) bool {
	if repo != (r.Mode == "gates" || r.Mode == "dispatch" || r.Mode == "dispatch-fixture") || (!repo && r.Mode != "orca-smoke") || b.checkpoint == nil || r.Phase != "starting" || r.Result != "unknown" || r.Reply {
		return false
	}
	digest := fmt.Sprintf("%x", sha256.Sum256([]byte(msg)))
	if r.Reason == "worktree_pending" {
		if n, ok := b.matches(ctx, *r); !ok || n != 0 {
			return false
		}
		if r.WorktreeID != "" || r.WorktreeIdentity != "" || r.SessionID != "" || r.UserTurnID != "" || r.PromptDigest != digest || !b.checkpoint("create_uncertain") {
			return false
		}
		var created struct {
			Worktree                  orcaTree
			Lineage, WorkspaceLineage json.RawMessage
		}
		args := []string{"worktree", "create", "--repo", "id:" + b.Workspace, "--name", treeName(*r), "--setup", "skip"}
		if r.ParentWorktreeIdentity != "" {
			args = append(args, "--parent-worktree", "identity:"+r.ParentWorktreeIdentity)
		} else {
			args = append(args, "--no-parent")
		}
		if b.checkoutHead != "" {
			args = append(args, "--base-branch", b.checkoutHead)
		}
		if !b.call(ctx, &created, args...) || !b.validTree(created.Worktree, *r) {
			return false
		}
		// Read back parentWorktreeId in matches before launching or sending.
		// A top-level creation must still prove it inherited no context.
		if r.ParentWorktreeIdentity == "" && (string(created.Lineage) != "null" || string(created.WorkspaceLineage) != "null") {
			return false
		}
		if created.Worktree.ParentWorktreeID != "" && created.Worktree.ParentWorktreeID != r.ParentWorktreeID {
			return false
		}
		if created.Worktree.ID == r.ParentWorktreeID || created.Worktree.Identity.Key == r.ParentWorktreeIdentity {
			return false
		}
		r.WorktreeID, r.WorktreeIdentity = created.Worktree.ID, created.Worktree.Identity.Key
		if !b.checkpoint("worktree_ready") {
			return false
		}
		// Keep display metadata independent of the stable checkout and launch receipt.
		if r.sessionTitle != "" {
			b.call(ctx, new(json.RawMessage), "worktree", "set", "--worktree", "identity:"+r.WorktreeIdentity, "--display-name", r.sessionTitle)
		}
	}
	if r.WorktreeID == "" || r.WorktreeIdentity == "" || r.PromptDigest == "" {
		return false
	}
	if r.Reason == "request_accepted" {
		return r.SessionID != "" && r.UserTurnID != ""
	}
	if r.PromptDigest != digest || r.UserTurnID != "" {
		return false
	}
	if r.Reason == "worktree_ready" {
		if r.SessionID != "" || !b.unique(ctx, *r, true) || !b.checkpoint("chat_uncertain") {
			return false
		}
		var chat struct {
			WorktreeID string
			Outcome    struct{ Kind, SessionID string }
		}
		if !b.call(ctx, &chat, "agent", "launch", "--agent", b.Agent, "--surface", "chat", "--worktree", "identity:"+r.WorktreeIdentity) || chat.WorktreeID != r.WorktreeID || chat.Outcome.Kind != "structured" || chat.Outcome.SessionID == "" {
			return false
		}
		r.SessionID = chat.Outcome.SessionID
		r.StartBinding = r.chatBinding()
		if !b.checkpoint("chat_ready") {
			return false
		}
	}
	if r.Reason != "chat_ready" || r.SessionID == "" || b.implementation != nil && r.SessionID == b.implementation.SessionID || r.StartBinding != r.chatBinding() || !b.unique(ctx, *r, true) {
		return false
	}
	if h, ok := b.read(ctx, *r, "1"); !ok || *h.Limited || len(h.Entries) != 0 || h.State != "" || !b.checkpoint("send_uncertain") {
		return false
	}
	if !b.sendChat(ctx, r, msg) {
		return false
	}
	return b.checkpoint("request_accepted")
}

func (b orcaBackend) sendChat(ctx context.Context, r *Receipt, msg string) bool {
	send := b.sendMessage(ctx, r.SessionID, msg, "")
	if send.accepted {
		r.UserTurnID = send.requestID
	}
	return send.accepted
}

func (b orcaBackend) sendMessage(ctx context.Context, session, msg, replay string) orcaSend {
	var sent struct {
		Status  string
		Receipt struct {
			Kind, OrcaSessionID, RequestID, Delivery string
			Chat                                     struct{ SessionID string }
		}
		Mutation struct{ RequestID string }
	}
	args := []string{"agent", "send", "orca_session_id:" + session, msg}
	if replay != "" {
		args = append(args, "--retry-request", replay)
	}
	var send orcaSend
	if !b.callWithReceipt(ctx, &sent, &send, args...) {
		return send
	}
	s := sent.Receipt
	if sent.Status != "accepted" || s.Kind != "chat" || s.OrcaSessionID != session || s.Chat.SessionID != session || s.RequestID == "" || s.RequestID != sent.Mutation.RequestID || s.Delivery != "admitted_submitted" || replay != "" && s.RequestID != replay {
		return send
	}
	send.requestID, send.accepted = s.RequestID, true
	return send
}

// Bind the persisted launch evidence to this exact blank session. Orca does
// not list a blank chat, so a substituted session ID cannot be checked there.
func (r Receipt) chatBinding() string {
	fields := []string{r.Key, r.WorktreeID, r.WorktreeIdentity, r.SessionID, r.PromptDigest}
	if r.ParentWorktreeIdentity != "" {
		fields = append(fields, r.ParentWorktreeID, r.ParentWorktreeIdentity)
	}
	data, _ := json.Marshal(fields)
	return fmt.Sprintf("%x", sha256.Sum256(data))
}

func (r *Receipt) prepareStart(c Config, msg string) {
	r.Reason = "create_uncertain"
	if c.Backend == "orca" {
		r.Reason = "worktree_pending"
		r.PromptDigest = fmt.Sprintf("%x", sha256.Sum256([]byte(msg)))
	}
}

func (r Receipt) resumable() bool {
	switch r.Reason {
	case "worktree_pending", "worktree_ready", "chat_ready", "request_accepted":
		return true
	}
	return false
}

func (b orcaBackend) completed(ctx context.Context, r *Receipt, expected string, reply *string) (string, string) {
	if (r.Mode != "gates" && r.Mode != "orca-smoke" && r.Mode != "dispatch" && r.Mode != "dispatch-fixture") || r.SessionID == "" || r.UserTurnID == "" || r.WorktreeID == "" || r.WorktreeIdentity == "" || r.PromptDigest == "" || r.StartBinding != r.chatBinding() {
		return "blocked", "missing_identity"
	}
	w := b.waitFor(ctx, *r, r.UserTurnID, "2")
	if w.Status == "timed_out" {
		return "unknown", "wait_unconfirmed"
	}
	if w.Status != "done" || w.Turn != "own" {
		return "blocked", "unproven_turn"
	}
	if w.Outcome != "success" {
		return "failed", "turn_failed"
	}
	// An archived implementation chat can disappear from the catalog after
	// its request finishes. Only operations on a live chat need that lookup.
	if r.Mode != "dispatch" && !b.unique(ctx, *r, false) {
		return "unknown", "identity_unconfirmed"
	}
	// The launch and request identify the assignment. Only a verifier or
	// the visibility pilot consumes an answer. Neither needs earlier turns.
	if r.Mode == "orca-smoke" || b.checkoutHead != "" {
		h, ok := b.read(ctx, *r, "1")
		if !ok || h.State != "done" || len(h.Entries) != 1 {
			return "unknown", "answer_unavailable"
		}
		last := h.Entries[0]
		answer := strings.TrimSpace(last.Text)
		if last.Kind != "message" || last.Role != "assistant" || answer == "" {
			return "blocked", "missing_answer"
		}
		if r.Mode == "orca-smoke" {
			if r.Marker == "" || fingerprint(smokePrompt(r.Marker)) != r.PromptDigest || answer != r.Marker {
				return "failed", "wrong_reply"
			}
		} else {
			if reply == nil || expected == "" || fingerprint(expected) != r.PromptDigest {
				return "blocked", "review_mismatch"
			}
			*reply = answer
		}
	}
	r.Reply = true
	return "passed", ""
}

func smokePrompt(marker string) string {
	return "Visibility test only. Reply only with " + marker + ". Do not use tools or change files."
}

func (b orcaBackend) planningFinished(ctx context.Context, r Receipt) (bool, bool) {
	result, _ := b.completed(ctx, &r, "", nil)
	done := result == "passed" && b.unique(ctx, r, false)
	return done, done
}

func (b orcaBackend) idleSession(ctx context.Context, r Receipt) bool {
	// Withdrawal can release a slot. Preserve the exclusive cancellation
	// handshake independently from implementation and review attribution.
	result, _ := b.completed(ctx, &r, "", nil)
	return result == "passed" && b.stopHistory(ctx, r, "done", false)
}

// Managed Orca implementation attempts use separate reservations.
func (b orcaBackend) resumeImplementation(context.Context, Receipt, *Receipt, string) bool {
	return false
}
