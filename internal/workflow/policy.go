package workflow

import (
	"bytes"
	"encoding/base64"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/UniClipboard/devloop/internal/policy"
)

func (c *client) policy() *policy.Config {
	if c.pol != nil {
		return c.pol
	}
	if explicit := strings.TrimSpace(os.Getenv("DEVLOOP_POLICY_FILE")); explicit != "" {
		cfg, err := policy.LoadFile(explicit)
		require(err == nil, errText(err))
		c.pol = cfg
		return cfg
	}
	if c.offline {
		c.pol = policy.BuiltinDefault()
		return c.pol
	}
	// 1. Prefer reading .github/devloop.yml from the trusted default branch in a matching local git checkout.
	if inMatchingGitRepo(c.repo) {
		ref := c.branch()
		cfg, found, err := policy.LoadFromGitRef("", ref)
		if err == nil && found {
			c.pol = cfg
			return cfg
		}
		if found && err != nil {
			require(false, err.Error())
		}
		if err == nil {
			// File does not exist on local default branch.
			c.pol = policy.BuiltinDefault()
			return c.pol
		}
		// If ref doesn't exist locally, try HEAD if we are on default branch; otherwise fall through to API.
	}
	// 2. Otherwise read from GitHub Contents API on the trusted default branch (never PR head).
	if c.repo != "" {
		cfg, found, err := c.fetchRemotePolicy()
		if err != nil {
			require(false, err.Error())
		}
		if found {
			c.pol = cfg
			return cfg
		}
	}
	c.pol = policy.BuiltinDefault()
	return c.pol
}

func errText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func inMatchingGitRepo(repo string) bool {
	out, err := exec.Command("git", "rev-parse", "--is-inside-work-tree").Output()
	if err != nil || strings.TrimSpace(string(out)) != "true" {
		return false
	}
	if repo == "" {
		return true
	}
	remote, err := exec.Command("git", "remote", "get-url", "origin").Output()
	if err != nil {
		return false
	}
	raw := strings.TrimSpace(string(remote))
	slug := strings.TrimSuffix(filepath.ToSlash(raw), ".git")
	return strings.HasSuffix(strings.ToLower(slug), "/"+strings.ToLower(repo)) ||
		strings.HasSuffix(strings.ToLower(slug), ":"+strings.ToLower(repo))
}

func (c *client) fetchRemotePolicy() (*policy.Config, bool, error) {
	endpoint := "repos/" + c.repo + "/contents/" + policy.DefaultPath + "?ref=" + url.QueryEscape(c.branch())
	cmd := exec.Command("gh", "api", endpoint)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		msg := strings.ToLower(string(out) + "\n" + stderr.String())
		if strings.Contains(msg, "404") || strings.Contains(msg, "not found") {
			return policy.BuiltinDefault(), false, nil
		}
		return nil, false, failure{err}.error
	}
	v := obj(decode(out))
	if v == nil || str(v["content"]) == "" {
		return policy.BuiltinDefault(), false, nil
	}
	raw, err := base64.StdEncoding.DecodeString(strings.ReplaceAll(str(v["content"]), "\n", ""))
	if err != nil {
		return nil, true, err
	}
	cfg, err := policy.Parse(raw)
	if err != nil {
		return nil, true, err
	}
	return cfg, true, nil
}
