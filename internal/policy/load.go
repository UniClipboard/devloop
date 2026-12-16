package policy

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// LoadFile reads and strictly validates a policy file from disk.
func LoadFile(path string) (*Config, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read policy %s: %w", path, err)
	}
	return Parse(b)
}

// LoadFromGitRef loads .github/devloop.yml from a trusted Git ref without reading the working tree.
// Returns (cfg, true, nil) if present and valid; (BuiltinDefault(), false, nil) if absent at ref;
// or an error if the file exists at ref but is invalid (fail-closed).
func LoadFromGitRef(dir, ref string) (*Config, bool, error) {
	if strings.TrimSpace(ref) == "" {
		return nil, false, errors.New("empty git ref")
	}
	args := []string{}
	if dir != "" {
		args = append(args, "-C", dir)
	}
	spec := ref + ":" + DefaultPath
	args = append(args, "show", spec)
	var stdout, stderr bytes.Buffer
	cmd := exec.Command("git", args...)
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.ToLower(stderr.String())
		if strings.Contains(msg, "does not exist") || strings.Contains(msg, "exists on disk, but not in") || strings.Contains(msg, "path '"+strings.ToLower(DefaultPath)+"'") {
			return BuiltinDefault(), false, nil
		}
		return nil, false, fmt.Errorf("git show %s failed: %s", spec, strings.TrimSpace(stderr.String()))
	}
	cfg, err := Parse(stdout.Bytes())
	if err != nil {
		return nil, true, err
	}
	return cfg, true, nil
}

// LoadLocalOrDefault reads .github/devloop.yml from dir if it exists; otherwise returns BuiltinDefault.
// Use LoadFromGitRef or remote default-branch API when evaluating untrusted PRs.
func LoadLocalOrDefault(dir string) (*Config, bool, error) {
	p := DefaultPath
	if dir != "" {
		p = filepath.Join(dir, DefaultPath)
	}
	info, err := os.Lstat(p)
	if err != nil {
		if os.IsNotExist(err) {
			return BuiltinDefault(), false, nil
		}
		return nil, false, err
	}
	if !info.Mode().IsRegular() {
		return nil, false, fmt.Errorf("policy %s must be a regular file", p)
	}
	cfg, err := LoadFile(p)
	if err != nil {
		return nil, true, err
	}
	return cfg, true, nil
}
