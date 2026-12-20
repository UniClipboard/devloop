package main

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/UniClipboard/devloop/internal/workflow"
)

const daemonHelp = `Usage: devloop daemon COMMAND [options]

Manage DevLoop as a background service (launchd on macOS, PID daemon elsewhere).

Commands:
  start [start options...]   Install/update and start DevLoop in the background
  stop [--home DIR]          Stop the background service
  restart [start options...] Restart the background service
  status [--home DIR]        Show daemon running status, PID and UI health
  logs [--home DIR] [--lines N]
                             Print recent daemon logs`

func runDaemon(args []string) (any, error) {
	if len(args) == 0 || args[0] == "--help" || args[0] == "-h" {
		return daemonHelp, nil
	}
	sub, rest := args[0], args[1:]
	switch sub {
	case "start":
		return daemonStart(rest)
	case "stop":
		return daemonStop(rest)
	case "restart":
		_, _ = daemonStop(extractHomeFlag(rest))
		return daemonStart(rest)
	case "status":
		return daemonStatus(rest)
	case "logs":
		return daemonLogs(rest)
	default:
		return nil, fmt.Errorf("unknown daemon subcommand %q, see devloop daemon --help", sub)
	}
}

func extractHomeFlag(args []string) []string {
	for i := 0; i < len(args)-1; i++ {
		if args[i] == "--home" {
			return []string{"--home", args[i+1]}
		}
	}
	return nil
}

func useLaunchdDriver() bool {
	override := strings.ToLower(strings.TrimSpace(os.Getenv("DEVLOOP_DAEMON_DRIVER")))
	if override == "pid" {
		return false
	}
	if override == "launchd" {
		return runtime.GOOS == "darwin"
	}
	return runtime.GOOS == "darwin"
}

func launchAgentPath(label string) (string, error) {
	uHome, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(uHome, "Library", "LaunchAgents", label+".plist"), nil
}

func daemonLogPath(home string) string {
	return filepath.Join(home, "daemon.log")
}

func daemonPIDPath(home string) string {
	return filepath.Join(home, "devloop.pid")
}

func readPIDFile(path string) int {
	raw, err := os.ReadFile(path)
	if err != nil {
		return 0
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(raw)))
	if err != nil || pid <= 0 {
		return 0
	}
	return pid
}

func daemonStart(args []string) (any, error) {
	opts, showHelp, err := parseStartOptions(args)
	if err != nil {
		return nil, err
	}
	if showHelp {
		return daemonHelp, nil
	}
	// Validate plan before detaching or editing launchd plist.
	plan, err := buildStartPlan(opts)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(plan.Home, 0700); err != nil {
		return nil, err
	}

	selfBin, err := os.Executable()
	if err != nil {
		return nil, fmt.Errorf("cannot locate devloop executable: %w", err)
	}
	selfBin, _ = filepath.Abs(selfBin)

	opts.Home = plan.Home
	startArgs := append([]string{"start"}, opts.toArgs()...)

	if useLaunchdDriver() {
		return daemonStartLaunchd(selfBin, startArgs, plan)
	}
	return daemonStartPID(selfBin, startArgs, plan)
}

func daemonStartPID(selfBin string, startArgs []string, plan startPlan) (any, error) {
	pidPath := daemonPIDPath(plan.Home)
	if existing := readPIDFile(pidPath); signalProcessAlive(existing) {
		_ = stopProcessByPID(existing)
	}

	logPath := daemonLogPath(plan.Home)
	logFile, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
	if err != nil {
		return nil, err
	}
	defer logFile.Close()

	cmd := exec.Command(selfBin, startArgs...)
	cmd.Dir = plan.Home
	if key := workflow.StatePublicKey(); key != "" {
		cmd.Env = append(os.Environ(), "DEVLOOP_STATE_PUBLIC_KEY="+key)
	}
	cmd.Stdout = logFile
	cmd.Stderr = logFile
	configureDetachedProcess(cmd)

	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("failed to start background daemon: %w", err)
	}
	pid := cmd.Process.Pid
	_ = os.WriteFile(pidPath, []byte(strconv.Itoa(pid)+"\n"), 0600)
	_ = cmd.Process.Release()

	uiHealthy := waitUIHealth(plan.Listen, plan.RunUI, 5*time.Second)
	return map[string]any{
		"ok":             true,
		"driver":         "pid",
		"running":        signalProcessAlive(pid),
		"pid":            pid,
		"home":           plan.Home,
		"ui_listen":      plan.Listen,
		"ui_healthy":     uiHealthy,
		"tunnel_enabled": plan.RunTunnel,
		"log_path":       logPath,
	}, nil
}

func daemonStartLaunchd(selfBin string, startArgs []string, plan startPlan) (any, error) {
	plistPath, err := launchAgentPath(launchdLabel)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(plistPath), 0700); err != nil {
		return nil, err
	}

	// Preserve critical env vars (e.g. DEVLOOP_GITHUB, DEVLOOP_CONSUMER, HTTP_PROXY, LODY_*) from an existing plist.
	envMap := readExistingPlistEnv(plistPath)
	delete(envMap, "DEVLOOP_STATE_PRIVATE_KEY")
	if key := workflow.StatePublicKey(); key != "" {
		envMap["DEVLOOP_STATE_PUBLIC_KEY"] = key
	}
	if uHome, err := os.UserHomeDir(); err == nil && envMap["HOME"] == "" {
		envMap["HOME"] = uHome
	}
	if envMap["PATH"] == "" {
		envMap["PATH"] = os.Getenv("PATH")
	}
	for _, key := range []string{"DEVLOOP_GITHUB", "DEVLOOP_CONSUMER", "HTTP_PROXY", "HTTPS_PROXY", "NO_PROXY"} {
		if v := strings.TrimSpace(os.Getenv(key)); v != "" {
			envMap[key] = v
		}
	}

	logPath := daemonLogPath(plan.Home)
	programArgs := append([]string{selfBin}, startArgs...)
	plistBytes := renderLaunchdPlist(launchdLabel, programArgs, plan.Home, logPath, envMap)
	if err := os.WriteFile(plistPath, plistBytes, 0600); err != nil {
		return nil, err
	}

	uid := strconv.Itoa(os.Getuid())
	// Clean up obsolete standalone devloop-ui plist if present so one unified service runs.
	if legacyPath, err := launchAgentPath(legacyUILabel); err == nil && fileExists(legacyPath) {
		_ = exec.Command("launchctl", "bootout", "gui/"+uid+"/"+legacyUILabel).Run()
		_ = os.Remove(legacyPath)
	}

	_ = exec.Command("launchctl", "bootout", "gui/"+uid+"/"+launchdLabel).Run()
	out, err := exec.Command("launchctl", "bootstrap", "gui/"+uid, plistPath).CombinedOutput()
	if err != nil {
		return nil, fmt.Errorf("launchctl bootstrap failed: %w (%s)", err, strings.TrimSpace(string(out)))
	}

	uiHealthy := waitUIHealth(plan.Listen, plan.RunUI, 5*time.Second)
	pid := readPIDFile(daemonPIDPath(plan.Home))
	return map[string]any{
		"ok":             true,
		"driver":         "launchd",
		"label":          launchdLabel,
		"plist":          plistPath,
		"running":        pid > 0 && signalProcessAlive(pid),
		"pid":            pid,
		"home":           plan.Home,
		"ui_listen":      plan.Listen,
		"ui_healthy":     uiHealthy,
		"tunnel_enabled": plan.RunTunnel,
		"log_path":       logPath,
	}, nil
}

func daemonStop(args []string) (any, error) {
	homeOverride, showHelp, err := parseHomeOnly(args)
	if err != nil {
		return nil, err
	}
	if showHelp {
		return daemonHelp, nil
	}
	home, err := resolveHomeDir(homeOverride)
	if err != nil {
		return nil, err
	}

	if useLaunchdDriver() {
		uid := strconv.Itoa(os.Getuid())
		_ = exec.Command("launchctl", "bootout", "gui/"+uid+"/"+launchdLabel).Run()
		_ = exec.Command("launchctl", "bootout", "gui/"+uid+"/"+legacyUILabel).Run()
	}

	pidPath := daemonPIDPath(home)
	pid := readPIDFile(pidPath)
	if pid > 0 {
		_ = stopProcessByPID(pid)
		_ = os.Remove(pidPath)
	}

	return map[string]any{
		"ok":      true,
		"stopped": true,
		"home":    home,
		"pid":     pid,
	}, nil
}

func daemonStatus(args []string) (any, error) {
	homeOverride, showHelp, err := parseHomeOnly(args)
	if err != nil {
		return nil, err
	}
	if showHelp {
		return daemonHelp, nil
	}
	home, err := resolveHomeDir(homeOverride)
	if err != nil {
		return nil, err
	}
	cfg, err := loadRuntimeConfig(home)
	if err != nil {
		return nil, err
	}

	pid := readPIDFile(daemonPIDPath(home))
	running := signalProcessAlive(pid)
	driver := "pid"
	if useLaunchdDriver() {
		driver = "launchd"
	}

	creds, enrolled := loadDeviceCreds(home)
	return map[string]any{
		"ok":             true,
		"driver":         driver,
		"running":        running,
		"pid":            pid,
		"home":           home,
		"auth_provider":  cfg.Auth.Provider,
		"cloud_enrolled": enrolled,
		"device_id":      creds.DeviceID,
		"sync_server":    creds.Server,
		"ui_listen":      cfg.UI.Listen,
		"ui_healthy":     probeUIHealth(cfg.UI.Listen),
		"tunnel_enabled": cfg.Tunnel.Enabled,
		"tunnel_mode":    cfg.Tunnel.Mode,
		"log_path":       daemonLogPath(home),
	}, nil
}

func daemonLogs(args []string) (any, error) {
	homeOverride := ""
	lines := 50
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--help", "-h":
			return daemonHelp, nil
		case "--home":
			if i+1 >= len(args) {
				return nil, errors.New("missing value for --home")
			}
			i++
			homeOverride = args[i]
		case "--lines", "-n":
			if i+1 >= len(args) {
				return nil, errors.New("missing value for --lines")
			}
			i++
			n, err := strconv.Atoi(args[i])
			if err != nil || n <= 0 {
				return nil, errors.New("lines must be a positive integer")
			}
			lines = n
		default:
			return nil, fmt.Errorf("unknown daemon logs option %q", args[i])
		}
	}
	home, err := resolveHomeDir(homeOverride)
	if err != nil {
		return nil, err
	}
	logPath := daemonLogPath(home)
	raw, err := os.ReadFile(logPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return map[string]any{"ok": true, "log_path": logPath, "lines": []string{}}, nil
		}
		return nil, err
	}
	all := strings.Split(strings.TrimRight(string(raw), "\n"), "\n")
	if len(all) > lines {
		all = all[len(all)-lines:]
	}
	return map[string]any{"ok": true, "log_path": logPath, "lines": all}, nil
}

func parseHomeOnly(args []string) (string, bool, error) {
	homeOverride := ""
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--help", "-h":
			return "", true, nil
		case "--home":
			if i+1 >= len(args) {
				return "", false, errors.New("missing value for --home")
			}
			i++
			homeOverride = args[i]
		default:
			return "", false, fmt.Errorf("unknown option %q", args[i])
		}
	}
	return homeOverride, false, nil
}

func probeUIHealth(listenAddr string) bool {
	if listenAddr == "" {
		return false
	}
	hc := &http.Client{Timeout: 800 * time.Millisecond}
	resp, err := hc.Get("http://" + listenAddr + "/api/v1/health")
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	return resp.StatusCode == http.StatusOK
}

func waitUIHealth(listenAddr string, runUI bool, timeout time.Duration) bool {
	if !runUI {
		return false
	}
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if probeUIHealth(listenAddr) {
			return true
		}
		time.Sleep(150 * time.Millisecond)
	}
	return false
}

// readExistingPlistEnv parses <key>EnvironmentVariables</key><dict>...</dict> from an existing macOS plist
// so upgrading to the unified devloop daemon preserves operator credentials and proxy settings.
func readExistingPlistEnv(path string) map[string]string {
	out := map[string]string{}
	raw, err := os.ReadFile(path)
	if err != nil {
		return out
	}
	dec := xml.NewDecoder(bytes.NewReader(raw))
	inEnv := false
	envDepth := 0
	lastKey := ""
	var pendingEnvKey bool
	for {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		switch t := tok.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "key":
				var k string
				if dec.DecodeElement(&k, &t) == nil {
					if !inEnv && k == "EnvironmentVariables" {
						pendingEnvKey = true
					} else if inEnv && envDepth == 1 {
						lastKey = k
					}
				}
			case "dict":
				if pendingEnvKey {
					inEnv = true
					envDepth = 1
					pendingEnvKey = false
				} else if inEnv {
					envDepth++
				}
			case "string":
				if inEnv && envDepth == 1 && lastKey != "" {
					var v string
					if dec.DecodeElement(&v, &t) == nil {
						out[lastKey] = v
					}
					lastKey = ""
				}
			default:
				if pendingEnvKey {
					pendingEnvKey = false
				}
			}
		case xml.EndElement:
			if t.Name.Local == "dict" && inEnv {
				envDepth--
				if envDepth <= 0 {
					inEnv = false
				}
			}
		}
	}
	return out
}

func xmlEscape(s string) string {
	var b bytes.Buffer
	_ = xml.EscapeText(&b, []byte(s))
	return b.String()
}

func renderLaunchdPlist(label string, programArgs []string, workDir, logPath string, env map[string]string) []byte {
	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="UTF-8"?>` + "\n")
	b.WriteString(`<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">` + "\n")
	b.WriteString("<plist version=\"1.0\">\n<dict>\n")
	b.WriteString("\t<key>Label</key>\n\t<string>" + xmlEscape(label) + "</string>\n")
	b.WriteString("\t<key>ProgramArguments</key>\n\t<array>\n")
	for _, a := range programArgs {
		b.WriteString("\t\t<string>" + xmlEscape(a) + "</string>\n")
	}
	b.WriteString("\t</array>\n")
	b.WriteString("\t<key>WorkingDirectory</key>\n\t<string>" + xmlEscape(workDir) + "</string>\n")
	if len(env) > 0 {
		keys := make([]string, 0, len(env))
		for k := range env {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		b.WriteString("\t<key>EnvironmentVariables</key>\n\t<dict>\n")
		for _, k := range keys {
			b.WriteString("\t\t<key>" + xmlEscape(k) + "</key>\n")
			b.WriteString("\t\t<string>" + xmlEscape(env[k]) + "</string>\n")
		}
		b.WriteString("\t</dict>\n")
	}
	b.WriteString("\t<key>RunAtLoad</key>\n\t<true/>\n")
	b.WriteString("\t<key>KeepAlive</key>\n\t<true/>\n")
	b.WriteString("\t<key>ThrottleInterval</key>\n\t<integer>15</integer>\n")
	b.WriteString("\t<key>StandardOutPath</key>\n\t<string>" + xmlEscape(logPath) + "</string>\n")
	b.WriteString("\t<key>StandardErrorPath</key>\n\t<string>" + xmlEscape(logPath) + "</string>\n")
	b.WriteString("</dict>\n</plist>\n")
	return []byte(b.String())
}
