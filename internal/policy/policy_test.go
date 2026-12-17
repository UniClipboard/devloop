package policy

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestStarterYAMLValid(t *testing.T) {
	cfg, err := Parse([]byte(StarterYAML()))
	if err != nil {
		t.Fatalf("StarterYAML failed to parse: %v", err)
	}
	if cfg.Version != 2 {
		t.Fatalf("expected version 2, got %d", cfg.Version)
	}
	if got := cfg.TierIDs(); !slices.Equal(got, []string{"L0", "L1", "L2", "L3"}) {
		t.Fatalf("unexpected starter tiers: %v", got)
	}
	if l0 := cfg.LevelSpecFor("L0"); l0.Policy.Gates.Gate2.Mode != "ci_only" || l0.Policy.Gates.Gate3.Mode != "ci_only" {
		t.Fatalf("expected L0 ci_only fast path, got %+v", l0.Policy.Gates)
	}
	if l1 := cfg.LevelSpecFor("L1"); l1.Policy.Gates.Gate3.Mode != "ci_only" || !l1.Policy.Batch {
		t.Fatalf("expected L1 ci_only + batch, got %+v", l1.Policy)
	}
	if l2 := cfg.LevelSpecFor("L2"); l2.Policy.Gates.Gate3.Mode != "independent" {
		t.Fatalf("expected L2 independent gate3, got %+v", l2.Policy.Gates.Gate3)
	}
	if l3 := cfg.LevelSpecFor("L3"); l3.Policy.Gates.Gate1 != "required_human" || l3.Policy.Gates.Gate4.Merge != "manual" || l3.Policy.Gates.Gate4.Approve != "human" {
		t.Fatalf("expected L3 human gate1 + human/manual gate4, got %+v", l3.Policy.Gates)
	}
	if len(cfg.PRGuards) != 1 || cfg.PRGuards[0].ID != "ui-visual" {
		t.Fatalf("expected starter ui-visual pr_guard, got %+v", cfg.PRGuards)
	}
}

func TestBuiltinDefaultValidAndParity(t *testing.T) {
	cfg := BuiltinDefault()
	if err := cfg.Validate(); err != nil {
		t.Fatalf("BuiltinDefault invalid: %v", err)
	}

	cases := []struct {
		name   string
		in     EvalInput
		want   string
		reason string
	}{
		{"docs single", EvalInput{Files: []string{"README.md"}}, "L0", ""},
		{"docs six files", EvalInput{Files: []string{
			"docs/guidelines/a.md", "docs/guidelines/b.md", "docs/guidelines/c.md",
			"docs/guidelines/d.md", "docs/guidelines/e.md", "README.md",
		}}, "L0", ""},
		{"docs eight files -> L2", EvalInput{Files: []string{
			"docs/guidelines/1.md", "docs/guidelines/2.md", "docs/guidelines/3.md",
			"docs/guidelines/4.md", "docs/guidelines/5.md", "docs/guidelines/6.md",
			"docs/guidelines/7.md", "docs/guidelines/8.md",
		}}, "L2", "merge_level:L2"},
		{"app i18n locale is L0", EvalInput{Files: []string{"app/expo/src/i18n/locales/en.json"}}, "L0", ""},
		{"single dir code is L1", EvalInput{Files: []string{"pkg/a.go", "pkg/b.go", "README.md"}}, "L1", ""},
		{"cross dir code is L2", EvalInput{Files: []string{"pkg/a.go", "other/b.go"}}, "L2", "merge_level:L2"},
		{"five files is L2", EvalInput{Files: []string{"pkg/1.go", "pkg/2.go", "pkg/3.go", "pkg/4.go", "pkg/5.go"}}, "L2", "merge_level:L2"},
		{"ui component is L2", EvalInput{Files: []string{"web/src/components/Button.tsx"}}, "L2", "merge_level:L2"},
		{"engine internal non-sensitive is L2", EvalInput{Files: []string{"engine/internal/sync/a.go"}}, "L2", "merge_level:L2"},
		{"engine internal sensitive is L3", EvalInput{Files: []string{"engine/internal/auth/token.go"}}, "L3", "merge_level:L3"},
		{"engine public is L3", EvalInput{Files: []string{"engine/api/public.go"}}, "L3", "merge_level:L3"},
		{"go.mod without nix triggers invariant + L3", EvalInput{Files: []string{"go.mod"}}, "L3", "missing_nix_vendor_hash_update:nix/package.nix,nix/unic.nix"},
		{"release branch is L3", EvalInput{Files: []string{"README.md"}, Branch: "release/v1.0"}, "L3", "merge_level:L3"},
		{"policy self modification is always L3", EvalInput{Files: []string{".github/devloop.yml"}}, "L3", "policy_self_modification:L3"},
		{"multi outcome lifts to L2", EvalInput{Files: []string{"README.md"}, MultiOutcome: true}, "L2", "merge_level:L2"},
		{"independent flag lifts to L2", EvalInput{Files: []string{"pkg/a.go"}, Independent: true}, "L2", "merge_level:L2"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res := cfg.Evaluate(tc.in)
			if res.Level != tc.want {
				t.Fatalf("got level %s, want %s (reasons=%v)", res.Level, tc.want, res.Reasons)
			}
			if tc.reason != "" && !slices.Contains(res.Reasons, tc.reason) {
				t.Fatalf("expected reason %q in %v", tc.reason, res.Reasons)
			}
		})
	}
}

func TestV1BackwardCompatibilityNormalization(t *testing.T) {
	raw := `
version: 1
levels:
  default: L1
  escalations:
    multi_outcome: L2
    release_channels: L2
    independent_flag: L2
  L0:
    match:
      all_paths_match: true
      max_files: 7
      paths: ["docs/**/*.md", "app/i18n/locales/*.json"]
    policy:
      intake: daemon
      agent_tier: fast
      batch: true
      gates:
        gate1: on_plan
        gate2: { mode: ci_only }
        gate3: { mode: ci_only }
        gate4: { approve: auto, merge: auto_squash }
  L1:
    match:
      max_files: 4
      max_dirs: 1
      ignore_l0_dirs: true
      exclude_paths: ["app/**"]
  L2:
    match:
      min_files: 5
      min_dirs: 2
      ignore_l0_dirs: true
      paths: ["app/**"]
  L3:
    match:
      paths: ["security/**"]
`
	cfg, err := Parse([]byte(raw))
	if err != nil {
		t.Fatalf("v1 parse failed: %v", err)
	}
	if !slices.Equal(cfg.TierIDs(), []string{"L0", "L1", "L2", "L3"}) {
		t.Fatalf("unexpected v1 normalized tiers: %v", cfg.TierIDs())
	}
	if cfg.TopLevel() != "L3" || cfg.LowestLevel() != "L0" {
		t.Fatalf("unexpected bounds: low=%s top=%s", cfg.LowestLevel(), cfg.TopLevel())
	}
	// L0-over-L2 allow_lower_allowlist semantics preserved automatically.
	if res := cfg.Evaluate(EvalInput{Files: []string{"app/i18n/locales/en.json"}}); res.Level != "L0" || res.Escalate {
		t.Fatalf("expected L0 non-escalate for allowlisted i18n file, got %+v", res)
	}
	// ignore_l0_dirs preserved for L1.
	if res := cfg.Evaluate(EvalInput{Files: []string{"pkg/a.go", "docs/guide.md"}}); res.Level != "L1" || res.Escalate {
		t.Fatalf("expected L1 non-escalate when ignoring L0 dir, got %+v", res)
	}
	// Self-modification forced to L3.
	if res := cfg.Evaluate(EvalInput{Files: []string{".github/devloop.yml"}}); res.Level != "L3" || !res.SelfModified {
		t.Fatalf("expected L3 self-mod, got %+v", res)
	}
}

func TestV2FiveTierL0ToL4AndPRGuards(t *testing.T) {
	raw := `
version: 2
levels:
  default: L1
  escalations:
    multi_outcome: L2
    release_channels: L3
    independent_flag: L2
  tiers:
    - id: L0
      kind: allowlist
      match:
        all_paths_match: true
        max_files: 7
        paths: ["docs/**/*.md", "app/expo/src/i18n/locales/*.json", "README.md"]
      policy:
        intake: daemon
        agent_tier: fast
        batch: true
        gates:
          gate1: on_plan
          gate2: { mode: ci_only }
          gate3: { mode: ci_only }
          gate4: { approve: auto, merge: auto_squash }
    - id: L1
      kind: allowlist
      match:
        max_files: 4
        max_dirs: 1
        ignore_lower_allowlists: true
        exclude_paths: ["app/**", "engine/**", ".github/**"]
      policy:
        intake: daemon
        agent_tier: fast
        batch: true
        gates:
          gate1: on_plan
          gate2: { mode: local_cmd }
          gate3: { mode: ci_only }
          gate4: { approve: auto, merge: auto_squash }
    - id: L2
      kind: escalate
      match:
        allow_lower_allowlist: true
        min_files: 5
        min_dirs: 2
        ignore_lower_allowlists: true
        paths: ["app/**", "engine/internal/**"]
      policy:
        intake: daemon
        agent_tier: standard
        batch: false
        gates:
          gate1: on_plan
          gate2: { mode: local_cmd }
          gate3: { mode: independent, verifier_tier: verifier }
          gate4: { approve: auto, merge: auto_squash }
    - id: L3
      kind: escalate
      description: "Autonomous to ready PR + independent Gate 3 + human Gate 4 + auto_squash"
      match:
        min_files: 15
        paths: ["engine/api/**", "**/package.json"]
      policy:
        intake: daemon
        agent_tier: reasoning
        batch: false
        gates:
          gate1: on_plan
          gate2: { mode: local_cmd }
          gate3: { mode: independent, verifier_tier: verifier }
          gate4: { approve: human, merge: auto_squash }
    - id: L4
      kind: escalate
      description: "Coordinator + human Gate 1 + independent Gate 3 + human Gate 4 + manual merge"
      match:
        min_files: 25
        branches: ["release/*"]
        paths: ["security/**", ".github/workflows/**"]
      policy:
        intake: coordinator
        agent_tier: reasoning
        batch: false
        gates:
          gate1: required_human
          gate2: { mode: local_cmd }
          gate3: { mode: independent, verifier_tier: verifier }
          gate4: { approve: human, merge: manual }

pr_guards:
  - id: ui-visual
    description: "UI changes require uploaded visual media and human Gate 4 approval"
    match_paths: ["app/**/*.tsx", "app/**/ui/**", "web/src/**/*.tsx"]
    exclude_paths: ["**/*.test.tsx"]
    require_pr_media: true
    require_human_gate4: true

invariants:
  - id: lockfile-sync
    when_changed: ["package.json"]
    require_changed: ["bun.lock"]
    on_violation: block
`
	cfg, err := Parse([]byte(raw))
	if err != nil {
		t.Fatalf("parse 5-tier v2 failed: %v", err)
	}
	if !slices.Equal(cfg.TierIDs(), []string{"L0", "L1", "L2", "L3", "L4"}) {
		t.Fatalf("unexpected tiers: %v", cfg.TierIDs())
	}
	if cfg.TopLevel() != "L4" || cfg.LowestLevel() != "L0" {
		t.Fatalf("unexpected bounds: low=%s top=%s", cfg.LowestLevel(), cfg.TopLevel())
	}

	// 1. L0 allowlist wins over L2 (allow_lower_allowlist: true).
	rL0 := cfg.Evaluate(EvalInput{Files: []string{"app/expo/src/i18n/locales/en.json"}})
	if rL0.Level != "L0" || rL0.Escalate || len(rL0.PRGuards) != 0 {
		t.Fatalf("expected L0, got %+v", rL0)
	}

	// 2. L2 + UI guard: upgrades gate4.approve to human + require_pr_media=true, keeps gate1=on_plan and merge=auto_squash!
	rL2UI := cfg.Evaluate(EvalInput{Files: []string{"app/expo/src/screens/Home.tsx"}})
	if rL2UI.Level != "L2" || !rL2UI.Escalate {
		t.Fatalf("expected L2 escalate, got %+v", rL2UI)
	}
	if !slices.Equal(rL2UI.PRGuards, []string{"ui-visual"}) {
		t.Fatalf("expected pr_guards [ui-visual], got %v", rL2UI.PRGuards)
	}
	if rL2UI.Policy.Gates.Gate1 != "on_plan" ||
		rL2UI.Policy.Gates.Gate4.Approve != "human" ||
		rL2UI.Policy.Gates.Gate4.Merge != "auto_squash" ||
		!rL2UI.Policy.Gates.Gate4.RequirePRMedia {
		t.Fatalf("unexpected L2+UI composed gates: %+v", rL2UI.Policy.Gates)
	}

	// 3. L2 test-only TSX excluded from ui-visual pr_guard stays auto approve & no media.
	rL2Test := cfg.Evaluate(EvalInput{Files: []string{"app/expo/src/screens/Home.test.tsx"}})
	if rL2Test.Level != "L2" || len(rL2Test.PRGuards) != 0 || rL2Test.Policy.Gates.Gate4.Approve != "auto" || rL2Test.Policy.Gates.Gate4.RequirePRMedia {
		t.Fatalf("expected excluded test tsx not to trigger ui-visual, got %+v", rL2Test)
	}

	// 4. L3 non-UI: gate1=on_plan, gate3=independent, gate4={human, auto_squash}, require_pr_media=false.
	rL3 := cfg.Evaluate(EvalInput{Files: []string{"engine/api/sync.go"}})
	if rL3.Level != "L3" || rL3.Policy.Gates.Gate1 != "on_plan" || rL3.Policy.Gates.Gate4.Approve != "human" || rL3.Policy.Gates.Gate4.Merge != "auto_squash" || rL3.Policy.Gates.Gate4.RequirePRMedia {
		t.Fatalf("unexpected L3 result: %+v", rL3)
	}

	// 5. L4 + UI: keeps L4 gate1=required_human and merge=manual, adds require_pr_media=true.
	rL4UI := cfg.Evaluate(EvalInput{Files: []string{"security/auth.go", "app/expo/src/screens/Login.tsx"}})
	if rL4UI.Level != "L4" || !slices.Equal(rL4UI.PRGuards, []string{"ui-visual"}) {
		t.Fatalf("expected L4+ui-visual, got %+v", rL4UI)
	}
	if rL4UI.Policy.Gates.Gate1 != "required_human" || rL4UI.Policy.Gates.Gate4.Approve != "human" || rL4UI.Policy.Gates.Gate4.Merge != "manual" || !rL4UI.Policy.Gates.Gate4.RequirePRMedia {
		t.Fatalf("unexpected L4+UI gates: %+v", rL4UI.Policy.Gates)
	}

	// 6. L4 non-UI: no pr_guards, require_pr_media=false.
	rL4NonUI := cfg.Evaluate(EvalInput{Files: []string{"security/auth.go"}})
	if rL4NonUI.Level != "L4" || len(rL4NonUI.PRGuards) != 0 || rL4NonUI.Policy.Gates.Gate4.RequirePRMedia {
		t.Fatalf("unexpected L4 non-UI: %+v", rL4NonUI)
	}

	// 7. Policy self-modification forces top tier L4.
	rSelf := cfg.Evaluate(EvalInput{Files: []string{".github/devloop.yml"}})
	if rSelf.Level != "L4" || !rSelf.SelfModified || !slices.Contains(rSelf.Reasons, "policy_self_modification:L4") {
		t.Fatalf("expected self modification forced L4, got %+v", rSelf)
	}

	// 8. Invariant on_violation: block forces top tier L4.
	rBlock := cfg.Evaluate(EvalInput{Files: []string{"package.json"}})
	if rBlock.Level != "L4" || len(rBlock.InvariantViolations) != 1 {
		t.Fatalf("expected block invariant -> L4, got %+v", rBlock)
	}
}

func TestV2TwoTierAndCustomNamedTiers(t *testing.T) {
	raw := `
version: 2
levels:
  default: low
  escalations:
    multi_outcome: high
    release_channels: high
    independent_flag: high
  tiers:
    - id: low
      kind: allowlist
      match:
        max_files: 3
        exclude_paths: ["infra/**"]
      policy:
        intake: daemon
        agent_tier: fast
        batch: true
        gates:
          gate1: off
          gate2: { mode: local_cmd }
          gate3: { mode: ci_only }
          gate4: { approve: auto, merge: auto_squash }
    - id: high
      kind: escalate
      match:
        min_files: 4
        paths: ["infra/**"]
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
	cfg, err := Parse([]byte(raw))
	if err != nil {
		t.Fatalf("2-tier parse failed: %v", err)
	}
	// Note: alphabetically "low" > "high", so rank comparison MUST use index, not string order!
	if cfg.MaxLevel("low", "high") != "high" || cfg.MaxLevel("high", "low") != "high" {
		t.Fatalf("MaxLevel must use tier index rank, not lexicographical order")
	}
	if r := cfg.Evaluate(EvalInput{Files: []string{"pkg/a.go"}}); r.Level != "low" || r.Escalate {
		t.Fatalf("expected low non-escalate, got %+v", r)
	}
	if r := cfg.Evaluate(EvalInput{Files: []string{"infra/main.tf"}}); r.Level != "high" || !r.Escalate {
		t.Fatalf("expected high escalate, got %+v", r)
	}
	if r := cfg.Evaluate(EvalInput{Files: []string{".github/devloop.yml"}}); r.Level != "high" || !r.SelfModified || !slices.Contains(r.Reasons, "policy_self_modification:high") {
		t.Fatalf("expected self-mod -> high, got %+v", r)
	}
	if !cfg.IsL1FastScope([]string{"pkg/a.go"}) || cfg.IsL1FastScope([]string{"infra/main.tf"}) {
		t.Fatalf("unexpected IsL1FastScope results for 2-tier custom names")
	}
}

func TestPRMediaValidation(t *testing.T) {
	valid := []struct {
		name string
		body string
	}{
		{"github user-attachments bare video URL", "Demo:\nhttps://github.com/user-attachments/assets/51763d4a-1234-5678-9abc-def012345678\n"},
		{"github user-attachments markdown img", "![UI](https://github.com/user-attachments/assets/51763d4a-1234-5678-9abc-def012345678)"},
		{"user-images markdown", "![before](https://user-images.githubusercontent.com/12345/abc-def.png)"},
		{"private-user-images html img", `<img width="600" alt="demo" src="https://private-user-images.githubusercontent.com/12/34.png?jwt=xyz" />`},
		{"repo assets URL", "![shot](https://github.com/org/repo/assets/1234/5678-abcd)"},
		{"generic https markdown image", "![preview](https://cdn.example.org/ui/shot.png)"},
		{"html video tag", `<video src="https://cdn.example.org/ui/demo.mp4" controls></video>`},
		{"html source inside video", `<video controls><source src='https://cdn.example.org/ui/demo.mp4' type='video/mp4'></video>`},
	}
	for _, tc := range valid {
		t.Run("valid/"+tc.name, func(t *testing.T) {
			if !HasUploadedPRMedia(tc.body) {
				t.Fatalf("expected valid PR media for %q", tc.body)
			}
		})
	}

	invalid := []struct {
		name string
		body string
	}{
		{"empty", ""},
		{"plain text", "Fixed button alignment and padding."},
		{"plain github issue url", "Refs https://github.com/org/repo/issues/123"},
		{"relative local path", "![screenshot](./screenshot.png)"},
		{"bare local filename", "![screenshot](screenshot.png)"},
		{"parent relative path", "![screenshot](../assets/ui.png)"},
		{"absolute local path", "![screenshot](/Users/dev/Desktop/ui.png)"},
		{"file scheme", "![screenshot](file:///tmp/ui.png)"},
		{"insecure http", "![screenshot](http://localhost:3000/ui.png)"},
		{"data uri", `<img src="data:image/png;base64,iVBORw0KGgo=">`},
		{"empty markdown url", "![screenshot]()"},
		{"placeholder ellipsis", "![screenshot](https://...)"},
		{"placeholder path ellipsis", "![screenshot](https://example.org/...)"},
		{"empty html img src", `<img src="" alt="todo">`},
		{"local html video", `<video src="./demo.mp4"></video>`},
		{"hidden in html comment", `<!-- ![screenshot](https://github.com/user-attachments/assets/51763d4a-1234-5678-9abc-def012345678) -->`},
		{"inside fenced code block", "```md\n![example](https://github.com/user-attachments/assets/51763d4a-1234-5678-9abc-def012345678)\n```"},
		{"inside inline code", "Upload like `https://github.com/user-attachments/assets/51763d4a-1234-5678-9abc-def012345678`"},
	}
	for _, tc := range invalid {
		t.Run("invalid/"+tc.name, func(t *testing.T) {
			if HasUploadedPRMedia(tc.body) {
				t.Fatalf("expected invalid PR media to be rejected for %q", tc.body)
			}
		})
	}
}

func TestSelfModificationForcedL3EvenWhenUnlisted(t *testing.T) {
	raw := `
version: 1
levels:
  L0:
    match:
      all_paths_match: true
      paths: [".github/**"]
  L3:
    match:
      paths: ["secrets/**"]
`
	cfg, err := Parse([]byte(raw))
	if err != nil {
		t.Fatalf("parse failed: %v", err)
	}
	res := cfg.Evaluate(EvalInput{Files: []string{".github/devloop.yml"}})
	if res.Level != "L3" || !res.SelfModified {
		t.Fatalf("expected self modification forced L3, got %+v", res)
	}
}

func TestVerificationProfilesAndCapabilities(t *testing.T) {
	raw := `
version: 1
repository:
  capabilities:
    platforms: [darwin, linux, win32]
    tools: [git, gh, bun]
    environments: [ios-simulator, android-emulator, physical-ios]
levels:
  L1:
    match:
      max_files: 4
      max_dirs: 1
  L2:
    match:
      paths: ["app/**"]
  L3:
    match:
      paths: [".github/**"]
verification:
  profiles:
    - id: ios-sim
      match_paths: ["app/ios/**", "app/expo/**"]
      applies_to: [gate2, gate3]
      requires: [darwin, ios-simulator]
      network: offline
      command: "bun run test:ios"
      on_unavailable: queue
    - id: physical-ble
      match_paths: ["app/ios/ble/**"]
      applies_to: [gate3]
      requires: [physical-ios]
      on_unavailable: block_device
`
	cfg, err := Parse([]byte(raw))
	if err != nil {
		t.Fatalf("parse failed: %v", err)
	}
	res := cfg.Evaluate(EvalInput{Files: []string{"app/ios/ble/scanner.swift"}})
	if res.Level != "L2" {
		t.Fatalf("expected L2, got %s", res.Level)
	}
	if len(res.VerificationProfiles) != 2 {
		t.Fatalf("expected 2 profiles, got %d", len(res.VerificationProfiles))
	}
	wantCaps := []string{"darwin", "ios-simulator", "physical-ios"}
	if !slices.Equal(res.RequiredCapabilities, wantCaps) {
		t.Fatalf("got caps %v, want %v", res.RequiredCapabilities, wantCaps)
	}
}

func TestParseRejectsInvalidCases(t *testing.T) {
	bad := []struct {
		name string
		yaml string
		want string
	}{
		{"empty", "", "empty policy"},
		{"wrong version", "version: 3\nlevels:\n  tiers: []\n", "unsupported policy version"},
		{"v2 with legacy L3 key", "version: 2\nlevels:\n  L3: {}\n", "use levels.tiers in version 2"},
		{"v1 with tiers", "version: 1\nlevels:\n  L3: {}\n  tiers:\n    - id: L3\n      kind: escalate\n", "requires policy version 2"},
		{"v2 empty tiers", "version: 2\nlevels:\n  tiers: []\n", "at least one tier"},
		{"v2 duplicate tier id", "version: 2\nlevels:\n  tiers:\n    - id: A\n      kind: allowlist\n    - id: A\n      kind: escalate\n", "duplicate tier id"},
		{"v2 bad tier id", "version: 2\nlevels:\n  tiers:\n    - id: 0bad\n      kind: escalate\n", "invalid tier id"},
		{"v2 bad kind", "version: 2\nlevels:\n  tiers:\n    - id: L4\n      kind: unknown\n", "kind invalid"},
		{"v2 allow_lower_allowlist on allowlist", "version: 2\nlevels:\n  tiers:\n    - id: L0\n      kind: allowlist\n      match:\n        allow_lower_allowlist: true\n    - id: L1\n      kind: escalate\n", "only valid on escalate"},
		{"v2 undeclared default", "version: 2\nlevels:\n  default: missing\n  tiers:\n    - id: top\n      kind: escalate\n", "invalid levels.default"},
		{"v2 top approve auto rejected", "version: 2\nlevels:\n  tiers:\n    - id: top\n      kind: escalate\n      policy:\n        gates:\n          gate4:\n            approve: auto\n            merge: manual\n", "must be human"},
		{"v2 pr_guard duplicate id", "version: 2\nlevels:\n  tiers:\n    - id: top\n      kind: escalate\npr_guards:\n  - id: ui\n    match_paths: ['app/**']\n  - id: ui\n    match_paths: ['web/**']\n", "duplicate pr_guard id"},
		{"v2 pr_guard empty match_paths", "version: 2\nlevels:\n  tiers:\n    - id: top\n      kind: escalate\npr_guards:\n  - id: ui\n    match_paths: []\n", "at least one match_paths"},
		{"unknown field", "version: 1\nauto_mrege: true\nlevels:\n  L3: {}\n", "not found"},
		{"missing L3", "version: 1\nlevels:\n  L1: {}\n", "L3 must be defined"},
		{"L3 auto_squash rejected", "version: 1\nlevels:\n  L3:\n    policy:\n      gates:\n        gate4:\n          merge: auto_squash\n", "must be manual"},
		{"L3 batch rejected", "version: 1\nlevels:\n  L3:\n    policy:\n      batch: true\n", "batch cannot be true"},
		{"bad glob backslash", "version: 1\nlevels:\n  L3:\n    match:\n      paths: ['a\\\\b']\n", "forward slashes"},
		{"bad glob double star inside segment", "version: 1\nlevels:\n  L3:\n    match:\n      paths: ['foo**bar']\n", "full path segment"},
		{"undeclared capability", "version: 1\nlevels:\n  L3: {}\nverification:\n  profiles:\n    - id: sim\n      match_paths: ['app/**']\n      requires: [unknown-sim]\n", "undeclared capability"},
		{"duplicate profile", "version: 1\nrepository:\n  capabilities:\n    environments: [sim]\nlevels:\n  L3: {}\nverification:\n  profiles:\n    - id: p1\n      match_paths: ['a/**']\n      requires: [sim]\n    - id: p1\n      match_paths: ['b/**']\n      requires: [sim]\n", "duplicate verification profile"},
	}
	for _, tc := range bad {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Parse([]byte(tc.yaml))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("expected error containing %q, got %v", tc.want, err)
			}
		})
	}
}

func TestLoadFromGitRefReadsTrustedCommitNotWorktree(t *testing.T) {
	dir := t.TempDir()
	runGit := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=test", "GIT_AUTHOR_EMAIL=test@example.com",
			"GIT_COMMITTER_NAME=test", "GIT_COMMITTER_EMAIL=test@example.com",
		)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v failed: %v\n%s", args, err, out)
		}
	}
	runGit("init", "-b", "main")
	p := filepath.Join(dir, ".github", "devloop.yml")
	if err := os.MkdirAll(filepath.Dir(p), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(StarterYAML()), 0644); err != nil {
		t.Fatal(err)
	}
	runGit("add", ".github/devloop.yml")
	runGit("commit", "-m", "add policy")

	// Tamper working tree with broken YAML; LoadFromGitRef("main") must still read committed version.
	if err := os.WriteFile(p, []byte("version: 999\n"), 0644); err != nil {
		t.Fatal(err)
	}
	cfg, found, err := LoadFromGitRef(dir, "main")
	if err != nil || !found || cfg.Version != 2 {
		t.Fatalf("expected trusted main policy v2, got found=%v err=%v cfg=%+v", found, err, cfg)
	}
}

func TestGlobMatching(t *testing.T) {
	if !MatchGlob("**/go.mod", "go.mod") || !MatchGlob("**/go.mod", "sub/a/go.mod") {
		t.Fatal("**/go.mod should match root and nested")
	}
	if !MatchGlob("docs/**/*.{md,mdx}", "docs/a/b/c.mdx") {
		t.Fatal("brace expansion with ** failed")
	}
	if MatchGlob("docs/*.md", "docs/sub/a.md") {
		t.Fatal("single star must not cross slash")
	}
}

func TestEvidencePolicyValidation(t *testing.T) {
	base := `
version: 1
repository:
  evidence:
    store: artifact
    issue_fallback: branch
levels:
  L3:
    match:
      paths: [".github/devloop.yml"]
    policy:
      gates:
        gate4:
          merge: manual
`
	cfg, err := Parse([]byte(base))
	if err != nil {
		t.Fatalf("expected valid artifact evidence policy, got error: %v", err)
	}
	if cfg.Repository.Evidence.Store != "artifact" || cfg.Repository.Evidence.IssueFallback != "branch" {
		t.Fatalf("unexpected evidence config: %+v", cfg.Repository.Evidence)
	}

	if BuiltinDefault().Repository.Evidence.Store != "branch" || BuiltinDefault().Repository.Evidence.IssueFallback != "none" {
		t.Fatalf("unexpected builtin evidence defaults: %+v", BuiltinDefault().Repository.Evidence)
	}

	badStore := strings.Replace(base, "store: artifact", "store: gist", 1)
	if _, err := Parse([]byte(badStore)); err == nil {
		t.Fatal("expected invalid repository.evidence.store to fail")
	}
	badFallback := strings.Replace(base, "issue_fallback: branch", "issue_fallback: comment", 1)
	if _, err := Parse([]byte(badFallback)); err == nil {
		t.Fatal("expected invalid repository.evidence.issue_fallback to fail")
	}

	stateCfg, err := Parse([]byte(`
version: 1
repository:
  state_log:
    store: single_comment
    notifications: silent
levels:
  L3:
    match:
      paths: [".github/devloop.yml"]
    policy:
      gates:
        gate4:
          merge: manual
`))
	if err != nil {
		t.Fatalf("expected valid state_log config, got: %v", err)
	}
	if stateCfg.Repository.StateLog.Store != "single_comment" || stateCfg.Repository.StateLog.Notifications != "silent" {
		t.Fatalf("unexpected state_log config: %+v", stateCfg.Repository.StateLog)
	}
	if BuiltinDefault().Repository.StateLog.Store != "comment_log" || BuiltinDefault().Repository.StateLog.Notifications != "human_only" {
		t.Fatalf("unexpected builtin state_log defaults: %+v", BuiltinDefault().Repository.StateLog)
	}
	if _, err := Parse([]byte("version: 1\nrepository:\n  state_log:\n    store: wiki\nlevels:\n  L3:\n    policy:\n      gates:\n        gate4:\n          merge: manual\n")); err == nil {
		t.Fatal("expected invalid state_log.store to fail")
	}
	if _, err := Parse([]byte("version: 1\nrepository:\n  state_log:\n    notifications: all\nlevels:\n  L3:\n    policy:\n      gates:\n        gate4:\n          merge: manual\n")); err == nil {
		t.Fatal("expected invalid state_log.notifications to fail")
	}
}
