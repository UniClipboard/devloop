// Package devhome resolves the shared private inventory and runtime directory.
package devhome

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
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
