package policy

import (
	"path"
	"regexp"
	"slices"
	"strings"
)

// ValidPlannedPath checks concrete repository-relative files before profile selection.
func ValidPlannedPath(file string) bool {
	return path.Clean(file) == file && file == strings.TrimSpace(file) && file != "." && file != ".." &&
		!strings.HasPrefix(file, "../") && !path.IsAbs(file) && !strings.ContainsAny(file, "\\*?")
}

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
	PRGuards             []string              `json:"pr_guards,omitempty"`
	VerificationProfiles []VerificationProfile `json:"verification_profiles,omitempty"`
	RequiredCapabilities []string              `json:"required_capabilities,omitempty"`
	InvariantViolations  []InvariantViolation  `json:"invariant_violations,omitempty"`
}

// Evaluate classifies a change deterministically against c.
// Levels only escalate (never downgrade below declared floor or higher-severity rules).
// Modifying .github/devloop.yml itself is always forced to c.TopLevel() regardless of YAML rules.
func (c *Config) Evaluate(in EvalInput) EvalResult {
	if len(c.Levels.Tiers) == 0 && c.Version == 1 {
		c.normalizeV1Levels()
	}

	files := normalizeFiles(in.Files)
	top := c.TopLevel()
	floor := in.Floor
	if !c.HasLevel(floor) {
		floor = c.LowestLevel()
	}
	if in.MultiOutcome {
		floor = c.MaxLevel(floor, c.Levels.Escalations.MultiOutcome)
	}
	if in.HasChannels {
		floor = c.MaxLevel(floor, c.Levels.Escalations.ReleaseChannels)
	}
	if in.Independent {
		floor = c.MaxLevel(floor, c.Levels.Escalations.IndependentFlag)
	}

	reasons := []string{}
	selfModified := false
	for _, f := range files {
		if f == DefaultPath {
			selfModified = true
			floor = top
			reasons = append(reasons, "policy_self_modification:"+top)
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
				floor = top
			} else if inv.EscalateTo != "" {
				floor = c.MaxLevel(floor, inv.EscalateTo)
			}
		}
	}

	// Evaluate ordered tiers:
	// 1. Scan escalate tiers from highest rank (N-1) down to 0 (respecting allow_lower_allowlist).
	// 2. If none matched, scan allowlist tiers from lowest rank (0) up to N-1.
	// 3. Fallback: empty files -> default; non-empty unmatched files -> lowest escalate tier
	//    when both allowlist and escalate tiers exist, else default.
	resolved := ""
	for i := len(c.Levels.Tiers) - 1; i >= 0; i-- {
		t := c.Levels.Tiers[i]
		if t.matchDisabled || t.Kind != "escalate" {
			continue
		}
		if c.matchesEscalateTier(i, files, in.Branch) {
			resolved = c.MaxLevel(floor, t.ID)
			break
		}
	}
	if resolved == "" {
		for i := 0; i < len(c.Levels.Tiers); i++ {
			t := c.Levels.Tiers[i]
			if t.matchDisabled || t.Kind != "allowlist" {
				continue
			}
			if c.matchesAllowlistTier(i, files) {
				resolved = c.MaxLevel(floor, t.ID)
				break
			}
		}
	}
	if resolved == "" {
		if len(files) == 0 {
			resolved = c.MaxLevel(floor, c.Levels.Default)
		} else if lowestEsc := c.lowestEscalateID(); lowestEsc != "" && c.hasActiveAllowlist() {
			resolved = c.MaxLevel(floor, lowestEsc)
		} else {
			resolved = c.MaxLevel(floor, c.Levels.Default)
		}
	}

	escalate := false
	resolvedRank := c.RankOf(resolved)
	if lowestEscRank := c.lowestEscalateRank(); lowestEscRank >= 0 {
		escalate = resolvedRank >= lowestEscRank
	} else if defRank := c.RankOf(c.Levels.Default); defRank >= 0 {
		escalate = resolvedRank > defRank
	}
	if escalate {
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

	// Compose orthogonal pr_guards monotonically onto resolved tier policy.
	effectivePolicy := c.LevelSpecFor(resolved).Policy
	var matchedGuards []string
	for _, g := range c.PRGuards {
		if matchesPRGuard(g, files) {
			matchedGuards = append(matchedGuards, g.ID)
			reasons = append(reasons, "pr_guard:"+g.ID)
			if g.RequirePRMedia {
				effectivePolicy.Gates.Gate4.RequirePRMedia = true
			}
			if g.RequireHumanGate4 {
				effectivePolicy.Gates.Gate4.Approve = "human"
			}
		}
	}

	return EvalResult{
		Level:                resolved,
		Tier:                 resolved,
		Escalate:             escalate,
		SelfModified:         selfModified,
		Files:                files,
		FileCount:            len(files),
		Reasons:              reasons,
		Policy:               effectivePolicy,
		PRGuards:             matchedGuards,
		VerificationProfiles: matchedProfiles,
		RequiredCapabilities: reqCaps,
		InvariantViolations:  violations,
	}
}

// IsL1FastScope reports whether files qualify for batchable fast-track delivery under c.
func (c *Config) IsL1FastScope(files []string) bool {
	if len(files) == 0 {
		return false
	}
	norm := normalizeFiles(files)
	res := c.Evaluate(EvalInput{Files: norm, Floor: c.LowestLevel()})
	if res.Escalate || !res.Policy.Batch || res.Policy.Gates.Gate4.Approve == "human" || res.Policy.Gates.Gate4.Merge == "manual" {
		return false
	}
	for _, p := range norm {
		if strings.HasPrefix(p, "/") || p == "." || p == ".." || strings.HasPrefix(p, "../") || strings.Contains(p, "\\") {
			return false
		}
	}
	spec := c.LevelSpecFor(res.Level)
	if !spec.Match.AllPathsMatch && len(spec.Match.ExcludePaths) > 0 {
		for _, f := range norm {
			if MatchAnyGlob(spec.Match.ExcludePaths, f) {
				return false
			}
		}
	}
	return true
}

// MatchesStrictAllowlist reports whether file satisfies any active allowlist tier with all_paths_match: true.
func (c *Config) MatchesStrictAllowlist(file string) bool {
	norm := normalizeFiles([]string{file})
	if len(norm) == 0 {
		return false
	}
	for i, t := range c.Levels.Tiers {
		if t.matchDisabled || t.Kind != "allowlist" || !t.Match.AllPathsMatch {
			continue
		}
		if c.matchesAllowlistTier(i, norm) {
			return true
		}
	}
	return false
}

func (c *Config) hasLowerStrictAllowlistMatch(idx int, files []string) bool {
	if len(files) == 0 {
		return false
	}
	for j := 0; j < idx; j++ {
		t := c.Levels.Tiers[j]
		if t.matchDisabled || t.Kind != "allowlist" || !t.Match.AllPathsMatch {
			continue
		}
		if c.matchesAllowlistTier(j, files) {
			return true
		}
	}
	return false
}

func (c *Config) matchesEscalateTier(idx int, files []string, branch string) bool {
	t := c.Levels.Tiers[idx]
	if t.matchDisabled {
		return false
	}
	m := t.Match
	if m.AllowLowerAllowlist && c.hasLowerStrictAllowlistMatch(idx, files) {
		return false
	}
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
	if m.MinDirs > 0 {
		if c.countDirs(idx, files, m.ignoreLower()) >= m.MinDirs {
			return true
		}
	}
	return false
}

func (c *Config) matchesAllowlistTier(idx int, files []string) bool {
	t := c.Levels.Tiers[idx]
	if t.matchDisabled || len(files) == 0 {
		return false
	}
	m := t.Match
	if m.MaxFiles > 0 && len(files) > m.MaxFiles {
		return false
	}
	if m.MaxDirs > 0 && c.countDirs(idx, files, m.ignoreLower()) > m.MaxDirs {
		return false
	}
	hasInclude := len(m.Paths) > 0 || len(m.PathRegexes) > 0
	if m.AllPathsMatch {
		if !hasInclude {
			return false
		}
		for _, f := range files {
			if !matchesFileRules(m, f) {
				return false
			}
		}
		return true
	}
	for _, f := range files {
		if len(m.ExcludePaths) > 0 && MatchAnyGlob(m.ExcludePaths, f) {
			return false
		}
		if hasInclude && !matchesFileRules(m, f) {
			return false
		}
	}
	return true
}

func (c *Config) countDirs(idx int, files []string, ignoreLower bool) int {
	dirs := map[string]bool{}
	for _, f := range files {
		if ignoreLower && c.matchesLowerAllowlistFile(idx, f) {
			continue
		}
		dirs[path.Dir(f)] = true
	}
	return len(dirs)
}

func (c *Config) matchesLowerAllowlistFile(idx int, file string) bool {
	for j := 0; j < idx; j++ {
		t := c.Levels.Tiers[j]
		if t.matchDisabled || t.Kind != "allowlist" {
			continue
		}
		if !t.Match.AllPathsMatch && !(c.Version == 1 && t.ID == "L0") {
			continue
		}
		if matchesFileRules(t.Match, file) {
			return true
		}
	}
	return false
}

func matchesPRGuard(g PRGuard, files []string) bool {
	for _, f := range files {
		if MatchAnyGlob(g.MatchPaths, f) {
			if len(g.ExcludePaths) == 0 || !MatchAnyGlob(g.ExcludePaths, f) {
				return true
			}
		}
	}
	return false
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
