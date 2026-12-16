package workflow

import (
	"os/exec"
	"path"
	"regexp"
	"slices"
	"strings"
)

var sensitive = regexp.MustCompile(`(?i)(^|/)(architecture|auth|billing|cloudauth|crypto|e2ee|identity|metrics|observability|otlp|pairing|posthog|relay|relayclient|relaycrypto|relayserver|release|releaseinfo|secret|security|tailcat|telemetry|trust)([/_.-]|$)`)
var ui = regexp.MustCompile(`(^|/)(ui|desktopui|boardui|views|screens|components)/|\.(tsx|jsx|css|vue|svelte)$`)
var protected = regexp.MustCompile(`^(docs/(contracts|decisions|architecture)|\.github/(workflows|actions)|tools/(issuebus|release|package|enginecheck)|\.agents/skills/dev-loop|release|nix|\.archify)/|\.(gradle(\.kts)?|podspec(\.json)?)$`)
var docs = regexp.MustCompile(`^((docs/guidelines|docs-site/content/docs)/.*\.mdx?|docs-site/public/images/docs/.*\.png|app/expo/src/i18n/locales/.*\.json|app/desktop/internal/i18n/locales\.json|(LESSONS|README|README_zh|CONTRIBUTING)\.md)$`)
var manifests = strings.Fields("AGENTS.md go.mod go.sum go.work go.work.sum package.json package-lock.json bun.lock bun.lockb yarn.lock pnpm-lock.yaml Package.swift Package.resolved Gemfile Gemfile.lock libs.versions.toml Cargo.toml Cargo.lock requirements.txt pyproject.toml uv.lock flake.nix flake.lock skills-lock.json Podfile Podfile.lock")

func level(files []string, floor string) string {
	require(one(floor, "L0", "L1", "L2", "L3"), "invalid merge level")
	dirs := map[string]bool{}
	if len(files) >= 25 {
		return "L3"
	}
	for _, p := range files {
		if p == "devloop" || protected.MatchString(p) || sensitive.MatchString(p) || one(path.Base(p), manifests...) || strings.HasPrefix(p, "engine/") && !strings.HasPrefix(p, "engine/internal/") {
			return "L3"
		}
		if docs.MatchString(p) {
			continue
		}
		dirs[path.Dir(p)] = true
		if ui.MatchString(p) || strings.HasPrefix(p, "engine/internal/") || strings.HasPrefix(p, "app/") {
			floor = max(floor, "L2")
		}
	}
	if len(files) > 0 && len(dirs) == 0 && len(files) < 8 {
		return floor
	}
	if len(files) > 4 || len(dirs) > 1 {
		return max(floor, "L2")
	}
	return max(floor, "L1")
}
func gitPaths(args ...string) []string {
	b := must(exec.Command("git", args...).Output())
	if len(b) == 0 {
		return []string{}
	}
	return strings.Split(strings.TrimSuffix(string(b), "\x00"), "\x00")
}
func escalation(args []string) object {
	base, floor := "HEAD", "L0"
	var files []string
	for len(args) > 0 {
		if args[0] == "--files" {
			files = append([]string{}, args[1:]...)
			break
		}
		require(len(args) > 1, "expected option value")
		switch args[0] {
		case "--base":
			base = args[1]
			require(text(base) && !strings.HasPrefix(base, "-"), "invalid base")
		case "--level":
			floor = args[1]
		default:
			require(false, "unsupported option")
		}
		args = args[2:]
	}
	if files == nil {
		files = append(gitPaths("diff", "--name-only", "--no-renames", "-z", base, "--"), gitPaths("ls-files", "--others", "--exclude-standard", "-z")...)
	}
	files = sorted(files)
	l := level(files, floor)
	reasons := []string{}
	if l >= "L2" {
		reasons = append(reasons, "merge_level:"+l)
	}
	if (one("go.mod", files...) || one("go.sum", files...)) && (!one("nix/package.nix", files...) || !one("nix/unic.nix", files...)) {
		reasons = append(reasons, "missing_nix_vendor_hash_update:nix/package.nix,nix/unic.nix")
	}
	return object{"escalate": l >= "L2", "level": l, "tier": l, "files": files, "file_count": len(files), "reasons": reasons}
}
func scope(files []string) []string {
	files = sorted(slices.Clone(files))
	require(len(files) > 0 && level(files, "L0") < "L2", "scope needs standard review")
	for _, p := range files {
		require(text(p) && path.Clean(p) == p && p != "." && p != ".." && !strings.HasPrefix(p, "../") && !strings.Contains(p, "\\") && !regexp.MustCompile(`^(/|\.github/|release/|engine/|app/)`).MatchString(p), "scope needs standard review")
	}
	return files
}
