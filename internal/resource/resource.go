// Package resource carries the controller and the remote worker with the CLI.
package resource

import (
	"context"
	"embed"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

//go:embed controller.py worker.py example.toml
var files embed.FS

// Run materializes only trusted, embedded code. The working directory remains
// the caller's checkout and interactive reservations retain the terminal.
func Run(ctx context.Context, home string, args []string, plan []byte) error {
	return RunAt(ctx, home, "", args, plan)
}

// RunAt scopes a daemon invocation to one repository without a process-wide chdir.
func RunAt(ctx context.Context, home, checkout string, args []string, plan []byte) error {
	dir, err := os.MkdirTemp("", "devloop-resource-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	for _, name := range []string{"controller.py", "worker.py", "example.toml"} {
		data, err := files.ReadFile(name)
		if err != nil {
			return err
		}
		if err = os.WriteFile(filepath.Join(dir, name), data, 0600); err != nil {
			return err
		}
	}
	python := "python3"
	if runtime.GOOS == "windows" {
		// The Store alias often resolves even when Python isn't installed.
		if p, err := exec.LookPath(python); err != nil || strings.EqualFold(filepath.Base(filepath.Dir(p)), "WindowsApps") {
			if exe, err := exec.LookPath("python.exe"); err == nil {
				python = exe
			}
		}
	}
	cmd := exec.CommandContext(ctx, python, append([]string{"-I", filepath.Join(dir, "controller.py")}, args...)...)
	cmd.Dir = checkout
	cmd.Env = append(os.Environ(), "DEVLOOP_HOME="+home, "DEVLOOP_RESOURCE_PLAN="+string(plan))
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("resource controller: %w", err)
	}
	return nil
}
