package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

const (
	defaultListenAddr   = "127.0.0.1:8787"
	defaultPagesProject = "devloop-web"
	defaultTunnelName   = "devloop-api"
	defaultPollInterval = "15s"
	defaultMaxParallel  = 4
	launchdLabel        = "app.uniclipboard.devloop"
	legacyUILabel       = "app.uniclipboard.devloop-ui"
)

// AuthRuntimeConfig describes the operator UI auth provider.
// Defaults to "local" (loopback-only, no Cloudflare required).
// Optional "cloudflare" enables Zero Trust Access + optional Tunnel;
// "oauth" is reserved for a future release.
type AuthRuntimeConfig struct {
	Provider     string   `json:"provider"` // "local" | "cloudflare" | "oauth" | ""
	TeamURL      string   `json:"team_url,omitempty"`
	Aud          string   `json:"aud,omitempty"`
	Allowlist    []string `json:"allowlist,omitempty"`
	PagesProject string   `json:"pages_project,omitempty"`
}

// TunnelRuntimeConfig controls optional Cloudflare Tunnel exposure.
type TunnelRuntimeConfig struct {
	Enabled    bool   `json:"enabled"`
	Mode       string `json:"mode,omitempty"` // "named" | "quick"
	Name       string `json:"name,omitempty"`
	Hostname   string `json:"hostname,omitempty"`
	ConfigPath string `json:"config_path,omitempty"`
}

// UIRuntimeConfig controls the embedded local UI/API endpoint.
type UIRuntimeConfig struct {
	Enabled   bool   `json:"enabled"`
	Listen    string `json:"listen,omitempty"`
	StaticDir string `json:"static_dir,omitempty"`
}

// DispatchRuntimeConfig controls the local GitHub intake dispatcher.
type DispatchRuntimeConfig struct {
	Enabled     bool   `json:"enabled"`
	Poll        string `json:"poll,omitempty"`
	MaxParallel int    `json:"max_parallel,omitempty"`
}

// RuntimeConfig is persisted in <DEVLOOP_HOME>/runtime.json (0600).
type RuntimeConfig struct {
	Auth     AuthRuntimeConfig     `json:"auth"`
	Tunnel   TunnelRuntimeConfig   `json:"tunnel"`
	UI       UIRuntimeConfig       `json:"ui"`
	Dispatch DispatchRuntimeConfig `json:"dispatch"`
}

func defaultRuntimeConfig() RuntimeConfig {
	return RuntimeConfig{
		Auth: AuthRuntimeConfig{
			Provider: "local",
		},
		Tunnel: TunnelRuntimeConfig{
			Enabled: false,
			Mode:    "named",
			Name:    defaultTunnelName,
		},
		UI: UIRuntimeConfig{
			Enabled: true,
			Listen:  defaultListenAddr,
		},
		Dispatch: DispatchRuntimeConfig{
			Enabled:     true,
			Poll:        defaultPollInterval,
			MaxParallel: defaultMaxParallel,
		},
	}
}

func resolveHomeDir(override string) (string, error) {
	if s := strings.TrimSpace(override); s != "" {
		return filepath.Abs(s)
	}
	if env := strings.TrimSpace(os.Getenv("DEVLOOP_HOME")); env != "" {
		return filepath.Abs(env)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("cannot resolve user home directory: %w", err)
	}
	switch runtime.GOOS {
	case "darwin":
		return filepath.Join(home, "Library", "Application Support", "DevLoop"), nil
	case "windows":
		if appData := strings.TrimSpace(os.Getenv("APPDATA")); appData != "" {
			return filepath.Join(appData, "DevLoop"), nil
		}
		return filepath.Join(home, "AppData", "Roaming", "DevLoop"), nil
	default:
		if xdg := strings.TrimSpace(os.Getenv("XDG_DATA_HOME")); xdg != "" {
			return filepath.Join(xdg, "devloop"), nil
		}
		return filepath.Join(home, ".local", "share", "devloop"), nil
	}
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
	if cfg.UI.Listen == "" {
		cfg.UI.Listen = defaultListenAddr
	}
	if cfg.Dispatch.Poll == "" {
		cfg.Dispatch.Poll = defaultPollInterval
	}
	if cfg.Dispatch.MaxParallel <= 0 {
		cfg.Dispatch.MaxParallel = defaultMaxParallel
	}
	if cfg.Auth.Provider == "" {
		cfg.Auth.Provider = "local"
	}
	if cfg.Auth.Provider == "cloudflare" && cfg.Auth.PagesProject == "" {
		cfg.Auth.PagesProject = defaultPagesProject
	}
	if cfg.Tunnel.Name == "" {
		cfg.Tunnel.Name = defaultTunnelName
	}
	if cfg.Tunnel.Mode == "" {
		cfg.Tunnel.Mode = "named"
	}
	return cfg, nil
}

func saveRuntimeConfig(home string, cfg RuntimeConfig) error {
	if err := os.MkdirAll(home, 0700); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	path := runtimeConfigPath(home)
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func normalizeTeamURL(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", nil
	}
	if !strings.Contains(s, "://") {
		s = "https://" + s
	}
	u, err := url.Parse(s)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil {
		return "", errors.New("team-url must be a valid https:// Cloudflare Access team URL")
	}
	// Strip accidental /cdn-cgi/access/certs suffix or trailing paths.
	return "https://" + u.Host, nil
}

func normalizeAllowlist(raw string) []string {
	var out []string
	seen := map[string]bool{}
	for _, part := range strings.Split(raw, ",") {
		e := strings.ToLower(strings.TrimSpace(part))
		if e != "" && !seen[e] {
			seen[e] = true
			out = append(out, e)
		}
	}
	return out
}

func isLoopbackAddr(addr string) bool {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return false
	}
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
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

func cloudflaredCertPath() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".cloudflared", "cert.pem")
}

func fileExists(path string) bool {
	if path == "" {
		return false
	}
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}

func (c RuntimeConfig) hasCFAccessConfig() bool {
	team := firstNonEmpty(c.Auth.TeamURL, os.Getenv("DEVLOOP_CF_TEAM_URL"), os.Getenv("CF_ACCESS_TEAM_URL"))
	aud := firstNonEmpty(c.Auth.Aud, os.Getenv("DEVLOOP_CF_AUD"), os.Getenv("CF_ACCESS_AUD"))
	allow := len(c.Auth.Allowlist) > 0 || strings.TrimSpace(os.Getenv("DEVLOOP_UI_ALLOWLIST")) != ""
	return team != "" && aud != "" && allow
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return ""
}
