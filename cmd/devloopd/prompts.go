package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os/exec"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// GitHub Contents defaults to the repository's default branch. Never read
// instructions from a candidate checkout or from issue text.
func repositoryPrompt(ctx context.Context, c Config, role, builtin string) (string, error) {
	path := "repos/" + c.Name + "/contents/.devloop/prompts/" + role + ".md"
	var file struct{ Type, Encoding, Content string }
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	unavailable := fmt.Errorf("cannot read %s", path)
	if c.FixtureAPI != "" {
		switch request(ctx, "GET", c.FixtureAPI+"/"+path, "", &file) {
		case 404:
			return builtin, nil
		case 200:
		default:
			return "", unavailable
		}
	} else {
		cmd := exec.CommandContext(ctx, "gh", "api", path)
		cmd.Env = policyEnv()
		cmd.WaitDelay = time.Second
		var out, diagnostics limited
		cmd.Stdout, cmd.Stderr = &out, &diagnostics
		if err := cmd.Run(); err != nil {
			if strings.HasSuffix(strings.TrimSpace(diagnostics.data.String()), "(HTTP 404)") {
				return builtin, nil
			}
			return "", unavailable
		}
		if out.overflow || json.Unmarshal(out.data.Bytes(), &file) != nil {
			return "", unavailable
		}
	}
	raw, err := base64.StdEncoding.DecodeString(file.Content)
	template := string(raw)
	if file.Type != "file" || file.Encoding != "base64" || err != nil || len(raw) > 16<<10 || !utf8.Valid(raw) || strings.ContainsRune(template, 0) || strings.Count(template, "{{default}}") > 1 {
		return "", fmt.Errorf("invalid prompt in %s", path)
	}
	if strings.TrimSpace(template) == "" {
		return builtin, nil
	}
	return strings.NewReplacer("{{default}}", builtin, "{{repo}}", c.Name, "{{issue}}", strconv.Itoa(c.Issue)).Replace(template), nil
}
