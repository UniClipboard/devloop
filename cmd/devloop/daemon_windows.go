//go:build windows

package main

import (
	"os"
	"os/exec"
)

func shutdownSignals() []os.Signal {
	return []os.Signal{os.Interrupt}
}

func configureChildProcess(cmd *exec.Cmd) {}

func configureDetachedProcess(cmd *exec.Cmd) {}

func terminateProcessTree(cmd *exec.Cmd, done <-chan error) {
	if cmd == nil || cmd.Process == nil {
		return
	}
	_ = cmd.Process.Kill()
	<-done
}

func signalProcessAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	p, err := os.FindProcess(pid)
	return err == nil && p != nil
}

func stopProcessByPID(pid int) error {
	if pid <= 0 {
		return nil
	}
	p, err := os.FindProcess(pid)
	if err != nil {
		return nil
	}
	return p.Kill()
}
