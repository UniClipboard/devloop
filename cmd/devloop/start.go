package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"

	"github.com/UniClipboard/devloop/internal/workflow"
)

const startHelp = `Usage: devloop start [options]

Run DevLoop in the foreground.
Press Ctrl+C to gracefully stop dispatch.
For background execution, use: devloop daemon start [options]

Options:
  --home DIR            Override DevLoop data directory
  --poll DURATION       Dispatch poll interval (default: 15s)
  --max-parallel N      Maximum concurrent issues (default: 4)
  --devloopd PATH       Explicit path to devloopd binary`

type startOptions struct {
	Home        string
	Poll        string
	MaxParallel int
	Devloopd    string
}

type startPlan struct {
	Bin  string
	Args []string
	Home string
}

func parseStartOptions(args []string) (startOptions, bool, error) {
	var opts startOptions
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
	if o.Poll != "" {
		out = append(out, "--poll", o.Poll)
	}
	if o.MaxParallel > 0 {
		out = append(out, "--max-parallel", strconv.Itoa(o.MaxParallel))
	}
	if o.Devloopd != "" {
		out = append(out, "--devloopd", o.Devloopd)
	}
	return out
}

func buildStartPlan(opts startOptions) (startPlan, error) {
	home, err := resolveHomeDir(opts.Home)
	if err != nil {
		return startPlan{}, err
	}
	cfg, err := loadRuntimeConfig(home)
	if err != nil {
		return startPlan{}, err
	}

	poll := firstNonEmpty(opts.Poll, cfg.Dispatch.Poll, defaultPollInterval)
	maxParallel := opts.MaxParallel
	if maxParallel <= 0 {
		maxParallel = cfg.Dispatch.MaxParallel
	}
	if maxParallel <= 0 {
		maxParallel = defaultMaxParallel
	}

	devloopdBin, err := resolveDevloopdBinary(opts.Devloopd, home)
	if err != nil {
		return startPlan{}, err
	}

	workerPath := filepath.Join(home, "worker.json")
	if !cfg.Dispatch.Enabled {
		return startPlan{}, errors.New("dispatch disabled in runtime.json")
	}
	if !fileExists(workerPath) {
		return startPlan{}, fmt.Errorf("worker profile not found at %s", workerPath)
	}
	return startPlan{Home: home, Bin: devloopdBin, Args: []string{"-config", "worker.json", "-state", "intake.sqlite", "-report", "status.json", "-poll", poll, "-max-parallel", strconv.Itoa(maxParallel), "dispatch"}}, nil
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

	cmd := exec.Command(plan.Bin, plan.Args...)
	cmd.Dir = plan.Home
	cmd.Env = append(os.Environ(), "DEVLOOP_HOME="+plan.Home)
	if key := workflow.StatePublicKey(); key != "" {
		cmd.Env = append(cmd.Env, "DEVLOOP_STATE_PUBLIC_KEY="+key)
	}
	cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
	configureChildProcess(cmd)
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case <-ctx.Done():
		terminateProcessTree(cmd, done)
	case err := <-done:
		if err != nil && ctx.Err() == nil {
			return nil, fmt.Errorf("dispatch exited unexpectedly: %w", err)
		}
	}
	return map[string]any{"ok": true, "stopped": true, "home": plan.Home}, nil
}
