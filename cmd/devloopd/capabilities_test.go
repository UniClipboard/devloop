package main

import (
	"context"
	"slices"
	"testing"
)

func TestAgentForTierFallbackAndOverride(t *testing.T) {
	c := Config{
		Agent:    "default-impl",
		Verifier: "default-verifier",
		Agents: map[string]string{
			"fast":      "flash-impl",
			"reasoning": "high-impl",
		},
	}
	if got := c.agentForTier("fast"); got != "flash-impl" {
		t.Fatalf("expected flash-impl, got %q", got)
	}
	if got := c.agentForTier("standard"); got != "default-impl" {
		t.Fatalf("expected fallback default-impl, got %q", got)
	}
	if got := c.agentForTier("reasoning"); got != "high-impl" {
		t.Fatalf("expected high-impl, got %q", got)
	}
	if got := c.agentForTier("verifier"); got != "default-verifier" {
		t.Fatalf("expected default-verifier, got %q", got)
	}
}

func TestLiveCapabilitiesAndOfflineProbe(t *testing.T) {
	t.Setenv("DEVLOOP_CONSUMER", "super-secret-token")
	check := `test -z "$DEVLOOP_CONSUMER"`
	if currentPlatform() == "win32" {
		check = "if defined DEVLOOP_CONSUMER exit 1"
	}
	c := Config{
		Provides: []string{"desktop-gui", "arm64"},
		Probes: map[string]ProbeConfig{
			"ios-simulator": {
				Check:        check,
				OfflineReady: true,
				TimeoutSec:   3,
			},
			"android-emulator": {
				Check:        "exit 1",
				OfflineReady: true,
				TimeoutSec:   3,
			},
		},
	}
	ctx := context.Background()
	live := c.liveCapabilities(ctx)
	want := []string{"arm64", "desktop-gui", "ios-simulator"}
	if !slices.Equal(live, want) {
		t.Fatalf("got live caps %v, want %v", live, want)
	}
	if !c.satisfiesCapabilities(ctx, []string{currentPlatform(), "ios-simulator"}) {
		t.Fatal("expected machine to satisfy platform + ios-simulator")
	}
	if c.satisfiesCapabilities(ctx, []string{"android-emulator"}) {
		t.Fatal("expected machine to NOT satisfy failing android-emulator probe")
	}
}
