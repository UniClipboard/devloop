package workflow

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"strings"
	"testing"

	"github.com/UniClipboard/devloop/internal/attestation"
	"github.com/UniClipboard/devloop/internal/policy"
)

func TestStateLogSignVerifyAndTamperDetection(t *testing.T) {
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	privPEM := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})
	pubPEM, err := attestation.DerivePublicPEM(privPEM)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("DEVLOOP_STATE_PUBLIC_KEY", pubPEM)
	t.Setenv("DEVLOOP_STATE_PRIVATE_KEY", "")

	c := &client{repo: "example/project"}
	ev0 := object{"v": 1, "id": "e0", "revision": 0, "action": "create", "actor": "worker", "issue": 17, "at": "2026-12-16T09:00:00Z", "data": object{"required": []any{"core"}, "channels": []any{}, "level": "L2"}}
	ev1 := object{"v": 1, "id": "e1", "revision": 1, "action": "ready", "actor": "worker", "issue": 17, "at": "2026-12-16T09:01:00Z", "data": object{}}

	m0 := attestation.StateEntryMessage(c.repo, 17, "", encode(ev0))
	s0, _ := attestation.SignState(privPEM, m0)
	h0 := sha256Hex(m0)

	m1 := attestation.StateEntryMessage(c.repo, 17, h0, encode(ev1))
	s1, _ := attestation.SignState(privPEM, m1)
	h1 := sha256Hex(m1)

	doc := object{
		"v": 1, "repo": c.repo, "issue": 17,
		"entries": []any{
			object{"event": ev0, "prev": "", "sha256": h0, "sig": hex.EncodeToString(s0)},
			object{"event": ev1, "prev": h0, "sha256": h1, "sig": hex.EncodeToString(s1)},
		},
	}
	state := replayWithPolicy([]object{ev0, ev1}, policy.BuiltinDefault())
	md := renderStateLogMarkdown(state, []object{ev0, ev1}, doc)
	if strings.Count(md, stateLogMarker) != 1 || !strings.HasSuffix(md, " -->") {
		t.Fatalf("unexpected rendered state log envelope")
	}

	parsed := extractStateLog(md)
	gotEvents, _ := c.verifyStateLog(17, parsed, "")
	if len(gotEvents) != 2 || gotEvents[1]["action"] != "ready" {
		t.Fatalf("unexpected verified events: %v", gotEvents)
	}

	// Tamper event field inside signed entry -> must fail closed.
	tampered := extractStateLog(md)
	rows(tampered["entries"])[1]["event"].(object)["actor"] = "attacker"
	if _, err := attempt(func() any { c.verifyStateLog(17, tampered, ""); return nil }); err == nil {
		t.Fatal("expected tampered state log entry to fail verification")
	}

	// Broken prev hash chain -> must fail closed.
	broken := extractStateLog(md)
	rows(broken["entries"])[1]["prev"] = strings.Repeat("0", 64)
	if _, err := attempt(func() any { c.verifyStateLog(17, broken, ""); return nil }); err == nil {
		t.Fatal("expected broken state log chain to fail verification")
	}
}

func TestHumanNotificationTriggersOnlyWhenHumanActionNeeded(t *testing.T) {
	pol := policy.BuiltinDefault()
	pol.Repository.StateLog.Store = "single_comment"
	pol.Repository.StateLog.Notifications = "human_only"

	if note := humanNotification(pol, "renew", object{}, object{"phase": "in-progress"}, object{"level": "L2", "phase": "in-progress", "revision": 5}); note != "" {
		t.Fatalf("renew must be silent, got %q", note)
	}
	if note := humanNotification(pol, "verify", object{}, object{"phase": "verifying"}, object{"level": "L2", "phase": "in-review", "revision": 6, "candidate": object{"pr": 42, "head": "1234567"}}); note != "" {
		t.Fatalf("L2 auto-merge verify must be silent, got %q", note)
	}
	if note := humanNotification(pol, "plan", object{}, object{"phase": "triage"}, object{"level": "L3", "phase": "planning", "revision": 2}); !strings.Contains(note, "Gate 1") {
		t.Fatalf("L3 planning should notify human, got %q", note)
	}
	if note := humanNotification(pol, "unblock", object{"reason": "decision"}, object{"phase": "planning"}, object{"level": "L3", "phase": "planning", "revision": 4}); note != "" {
		t.Fatalf("staying in planning on unblock must not re-notify Gate 1, got %q", note)
	}
	if note := humanNotification(pol, "verify", object{}, object{"phase": "verifying"}, object{"level": "L3", "phase": "in-review", "revision": 6, "candidate": object{"pr": 42, "head": "1234567"}}); !strings.Contains(note, "Gate 4") {
		t.Fatalf("L3 in-review should notify human, got %q", note)
	}
	if note := humanNotification(pol, "block", object{"reason": "visual"}, object{"phase": "in-review"}, object{"level": "L2", "phase": "in-review", "revision": 7}); !strings.Contains(note, "blocked:visual") {
		t.Fatalf("blocked:visual should notify human, got %q", note)
	}
	if note := humanNotification(pol, "block", object{"reason": "dependency"}, object{"phase": "ready"}, object{"level": "L2", "phase": "ready", "revision": 3}); note != "" {
		t.Fatalf("blocked:dependency should stay silent, got %q", note)
	}
	pol.Repository.StateLog.Notifications = "silent"
	if note := humanNotification(pol, "block", object{"reason": "decision"}, object{"phase": "planning"}, object{"level": "L3", "phase": "planning", "revision": 2}); note != "" {
		t.Fatalf("silent mode must emit no notification, got %q", note)
	}
}
