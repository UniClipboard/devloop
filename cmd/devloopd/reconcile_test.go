package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
)

func openTestIntakeDB(t *testing.T) *sql.DB {
	t.Helper()
	dbPath := filepath.Join(t.TempDir(), "intake #1.sqlite")
	db, err := sql.Open("sqlite", stateURI(dbPath)+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(`CREATE TABLE intake(issue INTEGER PRIMARY KEY, phase TEXT NOT NULL, receipt TEXT NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(dbPath); err != nil {
		t.Fatalf("SQLite opened a different path: %v", err)
	}
	return db
}

func TestReconcileMissedOperatorVerificationAndETag(t *testing.T) {
	db := openTestIntakeDB(t)
	report := filepath.Join(t.TempDir(), "status.json")

	// Pre-populate issue 40 as already tracked so reconcile must skip its /events endpoint.
	existingReceipt, _ := json.Marshal(Receipt{Mode: "dispatch-fixture", Key: "202:40:intake", Phase: "bound", Result: "unknown"})
	if _, err := db.Exec(`INSERT INTO intake VALUES(40, 'bound', ?)`, string(existingReceipt)); err != nil {
		t.Fatal(err)
	}

	var (
		failEventsOnce atomic.Bool
		issue40Events  atomic.Int32
		listHits       atomic.Int32
		notModifiedHit atomic.Int32
		srvURL         string
	)
	failEventsOnce.Store(true)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		repoURL := srvURL + "/repos/example-org/demo"
		switch r.URL.Path {
		case "/repos/example-org/demo":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":        202,
				"full_name": "example-org/demo",
				"archived":  false,
			})
		case "/repos/example-org/demo/issues":
			listHits.Add(1)
			if r.Header.Get("If-None-Match") == `"etag-v1"` {
				notModifiedHit.Add(1)
				w.WriteHeader(http.StatusNotModified)
				return
			}
			w.Header().Set("ETag", `"etag-v1"`)
			_ = json.NewEncoder(w).Encode([]map[string]any{
				// Already in intake -> must skip /events
				{"number": 40, "repository_url": repoURL, "state": "open", "labels": []map[string]string{{"name": "devloop"}}},
				// Valid operator-labeled issue with status:triage (verified across 2 event pages)
				{"number": 48, "repository_url": repoURL, "state": "open", "labels": []map[string]string{{"name": "devloop"}, {"name": "status:triage"}}},
				// Labeled by operator, then unlabeled, then re-labeled by non-operator -> must reject
				{"number": 49, "repository_url": repoURL, "state": "open", "labels": []map[string]string{{"name": "devloop"}}},
				// Pull request -> must ignore
				{"number": 50, "repository_url": repoURL, "state": "open", "pull_request": map[string]any{}, "labels": []map[string]string{{"name": "devloop"}}},
				// Locked issue -> must ignore
				{"number": 51, "repository_url": repoURL, "state": "open", "locked": true, "labels": []map[string]string{{"name": "devloop"}}},
				// Assigned issue -> must ignore
				{"number": 52, "repository_url": repoURL, "state": "open", "assignees": []map[string]any{{"id": 1}}, "labels": []map[string]string{{"name": "devloop"}}},
				// Active non-triage workflow status -> must ignore
				{"number": 53, "repository_url": repoURL, "state": "open", "labels": []map[string]string{{"name": "devloop"}, {"name": "status:in-review"}}},
				// Blocked issue -> must ignore
				{"number": 54, "repository_url": repoURL, "state": "open", "labels": []map[string]string{{"name": "devloop"}, {"name": "blocked:external"}}},
			})
		case "/repos/example-org/demo/issues/40/events":
			issue40Events.Add(1)
			w.WriteHeader(http.StatusInternalServerError)
		case "/repos/example-org/demo/issues/48/events":
			if failEventsOnce.CompareAndSwap(true, false) {
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			if r.URL.Query().Get("page") == "2" {
				_ = json.NewEncoder(w).Encode([]map[string]any{
					{
						"id":         90048,
						"event":      "labeled",
						"created_at": "2026-12-16T07:30:00Z",
						"label":      map[string]string{"name": "devloop"},
						"actor":      map[string]any{"id": 123, "type": "User"},
					},
				})
				return
			}
			w.Header().Set("Link", fmt.Sprintf(`<%s/repos/example-org/demo/issues/48/events?per_page=100&page=2>; rel="next"`, srvURL))
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{
					"id":         90047,
					"event":      "labeled",
					"created_at": "2026-12-16T07:00:00Z",
					"label":      map[string]string{"name": "devloop"},
					"actor":      map[string]any{"id": 999, "type": "User"},
				},
			})
		case "/repos/example-org/demo/issues/49/events":
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{
					"id":         90049,
					"event":      "labeled",
					"created_at": "2026-12-16T07:00:00Z",
					"label":      map[string]string{"name": "devloop"},
					"actor":      map[string]any{"id": 123, "type": "User"},
				},
				{
					"id":         90050,
					"event":      "unlabeled",
					"created_at": "2026-12-16T07:10:00Z",
					"label":      map[string]string{"name": "devloop"},
					"actor":      map[string]any{"id": 123, "type": "User"},
				},
				{
					"id":         90051,
					"event":      "labeled",
					"created_at": "2026-12-16T07:20:00Z",
					"label":      map[string]string{"name": "devloop"},
					"actor":      map[string]any{"id": 999, "type": "User"},
				},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	srvURL = srv.URL

	cfg := Config{
		Scope: Scope{
			Repository: 202,
			Name:       "example-org/demo",
			Operator:   123,
			HookID:     303,
			Label:      "devloop",
		},
		FixtureAPI: srv.URL,
	}

	var etag string
	// First call: issue 48 /events transiently returns 503 -> must NOT advance etag.
	added, _ := reconcileMissed(context.Background(), db, cfg, report, &etag)
	if added {
		t.Fatalf("expected no issue added on transient /events 503")
	}
	if etag != "" {
		t.Fatalf("expected empty etag after transient error, got %q", etag)
	}

	// Second call: issue 48 succeeds across 2 pages; 49/50/51/52 rejected; etag cached.
	added, hasETag := reconcileMissed(context.Background(), db, cfg, report, &etag)
	if !added || !hasETag || etag != `"etag-v1"` {
		t.Fatalf("expected added=true hasETag=true etag=etag-v1, got added=%v hasETag=%v etag=%q", added, hasETag, etag)
	}
	if issue40Events.Load() != 0 {
		t.Fatalf("expected already-tracked issue 40 to skip /events, got %d calls", issue40Events.Load())
	}

	var raw string
	if err := db.QueryRow(`SELECT receipt FROM intake WHERE issue=48`).Scan(&raw); err != nil {
		t.Fatalf("expected issue 48 in intake: %v", err)
	}
	var rec Receipt
	if err := json.Unmarshal([]byte(raw), &rec); err != nil {
		t.Fatal(err)
	}
	if rec.Phase != "pending" || rec.Delivery != "github-event-90048" || rec.Acknowledged {
		t.Fatalf("unexpected receipt for reconciled issue 48: %+v", rec)
	}

	var count int
	if err := db.QueryRow(`SELECT count(*) FROM intake`).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 2 { // issue 40 + issue 48 only
		t.Fatalf("expected exactly 2 intake rows (40 and 48), got %d", count)
	}

	// Third call: sends If-None-Match and receives 304 without re-scanning.
	added, hasETag = reconcileMissed(context.Background(), db, cfg, report, &etag)
	if added || !hasETag || notModifiedHit.Load() != 1 {
		t.Fatalf("expected 304 Not Modified short-circuit, got added=%v hasETag=%v 304s=%d", added, hasETag, notModifiedHit.Load())
	}

	// In a fresh database issue 40 is untracked. A pinned direct dispatcher
	// must ignore it even after the selected issue has already been admitted.
	pinned := openTestIntakeDB(t)
	cfg.HookID, cfg.Issue = 0, 48
	for _, want := range []bool{true, false} {
		added, _ := reconcileMissed(context.Background(), pinned, cfg, report, nil)
		if added != want || issue40Events.Load() != 0 {
			t.Fatalf("pinned discovery added=%v, other issue probes=%d", added, issue40Events.Load())
		}
	}
	if err := pinned.QueryRow("SELECT count(*) FROM intake WHERE issue=48").Scan(&count); err != nil || count != 1 {
		t.Fatalf("selected issue count=%d, err=%v", count, err)
	}
}

func TestReconcileMissedRejectsArchivedRepoAndCrossOriginNextLink(t *testing.T) {
	db := openTestIntakeDB(t)
	report := filepath.Join(t.TempDir(), "status.json")

	var (
		archived atomic.Bool
		srvURL   string
	)
	archived.Store(true)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		repoURL := srvURL + "/repos/example-org/demo"
		switch r.URL.Path {
		case "/repos/example-org/demo":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":        202,
				"full_name": "example-org/demo",
				"archived":  archived.Load(),
			})
		case "/repos/example-org/demo/issues":
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{"number": 60, "repository_url": repoURL, "state": "open", "labels": []map[string]string{{"name": "devloop"}}},
			})
		case "/repos/example-org/demo/issues/60/events":
			w.Header().Set("Link", `<https://evil.example.org/repos/example-org/demo/issues/60/events?page=2>; rel="next"`)
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{
					"id":         90060,
					"event":      "labeled",
					"created_at": "2026-12-16T07:30:00Z",
					"label":      map[string]string{"name": "devloop"},
					"actor":      map[string]any{"id": 123, "type": "User"},
				},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	srvURL = srv.URL

	cfg := Config{
		Scope: Scope{
			Repository: 202,
			Name:       "example-org/demo",
			Operator:   123,
			HookID:     303,
			Label:      "devloop",
		},
		FixtureAPI: srv.URL,
	}

	var etag string
	// Archived repo must reject all candidates.
	if added, _ := reconcileMissed(context.Background(), db, cfg, report, &etag); added {
		t.Fatal("expected archived repository to reject candidates")
	}

	// Unarchive repo, now cross-origin Link rel="next" must fail closed.
	archived.Store(false)
	if added, _ := reconcileMissed(context.Background(), db, cfg, report, &etag); added {
		t.Fatal("expected cross-origin pagination link to fail closed")
	}
}
