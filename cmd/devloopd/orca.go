package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"
)

type orcaBackend struct{ Config }

// The local CLI discovers the running app via HOME. Never inherit a parent
// session, pairing code, provider credentials or GitHub environment.
func (b orcaBackend) call(ctx context.Context, out any, args ...string) bool {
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
	}
	err := cmd.Run()
	// Only an explicit wait timeout has usable nonzero command output.
	timedOut := len(args) >= 2 && args[0] == "agent" && args[1] == "wait" && cmd.ProcessState != nil && cmd.ProcessState.ExitCode() == 2
	if (err != nil && !timedOut) || buf.overflow || json.Unmarshal(buf.data.Bytes(), &envelope) != nil || !envelope.OK || string(envelope.Result) == "null" || json.Unmarshal(envelope.Result, out) != nil {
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
	IsMainWorktree                                         bool
	Identity                                               struct{ Key string }
}

func treeName(r Receipt) string { return fmt.Sprintf("devloop-%x", sha256.Sum256([]byte(r.Key)))[:28] }

func (b orcaBackend) validTree(t orcaTree, r Receipt) bool {
	return (b.checkoutHead == "" || t.Head == b.checkoutHead) && t.HostID == "local" && t.RepoID == b.Workspace && strings.EqualFold(t.ProjectID, "github:"+b.Name) && !t.IsMainWorktree && strings.HasPrefix(t.ID, b.Workspace+"::") && strings.HasPrefix(t.Identity.Key, "wt2:local:") && t.DisplayName == treeName(r)
}

func (b orcaBackend) matches(ctx context.Context, r Receipt) (int, bool) {
	var list struct {
		Worktrees  []orcaTree
		Truncated  *bool
		TotalCount int
	}
	if !b.call(ctx, &list, "worktree", "list", "--repo", "id:"+b.Workspace, "--limit", "100") || list.Truncated == nil || *list.Truncated || len(list.Worktrees) == 0 || len(list.Worktrees) != list.TotalCount {
		return 0, false
	}
	n := 0
	for _, t := range list.Worktrees {
		if t.HostID != "local" || t.RepoID != b.Workspace || !strings.EqualFold(t.ProjectID, "github:"+b.Name) {
			return 0, false
		}
		if t.DisplayName == treeName(r) {
			if !b.validTree(t, r) || r.WorktreeID != "" && (t.ID != r.WorktreeID || t.Identity.Key != r.WorktreeIdentity) {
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

func (b orcaBackend) history(ctx context.Context, r Receipt) (orcaHistory, bool) {
	h, ok := b.historyWindow(ctx, r)
	return h, ok && !*h.Limited
}

func (b orcaBackend) historyWindow(ctx context.Context, r Receipt) (orcaHistory, bool) {
	var h orcaHistory
	ok := b.call(ctx, &h, "agent", "read", "orca_session_id:"+r.SessionID, "--limit", "100") && h.OrcaSessionID == r.SessionID && h.Agent == b.Agent && h.Kind == "chat" && h.Source == "chat" && h.Limited != nil && h.Entries != nil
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
	if r.SessionID == "" || len(list.Agents) != 1 {
		return false
	}
	a := list.Agents[0]
	return a.OrcaSessionID == r.SessionID && a.Agent == b.Agent && a.Kind == "chat" && a.WorktreeID == r.WorktreeID && a.HostID == "local" && (blank || a.State == state)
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
		args := []string{"worktree", "create", "--repo", "id:" + b.Workspace, "--name", treeName(*r), "--no-parent", "--setup", "skip"}
		if b.checkoutHead != "" {
			args = append(args, "--base-branch", b.checkoutHead)
		}
		if !b.call(ctx, &created, args...) || !b.validTree(created.Worktree, *r) || string(created.Lineage) != "null" || string(created.WorkspaceLineage) != "null" {
			return false
		}
		r.WorktreeID, r.WorktreeIdentity = created.Worktree.ID, created.Worktree.Identity.Key
		if !b.checkpoint("worktree_ready") {
			return false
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
	if r.Reason != "chat_ready" || r.SessionID == "" || r.StartBinding != r.chatBinding() || !b.unique(ctx, *r, true) {
		return false
	}
	if h, ok := b.history(ctx, *r); !ok || len(h.Entries) != 0 || h.State != "" || !b.checkpoint("send_uncertain") {
		return false
	}
	return b.send(ctx, r, msg) && b.checkpoint("request_accepted")
}
func (b orcaBackend) send(ctx context.Context, r *Receipt, msg string) bool {
	var sent struct {
		Status  string
		Receipt struct {
			Kind, OrcaSessionID, RequestID, Delivery string
			Chat                                     struct{ SessionID string }
		}
		Mutation struct{ RequestID string }
	}
	if !b.call(ctx, &sent, "agent", "send", "orca_session_id:"+r.SessionID, msg) {
		return false
	}
	s := sent.Receipt
	if sent.Status != "accepted" || s.Kind != "chat" || s.OrcaSessionID != r.SessionID || s.Chat.SessionID != r.SessionID || s.RequestID == "" || s.RequestID != sent.Mutation.RequestID || s.Delivery != "admitted_submitted" {
		return false
	}
	if r.UserTurnID == s.RequestID {
		return false
	}
	r.UserTurnID = s.RequestID
	return true
}

// Bind the persisted launch evidence to this exact blank session. Orca does
// not list a blank chat, so a substituted session ID cannot be checked there.
func (r Receipt) chatBinding() string {
	data, _ := json.Marshal([]string{r.Key, r.WorktreeID, r.WorktreeIdentity, r.SessionID, r.PromptDigest})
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
	if b.Roles != nil {
		response, err := roleCall(ctx, b.Config, r.Key, expected, false)
		if err != nil || reply == nil || !sameBinding(response.Receipt, *r) {
			return "blocked", "role_identity_mismatch"
		}
		*reply = response.Reply
		return response.Result, "role_observation"
	}
	if (r.Mode != "gates" && r.Mode != "orca-smoke" && r.Mode != "dispatch" && r.Mode != "dispatch-fixture") || r.SessionID == "" || r.UserTurnID == "" || r.WorktreeID == "" || r.WorktreeIdentity == "" || r.PromptDigest == "" {
		return "blocked", "missing_identity"
	}
	var w orcaWait
	if !b.call(ctx, &w, "agent", "wait", r.UserTurnID, "--timeout", "2") {
		return "unknown", "wait_unconfirmed"
	}
	if w.Status == "timed_out" {
		return "unknown", "turn_running"
	}
	if w.RequestID != r.UserTurnID || w.OrcaSessionID != r.SessionID || w.Status != "done" || w.Turn != "own" {
		return "blocked", "unproven_turn"
	}
	if w.Outcome != "success" {
		return "failed", "turn_failed"
	}
	if !b.unique(ctx, *r, false) {
		return "unknown", "identity_unconfirmed"
	}
	h, ok := b.historyWindow(ctx, *r)
	if ok && *h.Limited && (!b.continues(*r) || reply == nil || r.Cancellation != nil || len(h.Entries) < 2) {
		return "blocked", "history_truncated"
	}
	if !ok || h.State != "done" || len(h.Entries) < 2 {
		return "unknown", "history_unconfirmed"
	}
	first, last := h.Entries[0], h.Entries[len(h.Entries)-1]
	if last.Kind != "message" || last.Role != "assistant" || strings.TrimSpace(last.Text) == "" {
		return "blocked", "history_mismatch"
	}
	// Orca exposes only a newest-entry window. Match every visible user
	// message backwards against the journal, including the current prompt.
	prompts := []string{r.PromptDigest}
	if r.Advance != nil && b.continues(*r) {
		prompts = append(prompts, r.Advance.Prompts...)
	}
	remaining := len(prompts)
	for i := len(h.Entries) - 2; i >= 0; i-- {
		entry := h.Entries[i]
		if entry.Role != "user" {
			continue
		}
		if remaining == 0 || entry.Kind != "message" || fingerprint(entry.Text) != prompts[remaining-1] {
			return "blocked", "different_turn"
		}
		remaining--
	}
	if *h.Limited {
		if remaining == len(prompts) {
			return "blocked", "history_truncated"
		}
	} else if remaining != 0 || first.Role != "user" {
		return "blocked", "history_mismatch"
	}
	if b.continues(*r) && reply != nil {
		*reply = strings.TrimSpace(last.Text)
	}
	if r.Mode == "orca-smoke" && (len(h.Entries) != 2 || r.Marker == "" || first.Text != smokePrompt(r.Marker) || strings.TrimSpace(last.Text) != r.Marker) {
		return "failed", "wrong_reply"
	}
	if r.Mode == "gates" {
		if reply == nil || expected == "" || first.Text != expected || r.StartBinding != r.chatBinding() || (b.checkoutHead != "" && len(h.Entries) != 2) {
			return "blocked", "gate_history_mismatch"
		}
		*reply = strings.TrimSpace(last.Text)
	}
	r.Reply = true
	return "passed", ""
}

func smokePrompt(marker string) string {
	return "Visibility test only. Reply only with " + marker + ". Do not use tools or change files."
}

func (b orcaBackend) planningFinished(ctx context.Context, r Receipt) (bool, bool) {
	result, _ := b.completed(ctx, &r, "", nil)
	return result == "passed", result == "passed"
}

func (b orcaBackend) idleSession(ctx context.Context, r Receipt) bool {
	done, _ := b.planningFinished(ctx, r)
	return done
}

// Managed verification is rejected during configuration validation.
func (b orcaBackend) resumeImplementation(context.Context, Receipt, *Receipt, string) bool {
	return false
}
