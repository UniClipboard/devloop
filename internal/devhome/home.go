// Package devhome resolves the shared private inventory and runtime directory.
package devhome

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

func Resolve(override string) (string, error) {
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
	return filepath.Join(home, ".config", "devloop"), nil
}
