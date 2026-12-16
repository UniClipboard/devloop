package main

import (
	"errors"
	"os"
	"path/filepath"
	"slices"

	"github.com/UniClipboard/devloop/internal/policy"
)

const policyHelp = `Usage: devloop policy COMMAND

  init [--force]          Create a starter .github/devloop.yml policy file
  validate [FILE]         Strictly validate a repository policy file (default .github/devloop.yml)
  show [--base REF|FILE]  Print the resolved repository policy as JSON

Never commit credentials, host paths or private machine topology to .github/devloop.yml.`

func runPolicy(args []string) (any, error) {
	if len(args) == 0 || slices.Contains(args, "--help") {
		return policyHelp, nil
	}
	sub, rest := args[0], args[1:]
	switch sub {
	case "init":
		force := false
		for _, a := range rest {
			if a == "--force" && !force {
				force = true
			} else {
				return nil, errors.New("usage: devloop policy init [--force]")
			}
		}
		return initPolicyFile(force)
	case "validate":
		target := policy.DefaultPath
		if len(rest) == 1 {
			target = rest[0]
		} else if len(rest) > 1 {
			return nil, errors.New("usage: devloop policy validate [FILE]")
		}
		cfg, err := policy.LoadFile(target)
		if err != nil {
			return nil, err
		}
		defined := []string{}
		if cfg.Levels.L0 != nil {
			defined = append(defined, "L0")
		}
		if cfg.Levels.L1 != nil {
			defined = append(defined, "L1")
		}
		if cfg.Levels.L2 != nil {
			defined = append(defined, "L2")
		}
		if cfg.Levels.L3 != nil {
			defined = append(defined, "L3")
		}
		return map[string]any{
			"valid":                 true,
			"path":                  target,
			"version":               cfg.Version,
			"default_level":         cfg.Levels.Default,
			"levels":                defined,
			"capabilities":          cfg.AllCapabilities(),
			"verification_profiles": len(cfg.Verification.Profiles),
			"invariants":            len(cfg.Invariants),
		}, nil
	case "show":
		var cfg *policy.Config
		source := "builtin_default"
		if len(rest) == 0 {
			loaded, found, err := policy.LoadLocalOrDefault("")
			if err != nil {
				return nil, err
			}
			cfg = loaded
			if found {
				source = policy.DefaultPath
			}
		} else if len(rest) == 1 {
			loaded, err := policy.LoadFile(rest[0])
			if err != nil {
				return nil, err
			}
			cfg = loaded
			source = rest[0]
		} else if len(rest) == 2 && rest[0] == "--base" {
			loaded, found, err := policy.LoadFromGitRef("", rest[1])
			if err != nil {
				return nil, err
			}
			cfg = loaded
			if found {
				source = rest[1] + ":" + policy.DefaultPath
			}
		} else {
			return nil, errors.New("usage: devloop policy show [--base REF | FILE]")
		}
		return map[string]any{
			"source": source,
			"policy": cfg,
		}, nil
	default:
		return nil, errors.New("unknown policy command, see devloop policy --help")
	}
}

func initPolicyFile(force bool) (any, error) {
	target := policy.DefaultPath
	if info, err := os.Lstat(target); err == nil {
		if !info.Mode().IsRegular() {
			return nil, errors.New("expected a regular " + target)
		}
		if !force {
			return nil, errors.New(target + " already exists (pass --force to overwrite)")
		}
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	dir := filepath.Dir(target)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return nil, err
	}
	tmp, err := os.CreateTemp(dir, ".devloop-policy-*")
	if err != nil {
		return nil, err
	}
	defer os.Remove(tmp.Name())
	if _, err = tmp.WriteString(policy.StarterYAML()); err != nil {
		tmp.Close()
		return nil, err
	}
	if err = tmp.Chmod(0644); err != nil {
		tmp.Close()
		return nil, err
	}
	if err = tmp.Close(); err != nil {
		return nil, err
	}
	if err = os.Rename(tmp.Name(), target); err != nil {
		return nil, err
	}
	return map[string]any{
		"changed": true,
		"path":    target,
		"next":    "devloop policy validate",
	}, nil
}
