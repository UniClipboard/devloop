package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/UniClipboard/devloop/internal/attestation"
)

func (c *Config) configureCheckRuns() error {
	id, token := os.Getenv("DEVLOOP_CHECK_APP_ID"), os.Getenv("DEVLOOP_CHECK_TOKEN_FILE")
	if id == "" && token == "" {
		return nil
	}
	app, err := strconv.ParseInt(id, 10, 64)
	if err != nil || app <= 0 || id == os.Getenv("DEVLOOP_APP_ID") || token == "" {
		return errors.New("invalid verifier App configuration")
	}
	c.checkApp = app
	return nil
}

// Only gh publishing a service check receives the installation token.
// Reopen the operator-managed file on every call to support token rotation.
func (c Config) publishCheck(ctx context.Context, name, head, scope string) (int64, error) {
	failure := errors.New("unconfirmed verifier App check")
	token, err := os.ReadFile(os.Getenv("DEVLOOP_CHECK_TOKEN_FILE"))
	if err != nil || strings.TrimSpace(string(token)) == "" {
		return 0, failure
	}
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	payload, _ := json.Marshal(map[string]string{"name": name, "head_sha": head, "external_id": scope, "status": "completed", "conclusion": "neutral"})
	cmd := exec.CommandContext(ctx, "gh", "api", "repos/"+c.Name+"/check-runs", "--input", "-")
	cmd.Stdin = bytes.NewReader(payload)
	cmd.Env = append(policyEnv(), "GH_TOKEN="+strings.TrimSpace(string(token)))
	raw, err := cmd.Output()
	var check attestation.CheckRun
	if err != nil || json.Unmarshal(raw, &check) != nil || !check.Matches(c.checkApp, name, head, scope) {
		return 0, failure
	}
	return check.ID, nil
}

func (c Config) checkAuthority(ctx context.Context) bool {
	var variable struct{ Value string }
	raw, err := exec.CommandContext(ctx, "gh", "api", "repos/"+c.Name+"/actions/variables/DEVLOOP_CHECK_APP_ID").Output()
	return err == nil && json.Unmarshal(raw, &variable) == nil && variable.Value == strconv.FormatInt(c.checkApp, 10) && repositoryAccess(ctx, c)
}

// Only managed intake runs this probe. A neutral check has no gate authority.
func (c Config) verificationPreflight(ctx context.Context, offer intakeOffer) string {
	if !authorizedReview(ctx, c) {
		return "reporting_authority_unavailable"
	}
	review := c
	review.Agent = c.Verifier
	if v := c.OrcaVerifier; v != nil {
		review.Backend, review.CLI, review.Workspace = "orca", []string{v.CLI}, v.Workspace
		if len(offer.Gate3Profiles) > 0 {
			if _, err := os.Stat(c.resourceHome + "/resources.toml"); err != nil || len(v.Commands) == 0 {
				return "verification_resources_unavailable"
			}
		}
		for _, id := range offer.Gate3Profiles {
			if len(v.Commands[id]) == 0 {
				return "verification_command_unavailable"
			}
		}
		for _, args := range v.Commands {
			if len(args) == 0 || args[0] == "" {
				return "verification_command_unavailable"
			}
		}
	}
	if n, ok := review.executor().matches(ctx, Receipt{Key: "verifier-preflight"}); !ok || n != 0 {
		return "verifier_unavailable"
	}
	if c.checkApp != 0 {
		raw, err := exec.CommandContext(ctx, "gh", "api", "repos/"+c.Name+"/commits/HEAD", "--jq", ".sha").Output()
		head := strings.TrimSpace(string(raw))
		if err != nil || len(head) != 40 {
			return "verification_base_unavailable"
		}
		if _, err = c.publishCheck(ctx, "DevLoop verifier availability", head, strconv.Itoa(c.Issue)); err != nil {
			return "reporting_authority_unavailable"
		}
	}
	return ""
}
