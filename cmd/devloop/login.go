package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

const loginHelp = `Usage: devloop login [options]

Optional: configure remote UI authentication in DEVLOOP_HOME/runtime.json.
Local GitHub-bus workflows, dispatch and loopback UI work without running login.
Use --provider local to reset to loopback-only mode without Cloudflare.
Use --provider cloudflare for optional Cloudflare Zero Trust Access + Tunnel.

Options:
  --home DIR                Override DevLoop data directory
  --provider NAME           Auth provider: cloudflare | local (oauth reserved)
  --team-url URL            Cloudflare Access Team URL (https://<team>.cloudflareaccess.com)
  --aud TAG                 Cloudflare Access Application Audience (AUD) Tag
  --allowlist EMAILS        Comma-separated allowed operator emails
  --pages-project NAME      Cloudflare Pages project name (default: devloop-web)
  --tunnel-name NAME        Cloudflare Named Tunnel name (default: devloop-api)
  --tunnel-hostname HOST    Fixed public hostname for Named Tunnel
  --tunnel-mode MODE        Tunnel mode: named or quick (default: named)
  --enable-tunnel           Enable Cloudflare Tunnel on start/daemon start
  --disable-tunnel          Disable Cloudflare Tunnel on start/daemon start
  --skip-browser            Save config without launching cloudflared tunnel login
  --reauth                  Re-run cloudflared tunnel login even if cert.pem exists
  --status                  Show saved login status without modifying config`

func runLogin(args []string) (any, error) {
	var (
		homeOverride   string
		provider       string
		teamURL        string
		aud            string
		allowlistRaw   string
		pagesProject   string
		tunnelName     string
		tunnelHostname string
		tunnelMode     string
		enableTunnel   bool
		disableTunnel  bool
		skipBrowser    bool
		reauth         bool
		statusOnly     bool
	)

	for i := 0; i < len(args); i++ {
		arg := args[i]
		nextVal := func(name string) (string, error) {
			if i+1 >= len(args) {
				return "", fmt.Errorf("missing value for %s", name)
			}
			i++
			return args[i], nil
		}
		var err error
		switch arg {
		case "--help", "-h":
			return loginHelp, nil
		case "--home":
			homeOverride, err = nextVal(arg)
		case "--provider":
			provider, err = nextVal(arg)
		case "--team-url":
			teamURL, err = nextVal(arg)
		case "--aud":
			aud, err = nextVal(arg)
		case "--allowlist":
			allowlistRaw, err = nextVal(arg)
		case "--pages-project":
			pagesProject, err = nextVal(arg)
		case "--tunnel-name":
			tunnelName, err = nextVal(arg)
		case "--tunnel-hostname":
			tunnelHostname, err = nextVal(arg)
		case "--tunnel-mode":
			tunnelMode, err = nextVal(arg)
		case "--enable-tunnel":
			enableTunnel = true
		case "--disable-tunnel":
			disableTunnel = true
		case "--skip-browser":
			skipBrowser = true
		case "--reauth":
			reauth = true
		case "--status":
			statusOnly = true
		default:
			return nil, fmt.Errorf("unknown login option %q, see devloop login --help", arg)
		}
		if err != nil {
			return nil, err
		}
	}

	if enableTunnel && disableTunnel {
		return nil, errors.New("cannot combine --enable-tunnel and --disable-tunnel")
	}

	home, err := resolveHomeDir(homeOverride)
	if err != nil {
		return nil, err
	}
	cfg, err := loadRuntimeConfig(home)
	if err != nil {
		return nil, err
	}

	if statusOnly {
		return map[string]any{
			"ok":                    true,
			"home":                  home,
			"config_path":           runtimeConfigPath(home),
			"provider":              cfg.Auth.Provider,
			"team_url":              cfg.Auth.TeamURL,
			"aud_configured":        cfg.Auth.Aud != "",
			"allowlist":             cfg.Auth.Allowlist,
			"pages_project":         cfg.Auth.PagesProject,
			"tunnel_enabled":        cfg.Tunnel.Enabled,
			"tunnel_mode":           cfg.Tunnel.Mode,
			"tunnel_name":           cfg.Tunnel.Name,
			"tunnel_hostname":       cfg.Tunnel.Hostname,
			"cloudflared_logged_in": fileExists(cloudflaredCertPath()),
		}, nil
	}

	if provider == "" {
		if cfg.Auth.Provider != "" && cfg.Auth.Provider != "local" {
			provider = cfg.Auth.Provider
		} else {
			provider = "cloudflare"
		}
	}
	switch strings.ToLower(strings.TrimSpace(provider)) {
	case "local":
		cfg.Auth.Provider = "local"
		cfg.Auth.TeamURL = ""
		cfg.Auth.Aud = ""
		cfg.Auth.PagesProject = ""
		cfg.Tunnel.Enabled = false
		if allowlistRaw != "" {
			list := normalizeAllowlist(allowlistRaw)
			if len(list) == 0 {
				return nil, errors.New("allowlist must contain at least one email address")
			}
			cfg.Auth.Allowlist = list
		}
		if err := saveRuntimeConfig(home, cfg); err != nil {
			return nil, err
		}
		return map[string]any{
			"ok":             true,
			"provider":       cfg.Auth.Provider,
			"home":           home,
			"config_path":    runtimeConfigPath(home),
			"allowlist":      cfg.Auth.Allowlist,
			"tunnel_enabled": false,
		}, nil
	case "cloudflare", "cf":
		cfg.Auth.Provider = "cloudflare"
		if cfg.Auth.PagesProject == "" {
			cfg.Auth.PagesProject = defaultPagesProject
		}
	case "oauth":
		return nil, errors.New("official OAuth provider is not enabled yet; use --provider local or --provider cloudflare")
	default:
		return nil, fmt.Errorf("unsupported auth provider %q (supported: local, cloudflare)", provider)
	}

	if teamURL != "" {
		norm, err := normalizeTeamURL(teamURL)
		if err != nil {
			return nil, err
		}
		cfg.Auth.TeamURL = norm
	}
	if aud != "" {
		cfg.Auth.Aud = strings.TrimSpace(aud)
	}
	if allowlistRaw != "" {
		list := normalizeAllowlist(allowlistRaw)
		if len(list) == 0 {
			return nil, errors.New("allowlist must contain at least one email address")
		}
		cfg.Auth.Allowlist = list
	}
	if pagesProject != "" {
		cfg.Auth.PagesProject = strings.TrimSpace(pagesProject)
	}
	if tunnelName != "" {
		cfg.Tunnel.Name = strings.TrimSpace(tunnelName)
	}
	if tunnelHostname != "" {
		host := strings.TrimSpace(tunnelHostname)
		host = strings.TrimPrefix(host, "https://")
		host = strings.TrimPrefix(host, "http://")
		host = strings.TrimRight(host, "/")
		if host == "" || strings.Contains(host, "/") {
			return nil, errors.New("invalid tunnel hostname")
		}
		cfg.Tunnel.Hostname = host
	}
	if tunnelMode != "" {
		if tunnelMode != "named" && tunnelMode != "quick" {
			return nil, errors.New("tunnel-mode must be named or quick")
		}
		cfg.Tunnel.Mode = tunnelMode
	}
	if enableTunnel {
		cfg.Tunnel.Enabled = true
	}
	if disableTunnel {
		cfg.Tunnel.Enabled = false
	}

	if err := saveRuntimeConfig(home, cfg); err != nil {
		return nil, err
	}

	cfLoggedIn := fileExists(cloudflaredCertPath())
	browserTriggered := false
	if !skipBrowser && (!cfLoggedIn || reauth) {
		cfBin, err := exec.LookPath("cloudflared")
		if err != nil {
			return nil, errors.New("cloudflared is not installed in PATH (install via `brew install cloudflared` or pass --skip-browser to save config only)")
		}
		browserTriggered = true
		fmt.Fprintln(os.Stderr, "[login] Launching Cloudflare tunnel login in your browser...")
		cmd := exec.Command(cfBin, "tunnel", "login")
		cmd.Stdin = os.Stdin
		cmd.Stdout = os.Stderr
		cmd.Stderr = os.Stderr
		if err := cmd.Run(); err != nil {
			return nil, fmt.Errorf("cloudflared tunnel login failed: %w", err)
		}
		cfLoggedIn = fileExists(cloudflaredCertPath())
	}

	// If Named Tunnel hostname is configured and cert.pem exists, write a ready-to-use cloudflared.yml
	if cfg.Tunnel.Mode == "named" && cfg.Tunnel.Hostname != "" && cfLoggedIn {
		cfgFile := filepath.Join(home, "cloudflared.yml")
		if err := writeTunnelConfigIfNeeded(cfgFile, cfg.Tunnel.Name, cfg.Tunnel.Hostname, cfg.UI.Listen); err == nil {
			cfg.Tunnel.ConfigPath = cfgFile
			_ = saveRuntimeConfig(home, cfg)
		}
	}

	return map[string]any{
		"ok":                    true,
		"provider":              cfg.Auth.Provider,
		"home":                  home,
		"config_path":           runtimeConfigPath(home),
		"team_url":              cfg.Auth.TeamURL,
		"aud_configured":        cfg.Auth.Aud != "",
		"allowlist":             cfg.Auth.Allowlist,
		"tunnel_enabled":        cfg.Tunnel.Enabled,
		"tunnel_mode":           cfg.Tunnel.Mode,
		"tunnel_name":           cfg.Tunnel.Name,
		"tunnel_hostname":       cfg.Tunnel.Hostname,
		"cloudflared_logged_in": cfLoggedIn,
		"browser_triggered":     browserTriggered,
	}, nil
}

func writeTunnelConfigIfNeeded(path, tunnelName, hostname, listenAddr string) error {
	if listenAddr == "" {
		listenAddr = defaultListenAddr
	}
	content := fmt.Sprintf("tunnel: %s\ningress:\n  - hostname: %s\n    service: http://%s\n  - service: http_status:404\n",
		tunnelName, hostname, listenAddr)
	return os.WriteFile(path, []byte(content), 0600)
}
