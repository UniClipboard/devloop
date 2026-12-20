package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	"github.com/UniClipboard/devloop/internal/workflow"
)

const startHelp = `Usage: devloop start [options]

Run DevLoop in the foreground (dispatcher + local UI/API in one supervisor).
Press Ctrl+C to gracefully stop all managed processes.
For background execution, use: devloop daemon start [options]

Options:
  --home DIR            Override DevLoop data directory
  --listen ADDR         Local UI/API listen address (default: 127.0.0.1:8787)
  --static DIR          Optional built web/dist directory to serve locally
  --ui-only             Run only the UI/API server (skip dispatch loop)
  --no-ui               Run only the dispatch loop (skip UI/API server)
  --no-sync             Disable automatic cloud sync even when device.json exists
  --tunnel              Enable Cloudflare Tunnel for this run
  --no-tunnel           Disable Cloudflare Tunnel for this run
  --tunnel-mode MODE    Tunnel mode: named or quick
  --poll DURATION       Dispatch poll interval (default: 15s)
  --max-parallel N      Maximum concurrent issues (default: 4)
  --auth MODE           UI auth mode: auto | cf-access | dev-otp (default: auto)
  --devloopd PATH       Explicit path to devloopd binary`

type startOptions struct {
	Home        string
	Listen      string
	StaticDir   string
	UIOnly      bool
	NoUI        bool
	NoSync      bool
	TunnelOn    bool
	TunnelOff   bool
	TunnelMode  string
	Poll        string
	MaxParallel int
	AuthMode    string
	Devloopd    string
}

type childSpec struct {
	Name string
	Bin  string
	Args []string
	Dir  string
	Env  []string
}

type startPlan struct {
	Home       string
	Config     RuntimeConfig
	Listen     string
	AuthMode   string
	RunUI      bool
	RunDisp    bool
	RunSync    bool
	RunTunnel  bool
	TunnelMode string
	Children   []childSpec
}

func parseStartOptions(args []string) (startOptions, bool, error) {
	var opts startOptions
	opts.AuthMode = "auto"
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
			return opts, true, nil
		case "--home":
			opts.Home, err = nextVal(arg)
		case "--listen":
			opts.Listen, err = nextVal(arg)
		case "--static":
			opts.StaticDir, err = nextVal(arg)
		case "--ui-only":
			opts.UIOnly = true
		case "--no-ui":
			opts.NoUI = true
		case "--no-sync":
			opts.NoSync = true
		case "--tunnel":
			opts.TunnelOn = true
		case "--no-tunnel":
			opts.TunnelOff = true
		case "--tunnel-mode":
			opts.TunnelMode, err = nextVal(arg)
		case "--poll":
			opts.Poll, err = nextVal(arg)
		case "--max-parallel":
			var raw string
			raw, err = nextVal(arg)
			if err == nil {
				opts.MaxParallel, err = strconv.Atoi(raw)
				if err != nil || opts.MaxParallel <= 0 {
					return opts, false, errors.New("max-parallel must be a positive integer")
				}
			}
		case "--auth":
			opts.AuthMode, err = nextVal(arg)
		case "--devloopd":
			opts.Devloopd, err = nextVal(arg)
		default:
			return opts, false, fmt.Errorf("unknown start option %q, see devloop start --help", arg)
		}
		if err != nil {
			return opts, false, err
		}
	}
	return opts, false, nil
}

func (o startOptions) toArgs() []string {
	var out []string
	if o.Home != "" {
		out = append(out, "--home", o.Home)
	}
	if o.Listen != "" {
		out = append(out, "--listen", o.Listen)
	}
	if o.StaticDir != "" {
		out = append(out, "--static", o.StaticDir)
	}
	if o.UIOnly {
		out = append(out, "--ui-only")
	}
	if o.NoUI {
		out = append(out, "--no-ui")
	}
	if o.NoSync {
		out = append(out, "--no-sync")
	}
	if o.TunnelOn {
		out = append(out, "--tunnel")
	}
	if o.TunnelOff {
		out = append(out, "--no-tunnel")
	}
	if o.TunnelMode != "" {
		out = append(out, "--tunnel-mode", o.TunnelMode)
	}
	if o.Poll != "" {
		out = append(out, "--poll", o.Poll)
	}
	if o.MaxParallel > 0 {
		out = append(out, "--max-parallel", strconv.Itoa(o.MaxParallel))
	}
	if o.AuthMode != "" && o.AuthMode != "auto" {
		out = append(out, "--auth", o.AuthMode)
	}
	if o.Devloopd != "" {
		out = append(out, "--devloopd", o.Devloopd)
	}
	return out
}

func buildStartPlan(opts startOptions) (startPlan, error) {
	if opts.UIOnly && opts.NoUI {
		return startPlan{}, errors.New("cannot combine --ui-only and --no-ui")
	}
	if opts.TunnelOn && opts.TunnelOff {
		return startPlan{}, errors.New("cannot combine --tunnel and --no-tunnel")
	}

	home, err := resolveHomeDir(opts.Home)
	if err != nil {
		return startPlan{}, err
	}
	cfg, err := loadRuntimeConfig(home)
	if err != nil {
		return startPlan{}, err
	}

	listen := firstNonEmpty(opts.Listen, cfg.UI.Listen, defaultListenAddr)
	staticDir := firstNonEmpty(opts.StaticDir, cfg.UI.StaticDir)
	poll := firstNonEmpty(opts.Poll, cfg.Dispatch.Poll, defaultPollInterval)
	maxParallel := opts.MaxParallel
	if maxParallel <= 0 {
		maxParallel = cfg.Dispatch.MaxParallel
	}
	if maxParallel <= 0 {
		maxParallel = defaultMaxParallel
	}

	runUI := cfg.UI.Enabled
	runDisp := cfg.Dispatch.Enabled
	if opts.UIOnly {
		runUI = true
		runDisp = false
	}
	if opts.NoUI {
		runUI = false
		runDisp = true
	}

	runTunnel := cfg.Tunnel.Enabled
	if opts.TunnelOn {
		runTunnel = true
	}
	if opts.TunnelOff {
		runTunnel = false
	}
	if runTunnel && !runUI {
		return startPlan{}, errors.New("tunnel requires UI/API server (cannot combine --tunnel with --no-ui)")
	}

	tunnelMode := firstNonEmpty(opts.TunnelMode, cfg.Tunnel.Mode, "quick")
	if tunnelMode != "named" && tunnelMode != "quick" {
		return startPlan{}, errors.New("tunnel-mode must be named or quick")
	}

	authMode := opts.AuthMode
	if authMode == "" || authMode == "auto" {
		if cfg.hasCFAccessConfig() {
			authMode = "cf-access"
		} else {
			authMode = "dev-otp"
		}
	}
	if authMode != "cf-access" && authMode != "dev-otp" {
		return startPlan{}, fmt.Errorf("unsupported --auth mode %q (expected auto, cf-access or dev-otp)", authMode)
	}
	if runUI && runTunnel && authMode != "cf-access" {
		return startPlan{}, errors.New("refusing to open Cloudflare Tunnel without cf-access auth; run `devloop login --team-url ... --aud ... --allowlist ...` first")
	}
	if runUI && authMode == "dev-otp" && !isLoopbackAddr(listen) {
		return startPlan{}, errors.New("dev-otp auth is restricted to loopback listen addresses")
	}

	devloopdBin, err := resolveDevloopdBinary(opts.Devloopd, home)
	if err != nil {
		return startPlan{}, err
	}

	workerPath := filepath.Join(home, "worker.json")
	_, hasDeviceCreds := loadDeviceCreds(home)
	runSync := hasDeviceCreds && !opts.NoSync
	if runDisp && !fileExists(workerPath) && runSync {
		// Newly enrolled machines without a GitHub webhook dispatcher yet still sync & run UI cleanly.
		runDisp = false
	}

	plan := startPlan{
		Home:       home,
		Config:     cfg,
		Listen:     listen,
		AuthMode:   authMode,
		RunUI:      runUI,
		RunDisp:    runDisp,
		RunSync:    runSync,
		RunTunnel:  runTunnel,
		TunnelMode: tunnelMode,
	}

	if runDisp {
		if !fileExists(workerPath) {
			return startPlan{}, fmt.Errorf("worker profile not found at %s (pass --ui-only to start UI/API without dispatcher)", workerPath)
		}
		plan.Children = append(plan.Children, childSpec{
			Name: "dispatch",
			Bin:  devloopdBin,
			Args: []string{
				"-config", "worker.json",
				"-state", "intake.sqlite",
				"-report", "status.json",
				"-poll", poll,
				"-max-parallel", strconv.Itoa(maxParallel),
				"dispatch",
			},
			Dir: home,
		})
	}

	if runSync {
		syncArgs := []string{
			"-device", deviceCredsPath(home),
			"-state", "intake.sqlite",
			"-report", "status.json",
			"-max-parallel", strconv.Itoa(maxParallel),
			"-poll", "3s",
		}
		if fileExists(workerPath) {
			syncArgs = append([]string{"-config", "worker.json"}, syncArgs...)
		}
		syncArgs = append(syncArgs, "sync")
		plan.Children = append(plan.Children, childSpec{
			Name: "sync",
			Bin:  devloopdBin,
			Args: syncArgs,
			Dir:  home,
		})
	}

	if runUI {
		uiArgs := []string{
			"-state", "intake.sqlite",
			"-report", "status.json",
			"-listen", listen,
			"-source", "sqlite",
			"-auth", authMode,
		}
		if fileExists(workerPath) {
			uiArgs = append([]string{"-config", "worker.json"}, uiArgs...)
		}
		if staticDir != "" {
			uiArgs = append(uiArgs, "-static", staticDir)
		}
		uiArgs = append(uiArgs, "ui")

		var uiEnv []string
		if team := firstNonEmpty(cfg.Auth.TeamURL, os.Getenv("DEVLOOP_CF_TEAM_URL"), os.Getenv("CF_ACCESS_TEAM_URL")); team != "" {
			uiEnv = append(uiEnv, "DEVLOOP_CF_TEAM_URL="+team)
		}
		if aud := firstNonEmpty(cfg.Auth.Aud, os.Getenv("DEVLOOP_CF_AUD"), os.Getenv("CF_ACCESS_AUD")); aud != "" {
			uiEnv = append(uiEnv, "DEVLOOP_CF_AUD="+aud)
		}
		if len(cfg.Auth.Allowlist) > 0 {
			uiEnv = append(uiEnv, "DEVLOOP_UI_ALLOWLIST="+strings.Join(cfg.Auth.Allowlist, ","))
		} else if envAllow := strings.TrimSpace(os.Getenv("DEVLOOP_UI_ALLOWLIST")); envAllow != "" {
			uiEnv = append(uiEnv, "DEVLOOP_UI_ALLOWLIST="+envAllow)
		}
		plan.Children = append(plan.Children, childSpec{
			Name: "ui",
			Bin:  devloopdBin,
			Args: uiArgs,
			Dir:  home,
			Env:  uiEnv,
		})
	}

	if runTunnel {
		cfBin, err := exec.LookPath("cloudflared")
		if err != nil {
			return startPlan{}, errors.New("tunnel enabled but cloudflared is not installed in PATH")
		}
		var tArgs []string
		if tunnelMode == "named" {
			cfgFile := cfg.Tunnel.ConfigPath
			if cfgFile == "" {
				candidate := filepath.Join(home, "cloudflared.yml")
				if fileExists(candidate) {
					cfgFile = candidate
				}
			}
			if cfgFile != "" {
				tArgs = []string{"tunnel", "--no-autoupdate", "--config", cfgFile, "run", cfg.Tunnel.Name}
			} else {
				if !fileExists(cloudflaredCertPath()) {
					return startPlan{}, errors.New("named tunnel requires `devloop login` first (missing ~/.cloudflared/cert.pem)")
				}
				tArgs = []string{"tunnel", "--no-autoupdate", "run", cfg.Tunnel.Name}
			}
		} else {
			tArgs = []string{"tunnel", "--no-autoupdate", "--url", "http://" + listen}
		}
		plan.Children = append(plan.Children, childSpec{
			Name: "tunnel",
			Bin:  cfBin,
			Args: tArgs,
			Dir:  home,
		})
	}

	if len(plan.Children) == 0 {
		return startPlan{}, errors.New("nothing to start (both dispatcher and UI are disabled)")
	}

	return plan, nil
}

func runStart(args []string) (any, error) {
	opts, showHelp, err := parseStartOptions(args)
	if err != nil {
		return nil, err
	}
	if showHelp {
		return startHelp, nil
	}
	plan, err := buildStartPlan(opts)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(plan.Home, 0700); err != nil {
		return nil, err
	}

	pidPath := filepath.Join(plan.Home, "devloop.pid")
	_ = os.WriteFile(pidPath, []byte(strconv.Itoa(os.Getpid())+"\n"), 0600)
	defer os.Remove(pidPath)

	ctx, stop := signal.NotifyContext(context.Background(), shutdownSignals()...)
	defer stop()

	fmt.Fprintf(os.Stderr, "[devloop] starting in %s (dispatch=%v ui=%v sync=%v listen=%s auth=%s tunnel=%v)\n",
		plan.Home, plan.RunDisp, plan.RunUI, plan.RunSync, plan.Listen, plan.AuthMode, plan.RunTunnel)

	var (
		mu       sync.Mutex
		cmds     []*exec.Cmd
		wg       sync.WaitGroup
		firstErr error
		errOnce  sync.Once
	)

	recordErr := func(name string, e error) {
		if e == nil || ctx.Err() != nil {
			return
		}
		errOnce.Do(func() {
			firstErr = fmt.Errorf("%s exited unexpectedly: %w", name, e)
			stop()
		})
	}

	publicKey := workflow.StatePublicKey()
	for _, spec := range plan.Children {
		spec := spec
		cmd := exec.Command(spec.Bin, spec.Args...)
		cmd.Dir = spec.Dir
		cmd.Env = append(os.Environ(), spec.Env...)
		if spec.Name == "dispatch" || spec.Name == "sync" {
			cmd.Env = append(cmd.Env, "DEVLOOP_HOME="+plan.Home)
			if publicKey != "" {
				cmd.Env = append(cmd.Env, "DEVLOOP_STATE_PUBLIC_KEY="+publicKey)
			}
		}
		configureChildProcess(cmd)

		stdout, err := cmd.StdoutPipe()
		if err != nil {
			stop()
			return nil, err
		}
		stderr, err := cmd.StderrPipe()
		if err != nil {
			stop()
			return nil, err
		}

		if err := cmd.Start(); err != nil {
			stop()
			mu.Lock()
			for _, c := range cmds {
				terminateProcessTree(c)
			}
			mu.Unlock()
			return nil, fmt.Errorf("failed to start %s: %w", spec.Name, err)
		}

		mu.Lock()
		cmds = append(cmds, cmd)
		mu.Unlock()

		streamLogs := func(r io.Reader) {
			sc := bufio.NewScanner(r)
			buf := make([]byte, 0, 64*1024)
			sc.Buffer(buf, 512*1024)
			for sc.Scan() {
				fmt.Fprintf(os.Stderr, "[%s] %s\n", spec.Name, sc.Text())
			}
		}

		wg.Add(1)
		go func() {
			defer wg.Done()
			var logWG sync.WaitGroup
			logWG.Add(2)
			go func() { defer logWG.Done(); streamLogs(stdout) }()
			go func() { defer logWG.Done(); streamLogs(stderr) }()
			waitErr := cmd.Wait()
			logWG.Wait()
			recordErr(spec.Name, waitErr)
		}()
	}

	<-ctx.Done()
	fmt.Fprintln(os.Stderr, "[devloop] shutting down...")

	mu.Lock()
	snapshot := append([]*exec.Cmd(nil), cmds...)
	mu.Unlock()
	for _, c := range snapshot {
		terminateProcessTree(c)
	}
	wg.Wait()

	if firstErr != nil {
		return nil, firstErr
	}
	return map[string]any{"ok": true, "stopped": true, "home": plan.Home}, nil
}
