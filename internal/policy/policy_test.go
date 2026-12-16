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
	if cfg.Version != 1 {
		t.Fatalf("expected version 1, got %d", cfg.Version)
	}
	if cfg.Levels.L0.Policy.Gates.Gate2.Mode != "ci_only" || cfg.Levels.L0.Policy.Gates.Gate3.Mode != "ci_only" {
		t.Fatalf("expected L0 ci_only fast path, got %+v", cfg.Levels.L0.Policy.Gates)
	}
	if cfg.Levels.L1.Policy.Gates.Gate3.Mode != "ci_only" || !cfg.Levels.L1.Policy.Batch {
		t.Fatalf("expected L1 ci_only + batch, got %+v", cfg.Levels.L1.Policy)
	}
	if cfg.Levels.L2.Policy.Gates.Gate3.Mode != "independent" {
		t.Fatalf("expected L2 independent gate3, got %+v", cfg.Levels.L2.Policy.Gates.Gate3)
	}
	if cfg.Levels.L3.Policy.Gates.Gate1 != "required_human" || cfg.Levels.L3.Policy.Gates.Gate4.Merge != "manual" {
		t.Fatalf("expected L3 human gate1 + manual merge, got %+v", cfg.Levels.L3.Policy.Gates)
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
		{"wrong version", "version: 2\nlevels:\n  L3: {}\n", "unsupported policy version"},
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
	if err != nil || !found || cfg.Version != 1 {
		t.Fatalf("expected trusted main policy, got found=%v err=%v cfg=%+v", found, err, cfg)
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
