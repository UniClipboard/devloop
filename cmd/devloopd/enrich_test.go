package main

import (
	"context"
	"database/sql"
	"path/filepath"
	"strings"
	"testing"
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
	if got.Level != "L3" || got.Revisions != 14 || got.PR != "#3276" || !got.Gate1Approved {
		t.Fatalf("unexpected enriched fields: %+v", got)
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
