package workflow

import (
	"strings"
	"testing"

	"github.com/UniClipboard/devloop/internal/policy"
)

func catchFailure(fn func()) (msg string) {
	defer func() {
		if r := recover(); r != nil {
			if f, ok := r.(failure); ok {
				msg = f.Error()
				return
			}
			panic(r)
		}
	}()
	fn()
	return ""
}

func TestDynamicTiersInEnrollAndLevelWithPolicy(t *testing.T) {
	raw := `
version: 2
levels:
  default: low
  tiers:
    - id: low
      kind: allowlist
      match:
        max_files: 3
      policy:
        intake: daemon
        agent_tier: fast
        batch: true
        gates:
          gate1: off
          gate2: { mode: local_cmd }
          gate3: { mode: ci_only }
          gate4: { approve: auto, merge: auto_squash }
    - id: L4
      kind: escalate
      match:
        paths: ["security/**"]
      policy:
        intake: coordinator
        agent_tier: reasoning
        batch: false
        gates:
          gate1: required_human
          gate2: { mode: local_cmd }
          gate3: { mode: independent, verifier_tier: verifier }
          gate4: { approve: human, merge: manual }
`
	pol, err := policy.Parse([]byte(raw))
	if err != nil {
		t.Fatalf("parse failed: %v", err)
	}

	// Default omitted level resolves to LowestLevel ("low"), not hardcoded "L0".
	s := object{}
	if errMsg := catchFailure(func() {
		enrollWithPolicy(s, object{"required": []any{"fix"}, "channels": []any{}}, pol)
	}); errMsg != "" {
		t.Fatalf("expected enroll with omitted level to succeed, got %q", errMsg)
	}
	if s["level"] != "low" {
		t.Fatalf("expected level=low, got %v", s["level"])
	}

	// Explicit L4 accepted.
	s4 := object{}
	if errMsg := catchFailure(func() {
		enrollWithPolicy(s4, object{"required": []any{"fix"}, "channels": []any{}, "level": "L4"}, pol)
	}); errMsg != "" {
		t.Fatalf("expected enroll with L4 to succeed, got %q", errMsg)
	}
	if s4["level"] != "L4" {
		t.Fatalf("expected level=L4, got %v", s4["level"])
	}

	// Undeclared L2 rejected fail-closed.
	if errMsg := catchFailure(func() {
		enrollWithPolicy(object{}, object{"required": []any{"fix"}, "channels": []any{}, "level": "L2"}, pol)
	}); errMsg != "invalid merge level" {
		t.Fatalf("expected invalid merge level for undeclared L2, got %q", errMsg)
	}

	// levelWithPolicy accepts "" floor -> defaults to lowest tier "low".
	res := levelWithPolicy(pol, []string{"pkg/a.go"}, "", "", false, false, false)
	if res.Level != "low" {
		t.Fatalf("expected low, got %s", res.Level)
	}
}

func TestValidatePRMediaEnforcement(t *testing.T) {
	evalReq := policy.EvalResult{
		Level: "L2",
		Policy: policy.LevelPolicy{
			Gates: policy.GatesPolicy{
				Gate4: policy.Gate4Policy{Approve: "human", Merge: "auto_squash", RequirePRMedia: true},
			},
		},
	}

	// Missing media fails closed with --attach hint.
	msg := catchFailure(func() {
		validatePRMedia(object{"body": "No screenshot here"}, nil, evalReq)
	})
	if !strings.Contains(msg, "gh pr create --attach") || !strings.Contains(msg, "gh pr edit --attach") {
		t.Fatalf("expected actionable --attach error, got %q", msg)
	}

	// Local relative path fails closed.
	msg = catchFailure(func() {
		validatePRMedia(object{"body": "![ui](./local.png)"}, nil, evalReq)
	})
	if msg == "" {
		t.Fatal("expected local relative path to fail")
	}

	// Uploaded GitHub asset URL passes.
	msg = catchFailure(func() {
		validatePRMedia(object{"body": "Demo:\nhttps://github.com/user-attachments/assets/51763d4a-1234-5678-9abc-def012345678"}, nil, evalReq)
	})
	if msg != "" {
		t.Fatalf("expected uploaded GitHub asset URL to pass, got %q", msg)
	}

	// When RequirePRMedia is false, empty body passes.
	evalNoReq := evalReq
	evalNoReq.Policy.Gates.Gate4.RequirePRMedia = false
	if msg := catchFailure(func() {
		validatePRMedia(object{"body": ""}, nil, evalNoReq)
	}); msg != "" {
		t.Fatalf("expected pass when RequirePRMedia=false, got %q", msg)
	}
}
