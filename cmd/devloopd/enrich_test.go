package main

import (
	"context"
	"database/sql"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestIssueEnricherCachesAndAppliesRealMetadata(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "enrich.sqlite")
	db, err := sql.Open("sqlite", "file:"+dbPath+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	calls := 0
	enricher, err := newIssueEnricher(db, "example-org/demo", func(ctx context.Context, repo string, issue int) (issueEnrichment, error) {
		calls++
		return issueEnrichment{
			Issue:       issue,
			Title:       "[Bug] Fix Wayland auto-paste consent focus",
			State:       "CLOSED",
			Level:       "L3",
			Phase:       "verifying",
			Revision:    14,
			PR:          "#3276",
			Gate1Passed: true,
			Gates: []UIGateObservation{
				{Gate: 1, Result: "passed", Harness: "Plan review", Execution: "Approved revised plan"},
			},
			RevHistory: []UIRevision{
				{Rev: 1, Name: "Gate 1 · Plan review", Summary: "Approved revised plan", Status: "success"},
			},
		}, nil
	})
	if err != nil {
		t.Fatal(err)
	}

	raw := []UITask{{
		ID:        3271,
		Level:     "L2",
		Group:     "completed",
		Title:     "Issue #3271 (dispatch)",
		Subtitle:  "closed · closure_observed_integration_unverified",
		PR:        "—",
		Revisions: 1,
		Tokens:    nil,
	}}

	enriched := enricher.enrichTasks(context.Background(), raw)
	if calls != 1 {
		t.Fatalf("expected 1 fetch call, got %d", calls)
	}
	got := enriched[0]
	if got.Title != "[Bug] Fix Wayland auto-paste consent focus" {
		t.Fatalf("unexpected title: %q", got.Title)
	}
	if got.Level != "L3" || got.Revisions != 14 || got.PR != "#3276" || !got.Gate1Approved || got.Phase != "verifying" {
		t.Fatalf("unexpected enriched fields: %+v", got)
	}
	if got.Progress == nil || len(got.Progress.Gates) != 1 || got.Progress.Gates[0].Result != "passed" {
		t.Fatalf("expected structured progress gates, got: %+v", got.Progress)
	}
	if !strings.Contains(got.Subtitle, "PR #3276") || !strings.Contains(got.Subtitle, "验证与检查中") {
		t.Fatalf("expected readable Chinese subtitle, got: %q", got.Subtitle)
	}
	if got.Tokens != nil {
		t.Fatal("unknown tokens must remain nil")
	}

	// Second call hits SQLite cache without calling fetcher again
	_ = enricher.enrichTasks(context.Background(), raw)
	if calls != 1 {
		t.Fatalf("expected cache hit (calls=1), got %d", calls)
	}
}

func TestIssueEnricherPromotesBlockedTaskAndParsesControlComments(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "enrich-blocked.sqlite")
	db, err := sql.Open("sqlite", "file:"+dbPath+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	sampleComment := "@operator-a · evidence · in-progress → in-progress · revision 5\n\n<!-- unic-devloop: {\"action\": \"evidence\", \"actor\": \"operator-a\", \"at\": \"2026-12-16T00:18:28Z\", \"data\": {\"evidence\": {\"execution\": \"Stable targets missing fc45. External configuration required.\", \"result\": \"blocked\"}, \"gate\": 2}, \"issue\": 108, \"revision\": 4, \"v\": 1} -->"
	ev, ok := parseDevLoopControlComment(sampleComment, "2026-12-16T00:18:29Z")
	if !ok {
		t.Fatal("expected control comment to parse")
	}
	if ev.Revision != 5 || ev.Action != "evidence" || ev.FromPhase != "in-progress" || ev.ToPhase != "in-progress" || ev.Gate != 2 || ev.Result != "blocked" {
		t.Fatalf("unexpected parsed event: %+v", ev)
	}

	enricher, err := newIssueEnricher(db, "example-org/demo", func(ctx context.Context, repo string, issue int) (issueEnrichment, error) {
		return issueEnrichment{
			Issue:        issue,
			Title:        "Make current RPMs available on Fedora 45",
			State:        "OPEN",
			Level:        "L3",
			Phase:        "in-progress",
			Revision:     6,
			Generation:   1,
			Owner:        "operator-a",
			LeaseUntil:   "2026-12-16T00:41:20Z",
			Plan:         "Compare metadata, verify build, and confirm DNF installation.",
			Gate1Passed:  true,
			Blockers:     []string{"external"},
			MissingChans: []string{"copr-alpha", "copr-stable"},
			Actions:      []string{"unblock"},
			Gates: []UIGateObservation{
				{Gate: 1, Result: "passed", Harness: "Plan review", Execution: "Approved 5-step plan."},
				{Gate: 2, Result: "blocked", Harness: "COPR check", Execution: "Stable targets missing fc45."},
			},
			Events: []UIWorkflowEvent{ev},
		}, nil
	})
	if err != nil {
		t.Fatal(err)
	}

	raw := []UITask{{
		ID:        108,
		Level:     "L2",
		Group:     "running",
		Phase:     "bound",
		Title:     "Issue #108 (dispatch)",
		Session:   "lody-sess-108",
		Revisions: 1,
	}}
	got := enricher.enrichTasks(context.Background(), raw)[0]
	if got.Group != "attention" {
		t.Fatalf("expected blocked running task promoted to attention, got %q", got.Group)
	}
	if got.Phase != "in-progress" {
		t.Fatalf("expected phase in-progress, got %q", got.Phase)
	}
	if got.Progress == nil || len(got.Progress.Blockers) != 1 || got.Progress.Blockers[0] != "external" {
		t.Fatalf("missing blockers in progress: %+v", got.Progress)
	}
	if len(got.Progress.Actions) != 1 || got.Progress.Actions[0] != "unblock" {
		t.Fatalf("missing actions in progress: %+v", got.Progress)
	}
	if len(got.Progress.Gates) != 2 || got.Progress.Gates[1].Result != "blocked" {
		t.Fatalf("expected Gate 2 blocked result, got: %+v", got.Progress.Gates)
	}
}

func TestLodySessionEnricherCachesAndAttachesChildren(t *testing.T) {
	calls := 0
	online := true
	enr := newLodySessionEnricher(Config{}, func(ctx context.Context, cfg Config, sessionID string) (lodyObservation, bool) {
		calls++
		return lodyObservation{
			Live: &UILiveSession{
				ID:            sessionID,
				State:         "idle",
				MachineOnline: &online,
				Branch:        "intake-108",
				LatestSummary: "Delegated local VM build check to worker.",
			},
			Children: []UILiveSession{
				{
					ID:            "worker-108",
					Title:         "#108 Fedora 45 RPM verification",
					State:         "busy",
					Branch:        "fix/fedora45-copr",
					LatestSummary: "Local aarch64 rpmbuild passed.",
				},
			},
		}, true
	})
	now := time.Unix(1_800_000_000, 0)
	enr.now = func() time.Time { return now }

	tasks := []UITask{
		{ID: 108, Group: "attention", Phase: "in-progress", Session: "coord-108"},
		{ID: 109, Group: "completed", Phase: "closed", Session: "coord-109"},
		{ID: 110, Group: "queued", Phase: "pending", Session: "—"},
	}

	got := enr.enrichTasks(context.Background(), tasks)
	if calls != 1 {
		t.Fatalf("expected 1 lody probe (active bound task only), got %d", calls)
	}
	if got[0].Progress == nil || got[0].Progress.LiveSession == nil || got[0].Progress.LiveSession.State != "idle" {
		t.Fatalf("expected live coordinator session, got %+v", got[0].Progress)
	}
	if len(got[0].Progress.ChildSessions) != 1 || got[0].Progress.ChildSessions[0].ID != "worker-108" {
		t.Fatalf("expected 1 child session, got %+v", got[0].Progress.ChildSessions)
	}
	if got[1].Progress != nil || got[2].Progress != nil {
		t.Fatalf("expected completed and queued tasks skipped")
	}

	// Second call within TTL uses cache
	_ = enr.enrichTasks(context.Background(), tasks)
	if calls != 1 {
		t.Fatalf("expected cached lody observation (calls=1), got %d", calls)
	}

	// Verify waiting phase maps to attention in receiptToUITask
	waitingTask := receiptToUITask(111, "waiting", Receipt{Key: "202:111:intake", Phase: "waiting", Reason: "human_decision"}, taskAnnotation{}, "p1", "r1", nil)
	if waitingTask.Group != "attention" || waitingTask.Phase != "waiting" {
		t.Fatalf("expected waiting receipt mapped to attention, got group=%q phase=%q", waitingTask.Group, waitingTask.Phase)
	}

	// Verify markdown stripping for brief summaries
	summary := sanitizeBriefSummary("## **#108 Build passed** — see [log](https://example.org/log)\n| col |\n|---|", 80)
	if summary != "#108 Build passed — see log" {
		t.Fatalf("unexpected sanitized summary: %q", summary)
	}
}
