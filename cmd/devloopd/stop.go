package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

// Require a withdrawn enrollment with no App history before cancellation.
func stopIssue(ctx context.Context, db *sql.DB, c Config, path string, issue int, expected *Receipt) error {
	mode := "dispatch"
	if c.FixtureAPI != "" {
		mode = "dispatch-fixture"
	}
	if c.Issue != 0 && c.Issue != issue {
		return errors.New("issue outside dispatch scope")
	}
	identity, _ := json.Marshal([]any{mode, c})
	var raw, phase string
	if c.Workspace == "" || c.Agent == "" || c.Machine == "" || c.Operator <= 0 || c.Label != "devloop" || len(c.CLI) == 0 || db.QueryRowContext(ctx, `SELECT phase,receipt FROM intake WHERE issue=? AND EXISTS(SELECT 1 FROM profile WHERE id=1 AND identity=?)`, issue, string(identity)).Scan(&phase, &raw) != nil {
		return errors.New("unconfirmed task or profile")
	}
	t := intake{issue: issue}
	if json.Unmarshal([]byte(raw), &t.Receipt) != nil || t.Mode != mode || t.Key != fmt.Sprintf("%d:%d:intake", c.Repository, issue) || t.Phase != phase || (c.Backend != "orca" && (t.SessionID == "" || t.UserTurnID == "")) || t.Delivery == "" {
		return errors.New("invalid execution identity")
	}
	if expected != nil && (expected.SessionID != t.SessionID || expected.UserTurnID != t.UserTurnID || expected.Delivery != t.Delivery) {
		return errors.New("execution changed")
	}
	if phase == "stopped" && t.Result == "cancelled" {
		return t.report(path)
	}
	if phase != "bound" && !(c.Backend == "orca" && phase == "starting") {
		return errors.New("expected a bound task")
	}
	c.Issue = issue
	if checkIssue(ctx, c, false) != "label_removed" {
		return errors.New("withdrawal not confirmed")
	}
	if c.Backend != "orca" && !c.executor().idleSession(ctx, t.Receipt) {
		return errors.New("idle execution not confirmed")
	}
	withdrawn := func() error {
		var view struct {
			Number    int
			Withdrawn bool
		}
		if err := issuePolicy(ctx, c, &view, "enrollment", fmt.Sprint(issue)); err != nil || view.Number != issue || !view.Withdrawn {
			return errors.New("App history present or unavailable")
		}
		if checkIssue(ctx, c, true) != "label_removed" {
			return errors.New("withdrawal changed")
		}
		return nil
	}
	if err := withdrawn(); err != nil {
		return err
	}
	if c.Backend == "orca" {
		t.persisted = raw
		if err := cancelOrca(ctx, db, c, path, &t, withdrawn); err != nil {
			return err
		}
		raw = t.persisted
		if err := withdrawn(); err != nil {
			return err
		}
	}
	t.Phase, t.Result, t.Reason, t.Updated = "stopped", "cancelled", "label_removed", time.Now().UTC()
	b, err := json.Marshal(t.Receipt)
	if err != nil {
		return err
	}
	res, err := db.ExecContext(ctx, `UPDATE intake SET phase='stopped',receipt=? WHERE issue=? AND phase=? AND receipt=? AND EXISTS(SELECT 1 FROM profile WHERE id=1 AND identity=?)`, string(b), issue, phase, raw, string(identity))
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil || n != 1 {
		var current string
		var winner Receipt
		if db.QueryRowContext(ctx, "SELECT receipt FROM intake WHERE issue=? AND phase='stopped'", issue).Scan(&current) != nil || json.Unmarshal([]byte(current), &winner) != nil || winner.Result != "cancelled" || winner.SessionID != t.SessionID || winner.UserTurnID != t.UserTurnID || winner.Delivery != t.Delivery || winner.Key != t.Key {
			return errors.New("reservation changed")
		}
		t.Receipt = winner
	}
	return t.report(path)
}
