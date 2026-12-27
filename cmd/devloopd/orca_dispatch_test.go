package main

import (
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestOrcaDispatchPrompt(t *testing.T) {
	// FixtureAPI deliberately sends a smoke marker. Use a local gh to exercise
	// real enrollment and repository template expansion without a live agent.
	dir := t.TempDir()
	template := base64.StdEncoding.EncodeToString([]byte("{{default}}\nReview {{repo}}#{{issue}}"))
	gh := `#!/bin/sh
[ "$*" = "api repos/example-org/demo/contents/.devloop/prompts/coordinator.md" ] || exit 1
echo '{"type":"file","encoding":"base64","content":"` + template + `"}'
`
	name := "gh"
	if currentPlatform() == "win32" {
		name = "gh.cmd"
		gh = "@echo off\r\nif not \"%*\"==\"api repos/example-org/demo/contents/.devloop/prompts/coordinator.md\" exit /b 1\r\necho " + `{"type":"file","encoding":"base64","content":"` + template + `"}`
	}
	if err := os.WriteFile(filepath.Join(dir, name), []byte(gh), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	c := Config{Backend: "orca"}
	c.Name, c.Issue = "example-org/demo", 23
	msg, err := c.dispatchPrompt(t.Context(), intakeOffer{})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ name, want, forbidden string }{
		{"hook_worktree", "Allow temporary worktrees and isolated snapshots managed by repository hooks, builds and tests", "Use only this Orca session and worktree"},
		{"read_only_review", "Run repository-required read-only review subagents, including docs-site-reviewer", "Do not start Lody or another worker"},
		{"lease_renewal", "Renew only the current App-confirmed owner's lease for the same generation", ""},
		{"routine_delivery", "Continue local validation, documentation updates, commits, pushes, PR creation and CI repairs within the approved scope without further confirmation", ""},
		{"no_profiles", "On exit 0 with status not_applicable and empty profiles, continue normal gates with data.paths and no resource receipt or consent request", ""},
		{"human_gate", "Wait for missing required human approval", ""},
		{"independent_gate", "Leave independent Gate 3 verification to DevLoop", "If a separate role or approval is required"},
		{"source_consent", "Wait for required source transfer consent before transferring source", ""},
		{"rejected_transition", "Stop on a rejected or unconfirmed transition", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if !strings.Contains(msg, tc.want) {
				t.Errorf("missing instruction %q", tc.want)
			}
			if tc.forbidden != "" && strings.Contains(msg, tc.forbidden) {
				t.Errorf("ambiguous instruction %q", tc.forbidden)
			}
		})
	}
	for _, required := range []string{"required_human Gate 1 plan approval", "Never implement before the App confirms the lease", "Do not launch Lody, another implementation worker or a competing session", "Never self-approve", "standard check request before waiting for PR CI", "Review example-org/demo#23"} {
		if strings.Count(msg, required) != 1 {
			t.Errorf("expected exactly one %q", required)
		}
	}
}
