package main

import (
	"context"
	"os"
	"os/exec"
	"runtime"
	"slices"
	"strings"
	"time"
)

// ProbeConfig defines a local health-check command that detects whether a
// dynamic capability (such as an offline iOS Simulator or Android AVD) is ready.
type ProbeConfig struct {
	Check        string `json:"check"`
	OfflineReady bool   `json:"offline_ready,omitempty"`
	TimeoutSec   int    `json:"timeout_sec,omitempty"`
}

// agentForTier resolves a logical repository policy tier (fast, standard,
// reasoning, verifier) to a local Lody agent config ID, falling back safely.
func (c Config) agentForTier(tier string) string {
	if tier != "" && c.Agents != nil {
		if id := strings.TrimSpace(c.Agents[tier]); id != "" {
			return id
		}
	}
	if tier == "verifier" && c.Verifier != "" {
		return c.Verifier
	}
	return c.Agent
}

func currentPlatform() string {
	if runtime.GOOS == "windows" {
		return "win32"
	}
	return runtime.GOOS
}

// liveCapabilities returns the deduplicated set of capabilities this machine
// currently provides: static Provides + passing dynamic Probes.
func (c Config) liveCapabilities(ctx context.Context) []string {
	caps := make([]string, 0, len(c.Provides)+len(c.Probes)+1)
	for _, p := range c.Provides {
		if t := strings.TrimSpace(p); t != "" {
			caps = append(caps, t)
		}
	}
	for name, probe := range c.Probes {
		if strings.TrimSpace(name) == "" || strings.TrimSpace(probe.Check) == "" {
			continue
		}
		if runCapabilityProbe(ctx, probe) {
			caps = append(caps, strings.TrimSpace(name))
		}
	}
	slices.Sort(caps)
	return slices.Compact(caps)
}

func (c Config) satisfiesCapabilities(ctx context.Context, required []string) bool {
	if len(required) == 0 {
		return true
	}
	live := c.liveCapabilities(ctx)
	plat := currentPlatform()
	for _, req := range required {
		if req == plat || slices.Contains(live, req) {
			continue
		}
		if _, err := exec.LookPath(req); err == nil {
			continue
		}
		return false
	}
	return true
}

func runCapabilityProbe(ctx context.Context, probe ProbeConfig) bool {
	timeout := 5 * time.Second
	if probe.TimeoutSec > 0 {
		timeout = time.Duration(probe.TimeoutSec) * time.Second
	}
	pctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	var cmd *exec.Cmd
	if runtime.GOOS == "windows" {
		cmd = exec.CommandContext(pctx, "cmd", "/C", probe.Check)
	} else {
		cmd = exec.CommandContext(pctx, "sh", "-c", probe.Check)
	}
	cmd.WaitDelay = time.Second
	// Strip DevLoop/GitHub/Lody secrets from probe execution environment.
	for _, v := range os.Environ() {
		key, _, _ := strings.Cut(v, "=")
		if strings.HasPrefix(key, "DEVLOOP_") || strings.HasPrefix(key, "LODY_") || key == "GH_TOKEN" || key == "GITHUB_TOKEN" || key == "REPO_BOT_TOKEN" {
			continue
		}
		cmd.Env = append(cmd.Env, v)
	}
	return cmd.Run() == nil
}
