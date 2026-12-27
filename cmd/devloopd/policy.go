package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/UniClipboard/devloop/internal/workflow"
)

type intakeOffer struct {
	RequiresVerifier bool     `json:"requires_verifier"`
	Gate3Profiles    []string `json:"gate3_profiles"`
	Title            string
	Dependencies     []int
}

// Use the CLI installed beside this daemon. Never execute a target checkout.
func scanIntake(ctx context.Context, c Config) (intakeOffer, string) {
	if c.Issue <= 0 {
		return intakeOffer{}, "invalid_intake"
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	var rows []struct {
		intakeOffer
		Number   int
		Revision *int
		Actions  []string
	}
	if err := issuePolicy(ctx, c, &rows, "scan", "--intake", strconv.Itoa(c.Issue)); err != nil || rows == nil || len(rows) > 1 {
		return intakeOffer{}, "preflight_unavailable"
	}
	if len(rows) == 0 {
		return intakeOffer{}, "offer_changed"
	}
	r := rows[0]
	if r.Number != c.Issue || r.Revision == nil || *r.Revision != 0 || len(r.Actions) != 1 || r.Actions[0] != "create" {
		return intakeOffer{}, "invalid_offer"
	}
	for _, dep := range r.Dependencies {
		if dep <= 0 || dep == r.Number {
			return intakeOffer{}, "invalid_dependency"
		}
	}
	return r.intakeOffer, ""
}

func issuePolicy(ctx context.Context, c Config, result any, args ...string) error {
	if c.FixtureAPI != "" {
		var snapshot json.RawMessage
		if request(ctx, "GET", c.FixtureAPI+"/scan", "", &snapshot) != 200 {
			return fmt.Errorf("fixture scan")
		}
		file, err := os.CreateTemp("", "devloop-scan-*.json")
		if err != nil {
			return err
		}
		defer os.Remove(file.Name())
		_, err = file.Write(snapshot)
		if closeErr := file.Close(); err != nil || closeErr != nil {
			return fmt.Errorf("cannot stage offline snapshot")
		}
		args = append([]string{"--fixture", file.Name()}, args...)
	}
	return policy(ctx, c, result, args...)
}

func policy(ctx context.Context, c Config, result any, args ...string) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	name := "devloop"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	cmd := exec.CommandContext(ctx, filepath.Join(filepath.Dir(exe), name), append([]string{"--repo", c.Name}, args...)...)
	cmd.Dir = c.checkoutDir
	cmd.WaitDelay = time.Second
	cmd.Env = policyEnv()
	if home := os.Getenv("DEVLOOP_HOME"); home != "" {
		cmd.Env = append(cmd.Env, "DEVLOOP_HOME="+home)
	}
	// Only these installed CLI commands replay the signed history.
	command := args[0]
	if command == "--fixture" && len(args) > 2 {
		command = args[2]
	}
	switch command {
	case "scan", "enrollment", "gate4", "ci-status", "gate-status", "request":
		if key := workflow.StatePublicKey(); key != "" {
			cmd.Env = append(cmd.Env, "DEVLOOP_STATE_PUBLIC_KEY="+key)
		}
	}
	if len(c.Provides) > 0 || len(c.Probes) > 0 {
		if live := c.liveCapabilities(ctx); len(live) > 0 {
			cmd.Env = append(cmd.Env, "DEVLOOP_CAPABILITIES="+strings.Join(live, ","))
		}
	}
	var out, diagnostics limited
	cmd.Stdout, cmd.Stderr = &out, &diagnostics
	if cmd.Run() != nil || out.overflow || diagnostics.overflow || (args[0] == "--fixture" || args[0] == "scan") && diagnostics.data.Len() > 0 {
		return fmt.Errorf("devloop %s failed or incomplete", args[0])
	}
	return json.Unmarshal(out.data.Bytes(), result)
}

func policyEnv() []string {
	var env []string
	for _, v := range os.Environ() {
		key, _, _ := strings.Cut(v, "=")
		switch key {
		case "DEVLOOP_BOT_ID", "DEVLOOP_APP_ID", "DEVLOOP_BOT_LOGIN", "DEVLOOP_CUTOVER", "DEVLOOP_POLICY_FILE":
		default:
			if strings.HasPrefix(key, "DEVLOOP_") || strings.HasPrefix(key, "LODY_") || key == "REPO_BOT_TOKEN" {
				continue
			}
		}
		env = append(env, v)
	}
	return append(env, "GH_PROMPT_DISABLED=1")
}
