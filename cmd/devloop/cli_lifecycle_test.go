package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLaunchdPlistRoundTripPreservesEnv(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "app.uniclipboard.devloop.plist")
	origEnv := map[string]string{
		"DEVLOOP_GITHUB":   "synthetic-github-token-for-unit-test",
		"DEVLOOP_CONSUMER": "synthetic-consumer-token-for-unit-test",
		"HTTP_PROXY":       "http://127.0.0.1:7890",
		"HTTPS_PROXY":      "http://127.0.0.1:7890",
	}
	raw := renderLaunchdPlist(launchdLabel, []string{"/usr/local/bin/devloop", "start"}, dir, filepath.Join(dir, "daemon.log"), origEnv)
	if err := os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	got := readExistingPlistEnv(path)
	for k, want := range origEnv {
		if got[k] != want {
			t.Fatalf("env[%s]=%q want %q", k, got[k], want)
		}
	}
}
