package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"
)

// Only a clean fast-forward of the configured repository's main can offer work.
// The coordinator and App independently revalidate before making transitions.
func scan(ctx context.Context, c Config) (map[int]bool, error) {
	var rows []struct {
		Number   int
		Revision *int
		Actions  []string
	}
	if c.FixtureAPI != "" {
		if request(ctx, "GET", c.FixtureAPI+"/scan", "", &rows) != 200 {
			return nil, fmt.Errorf("fixture scan")
		}
	} else {
		ctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
		defer cancel()
		run := func(name string, args ...string) (string, error) {
			cmd := exec.CommandContext(ctx, name, args...)
			cmd.Dir = "policy"
			cmd.WaitDelay = time.Second
			cmd.Env = []string{"GIT_TERMINAL_PROMPT=0"}
			for _, v := range os.Environ() {
				if !strings.HasPrefix(v, "DEVLOOP_") && !strings.HasPrefix(v, "LODY_") {
					cmd.Env = append(cmd.Env, v)
				}
			}
			var out, diagnostics limited
			cmd.Stdout, cmd.Stderr = &out, &diagnostics
			if cmd.Run() != nil || out.overflow || diagnostics.overflow || name == "./devloop" && diagnostics.data.Len() != 0 {
				return "", fmt.Errorf("%s failed or incomplete", name)
			}
			return strings.TrimSpace(out.data.String()), nil
		}
		url, err := run("git", "remote", "get-url", "origin")
		if err != nil || url != "https://github.com/"+c.Name+".git" {
			return nil, fmt.Errorf("unexpected policy remote")
		}
		branch, err := run("git", "branch", "--show-current")
		if err != nil || branch != "main" {
			return nil, fmt.Errorf("unexpected policy branch")
		}
		status, err := run("git", "status", "--porcelain")
		if err != nil || status != "" {
			return nil, fmt.Errorf("dirty policy checkout")
		}
		if _, err = run("git", "pull", "--ff-only", "origin", "main"); err != nil {
			return nil, err
		}
		if _, err = run("git", "diff", "--exit-code", "HEAD", "FETCH_HEAD", "--"); err != nil {
			return nil, err
		}
		data, err := run("./devloop", "--repo", c.Name, "scan")
		if err != nil {
			return nil, err
		}
		if err = json.Unmarshal([]byte(data), &rows); err != nil {
			return nil, err
		}
	}
	offers := map[int]bool{}
	for _, r := range rows {
		if r.Revision != nil && *r.Revision == 0 && len(r.Actions) == 1 && r.Actions[0] == "create" {
			offers[r.Number] = true
		}
	}
	return offers, nil
}
