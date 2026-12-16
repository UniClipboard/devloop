package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

const enrollHelp = `Usage: devloop enroll --server URL --token TOKEN [options]

Enroll this machine with DevLoop Cloud using a one-time token generated in the Web UI.
Saves per-device credentials to DEVLOOP_HOME/device.json (0600), performs an initial
cloud sync, and starts/restarts the background daemon unless --no-daemon is set.

Options:
  --server URL       Cloud sync endpoint (e.g. https://devloop-sync.<subdomain>.workers.dev)
  --token TOKEN      One-time enrollment token from Web UI "添加设备"
  --name NAME        Friendly device name (defaults to hostname)
  --home DIR         Override DevLoop data directory
  --devloopd PATH    Explicit path to devloopd binary
  --no-daemon        Save credentials and run one initial sync without starting daemon`

type deviceCreds struct {
	Server      string `json:"server"`
	DeviceID    string `json:"device_id"`
	DeviceToken string `json:"device_token"`
	OrgID       string `json:"org_id,omitempty"`
	Name        string `json:"name,omitempty"`
}

func deviceCredsPath(home string) string {
	return filepath.Join(home, "device.json")
}

func loadDeviceCreds(home string) (deviceCreds, bool) {
	raw, err := os.ReadFile(deviceCredsPath(home))
	if err != nil {
		return deviceCreds{}, false
	}
	var c deviceCreds
	if json.Unmarshal(raw, &c) != nil || c.Server == "" || c.DeviceToken == "" {
		return deviceCreds{}, false
	}
	return c, true
}

func validateSyncServerURL(raw string) (string, error) {
	s := strings.TrimRight(strings.TrimSpace(raw), "/")
	u, err := url.Parse(s)
	if err != nil || u.Hostname() == "" || u.User != nil {
		return "", errors.New("invalid --server URL")
	}
	if u.Scheme == "https" {
		return s, nil
	}
	if u.Scheme == "http" && isLoopbackAddr(u.Host) {
		return s, nil
	}
	return "", errors.New("--server must use https:// (or loopback http://127.0.0.1 for local tests)")
}

func runEnroll(args []string) (any, error) {
	var (
		serverRaw    string
		token        string
		deviceName   string
		homeOverride string
		devloopdPath string
		noDaemon     bool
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
			return enrollHelp, nil
		case "--server":
			serverRaw, err = nextVal(arg)
		case "--token":
			token, err = nextVal(arg)
		case "--name":
			deviceName, err = nextVal(arg)
		case "--home":
			homeOverride, err = nextVal(arg)
		case "--devloopd":
			devloopdPath, err = nextVal(arg)
		case "--no-daemon":
			noDaemon = true
		default:
			return nil, fmt.Errorf("unknown enroll option %q, see devloop enroll --help", arg)
		}
		if err != nil {
			return nil, err
		}
	}

	if serverRaw == "" || token == "" {
		return nil, errors.New("devloop enroll requires --server and --token (see devloop enroll --help)")
	}
	serverURL, err := validateSyncServerURL(serverRaw)
	if err != nil {
		return nil, err
	}

	home, err := resolveHomeDir(homeOverride)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(home, 0700); err != nil {
		return nil, err
	}

	hostname, _ := os.Hostname()
	if deviceName == "" {
		deviceName = hostname
	}
	cfg, _ := loadRuntimeConfig(home)

	reqBody, _ := json.Marshal(map[string]any{
		"token":        strings.TrimSpace(token),
		"name":         strings.TrimSpace(deviceName),
		"hostname":     hostname,
		"os":           runtime.GOOS,
		"arch":         runtime.GOARCH,
		"max_parallel": cfg.Dispatch.MaxParallel,
	})

	hc := &http.Client{Timeout: 15 * time.Second}
	resp, err := hc.Post(serverURL+"/v1/devices/enroll", "application/json", bytes.NewReader(reqBody))
	if err != nil {
		return nil, fmt.Errorf("failed to contact sync server: %w", err)
	}
	defer resp.Body.Close()

	respBytes, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	var enrollResp struct {
		OK          bool   `json:"ok"`
		DeviceID    string `json:"device_id"`
		DeviceToken string `json:"device_token"`
		OrgID       string `json:"org_id"`
		Name        string `json:"name"`
		Error       string `json:"error"`
	}
	_ = json.Unmarshal(respBytes, &enrollResp)
	if resp.StatusCode < 200 || resp.StatusCode >= 300 || !enrollResp.OK || enrollResp.DeviceToken == "" {
		msg := enrollResp.Error
		if msg == "" {
			msg = fmt.Sprintf("HTTP %d", resp.StatusCode)
		}
		return nil, fmt.Errorf("device enrollment rejected: %s", msg)
	}

	creds := deviceCreds{
		Server:      serverURL,
		DeviceID:    enrollResp.DeviceID,
		DeviceToken: enrollResp.DeviceToken,
		OrgID:       enrollResp.OrgID,
		Name:        enrollResp.Name,
	}
	rawCreds, _ := json.MarshalIndent(creds, "", "  ")
	rawCreds = append(rawCreds, '\n')
	credsPath := deviceCredsPath(home)
	tmp := credsPath + ".tmp"
	if err := os.WriteFile(tmp, rawCreds, 0600); err != nil {
		return nil, err
	}
	if err := os.Rename(tmp, credsPath); err != nil {
		return nil, err
	}

	// Perform an immediate one-shot sync so tasks & online state appear in Web UI right away.
	initialSynced := false
	if bin, err := resolveDevloopdBinary(devloopdPath, home); err == nil {
		syncArgs := []string{"-device", credsPath, "-state", "intake.sqlite", "-report", "status.json", "-once"}
		if fileExists(filepath.Join(home, "worker.json")) {
			syncArgs = append([]string{"-config", "worker.json"}, syncArgs...)
		}
		syncArgs = append(syncArgs, "sync")
		cmd := exec.Command(bin, syncArgs...)
		cmd.Dir = home
		if out, err := cmd.CombinedOutput(); err == nil {
			initialSynced = true
		} else {
			fmt.Fprintf(os.Stderr, "[enroll] initial sync warning: %v (%s)\n", err, strings.TrimSpace(string(out)))
		}
	}

	daemonStarted := false
	if !noDaemon {
		var dArgs []string
		if homeOverride != "" {
			dArgs = append(dArgs, "--home", home)
		}
		if devloopdPath != "" {
			dArgs = append(dArgs, "--devloopd", devloopdPath)
		}
		if _, err := runDaemon(append([]string{"restart"}, dArgs...)); err == nil {
			daemonStarted = true
		} else {
			fmt.Fprintf(os.Stderr, "[enroll] daemon restart skipped: %v\n", err)
		}
	}

	return map[string]any{
		"ok":             true,
		"device_id":      creds.DeviceID,
		"name":           creds.Name,
		"server":         creds.Server,
		"home":           home,
		"credentials":    credsPath,
		"initial_synced": initialSynced,
		"daemon_started": daemonStarted,
	}, nil
}
