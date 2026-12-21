package main

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"

	pol "github.com/UniClipboard/devloop/internal/policy"
	"github.com/UniClipboard/devloop/internal/resource"
)

// The dispatcher runs in its private home. Inventory checks are advisory.
// Actual execution rechecks the repository grant and locks each target.
func (c Config) admitVerification(ctx context.Context, view *snapshot, starting bool) bool {
	if len(view.Policy.Profiles) == 0 {
		return len(view.Policy.RequiredCapabilities) == 0 || c.satisfiesCapabilities(ctx, view.Policy.RequiredCapabilities)
	}
	var profiles []pol.VerificationProfile
	var required []string
	for _, p := range view.Policy.Profiles {
		if slices.Contains(p.AppliesTo, "gate3") {
			profiles = append(profiles, p)
			required = append(required, p.Requires...)
		}
	}
	if len(profiles) == 0 {
		return true
	}
	home := c.resourceHome
	if home == "" {
		return false
	}
	if _, err := os.Stat(filepath.Join(home, "resources.toml")); errors.Is(err, os.ErrNotExist) {
		return c.OrcaVerifier == nil && (!starting || c.satisfiesCapabilities(ctx, required))
	} else if err != nil {
		return false
	}
	plan, err := json.Marshal(profiles)
	args := []string{"match"}
	if c.OrcaVerifier != nil {
		// Managed Orca checks export from this service clone. Lody runs in
		// its own checkout, where its grant must be checked separately.
		args = []string{"preflight", "--claim"}
	}
	if err != nil || (starting && resource.RunAt(ctx, home, c.checkoutDir, args, plan) != nil) {
		return false
	}
	for _, p := range profiles {
		view.resourceIDs = append(view.resourceIDs, p.ID)
	}
	return true
}

type resourceSummary struct {
	Base     string `json:"base"`
	Head     string `json:"head"`
	Gate     string `json:"gate"`
	Digest   string `json:"source_sha256"`
	Profiles map[string]struct {
		Result string `json:"result"`
		Exit   *int   `json:"exit"`
	} `json:"profiles"`
}

// Bind the independent verifier's report to all expected profiles. Publish
// only the projected fields, never host names, output paths or command text.
func (v snapshot) checkResourceReceipt(raw string) (resourceSummary, error) {
	var summary resourceSummary
	invalid := errors.New("incomplete or mismatched resource verification")
	if json.Unmarshal([]byte(raw), &summary) != nil || summary.Base != v.State.Candidate.Base || summary.Head != v.State.Candidate.Head || summary.Gate != "gate3" || len(summary.Profiles) != len(v.resourceIDs) {
		return summary, invalid
	}
	if digest, err := hex.DecodeString(summary.Digest); err != nil || len(digest) != 32 {
		return summary, invalid
	}
	for _, id := range v.resourceIDs {
		job := summary.Profiles[id]
		if job.Result != "passed" || job.Exit == nil || *job.Exit != 0 {
			return summary, invalid
		}
	}
	return summary, nil
}
