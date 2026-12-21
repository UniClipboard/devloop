package main

import (
	pol "github.com/UniClipboard/devloop/internal/policy"
	"testing"
)

func TestOrcaResourceAdmission(t *testing.T) {
	c := Config{OrcaVerifier: &orcaVerifierProfile{}, resourceHome: t.TempDir()}
	for _, test := range []struct {
		name, gate string
		want       bool
	}{
		{"no-match", "", true}, {"implementation-only", "gate2", true}, {"missing-inventory", "gate3", false},
	} {
		t.Run(test.name, func(t *testing.T) {
			var v snapshot
			if test.gate != "" {
				v.Policy.Profiles = []pol.VerificationProfile{{ID: "sample", AppliesTo: []string{test.gate}}}
			}
			if ok := c.admitVerification(t.Context(), &v, true); ok != test.want {
				t.Fatalf("admission %v, want %v", ok, test.want)
			}
			if test.want {
				if receipt, err := runReviewChecks(t.Context(), c, v); err != nil || receipt != "" {
					t.Fatalf("unexpected resource evidence %q, %v", receipt, err)
				}
			}
		})
	}
}
