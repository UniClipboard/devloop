package main

import (
	"errors"
	"os"
	"strings"
)

const begin = "<!-- devloop:begin -->"
const end = "<!-- devloop:end -->"
const instructions = begin + `
## DevLoop

Use devloop for development issues, ownership, verification and PR delivery.
Run devloop --help to discover workflows, then devloop COMMAND --help
before unfamiliar operations.
Follow the confirmed result. Never bypass ownership checks or approvals.
` + end

func initAgents() (any, error) {
	const path = "AGENTS.md"
	mode := os.FileMode(0644)
	var data []byte
	info, err := os.Lstat(path)
	if err == nil {
		if !info.Mode().IsRegular() {
			return nil, errors.New("expected a regular AGENTS.md")
		}
		mode = info.Mode().Perm()
		data, err = os.ReadFile(path)
		if err != nil {
			return nil, err
		}
	} else if !os.IsNotExist(err) {
		return nil, err
	}

	old := string(data)
	newline := "\n"
	if strings.Contains(old, "\r\n") {
		newline = "\r\n"
	}
	block := strings.ReplaceAll(instructions, "\n", newline)
	first, last := strings.Index(old, begin), strings.Index(old, end)
	var updated string
	if first < 0 && last < 0 {
		updated = old
		if old != "" {
			if !strings.HasSuffix(old, "\n") {
				updated += newline
			}
			if !strings.HasSuffix(updated, newline+newline) {
				updated += newline
			}
		}
		updated += block + newline
	} else {
		after := last + len(end)
		if first < 0 || last < first || strings.Count(old, begin) != 1 || strings.Count(old, end) != 1 ||
			(first > 0 && old[first-1] != '\n') || (after < len(old) && old[after] != '\n' && !strings.HasPrefix(old[after:], "\r\n")) {
			return nil, errors.New("ambiguous DevLoop markers in AGENTS.md")
		}
		if strings.HasPrefix(old[first:], begin+"\n") {
			block = instructions
		}
		updated = old[:first] + block + old[after:]
	}
	changed := old != updated
	if changed {
		file, err := os.CreateTemp(".", ".devloop-*")
		if err != nil {
			return nil, err
		}
		defer os.Remove(file.Name())
		_, err = file.WriteString(updated)
		if err == nil {
			err = file.Chmod(mode)
		}
		if closeErr := file.Close(); err == nil {
			err = closeErr
		}
		if err != nil {
			return nil, err
		}
		if err = os.Rename(file.Name(), path); err != nil {
			return nil, err
		}
	}
	return map[string]any{"changed": changed, "path": path, "next": "devloop --help"}, nil
}
