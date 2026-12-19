//go:build darwin || linux

// Install as codex and opencode on the broker's restricted PATH, and as
// runner at the fixed path below. Only the unprivileged target starts a CLI.
package main

import (
	"io"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const base = "/Library/DevLoopProviders"

func protected(path string) bool {
	for dir := path; ; dir = filepath.Dir(dir) {
		st, err := os.Lstat(dir)
		if err != nil || st.Sys().(*syscall.Stat_t).Uid != 0 || st.Mode().Perm()&022 != 0 || (dir == path && !st.Mode().IsRegular()) || (dir != path && !st.IsDir()) {
			return false
		}
		if dir == "/" {
			return true
		}
	}
}

func main() {
	if run() != nil {
		os.Exit(126)
	}
}

func run() error {
	deny := os.ErrPermission
	exe, err := os.Executable()
	if err != nil || os.Getuid() != os.Geteuid() || os.Geteuid() == 0 || !protected(exe) {
		return deny
	}
	inner := exe == base+"/runner"
	provider := filepath.Base(exe)
	args := os.Args[1:]
	if inner {
		if len(args) != 2 {
			return deny
		}
		provider, args = args[0], args[1:]
	} else if exe != base+"/bin/"+provider {
		return deny
	}
	broker, target, mode := "devloopimpl", "devloopcode", "app-server"
	switch provider {
	case "codex":
		// Orca supplies host-specific hook paths. Do not forward host settings.
		if !inner && len(args) == 3 && args[0] == "-c" && strings.HasPrefix(args[1], "hooks.state=") && args[2] == mode {
			args = args[2:]
		}
	case "opencode":
		broker, target, mode = "devloopreview", "devloopcheck", "acp"
	default:
		return deny
	}
	if len(args) != 1 || (args[0] != mode && args[0] != "--version") {
		return deny
	}
	actor := broker
	if inner {
		actor = target
	}
	// Account aliases must never collapse the process boundary.
	seen := map[string]bool{"0": true}
	for _, name := range []string{"devloopimpl", "devloopreview", "devloopsigner", "devloopcode", "devloopcheck"} {
		u, e := user.Lookup(name)
		if e != nil || seen[u.Uid] || u.HomeDir != "/Users/"+name {
			return deny
		}
		seen[u.Uid] = true
	}
	account, err := user.Lookup(actor)
	if err != nil || account.Uid != strconv.Itoa(os.Geteuid()) || account.HomeDir != "/Users/"+actor {
		return deny
	}
	// Rebuild the argument vector and environment on both sides. No fallback.
	var cmd *exec.Cmd
	if !inner {
		if !protected(base + "/runner") {
			return deny
		}
		cmd = exec.Command("/usr/bin/sudo", "-n", "-H", "-u", target, "--", base+"/runner", provider, args[0])
	} else {
		tool := base + "/providers/" + provider
		if !protected(tool) {
			return deny
		}
		cmd = exec.Command(tool, args[0])
	}
	cmd.Dir = account.HomeDir
	cmd.Env = []string{"HOME=" + account.HomeDir, "USER=" + actor, "LOGNAME=" + actor, "PATH=/usr/bin:/bin:/usr/sbin:/sbin", "LANG=en_US.UTF-8"}
	// Keep the protocol stream, but never hand the provider a descriptor
	// for a broker-owned file, terminal or control socket.
	cmd.Stdin = struct{ io.Reader }{os.Stdin}
	cmd.Stdout = struct{ io.Writer }{os.Stdout}
	cmd.Stderr = io.Discard
	cmd.WaitDelay = time.Second
	if err := cmd.Run(); err != nil {
		if e, ok := err.(*exec.ExitError); ok && e.ExitCode() > 0 {
			os.Exit(e.ExitCode())
		}
		return err
	}
	return nil
}
