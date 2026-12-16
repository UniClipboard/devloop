package workflow

import (
	"os"
	"os/exec"
	"path"
	"slices"
	"strings"

	"github.com/UniClipboard/devloop/internal/policy"
)

func levelWithPolicy(pol *policy.Config, files []string, floor, branch string, multiOutcome, hasChannels, independent bool) policy.EvalResult {
	if pol == nil {
		pol = policy.BuiltinDefault()
	}
	if floor == "" {
		floor = pol.LowestLevel()
	}
	require(pol.HasLevel(floor), "invalid merge level")
	return pol.Evaluate(policy.EvalInput{
		Files:        files,
		Floor:        floor,
		Branch:       branch,
		MultiOutcome: multiOutcome,
		HasChannels:  hasChannels,
		Independent:  independent,
	})
}

func level(files []string, floor string) string {
	return levelWithPolicy(policy.BuiltinDefault(), files, floor, "", false, false, false).Level
}

func gitPaths(args ...string) []string {
	b := must(exec.Command("git", args...).Output())
	if len(b) == 0 {
		return []string{}
	}
	return strings.Split(strings.TrimSuffix(string(b), "\x00"), "\x00")
}

func escalation(args []string) object {
	base, floor, branch, policyFile := "HEAD", "", "", strings.TrimSpace(os.Getenv("DEVLOOP_POLICY_FILE"))
	levelSet := false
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
			levelSet = true
		case "--branch":
			branch = args[1]
		case "--policy":
			policyFile = args[1]
			require(text(policyFile), "invalid policy path")
		default:
			require(false, "unsupported option")
		}
		args = args[2:]
	}
	if files == nil {
		files = append(gitPaths("diff", "--name-only", "--no-renames", "-z", base, "--"), gitPaths("ls-files", "--others", "--exclude-standard", "-z")...)
	}
	files = sorted(files)

	var pol *policy.Config
	customPolicy := false
	if policyFile != "" {
		cfg, err := policy.LoadFile(policyFile)
		require(err == nil, errText(err))
		pol = cfg
		customPolicy = true
	} else if inMatchingGitRepo("") {
		cfg, found, err := policy.LoadFromGitRef("", base)
		if err == nil {
			pol = cfg
			customPolicy = found
		} else if found {
			require(false, err.Error())
		}
	}
	if pol == nil {
		pol = policy.BuiltinDefault()
	}
	if levelSet {
		require(text(floor) && pol.HasLevel(floor), "invalid merge level")
	}

	res := levelWithPolicy(pol, files, floor, branch, false, false, false)
	out := object{
		"escalate":   res.Escalate,
		"level":      res.Level,
		"tier":       res.Tier,
		"files":      res.Files,
		"file_count": res.FileCount,
		"reasons":    res.Reasons,
	}
	if customPolicy || res.SelfModified || len(res.VerificationProfiles) > 0 || len(res.RequiredCapabilities) > 0 || len(res.PRGuards) > 0 {
		out["policy"] = res.Policy
		out["self_modified"] = res.SelfModified
		if len(res.PRGuards) > 0 {
			out["pr_guards"] = res.PRGuards
		}
		if len(res.VerificationProfiles) > 0 {
			out["verification_profiles"] = res.VerificationProfiles
		}
		if len(res.RequiredCapabilities) > 0 {
			out["required_capabilities"] = res.RequiredCapabilities
		}
		if len(res.InvariantViolations) > 0 {
			out["invariant_violations"] = res.InvariantViolations
		}
	}
	return out
}

func scopeWithPolicy(pol *policy.Config, files []string) []string {
	if pol == nil {
		pol = policy.BuiltinDefault()
	}
	files = sorted(slices.Clone(files))
	require(len(files) > 0 && pol.IsL1FastScope(files), "scope needs standard review")
	for _, p := range files {
		require(text(p) && path.Clean(p) == p && p != "." && p != ".." && !strings.HasPrefix(p, "../") && !strings.Contains(p, "\\"), "scope needs standard review")
	}
	return files
}

func scope(files []string) []string {
	return scopeWithPolicy(policy.BuiltinDefault(), files)
}
