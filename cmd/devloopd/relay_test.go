package main

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestValidateConfigDispatchAndRelayModes(t *testing.T) {
	t.Setenv("DEVLOOP_CONSUMER", "")
	t.Setenv("DEVLOOP_WEBHOOK", "")
	t.Setenv("DEVLOOP_GITHUB", "")
	t.Setenv("LODY_SESSION_ID", "")

	baseDirect := Config{
		Scope: Scope{
			Repository: 202,
			Name:       "example-org/demo",
			Operator:   123,
			Label:      "devloop",
		},
		Workspace: "workspace",
		Machine:   "machine",
		Agent:     "agent",
		CLI:       []string{filepath.Join(t.TempDir(), "lody")},
	}

	// Direct GitHub-bus dispatch requires neither Relay, HookID nor DEVLOOP_CONSUMER.
	if reason := validateConfig("dispatch", baseDirect, "intake.sqlite", "status.json", time.Hour, time.Minute, 4, "127.0.0.1:8765"); reason != "" {
		t.Fatalf("expected direct dispatch config to pass without relay or consumer, got %q", reason)
	}

	pinned := baseDirect
	pinned.Issue = 48
	if reason := validateConfig("dispatch", pinned, "intake.sqlite", "status.json", time.Hour, time.Minute, 1, ""); reason != "" {
		t.Fatalf("single-issue Lody dispatch rejected: %s", reason)
	}

	// Fixture direct dispatch also works without Relay, HookID or DEVLOOP_CONSUMER.
	directFixture := baseDirect
	directFixture.FixtureAPI = "http://127.0.0.1:18080"
	directFixture.CLI = []string{filepath.Join(t.TempDir(), "fake-lody")}
	if reason := validateConfig("dispatch-fixture", directFixture, "intake.sqlite", "status.json", time.Hour, time.Minute, 4, "127.0.0.1:8765"); reason != "" {
		t.Fatalf("expected direct dispatch-fixture config to pass, got %q", reason)
	}

	// Partial relay config: Relay without HookID must fail.
	partialRelay := baseDirect
	partialRelay.Relay = "https://relay.example.org"
	if reason := validateConfig("dispatch", partialRelay, "intake.sqlite", "status.json", time.Hour, time.Minute, 4, "127.0.0.1:8765"); reason == "" {
		t.Fatal("expected Relay without HookID to fail")
	}

	// Partial relay config: HookID without Relay must fail.
	partialHook := baseDirect
	partialHook.HookID = 303
	if reason := validateConfig("dispatch", partialHook, "intake.sqlite", "status.json", time.Hour, time.Minute, 4, "127.0.0.1:8765"); reason == "" {
		t.Fatal("expected HookID without Relay to fail")
	}

	// Relay + HookID without DEVLOOP_CONSUMER must fail.
	withRelay := baseDirect
	withRelay.HookID = 303
	withRelay.Relay = "https://relay.example.org"
	if reason := validateConfig("dispatch", withRelay, "intake.sqlite", "status.json", time.Hour, time.Minute, 4, "127.0.0.1:8765"); reason == "" {
		t.Fatal("expected dispatch with relay and missing DEVLOOP_CONSUMER to fail")
	}

	// Non-HTTPS relay in live dispatch must fail even with DEVLOOP_CONSUMER.
	t.Setenv("DEVLOOP_CONSUMER", strings.Repeat("a", 32))
	httpRelay := withRelay
	httpRelay.Relay = "http://127.0.0.1:8765"
	if reason := validateConfig("dispatch", httpRelay, "intake.sqlite", "status.json", time.Hour, time.Minute, 4, "127.0.0.1:8765"); reason == "" {
		t.Fatal("expected http:// relay in live dispatch to fail")
	}

	// Valid HTTPS relay + HookID + DEVLOOP_CONSUMER passes.
	if reason := validateConfig("dispatch", withRelay, "intake.sqlite", "status.json", time.Hour, time.Minute, 4, "127.0.0.1:8765"); reason != "" {
		t.Fatalf("expected valid relay dispatch config to pass, got %q", reason)
	}

	pinned.Relay, pinned.HookID = withRelay.Relay, withRelay.HookID
	if reason := validateConfig("dispatch", pinned, "intake.sqlite", "status.json", time.Hour, time.Minute, 1, ""); reason == "" {
		t.Fatal("relay leases cannot be limited to one issue")
	}

	// Go relay in dispatch mode passes when DEVLOOP_WEBHOOK and DEVLOOP_CONSUMER are set.
	t.Setenv("DEVLOOP_WEBHOOK", "secret-webhook")
	dispatchRelay := Config{
		Scope: Scope{
			Repository: 202,
			Name:       "example-org/demo",
			Operator:   123,
			HookID:     303,
			Label:      "devloop",
		},
	}
	if reason := validateConfig("relay", dispatchRelay, "relay.sqlite", "", time.Hour, time.Minute, 4, "127.0.0.1:8765"); reason != "" {
		t.Fatalf("expected valid dispatch relay config to pass, got %q", reason)
	}

	// Go relay in dispatch mode rejects Issue != 0, missing HookID, Installation != 0, or wrong label.
	badRelays := []Config{
		{Scope: Scope{Repository: 202, Name: "example-org/demo", Operator: 123, HookID: 303, Issue: 42, Label: "devloop"}},
		{Scope: Scope{Repository: 202, Name: "example-org/demo", Operator: 123, Label: "devloop"}},
		{Scope: Scope{Repository: 202, Name: "example-org/demo", Operator: 123, HookID: 303, Installation: 101, Label: "devloop"}},
		{Scope: Scope{Repository: 202, Name: "example-org/demo", Operator: 123, HookID: 303, Label: "ready"}},
		{Scope: Scope{Repository: 202, Name: "example-org/demo", Operator: 123, HookID: 303, Label: "devloop"}, Relay: "https://relay.example.org"},
	}
	for i, bad := range badRelays {
		if reason := validateConfig("relay", bad, "relay.sqlite", "", time.Hour, time.Minute, 4, "127.0.0.1:8765"); reason == "" {
			t.Fatalf("expected bad relay case %d to fail", i)
		}
	}
}

func TestGoRelayDispatchMode(t *testing.T) {
	webhookSecret := "synthetic-webhook-secret"
	consumerToken := strings.Repeat("c", 32)
	t.Setenv("DEVLOOP_WEBHOOK", webhookSecret)
	t.Setenv("DEVLOOP_CONSUMER", consumerToken)

	dbPath := filepath.Join(t.TempDir(), "relay.sqlite")
	db, err := sql.Open("sqlite", "file:"+dbPath+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)

	scope := Scope{
		Operator:   123,
		HookID:     303,
		Repository: 202,
		Name:       "example-org/demo",
		Label:      "devloop",
	}
	handler, err := newRelayHandler(db, scope)
	if err != nil {
		t.Fatal(err)
	}

	sign := func(raw []byte) string {
		mac := hmac.New(sha256.New, []byte(webhookSecret))
		mac.Write(raw)
		return "sha256=" + hex.EncodeToString(mac.Sum(nil))
	}

	deliver := func(eventName, hookID, delivery string, payload map[string]any, validSig bool) int {
		raw, _ := json.Marshal(payload)
		req := httptest.NewRequest(http.MethodPost, "/github/webhook", bytes.NewReader(raw))
		req.Header.Set("X-GitHub-Event", eventName)
		req.Header.Set("X-GitHub-Hook-ID", hookID)
		req.Header.Set("X-GitHub-Delivery", delivery)
		if validSig {
			req.Header.Set("X-Hub-Signature-256", sign(raw))
		} else {
			req.Header.Set("X-Hub-Signature-256", "sha256=deadbeef")
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec.Code
	}

	basePayload := func(issue int, state string, sender int64, action, label string) map[string]any {
		return map[string]any{
			"repository": map[string]any{"id": 202, "full_name": "example-org/demo"},
			"issue":      map[string]any{"number": issue, "state": state},
			"sender":     map[string]any{"id": sender},
			"action":     action,
			"label":      map[string]any{"name": label},
		}
	}

	// Reject bad signature and wrong hook ID (including on ping).
	if code := deliver("issues", "303", "del-1", basePayload(42, "open", 123, "labeled", "devloop"), false); code != 401 {
		t.Fatalf("bad sig = %d, want 401", code)
	}
	if code := deliver("ping", "999", "del-ping-bad", map[string]any{}, true); code != 403 {
		t.Fatalf("wrong hook ping = %d, want 403", code)
	}
	if code := deliver("ping", "303", "del-ping-ok", map[string]any{}, true); code != 204 {
		t.Fatalf("valid hook ping = %d, want 204", code)
	}

	// Reject wrong repository or mixed installation payload.
	mixed := basePayload(42, "open", 123, "labeled", "devloop")
	mixed["installation"] = map[string]any{"id": 101}
	if code := deliver("issues", "303", "del-mixed", mixed, true); code != 403 {
		t.Fatalf("mixed installation = %d, want 403", code)
	}

	// Ignore non-operator, closed issue, PR, wrong label and wrong action.
	if code := deliver("issues", "303", "del-nonop", basePayload(42, "open", 999, "labeled", "devloop"), true); code != 204 {
		t.Fatalf("non-operator = %d, want 204", code)
	}
	if code := deliver("issues", "303", "del-closed", basePayload(42, "closed", 123, "labeled", "devloop"), true); code != 204 {
		t.Fatalf("closed issue = %d, want 204", code)
	}
	prPayload := basePayload(42, "open", 123, "labeled", "devloop")
	prPayload["issue"].(map[string]any)["pull_request"] = map[string]any{}
	if code := deliver("issues", "303", "del-pr", prPayload, true); code != 204 {
		t.Fatalf("PR payload = %d, want 204", code)
	}
	if code := deliver("issues", "303", "del-lbl", basePayload(42, "open", 123, "labeled", "other"), true); code != 204 {
		t.Fatalf("wrong label = %d, want 204", code)
	}

	// Accept #42 once (202); duplicate delivery returns 204.
	if code := deliver("issues", "303", "del-42a", basePayload(42, "open", 123, "labeled", "devloop"), true); code != 202 {
		t.Fatalf("first #42 = %d, want 202", code)
	}
	if code := deliver("issues", "303", "del-42b", basePayload(42, "open", 123, "labeled", "devloop"), true); code != 204 {
		t.Fatalf("duplicate #42 = %d, want 204", code)
	}
	// Accept #43 once (202).
	if code := deliver("issues", "303", "del-43", basePayload(43, "open", 123, "labeled", "devloop"), true); code != 202 {
		t.Fatalf("first #43 = %d, want 202", code)
	}

	// Unauthenticated lease rejected.
	req := httptest.NewRequest(http.MethodPost, "/v1/leases", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != 401 {
		t.Fatalf("unauth lease = %d, want 401", rec.Code)
	}

	lease := func() (int, Lease) {
		r := httptest.NewRequest(http.MethodPost, "/v1/leases", nil)
		r.Header.Set("Authorization", "Bearer "+consumerToken)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		var out Lease
		if w.Code == 200 {
			_ = json.Unmarshal(w.Body.Bytes(), &out)
		}
		return w.Code, out
	}

	ack := func(id string) int {
		r := httptest.NewRequest(http.MethodPost, "/v1/leases/"+id+"/ack", nil)
		r.Header.Set("Authorization", "Bearer "+consumerToken)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w.Code
	}

	code, l1 := lease()
	if code != 200 || l1.Event.Issue != 42 || l1.Event.Operator != 123 || l1.Event.HookID != 303 || l1.Event.Delivery != "del-42a" || l1.Event.Version != 1 {
		t.Fatalf("unexpected first lease: code=%d lease=%+v", code, l1)
	}
	if code := ack(l1.ID); code != 204 {
		t.Fatalf("ack l1 = %d, want 204", code)
	}
	// Repeated ack by same lease ID is idempotent.
	if code := ack(l1.ID); code != 204 {
		t.Fatalf("repeat ack l1 = %d, want 204", code)
	}
	if code := ack("unknown-lease"); code != 409 {
		t.Fatalf("unknown ack = %d, want 409", code)
	}

	// Re-create handler on the same SQLite DB (simulating relay restart).
	handler, err = newRelayHandler(db, scope)
	if err != nil {
		t.Fatal(err)
	}

	// Redelivery of acked #42 must return 204 and not reopen.
	if code := deliver("issues", "303", "del-42c", basePayload(42, "open", 123, "labeled", "devloop"), true); code != 204 {
		t.Fatalf("post-ack #42 redelivery = %d, want 204", code)
	}

	code, l2 := lease()
	if code != 200 || l2.Event.Issue != 43 || l2.Event.Delivery != "del-43" {
		t.Fatalf("unexpected second lease after restart: code=%d lease=%+v", code, l2)
	}
	if code := ack(l2.ID); code != 204 {
		t.Fatalf("ack l2 = %d, want 204", code)
	}

	// Empty queue returns 204.
	if code, _ := lease(); code != 204 {
		t.Fatalf("empty lease = %d, want 204", code)
	}
}
