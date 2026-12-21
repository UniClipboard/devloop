package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/UniClipboard/devloop/internal/devhome"
)

const (
	defaultPollInterval = "15s"
	defaultMaxParallel  = 4
	launchdLabel        = "app.uniclipboard.devloop"
)

type DispatchRuntimeConfig struct {
	Enabled     bool   `json:"enabled"`
	Poll        string `json:"poll,omitempty"`
	MaxParallel int    `json:"max_parallel,omitempty"`
}

// RuntimeConfig is persisted in <DEVLOOP_HOME>/runtime.json (0600).
type RuntimeConfig struct {
	Dispatch DispatchRuntimeConfig `json:"dispatch"`
}

func defaultRuntimeConfig() RuntimeConfig {
	return RuntimeConfig{
		Dispatch: DispatchRuntimeConfig{
			Enabled:     true,
			Poll:        defaultPollInterval,
			MaxParallel: defaultMaxParallel,
		},
	}
}

func resolveHomeDir(override string) (string, error) {
	return devhome.Resolve(override)
}

func runtimeConfigPath(home string) string {
	return filepath.Join(home, "runtime.json")
}

func loadRuntimeConfig(home string) (RuntimeConfig, error) {
	cfg := defaultRuntimeConfig()
	raw, err := os.ReadFile(runtimeConfigPath(home))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return cfg, nil
		}
		return cfg, err
	}
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return cfg, fmt.Errorf("invalid runtime.json: %w", err)
	}
	if cfg.Dispatch.Poll == "" {
		cfg.Dispatch.Poll = defaultPollInterval
	}
	if cfg.Dispatch.MaxParallel <= 0 {
		cfg.Dispatch.MaxParallel = defaultMaxParallel
	}
	return cfg, nil
}

func resolveDevloopdBinary(explicit, home string) (string, error) {
	if s := strings.TrimSpace(explicit); s != "" {
		if info, err := os.Stat(s); err == nil && !info.IsDir() {
			return filepath.Abs(s)
		}
		return "", fmt.Errorf("devloopd binary not found at %s", s)
	}
	exeName := "devloopd"
	if runtime.GOOS == "windows" {
		exeName = "devloopd.exe"
	}
	candidates := []string{
		filepath.Join(home, exeName),
	}
	if self, err := os.Executable(); err == nil {
		candidates = append(candidates, filepath.Join(filepath.Dir(self), exeName))
	}
	for _, c := range candidates {
		if info, err := os.Stat(c); err == nil && !info.IsDir() {
			return filepath.Abs(c)
		}
	}
	if p, err := exec.LookPath(exeName); err == nil {
		return p, nil
	}
	return "", errors.New("devloopd binary not found (install devloopd alongside devloop, in DEVLOOP_HOME, or pass --devloopd)")
}

func fileExists(path string) bool {
	if path == "" {
		return false
	}
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return ""
}
