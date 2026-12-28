package main

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/UniClipboard/devloop/internal/workflow"
)

func request(ctx context.Context, method, endpoint, token string, out any) int {
	status, _, _ := requestMeta(ctx, method, endpoint, token, "", out)
	return status
}

// The signed workflow already requires an authenticated gh. Use its account
// for active dispatches without extracting credentials or spending the public
// discovery quota on each poll.
func readActiveIssue(ctx context.Context, c Config, out any) bool {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "gh", "api", "--hostname", "github.com", fmt.Sprintf("repos/%s/issues/%d", c.Name, c.Issue))
	cmd.WaitDelay = time.Second
	cmd.Env = policyEnv()
	var response limited
	cmd.Stdout = &response
	return cmd.Run() == nil && !response.overflow && json.Unmarshal(response.data.Bytes(), out) == nil
}

func readLabelEvent(ctx context.Context, c Config) string {
	var event struct {
		ID    int64
		Event string
		Label struct{ Name string }
		Issue struct {
			Number        int
			RepositoryURL string `json:"repository_url"`
		}
	}
	repo := "https://api.github.com/repos/" + c.Name
	if request(ctx, "GET", fmt.Sprintf("%s/issues/events/%d", repo, c.EventID), "", &event) != 200 {
		return "event_unavailable"
	}
	if event.ID != c.EventID || event.Event != "labeled" || event.Label.Name != c.Label || event.Issue.Number != c.Issue || event.Issue.RepositoryURL != repo {
		return "event_mismatch"
	}
	return ""
}

func eligible(ctx context.Context, c Config) string {
	return checkIssue(ctx, c, false)
}

func checkIssue(ctx context.Context, c Config, bound bool) string {
	api := c.FixtureAPI
	if api == "" {
		api = "https://api.github.com"
	}
	repo := api + "/repos/" + c.Name
	token := os.Getenv("DEVLOOP_GITHUB")
	var target struct {
		ID       int64
		Name     string `json:"full_name"`
		Archived bool
	}
	if !bound {
		if request(ctx, "GET", repo, token, &target) != 200 {
			return "github_unavailable"
		}
		if target.ID != c.Repository || target.Name != c.Name || target.Archived {
			return "repository_changed"
		}
	}
	var issue struct {
		RepositoryURL string `json:"repository_url"`
		Number        int
		State         string
		PR            json.RawMessage `json:"pull_request"`
		Locked        bool
		Assignees     []json.RawMessage
		Labels        []struct{ Name string }
	}
	if bound && c.Operator > 0 && c.FixtureAPI == "" && token == "" {
		if !readActiveIssue(ctx, c, &issue) {
			return "github_unavailable"
		}
	} else if request(ctx, "GET", fmt.Sprintf("%s/issues/%d", repo, c.Issue), token, &issue) != 200 {
		return "github_unavailable"
	}
	if bound {
		if issue.Number != c.Issue || issue.PR != nil || issue.RepositoryURL != repo {
			return "github_unavailable"
		}
		if issue.State == "closed" {
			return "closed"
		}
		if issue.State != "open" {
			return "github_unavailable"
		}
		if c.Operator != 0 && !hasLabel(issue.Labels, c.Label) {
			if issue.Labels == nil {
				return "github_unavailable"
			}
			return "label_removed"
		}
		planning := false
		for _, label := range issue.Labels {
			switch label.Name {
			case "blocked:decision", "blocked:visual", "blocked:external", "status:needs-decision", "status:ready-for-test":
				return "waiting"
			case "status:in-review", "status:verified":
				if c.FixtureAPI == "" {
					return "review"
				}
			case "status:verifying", "status:in-progress":
				// Without managed gates there is no CI watcher to notice
				// an external merge before the review phase.
				if c.FixtureAPI == "" && c.Verifier == "" {
					return "review"
				}
			case "status:planning":
				planning = true
			}
		}
		if planning {
			return "planning"
		}
		return "open"
	}
	if issue.Number != c.Issue || issue.RepositoryURL != repo || issue.State != "open" || issue.PR != nil || (c.Operator != 0 && (issue.Locked || len(issue.Assignees) > 0)) {
		return "issue_ineligible"
	}
	if c.Operator != 0 && (hasBlockingOrActiveStatus(issue.Labels) || hasLabel(issue.Labels, "duplicate") || hasLabel(issue.Labels, "wontfix")) {
		return "issue_held"
	}
	for _, label := range issue.Labels {
		if label.Name == c.Label {
			return ""
		}
	}
	return "label_removed"
}

type Receipt struct {
	Gate2                                      *gate2Binding         `json:",omitempty"`
	Gate3                                      []reviewDelivery      `json:",omitempty"`
	Gate4                                      *workflow.Gate4Review `json:",omitempty"`
	CIRepairs                                  []ciRepair            `json:",omitempty"`
	Cancellation                               *cancellation         `json:",omitempty"`
	StartBinding                               string                `json:",omitempty"`
	RecoveryIssue                              string                `json:",omitempty"`
	WorktreeID                                 string                `json:",omitempty"`
	WorktreeIdentity                           string                `json:",omitempty"`
	ParentWorktreeID                           string                `json:",omitempty"`
	ParentWorktreeIdentity                     string                `json:",omitempty"`
	PromptDigest                               string                `json:",omitempty"`
	Marker                                     string                `json:",omitempty"`
	sessionTitle                               string                // Display only. Keep issue text out of persisted receipts.
	Mode, Key, Delivery, Phase, Reason, Result string
	Received                                   int64
	Acknowledged                               bool
	SessionID, UserTurnID                      string
	Matches                                    *int
	Reply                                      bool
	GUI                                        *bool
	Tokens                                     *int
	Updated                                    time.Time
}

func writeReport(path string, r Receipt) error {
	if r.Mode != "dispatch" && r.Mode != "dispatch-fixture" {
		r.Updated = time.Now().UTC()
	}
	f, e := os.CreateTemp(filepath.Dir(path), ".receipt-*")
	if e != nil {
		return e
	}
	defer os.Remove(f.Name())
	e = json.NewEncoder(f).Encode(r)
	if closeErr := f.Close(); e != nil {
		return e
	} else if closeErr != nil {
		return closeErr
	}
	return os.Rename(f.Name(), path)
}

func run(db *sql.DB, c Config, mode, path string, budget, poll time.Duration) int {
	ctx, cancel := context.WithTimeout(context.Background(), budget)
	defer cancel()
	_, err := db.Exec("CREATE TABLE IF NOT EXISTS execution(id INTEGER PRIMARY KEY CHECK(id=1), phase TEXT, receipt TEXT)")
	if err != nil {
		return 2
	}
	r := Receipt{Mode: mode, Key: fmt.Sprintf("%d:%d:1:smoke:initial", c.Repository, c.Issue), Phase: "idle", Result: "unknown"}
	if c.HookID > 0 {
		r.Key = fmt.Sprintf("%d:%d:1:smoke:hook-%d", c.Repository, c.Issue, c.HookID)
	}
	var raw string
	err = db.QueryRow("SELECT receipt FROM execution WHERE id=1").Scan(&raw)
	if err == nil {
		if json.Unmarshal([]byte(raw), &r) != nil {
			return 2
		}
	} else if err != sql.ErrNoRows {
		return 2
	}
	save := func(next, reason, result string) bool {
		prev := r.Phase
		r.Phase, r.Reason, r.Result = next, reason, result
		b, _ := json.Marshal(r)
		var res sql.Result
		var e error
		if prev == "idle" {
			res, e = db.Exec("INSERT OR IGNORE INTO execution VALUES(1,?,?)", next, string(b))
		} else {
			res, e = db.Exec("UPDATE execution SET phase=?,receipt=? WHERE id=1 AND phase=? AND receipt=?", next, string(b), prev, raw)
		}
		if e != nil {
			return false
		}
		n, _ := res.RowsAffected()
		if n != 1 {
			return false
		}
		raw = string(b)
		return writeReport(path, r) == nil
	}
	token := os.Getenv("DEVLOOP_CONSUMER")
	if writeReport(path, r) != nil {
		return 2
	}
	for ctx.Err() == nil {
		switch r.Phase {
		case "idle":
			if mode == "orca-smoke" {
				r.Marker = "DEVLOOP_" + rand.Text()
				r.Key += ":" + r.Marker
				if !save("pending", "", "unknown") {
					return 2
				}
				continue
			}
			if mode == "replay" {
				reason := readLabelEvent(ctx, c)
				if reason == "event_unavailable" {
					r.Reason = reason
					break
				}
				r.Delivery = fmt.Sprintf("github-event-%d", c.EventID)
				r.Received = time.Now().Unix()
				if reason != "" {
					if !save("stopped", reason, "blocked") {
						return 2
					}
					return 3
				}
				if !save("pending", "", "unknown") {
					return 2
				}
				continue
			}
			var l Lease
			code := request(ctx, "POST", c.Relay+"/v1/leases", token, &l)
			if code == 200 {
				if l.Event.Version != 1 || l.Event.Scope != c.Scope || l.Event.Delivery == "" || l.ID == "" || l.Event.Received <= 0 {
					return 2
				}
				r.Delivery, r.Received = l.Event.Delivery, l.Event.Received
				if !save("pending", "", "unknown") {
					return 2
				}
				r.Acknowledged = request(ctx, "POST", c.Relay+"/v1/leases/"+l.ID+"/ack", token, nil) == 204
				if !save("pending", "", "unknown") {
					return 2
				}
				continue
			}
			if code == 204 {
				r.Reason = "no_event"
			} else {
				r.Reason = "relay_unavailable"
			}
		case "pending":
			count, ok := c.executor().matches(ctx, r)
			if !ok {
				r.Reason = "catalog_unavailable"
				break
			}
			if count != 0 {
				r.Matches = &count
				if !save("stopped", "existing_session", "blocked") {
					return 2
				}
				return 3
			}
			reason := ""
			if mode != "orca-smoke" {
				reason = eligible(ctx, c)
			}
			if reason == "github_unavailable" {
				r.Reason = reason
				break
			}
			if reason != "" {
				if !save("stopped", reason, "blocked") {
					return 2
				}
				return 3
			}
			if ctx.Err() != nil {
				break
			}
			msg := prompt
			if mode == "orca-smoke" {
				msg = smokePrompt(r.Marker)
			}
			r.prepareStart(c, msg)
			if !save("starting", r.Reason, "unknown") {
				return 2
			}
			if mode == "orca-smoke" {
				continue
			}
			if !c.executor().launch(ctx, &r, msg, false) {
				return 3
			}
			if !save("bound", "", "unknown") {
				return 2
			}
			continue
		case "starting":
			if mode != "orca-smoke" || !r.resumable() {
				return 3
			}
			if r.Mode != mode || r.Marker == "" || r.Key != fmt.Sprintf("%d:%d:1:smoke:initial:%s", c.Repository, c.Issue, r.Marker) {
				r.RecoveryIssue = "invalid_smoke_identity"
				save("starting", r.Reason, "unknown")
				return 3
			}
			c.checkpoint = func(reason string) bool { r.RecoveryIssue = ""; return save("starting", reason, "unknown") }
			if !c.executor().launch(ctx, &r, smokePrompt(r.Marker), false) {
				if r.resumable() {
					r.RecoveryIssue = "execution_unconfirmed"
					save("starting", r.Reason, "unknown")
				}
				return 3
			}
			r.RecoveryIssue = ""
			if !save("bound", "", "unknown") {
				return 2
			}
			continue
		case "stopped":
			return 3
		case "passed":
			return 0
		case "bound":
			result, reason := c.executor().completed(ctx, &r, prompt, nil)
			if result == "passed" {
				if !save("passed", "", "passed") {
					return 2
				}
				return 0
			}
			if result != "unknown" {
				if !save("stopped", reason, result) {
					return 2
				}
				return 3
			}
			if mode == "orca-smoke" && reason != r.Reason && !save("bound", reason, "unknown") {
				return 2
			}
			r.Reason = reason
		default:
			return 2
		}
		if writeReport(path, r) != nil {
			return 2
		}
		select {
		case <-ctx.Done():
		case <-time.After(poll):
		}
	}
	r.Reason = "deadline_" + r.Reason
	if writeReport(path, r) != nil {
		return 2
	}
	return 4
}
