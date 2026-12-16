package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// Use the CLI installed beside this daemon. Never execute a target checkout.
func scan(ctx context.Context, c Config) (map[int]bool, error) {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	args := []string{}
	if c.FixtureAPI != "" {
		var snapshot json.RawMessage
		if request(ctx, "GET", c.FixtureAPI+"/scan", "", &snapshot) != 200 {
			return nil, fmt.Errorf("fixture scan")
		}
		file, err := os.CreateTemp("", "devloop-scan-*.json")
		if err != nil {
			return nil, err
		}
		defer os.Remove(file.Name())
		_, err = file.Write(snapshot)
		if closeErr := file.Close(); err != nil || closeErr != nil {
			return nil, fmt.Errorf("cannot stage offline snapshot")
		}
		args = append(args, "--fixture", file.Name())
	}
	var rows []struct {
		Number   int
		Revision *int
		Actions  []string
	}
	if err := policy(ctx, c, &rows, append(args, "scan")...); err != nil || rows == nil {
		return nil, fmt.Errorf("invalid scan result")
	}
	offers := map[int]bool{}
	for _, r := range rows {
		if _, seen := offers[r.Number]; seen || r.Number <= 0 {
			return nil, fmt.Errorf("ambiguous scan result")
		}
		offers[r.Number] = r.Revision != nil && *r.Revision == 0 && len(r.Actions) == 1 && r.Actions[0] == "create"
	}
	return offers, nil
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
	cmd.WaitDelay = time.Second
	for _, v := range os.Environ() {
		key, _, _ := strings.Cut(v, "=")
		switch key {
		case "DEVLOOP_BOT_ID", "DEVLOOP_APP_ID", "DEVLOOP_BOT_LOGIN", "DEVLOOP_CUTOVER", "DEVLOOP_POLICY_FILE":
		default:
			if strings.HasPrefix(key, "DEVLOOP_") || strings.HasPrefix(key, "LODY_") || key == "REPO_BOT_TOKEN" {
				continue
			}
		}
		cmd.Env = append(cmd.Env, v)
	}
	if len(c.Provides) > 0 || len(c.Probes) > 0 {
		if live := c.liveCapabilities(ctx); len(live) > 0 {
			cmd.Env = append(cmd.Env, "DEVLOOP_CAPABILITIES="+strings.Join(live, ","))
		}
	}
	cmd.Env = append(cmd.Env, "GH_PROMPT_DISABLED=1")
	var out, diagnostics limited
	cmd.Stdout, cmd.Stderr = &out, &diagnostics
	if cmd.Run() != nil || out.overflow || diagnostics.overflow || (args[0] == "--fixture" || args[0] == "scan") && diagnostics.data.Len() > 0 {
		return fmt.Errorf("devloop %s failed or incomplete", args[0])
	}
	return json.Unmarshal(out.data.Bytes(), result)
}
