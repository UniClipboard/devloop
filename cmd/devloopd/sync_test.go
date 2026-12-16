package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestCloudSyncAgentOfflineBufferDrainAndCommands(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "intake.sqlite")
	db, err := sql.Open("sqlite", "file:"+dbPath+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)

	if _, err := db.Exec(`CREATE TABLE intake(issue INTEGER PRIMARY KEY, phase TEXT NOT NULL, receipt TEXT NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	tokVal := 51200
	rec, _ := json.Marshal(Receipt{
		Mode:      "dispatch",
		Key:       "202:42:intake",
		Phase:     "bound",
		Reason:    "awaiting_repository_closure",
		Received:  time.Now().Unix() - 120,
		SessionID: "lody-sync-42",
		Tokens:    &tokVal,
	})
	if _, err := db.Exec(`INSERT INTO intake VALUES(42, 'bound', ?)`, string(rec)); err != nil {
		t.Fatal(err)
	}

	store, err := NewSQLiteWorkspaceStore(db, "", UIOrg{ID: "org-1", Name: "ExampleOrg", Slug: "example-org", OwnerEmail: "op@example.org"}, nil)
	if err != nil {
		t.Fatal(err)
	}

	var (
		offline   atomic.Bool
		mu        sync.Mutex
		pushed    []syncOutboxEvent
		ackedCmds []string
		sendCmd   atomic.Bool
	)
	offline.Store(true)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer dlv_dev_test_token" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if offline.Load() {
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte(`{"error":"offline"}`))
			return
		}
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/v1/sync/push":
			var req syncPushRequest
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			mu.Lock()
			pushed = append(pushed, req.Events...)
			mu.Unlock()
			var cmds []cloudDeviceCommand
			if sendCmd.CompareAndSwap(true, false) {
				cmds = append(cmds, cloudDeviceCommand{
					ID:      "cmd_gui_42",
					Command: "gui_confirm",
					Payload: map[string]any{"task_id": 42},
				})
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(syncPushResponse{
				OK:       true,
				DeviceID: "dev_test_1",
				Accepted: len(req.Events),
				Commands: cmds,
			})
		case r.Method == http.MethodPost && r.URL.Path == "/v1/sync/commands/cmd_gui_42/ack":
			mu.Lock()
			ackedCmds = append(ackedCmds, "cmd_gui_42")
			mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"ok":true}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	agent, err := newCloudSyncAgent(
		DeviceCredentials{Server: srv.URL, DeviceID: "dev_test_1", DeviceToken: "dlv_dev_test_token"},
		db, store, Config{Scope: Scope{Repository: 202, Name: "example-org/demo"}}, 4, srv.Client(),
	)
	if err != nil {
		t.Fatal(err)
	}

	// 1. Offline: push fails, event remains safely staged in sync_outbox
	if _, err := agent.syncOnce(context.Background(), true); err == nil {
		t.Fatal("expected offline error")
	}
	pending, err := agent.pendingOutbox(50)
	if err != nil || len(pending) != 1 {
		t.Fatalf("expected 1 buffered offline event, got %d (err=%v)", len(pending), err)
	}

	// 2. Local mutation while still offline stages a second event in order
	if _, err := store.ToggleGUIConfirm(42); err != nil {
		t.Fatal(err)
	}
	if _, err := agent.syncOnce(context.Background(), false); err == nil {
		t.Fatal("expected still offline error")
	}
	pending, _ = agent.pendingOutbox(50)
	if len(pending) != 2 {
		t.Fatalf("expected 2 buffered offline events, got %d", len(pending))
	}

	// 3. Reconnect: drains both events in order AND executes returned cloud command + acks it
	offline.Store(false)
	sendCmd.Store(true)
	res, err := agent.syncOnce(context.Background(), false)
	if err != nil {
		t.Fatalf("reconnect sync failed: %v", err)
	}
	if res.Accepted != 2 {
		t.Fatalf("expected 2 drained events, got %d", res.Accepted)
	}

	mu.Lock()
	pushedCount := len(pushed)
	ackCount := len(ackedCmds)
	mu.Unlock()
	if pushedCount != 2 || ackCount != 1 {
		t.Fatalf("pushed=%d acked=%d, want 2 and 1", pushedCount, ackCount)
	}

	// 4. Subsequent sync pushes the command mutation result so cloud stays consistent
	res2, err := agent.syncOnce(context.Background(), false)
	if err != nil {
		t.Fatalf("post-command sync failed: %v", err)
	}
	if res2.Accepted != 1 {
		t.Fatalf("expected 1 follow-up event after command mutation, got %d", res2.Accepted)
	}
}
