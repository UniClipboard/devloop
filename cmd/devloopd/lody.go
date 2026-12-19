package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

const prompt = "Visibility test only. Reply with DEVLOOP_OK. Do not use tools or change files."

func title(r Receipt) string {
	if r.sessionTitle != "" {
		return r.sessionTitle
	}
	return "DevLoop [" + r.Key + "]"
}

func issueSessionTitle(number int, subject string) string {
	subject = strings.TrimSpace(subject)
	if subject == "" {
		return fmt.Sprintf("#%d", number)
	}
	return fmt.Sprintf("#%d [%s]", number, subject)
}

type limited struct {
	data     bytes.Buffer
	overflow bool
}

func (b *limited) Write(p []byte) (int, error) {
	if b.data.Len()+len(p) > 1<<20 {
		b.overflow = true
		return len(p), nil
	}
	return b.data.Write(p)
}

func cli(ctx context.Context, c Config, out any, op string, opts ...string) bool {
	args := append([]string{"session", op}, opts...)
	return runLodyJSON(ctx, c, out, append(args, "--workspace", c.Workspace)...)
}

// Resolve only the configured workspace. The CLI default may belong to another team.
func lodyWorkspaceSlug(c Config) string {
	if c.Workspace == "" || len(c.CLI) == 0 || !filepath.IsAbs(c.CLI[0]) {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var result struct {
		OK         bool
		Workspaces []struct{ ID, Slug string }
	}
	if runLodyJSON(ctx, c, &result, "workspace", "list") && result.OK {
		for _, workspace := range result.Workspaces {
			if workspace.ID == c.Workspace {
				return workspace.Slug
			}
		}
	}
	return ""
}

func runLodyJSON(ctx context.Context, c Config, out any, command ...string) bool {
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	args := append([]string{}, c.CLI[1:]...)
	args = append(args, command...)
	args = append(args, "--json")
	cmd := exec.CommandContext(ctx, c.CLI[0], args...)
	cmd.WaitDelay = time.Second
	cmd.Env = []string{}
	for _, v := range os.Environ() {
		name, _, _ := strings.Cut(v, "=")
		endpoint := c.FixtureAPI == "" && (name == "LODY_AUTH_URL" || name == "LODY_AUTH_SITE_URL" || name == "LODY_SERVER_URL")
		if name == "GH_TOKEN" || name == "GITHUB_TOKEN" || name == "REPO_BOT_TOKEN" {
			continue
		}
		if endpoint || (!strings.HasPrefix(v, "DEVLOOP_") && !strings.HasPrefix(v, "LODY_")) {
			cmd.Env = append(cmd.Env, v)
		}
	}
	var buf limited
	cmd.Stdout = &buf
	if cmd.Run() != nil || buf.overflow {
		return false
	}
	return json.Unmarshal(buf.data.Bytes(), out) == nil
}

func matches(ctx context.Context, c Config, r Receipt) (int, bool) {
	var x struct {
		OK          bool
		WorkspaceID string
		Sessions    []struct{ ID, Title, MachineID, AgentConfigID string }
	}
	if !cli(ctx, c, &x, "list", "--query", title(r), "--all", "--limit", "100") || !x.OK || x.WorkspaceID != c.Workspace || x.Sessions == nil || len(x.Sessions) >= 100 {
		return 0, false
	}
	n := 0
	for _, s := range x.Sessions {
		if s.Title == title(r) {
			if r.SessionID != "" && (s.ID != r.SessionID || s.MachineID != c.Machine || s.AgentConfigID != c.Agent) {
				return -1, true
			}
			n++
		}
	}
	return n, true
}

func launch(ctx context.Context, c Config, r *Receipt, msg string, repo bool) bool {
	var x struct {
		OK                                                           bool
		SessionID, UserTurnID, WorkspaceID, MachineID, AgentConfigID string
	}
	args := []string{"--title", title(*r), "--machine", c.Machine, "--agent-config", c.Agent}
	if repo {
		args = append(args, "--repo", c.Name)
	}
	if c.Agent == c.Verifier {
		args = append(args, "--mcp-server-ids", "[]")
	}
	args = append(args, "--prompt", msg)
	if !cli(ctx, c, &x, "create", args...) || !x.OK || x.SessionID == "" || x.UserTurnID == "" || x.WorkspaceID != c.Workspace || x.MachineID != c.Machine || x.AgentConfigID != c.Agent {
		return false
	}
	r.SessionID, r.UserTurnID = x.SessionID, x.UserTurnID
	return true
}

func observe(ctx context.Context, c Config, r *Receipt) (string, string) {
	return completed(ctx, c, r, prompt, nil)
}
func completed(ctx context.Context, c Config, r *Receipt, expected string, reply *string) (string, string) {
	var s struct {
		ActiveTurn                                                                       json.RawMessage
		OK                                                                               bool
		SessionID, MachineID, LatestUserMsgID, LastHandledUserMsgID, LastFailedUserMsgID string
		Workspace                                                                        struct{ ID string }
		Agent                                                                            struct{ AgentConfigID string }
	}
	if !cli(ctx, c, &s, "status", r.SessionID) || !s.OK {
		return "unknown", "status_unavailable"
	}
	if s.SessionID != r.SessionID || s.Workspace.ID != c.Workspace || s.Agent.AgentConfigID != c.Agent || s.MachineID != c.Machine {
		return "blocked", "identity_mismatch"
	}
	if s.LastFailedUserMsgID == r.UserTurnID {
		return "failed", "turn_failed"
	}
	if s.LatestUserMsgID != "" && s.LatestUserMsgID != r.UserTurnID {
		return "blocked", "different_turn"
	}
	if s.LatestUserMsgID == "" || s.LastHandledUserMsgID != r.UserTurnID || len(s.ActiveTurn) > 0 && string(s.ActiveTurn) != "null" {
		return "unknown", "waiting_for_turn"
	}
	var h struct {
		OK, HasMore            bool
		SessionID, WorkspaceID string
		Total                  int
		Entries                []struct{ ID, Role, Text, CompletedAt string }
	}
	if !cli(ctx, c, &h, "history", r.SessionID, "--limit", "3") || !h.OK || h.SessionID != r.SessionID || h.WorkspaceID != c.Workspace {
		return "unknown", "history_unavailable"
	}
	// A repair or an operator-selected prior implementation can have earlier turns.
	if reply != nil && c.Agent != c.Verifier && len(h.Entries) >= 2 && h.Total >= len(h.Entries) {
		h.Entries = h.Entries[len(h.Entries)-2:]
		h.HasMore = false
		h.Total = 2
	}
	if h.HasMore || h.Total > 2 || len(h.Entries) > 2 {
		return "blocked", "ambiguous_history"
	}
	if h.Total != 2 || len(h.Entries) != 2 || h.Entries[1].CompletedAt == "" {
		return "unknown", "incomplete_history"
	}
	u, a := h.Entries[0], h.Entries[1]
	if u.ID != r.UserTurnID || u.Role != "user" || (expected != "" && u.Text != expected) || a.Role != "assistant" {
		return "blocked", "history_mismatch"
	}
	if reply != nil {
		r.Updated, _ = time.Parse(time.RFC3339Nano, a.CompletedAt)
		if r.Updated.IsZero() {
			return "blocked", "invalid completion time"
		}
		*reply = strings.TrimSpace(a.Text)
		return "passed", ""
	}
	if strings.TrimSpace(a.Text) != "DEVLOOP_OK" {
		return "failed", "wrong_reply"
	}
	r.Reply = true
	n, ok := matches(ctx, c, *r)
	if !ok {
		return "unknown", "catalog_unconfirmed"
	}
	if n < 0 {
		return "blocked", "catalog_mismatch"
	}
	r.Matches = &n
	if n > 1 {
		return "blocked", "multiple_sessions"
	}
	if n == 0 {
		return "unknown", "session_not_visible"
	}
	return "passed", ""
}

func resumeImplementation(ctx context.Context, c Config, previous Receipt, r *Receipt, msg string) bool {
	var reply string
	if status, _ := completed(ctx, c, &previous, "", &reply); status != "passed" {
		return false
	}
	var next struct {
		OK                    bool
		SessionID, UserTurnID string
	}
	if !cli(ctx, c, &next, "chat", previous.SessionID, "--prompt", msg) || !next.OK || next.SessionID != previous.SessionID || next.UserTurnID == "" || next.UserTurnID == previous.UserTurnID {
		return false
	}
	r.SessionID, r.UserTurnID = next.SessionID, next.UserTurnID
	return true
}

func idleSession(ctx context.Context, c Config, r Receipt) bool {
	var children struct {
		OK          bool
		WorkspaceID string
		Sessions    []json.RawMessage
	}
	if !cli(ctx, c, &children, "list", "--opened-by", r.SessionID, "--all", "--limit", "1") || !children.OK || children.WorkspaceID != c.Workspace || children.Sessions == nil || len(children.Sessions) > 0 {
		return false
	}
	var s struct {
		OK, MachineOnline                                                                bool
		Status                                                                           struct{ Type string }
		LiveStatus                                                                       struct{ State string }
		SessionID, MachineID, LatestUserMsgID, LastHandledUserMsgID, LastFailedUserMsgID string
		Workspace                                                                        struct{ ID string }
		Agent                                                                            struct{ AgentConfigID string }
		ActiveTurn                                                                       json.RawMessage
	}
	if !cli(ctx, c, &s, "status", r.SessionID) || !s.OK || !s.MachineOnline || s.Status.Type != "idle" {
		return false
	}
	switch s.LiveStatus.State {
	case "", "idle", "unknown":
	default:
		return false
	}
	return s.SessionID == r.SessionID && s.Workspace.ID == c.Workspace && s.Agent.AgentConfigID == c.Agent && s.MachineID == c.Machine && s.LatestUserMsgID == r.UserTurnID && s.LastHandledUserMsgID == r.UserTurnID && s.LastFailedUserMsgID != r.UserTurnID && (len(s.ActiveTurn) == 0 || string(s.ActiveTurn) == "null")
}
