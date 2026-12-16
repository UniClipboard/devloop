package policy

import (
	"path"
	"regexp"
	"slices"
	"strings"
)

// EvalInput supplies the facts used to classify a change against a repository policy.
type EvalInput struct {
	Files        []string
	Floor        string
	Branch       string
	MultiOutcome bool
	HasChannels  bool
	Independent  bool
}

// InvariantViolation records a violated cross-file invariant.
type InvariantViolation struct {
	ID         string   `json:"id"`
	Missing    []string `json:"missing"`
	Action     string   `json:"action"`
	EscalateTo string   `json:"escalate_to,omitempty"`
	Message    string   `json:"message"`
}

// EvalResult holds the deterministic classification and resolved gate/verification policy.
type EvalResult struct {
	Level                string                `json:"level"`
	Tier                 string                `json:"tier"`
	Escalate             bool                  `json:"escalate"`
	SelfModified         bool                  `json:"self_modified,omitempty"`
	Files                []string              `json:"files"`
	FileCount            int                   `json:"file_count"`
	Reasons              []string              `json:"reasons"`
	Policy               LevelPolicy           `json:"policy"`
	VerificationProfiles []VerificationProfile `json:"verification_profiles,omitempty"`
	RequiredCapabilities []string              `json:"required_capabilities,omitempty"`
	InvariantViolations  []InvariantViolation  `json:"invariant_violations,omitempty"`
}

// Evaluate classifies a change deterministically against c.
// Levels only escalate (never downgrade below declared floor or higher-severity rules).
// Modifying .github/devloop.yml itself is always forced to L3 regardless of YAML rules.
func (c *Config) Evaluate(in EvalInput) EvalResult {
	files := normalizeFiles(in.Files)
	floor := in.Floor
	if !slices.Contains(validLevels, floor) {
		floor = "L0"
	}
	if in.MultiOutcome {
		floor = maxLevel(floor, c.Levels.Escalations.MultiOutcome)
	}
	if in.HasChannels {
		floor = maxLevel(floor, c.Levels.Escalations.ReleaseChannels)
	}
	if in.Independent {
		floor = maxLevel(floor, c.Levels.Escalations.IndependentFlag)
	}

	reasons := []string{}
	selfModified := false
	for _, f := range files {
		if f == DefaultPath {
			selfModified = true
			floor = "L3"
			reasons = append(reasons, "policy_self_modification:L3")
			break
		}
	}

	// Check cross-file invariants.
	var violations []InvariantViolation
	for _, inv := range c.Invariants {
		triggered := false
		for _, f := range files {
			if MatchAnyGlob(inv.WhenChanged, f) {
				triggered = true
				break
			}
		}
		if !triggered {
			continue
		}
		var missing []string
		for _, req := range inv.RequireChanged {
			found := false
			for _, f := range files {
				if MatchGlob(req, f) {
					found = true
					break
				}
			}
			if !found {
				missing = append(missing, req)
			}
		}
		if len(missing) > 0 {
			msg := inv.Message
			if msg == "" {
				msg = inv.ID + ":" + strings.Join(missing, ",")
			}
			violations = append(violations, InvariantViolation{
				ID:         inv.ID,
				Missing:    missing,
				Action:     inv.OnViolation,
				EscalateTo: inv.EscalateTo,
				Message:    msg,
			})
			reasons = append(reasons, msg)
			if inv.OnViolation == "block" {
				floor = "L3"
			} else if inv.EscalateTo != "" {
				floor = maxLevel(floor, inv.EscalateTo)
			}
		}
	}

	// Evaluate L3 -> L0 (when all files match allowlist) -> L2 -> L1 -> fallback.
	// L3 always wins first; L0 is checked before L2 so allowlisted docs/i18n
	// (e.g. app/expo/src/i18n/locales/*.json or 5..7 docs files) stay L0 unless L3 applies.
	resolved := floor
	switch {
	case c.matchesHighLevel(c.Levels.L3, files, in.Branch, false):
		resolved = maxLevel(floor, "L3")
	case c.matchesL0(files):
		resolved = maxLevel(floor, "L0")
	case c.matchesHighLevel(c.Levels.L2, files, in.Branch, true):
		resolved = maxLevel(floor, "L2")
	case c.matchesL1(files):
		resolved = maxLevel(floor, "L1")
	default:
		if len(files) == 0 {
			resolved = maxLevel(floor, c.Levels.Default)
		} else {
			// Files did not satisfy L0 or L1 (for instance, excluded from L1 or exceeding L1 limits).
			// Fail closed to at least L2 if L2 exists, else default.
			if c.Levels.L2 != nil && (c.Levels.L1 != nil || c.Levels.L0 != nil) {
				resolved = maxLevel(floor, "L2")
			} else {
				resolved = maxLevel(floor, c.Levels.Default)
			}
		}
	}

	if resolved >= "L2" {
		reasons = append([]string{"merge_level:" + resolved}, reasons...)
	}

	// Match verification profiles and collect required capabilities.
	var matchedProfiles []VerificationProfile
	capSet := map[string]bool{}
	for _, prof := range c.Verification.Profiles {
		matched := false
		for _, f := range files {
			if MatchAnyGlob(prof.MatchPaths, f) {
				matched = true
				break
			}
		}
		if matched {
			matchedProfiles = append(matchedProfiles, prof)
			for _, req := range prof.Requires {
				capSet[req] = true
			}
		}
	}
	reqCaps := make([]string, 0, len(capSet))
	for k := range capSet {
		reqCaps = append(reqCaps, k)
	}
	slices.Sort(reqCaps)

	spec := c.LevelSpecFor(resolved)
	return EvalResult{
		Level:                resolved,
		Tier:                 resolved,
		Escalate:             resolved >= "L2",
		SelfModified:         selfModified,
		Files:                files,
		FileCount:            len(files),
		Reasons:              reasons,
		Policy:               spec.Policy,
		VerificationProfiles: matchedProfiles,
		RequiredCapabilities: reqCaps,
		InvariantViolations:  violations,
	}
}

// IsL1FastScope reports whether files qualify for L0/L1 fast-track batching under c.
func (c *Config) IsL1FastScope(files []string) bool {
	if len(files) == 0 {
		return false
	}
	norm := normalizeFiles(files)
	res := c.Evaluate(EvalInput{Files: norm, Floor: "L0"})
	if res.Level >= "L2" || !res.Policy.Batch {
		return false
	}
	for _, p := range norm {
		if strings.HasPrefix(p, "/") || p == "." || p == ".." || strings.HasPrefix(p, "../") || strings.Contains(p, "\\") {
			return false
		}
	}
	if res.Level == "L1" && c.Levels.L1 != nil {
		for _, f := range norm {
			if len(c.Levels.L1.Match.ExcludePaths) > 0 && MatchAnyGlob(c.Levels.L1.Match.ExcludePaths, f) {
				return false
			}
		}
	}
	return true
}

func (c *Config) matchesHighLevel(spec *LevelSpec, files []string, branch string, checkDirs bool) bool {
	if spec == nil {
		return false
	}
	m := spec.Match
	if m.MinFiles > 0 && len(files) >= m.MinFiles {
		return true
	}
	if branch != "" && len(m.Branches) > 0 && MatchAnyGlob(m.Branches, branch) {
		return true
	}
	for _, f := range files {
		if matchesFileRules(m, f) {
			return true
		}
	}
	if checkDirs && m.MinDirs > 0 {
		if c.countDirs(files, m.IgnoreL0Dirs) >= m.MinDirs {
			return true
		}
	}
	return false
}

func (c *Config) matchesL0(files []string) bool {
	spec := c.Levels.L0
	if spec == nil || len(files) == 0 {
		return false
	}
	m := spec.Match
	if m.MaxFiles > 0 && len(files) > m.MaxFiles {
		return false
	}
	if len(m.Paths) == 0 && len(m.PathRegexes) == 0 {
		return false
	}
	if m.AllPathsMatch {
		for _, f := range files {
			if !matchesFileRules(m, f) {
				return false
			}
		}
		return true
	}
	for _, f := range files {
		if matchesFileRules(m, f) {
			return true
		}
	}
	return false
}

func (c *Config) matchesL1(files []string) bool {
	spec := c.Levels.L1
	if spec == nil || len(files) == 0 {
		return false
	}
	m := spec.Match
	if m.MaxFiles > 0 && len(files) > m.MaxFiles {
		return false
	}
	if m.MaxDirs > 0 && c.countDirs(files, m.IgnoreL0Dirs) > m.MaxDirs {
		return false
	}
	for _, f := range files {
		if len(m.ExcludePaths) > 0 && MatchAnyGlob(m.ExcludePaths, f) {
			return false
		}
		if (len(m.Paths) > 0 || len(m.PathRegexes) > 0) && !matchesFileRules(m, f) {
			return false
		}
	}
	return true
}

func (c *Config) countDirs(files []string, ignoreL0 bool) int {
	dirs := map[string]bool{}
	for _, f := range files {
		if ignoreL0 && c.Levels.L0 != nil && matchesFileRules(c.Levels.L0.Match, f) {
			continue
		}
		dirs[path.Dir(f)] = true
	}
	return len(dirs)
}

func matchesFileRules(m LevelMatch, file string) bool {
	if len(m.Paths) > 0 && MatchAnyGlob(m.Paths, file) {
		if len(m.ExcludePaths) == 0 || !MatchAnyGlob(m.ExcludePaths, file) {
			return true
		}
	}
	for _, expr := range m.PathRegexes {
		if re, err := regexp.Compile(expr); err == nil && re.MatchString(file) {
			return true
		}
	}
	return false
}

func normalizeFiles(files []string) []string {
	out := make([]string, 0, len(files))
	for _, f := range files {
		f = strings.TrimSpace(f)
		if f == "" {
			continue
		}
		f = strings.TrimPrefix(path.Clean(f), "./")
		out = append(out, f)
	}
	slices.Sort(out)
	return slices.Compact(out)
}

func maxLevel(a, b string) string {
	if a >= b {
		return a
	}
	return b
}
