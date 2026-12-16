package main

import (
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestLoginCloudflareAndFutureOAuth(t *testing.T) {
	home := t.TempDir()

	// Official OAuth is reserved for future release and must fail without writing config.
	if _, err := runLogin([]string{"--home", home, "--provider", "oauth", "--skip-browser"}); err == nil {
		t.Fatal("expected error for oauth provider")
	}
	if fileExists(runtimeConfigPath(home)) {
		t.Fatal("oauth failure should not create runtime.json")
	}

	// Mutually exclusive tunnel flags fail cleanly.
	if _, err := runLogin([]string{"--home", home, "--enable-tunnel", "--disable-tunnel", "--skip-browser"}); err == nil {
		t.Fatal("expected error when combining --enable-tunnel and --disable-tunnel")
	}

	// Cloudflare login normalizes team URL (stripping /cdn-cgi/access/certs) and persists config.
	resAny, err := runLogin([]string{
		"--home", home,
		"--provider", "cloudflare",
		"--team-url", "https://example-team.cloudflareaccess.com/cdn-cgi/access/certs",
		"--aud", "synthetic-aud-123",
		"--allowlist", "Operator@Example.org, maintainer@example.org",
		"--tunnel-hostname", "devloop-api.example.org",
		"--disable-tunnel",
		"--skip-browser",
	})
	if err != nil {
		t.Fatalf("runLogin failed: %v", err)
	}
	res := resAny.(map[string]any)
	if res["team_url"] != "https://example-team.cloudflareaccess.com" {
		t.Fatalf("unexpected normalized team_url: %v", res["team_url"])
	}
	if res["tunnel_enabled"] != false {
		t.Fatalf("expected tunnel_enabled=false, got %v", res["tunnel_enabled"])
	}

	// Verify status reads persisted config accurately.
	statusAny, err := runLogin([]string{"--home", home, "--status"})
	if err != nil {
		t.Fatalf("runLogin --status failed: %v", err)
	}
	status := statusAny.(map[string]any)
	if status["provider"] != "cloudflare" || status["aud_configured"] != true {
		t.Fatalf("unexpected status: %+v", status)
	}

	// Toggle tunnel ON without clobbering existing CF Access settings.
	if _, err := runLogin([]string{"--home", home, "--enable-tunnel", "--skip-browser"}); err != nil {
		t.Fatalf("enable tunnel failed: %v", err)
	}
	cfg, err := loadRuntimeConfig(home)
	if err != nil {
		t.Fatalf("loadRuntimeConfig failed: %v", err)
	}
	if !cfg.Tunnel.Enabled || cfg.Auth.Aud != "synthetic-aud-123" || len(cfg.Auth.Allowlist) != 2 {
		t.Fatalf("unexpected persisted config: %+v", cfg)
	}

	// Resetting back to --provider local removes Cloudflare settings without running cloudflared.
	localResAny, err := runLogin([]string{"--home", home, "--provider", "local"})
	if err != nil {
		t.Fatalf("local login reset failed: %v", err)
	}
	localRes := localResAny.(map[string]any)
	if localRes["provider"] != "local" || localRes["tunnel_enabled"] != false {
		t.Fatalf("unexpected local reset result: %+v", localRes)
	}
	cfgAfter, err := loadRuntimeConfig(home)
	if err != nil {
		t.Fatalf("loadRuntimeConfig after local reset failed: %v", err)
	}
	if cfgAfter.Auth.Provider != "local" || cfgAfter.Auth.TeamURL != "" || cfgAfter.Auth.Aud != "" || cfgAfter.Tunnel.Enabled {
		t.Fatalf("expected clean local config, got: %+v", cfgAfter)
	}
}

func TestDefaultRuntimeConfigIsLocalWithoutCloudflare(t *testing.T) {
	home := t.TempDir()
	cfg, err := loadRuntimeConfig(home)
	if err != nil {
		t.Fatalf("loadRuntimeConfig failed: %v", err)
	}
	if cfg.Auth.Provider != "local" || cfg.Auth.PagesProject != "" || cfg.Tunnel.Enabled {
		t.Fatalf("expected Cloudflare-free default runtime config, got: %+v", cfg)
	}
	if cfg.hasCFAccessConfig() {
		t.Fatal("default runtime config must not enable cf-access")
	}

	// With worker.json present and no runtime.json / no Cloudflare, devloop start plans local dispatch + dev-otp UI.
	fakeBin := filepath.Join(home, "devloopd")
	if runtime.GOOS == "windows" {
		fakeBin += ".exe"
	}
	if err := os.WriteFile(fakeBin, []byte("#!/bin/sh\n"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "worker.json"), []byte(`{"Repository":202,"Name":"example-org/demo","Operator":123,"Label":"devloop"}`), 0600); err != nil {
		t.Fatal(err)
	}
	opts, _, err := parseStartOptions([]string{"--home", home, "--devloopd", fakeBin})
	if err != nil {
		t.Fatal(err)
	}
	plan, err := buildStartPlan(opts)
	if err != nil {
		t.Fatalf("buildStartPlan local failed: %v", err)
	}
	if plan.AuthMode != "dev-otp" || !plan.RunDisp || !plan.RunUI || plan.RunSync || plan.RunTunnel {
		t.Fatalf("unexpected local plan: %+v", plan)
	}
}

func TestStartPlanSecurityAndFlags(t *testing.T) {
	home := t.TempDir()
	fakeBin := filepath.Join(home, "devloopd")
	if runtime.GOOS == "windows" {
		fakeBin += ".exe"
	}
	if err := os.WriteFile(fakeBin, []byte("#!/bin/sh\n"), 0755); err != nil {
		t.Fatal(err)
	}

	// Tunnel without CF Access config must fail closed.
	opts, _, err := parseStartOptions([]string{"--home", home, "--ui-only", "--tunnel", "--devloopd", fakeBin})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := buildStartPlan(opts); err == nil || !strings.Contains(err.Error(), "cf-access") {
		t.Fatalf("expected fail-closed cf-access error for tunnel, got: %v", err)
	}

	// Non-loopback listen with dev-otp must fail closed.
	opts2, _, _ := parseStartOptions([]string{"--home", home, "--ui-only", "--listen", "0.0.0.0:8787", "--auth", "dev-otp", "--devloopd", fakeBin})
	if _, err := buildStartPlan(opts2); err == nil || !strings.Contains(err.Error(), "loopback") {
		t.Fatalf("expected loopback restriction error, got: %v", err)
	}

	// Missing worker.json without --ui-only must fail fast.
	opts3, _, _ := parseStartOptions([]string{"--home", home, "--devloopd", fakeBin})
	if _, err := buildStartPlan(opts3); err == nil || !strings.Contains(err.Error(), "worker.json") {
		t.Fatalf("expected missing worker.json error, got: %v", err)
	}

	// Save CF Access config and verify auto auth selects cf-access with env injection.
	if _, err := runLogin([]string{
		"--home", home,
		"--team-url", "https://example-team.cloudflareaccess.com",
		"--aud", "synthetic-aud-123",
		"--allowlist", "operator@example.org",
		"--skip-browser",
	}); err != nil {
		t.Fatal(err)
	}
	opts4, _, _ := parseStartOptions([]string{"--home", home, "--ui-only", "--devloopd", fakeBin})
	plan, err := buildStartPlan(opts4)
	if err != nil {
		t.Fatalf("buildStartPlan failed: %v", err)
	}
	if plan.AuthMode != "cf-access" || !plan.RunUI || plan.RunDisp || plan.RunTunnel {
		t.Fatalf("unexpected plan: %+v", plan)
	}
	if len(plan.Children) != 1 || plan.Children[0].Name != "ui" {
		t.Fatalf("unexpected children: %+v", plan.Children)
	}
	envJoined := strings.Join(plan.Children[0].Env, "\n")
	if !strings.Contains(envJoined, "DEVLOOP_CF_TEAM_URL=https://example-team.cloudflareaccess.com") ||
		!strings.Contains(envJoined, "DEVLOOP_CF_AUD=synthetic-aud-123") ||
		!strings.Contains(envJoined, "DEVLOOP_UI_ALLOWLIST=operator@example.org") {
		t.Fatalf("missing CF Access env vars: %s", envJoined)
	}
}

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

func TestDaemonPIDLifecycleEndToEnd(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("PID daemon signal lifecycle test runs on POSIX")
	}

	tmp := t.TempDir()
	devloopBin := filepath.Join(tmp, "devloop")
	devloopdBin := filepath.Join(tmp, "devloopd")
	home := filepath.Join(tmp, "home")

	repoRoot, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	b1 := exec.Command("go", "build", "-o", devloopBin, "./cmd/devloop")
	b1.Dir = repoRoot
	if out, err := b1.CombinedOutput(); err != nil {
		t.Fatalf("build devloop: %v\n%s", err, out)
	}
	b2 := exec.Command("go", "build", "-o", devloopdBin, "./cmd/devloopd")
	b2.Dir = repoRoot
	if out, err := b2.CombinedOutput(); err != nil {
		t.Fatalf("build devloopd: %v\n%s", err, out)
	}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	listenAddr := ln.Addr().String()
	_ = ln.Close()

	runCLI := func(args ...string) map[string]any {
		t.Helper()
		cmd := exec.Command(devloopBin, args...)
		cmd.Dir = repoRoot
		cmd.Env = append(os.Environ(),
			"DEVLOOP_HOME="+home,
			"DEVLOOP_DAEMON_DRIVER=pid",
			"DEVLOOP_UI_ALLOWLIST=operator@example.org",
		)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("devloop %v failed: %v\n%s", args, err, out)
		}
		var m map[string]any
		if err := json.Unmarshal(out, &m); err != nil {
			t.Fatalf("devloop %v non-JSON output: %v\n%s", args, err, out)
		}
		return m
	}

	// Ensure cleanup even if assertions fail.
	defer func() {
		cmd := exec.Command(devloopBin, "daemon", "stop")
		cmd.Env = append(os.Environ(), "DEVLOOP_HOME="+home, "DEVLOOP_DAEMON_DRIVER=pid")
		_ = cmd.Run()
	}()

	started := runCLI("daemon", "start", "--ui-only", "--listen", listenAddr, "--auth", "dev-otp", "--devloopd", devloopdBin)
	if started["running"] != true || started["ui_healthy"] != true {
		t.Fatalf("expected running & ui_healthy, got: %+v", started)
	}

	// Persist listen addr in runtime.json so `daemon status` probes the same port.
	cfg, _ := loadRuntimeConfig(home)
	cfg.UI.Listen = listenAddr
	_ = saveRuntimeConfig(home, cfg)

	status := runCLI("daemon", "status")
	if status["running"] != true || status["ui_healthy"] != true {
		t.Fatalf("unexpected daemon status: %+v", status)
	}

	logs := runCLI("daemon", "logs", "--lines", "20")
	lines, _ := logs["lines"].([]any)
	if len(lines) == 0 {
		t.Fatalf("expected non-empty daemon logs, got: %+v", logs)
	}

	stopped := runCLI("daemon", "stop")
	if stopped["stopped"] != true {
		t.Fatalf("unexpected stop output: %+v", stopped)
	}

	after := runCLI("daemon", "status")
	if after["running"] != false {
		t.Fatalf("expected running=false after stop, got: %+v", after)
	}
}

func TestEnrollSavesCredentialsAndEnablesSyncPlan(t *testing.T) {
	home := t.TempDir()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/v1/devices/enroll" {
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			if body["token"] != "dlv_enr_valid" {
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = w.Write([]byte(`{"error":"invalid token"}`))
				return
			}
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok":           true,
				"device_id":    "dev_abc123",
				"device_token": "dlv_dev_secret_xyz",
				"org_id":       "org-acme",
				"name":         body["name"],
			})
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()

	// Invalid token rejected
	if _, err := runEnroll([]string{"--home", home, "--server", srv.URL, "--token", "bad", "--no-daemon"}); err == nil {
		t.Fatal("expected enrollment rejection for invalid token")
	}

	// Valid enrollment saves device.json (0600)
	resAny, err := runEnroll([]string{"--home", home, "--server", srv.URL, "--token", "dlv_enr_valid", "--name", "Studio-Mac", "--no-daemon"})
	if err != nil {
		t.Fatalf("runEnroll failed: %v", err)
	}
	res := resAny.(map[string]any)
	if res["device_id"] != "dev_abc123" || res["name"] != "Studio-Mac" {
		t.Fatalf("unexpected enroll result: %+v", res)
	}
	creds, ok := loadDeviceCreds(home)
	if !ok || creds.DeviceID != "dev_abc123" || creds.DeviceToken != "dlv_dev_secret_xyz" {
		t.Fatalf("unexpected saved creds: %+v (ok=%v)", creds, ok)
	}

	// Start plan automatically includes `sync` child when device.json exists (even without worker.json)
	fakeBin := filepath.Join(home, "devloopd")
	if runtime.GOOS == "windows" {
		fakeBin += ".exe"
	}
	_ = os.WriteFile(fakeBin, []byte("#!/bin/sh\n"), 0755)
	opts, _, _ := parseStartOptions([]string{"--home", home, "--devloopd", fakeBin})
	plan, err := buildStartPlan(opts)
	if err != nil {
		t.Fatalf("buildStartPlan after enroll failed: %v", err)
	}
	if !plan.RunSync || plan.RunDisp {
		t.Fatalf("expected RunSync=true RunDisp=false without worker.json, got %+v", plan)
	}
}
