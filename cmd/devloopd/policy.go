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
func scan(ctx context.Context, c Config) (map[int]intakeOffer, error) {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	args := []string{"scan"}
	if c.Issue > 0 {
		args = append(args, "--intake", strconv.Itoa(c.Issue))
	}
	var rows []struct {
		intakeOffer
		Number   int
		Revision *int
		Actions  []string
	}
	if err := issuePolicy(ctx, c, &rows, args...); err != nil || rows == nil {
		return nil, fmt.Errorf("invalid scan result")
	}
	offers := map[int]intakeOffer{}
	seen := map[int]bool{}
	for _, r := range rows {
		if seen[r.Number] || r.Number <= 0 || c.Issue > 0 && r.Number != c.Issue {
			return nil, fmt.Errorf("ambiguous scan result")
		}
		seen[r.Number] = true
		if r.Revision != nil && *r.Revision == 0 && len(r.Actions) == 1 && r.Actions[0] == "create" {
			for _, dep := range r.Dependencies {
				if dep <= 0 || dep == r.Number {
					return nil, fmt.Errorf("invalid prerequisite")
				}
			}
			offers[r.Number] = r.intakeOffer
		}
	}
	return offers, nil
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
