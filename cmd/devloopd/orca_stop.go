package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

type cancellation struct {
	Token, RequestID, Outcome string
	Requested, Confirmed      time.Time
}

func (x cancellation) prompt() string {
	return "Stop this task now. Do not start any further work. Reply only with " + x.Token + " after all prior actions have stopped."
}

type orcaWait struct{ RequestID, OrcaSessionID, Status, Stage, Turn, Outcome string }

func (b orcaBackend) waitFor(ctx context.Context, r Receipt, id, seconds string) orcaWait {
	var w orcaWait
	if id == "" || !b.call(ctx, &w, "agent", "wait", id, "--timeout", seconds) || w.RequestID != id || w.OrcaSessionID != r.SessionID {
		return orcaWait{}
	}
	return w
}

func (b orcaBackend) stopHistory(ctx context.Context, r Receipt, state string, ack bool) bool {
	if !b.inState(ctx, r, state) {
		return false
	}
	h, ok := b.read(ctx, r, "100")
	if !ok || *h.Limited || h.State != state || len(h.Entries) == 0 {
		return false
	}
	first := h.Entries[0]
	if first.Kind != "message" || first.Role != "user" || fmt.Sprintf("%x", sha256.Sum256([]byte(first.Text))) != r.PromptDigest {
		return false
	}
	users := 1
	for _, entry := range h.Entries[1:] {
		if entry.Role == "user" {
			users++
			if !ack || users != 2 || entry.Kind != "message" || entry.Text != r.Cancellation.prompt() {
				return false
			}
		}
		if state == "done" && entry.Kind == "tool" && (entry.State == "running" || entry.State == "pending") {
			return false
		}
	}
	if !ack {
		return true
	}
	last := h.Entries[len(h.Entries)-1]
	return users == 2 && last.Kind == "message" && last.Role == "assistant" && strings.TrimSpace(last.Text) == r.Cancellation.Token
}

// Only a proven, completed turn or an unconsumed pre-send checkpoint can
// release capacity. An accepted steering message alone proves neither.
func cancelOrca(ctx context.Context, db *sql.DB, c Config, path string, t *intake, withdrawn func() error) error {
	b := orcaBackend{c}
	r := &t.Receipt
	x := r.Cancellation
	unknown := errors.New("Orca stop unconfirmed; reservation retained")
	if t.Phase == "starting" && t.Reason != "request_accepted" && x == nil {
		if !r.resumable() || r.UserTurnID != "" || r.PromptDigest == "" {
			return unknown
		}
		switch r.Reason {
		case "worktree_pending":
			if r.WorktreeID != "" || r.WorktreeIdentity != "" || r.SessionID != "" {
				return unknown
			}
		case "worktree_ready", "chat_ready":
			if r.WorktreeID == "" || r.WorktreeIdentity == "" || !b.unique(ctx, *r, true) {
				return unknown
			}
			if r.Reason == "worktree_ready" && r.SessionID != "" {
				return unknown
			}
			if r.Reason == "chat_ready" {
				if r.SessionID == "" || r.StartBinding != r.chatBinding() {
					return unknown
				}
				if h, ok := b.read(ctx, *r, "1"); !ok || *h.Limited || len(h.Entries) != 0 || h.State != "" {
					return unknown
				}
			}
		}
		now := time.Now().UTC()
		r.Cancellation = &cancellation{Requested: now, Confirmed: now, Outcome: "not_sent"}
		return nil
	}
	if r.WorktreeID == "" || r.WorktreeIdentity == "" || r.SessionID == "" || r.UserTurnID == "" || r.PromptDigest == "" || (r.StartBinding != "" && r.StartBinding != r.chatBinding()) {
		return unknown
	}
	if x == nil {
		w := b.waitFor(ctx, *r, r.UserTurnID, "1")
		if w.Status == "done" {
			if !b.idleSession(ctx, *r) {
				return unknown
			}
			now := time.Now().UTC()
			r.Cancellation = &cancellation{Requested: now, Confirmed: now, Outcome: "already_done"}
			return nil
		}
		if w.Status != "timed_out" || w.Stage != "turn_running" || !b.stopHistory(ctx, *r, "working", false) {
			return unknown
		}
		if err := withdrawn(); err != nil {
			return err
		}
		x = &cancellation{Token: "DEVLOOP_STOPPED_" + rand.Text(), Requested: time.Now().UTC()}
		r.Cancellation = x
		r.Reason = "cancel_uncertain"
		if err := t.save(db, path, t.Phase, 0); err != nil {
			return err
		}
		var sent struct {
			Status  string
			Receipt struct {
				Kind, OrcaSessionID, RequestID string
				Chat                           struct{ SessionID string }
			}
			Mutation struct{ RequestID string }
		}
		if !b.call(ctx, &sent, "agent", "send", "orca_session_id:"+r.SessionID, x.prompt(), "--now") || sent.Status != "accepted" || sent.Receipt.Kind != "chat" || sent.Receipt.OrcaSessionID != r.SessionID || sent.Receipt.Chat.SessionID != r.SessionID || sent.Receipt.RequestID == "" || sent.Receipt.RequestID == r.UserTurnID || sent.Receipt.RequestID != sent.Mutation.RequestID {
			return unknown
		}
		x.RequestID = sent.Receipt.RequestID
		r.Reason = "cancel_pending"
		if err := t.save(db, path, t.Phase, 0); err != nil {
			return err
		}
	}
	if r.Reason != "cancel_pending" || x.Requested.IsZero() || x.RequestID == "" || x.RequestID == r.UserTurnID || x.Token == "" {
		return unknown
	}
	original := b.waitFor(ctx, *r, r.UserTurnID, "30")
	stop := b.waitFor(ctx, *r, x.RequestID, "10")
	if original.Status != "done" || stop.Status != "done" || original.Outcome != "success" || stop.Outcome != "success" || original.Turn != stop.Turn || !b.stopHistory(ctx, *r, "done", true) {
		return unknown
	}
	switch original.Turn {
	case "shared":
		x.Outcome = "cooperative_stop"
	case "own":
		x.Outcome = "completed_before_stop"
	default:
		return unknown
	}
	x.Confirmed = time.Now().UTC()
	return nil
}
