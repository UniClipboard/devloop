// Package policy loads, validates, and evaluates repository-owned DevLoop policy (.github/devloop.yml).
package policy

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// DefaultPath is the canonical repository-relative location of the DevLoop policy file.
const DefaultPath = ".github/devloop.yml"

// Config represents a parsed and validated .github/devloop.yml document.
type Config struct {
	Version      int                `yaml:"version" json:"version"`
	Repository   RepositoryConfig   `yaml:"repository" json:"repository"`
	Levels       LevelsConfig       `yaml:"levels" json:"levels"`
	PRGuards     []PRGuard          `yaml:"pr_guards" json:"pr_guards,omitempty"`
	Verification VerificationConfig `yaml:"verification" json:"verification"`
	Invariants   []Invariant        `yaml:"invariants" json:"invariants,omitempty"`
	CI           CIConfig           `yaml:"ci" json:"ci"`
	Lifecycle    LifecycleConfig    `yaml:"lifecycle" json:"lifecycle"`
	Reviews      ReviewsConfig      `yaml:"reviews" json:"reviews"`

	v1HasTiers bool
}

type RepositoryConfig struct {
	DefaultBranch      string             `yaml:"default_branch" json:"default_branch,omitempty"`
	DispatchLabel      string             `yaml:"dispatch_label" json:"dispatch_label"`
	TransitionWorkflow string             `yaml:"transition_workflow" json:"transition_workflow"`
	Cutover            string             `yaml:"cutover" json:"cutover,omitempty"`
	Evidence           EvidenceConfig     `yaml:"evidence" json:"evidence"`
	StateLog           StateLogConfig     `yaml:"state_log" json:"state_log"`
	Capabilities       CapabilitiesConfig `yaml:"capabilities" json:"capabilities"`
}

type EvidenceConfig struct {
	Store         string `yaml:"store" json:"store"`
	IssueFallback string `yaml:"issue_fallback" json:"issue_fallback"`
}

type StateLogConfig struct {
	Store         string `yaml:"store" json:"store"`
	Notifications string `yaml:"notifications" json:"notifications"`
}

type CapabilitiesConfig struct {
	Platforms    []string `yaml:"platforms" json:"platforms"`
	Tools        []string `yaml:"tools" json:"tools"`
	Environments []string `yaml:"environments" json:"environments,omitempty"`
}

type LevelsConfig struct {
	Default     string            `yaml:"default" json:"default"`
	Escalations EscalationsConfig `yaml:"escalations" json:"escalations"`
	Tiers       []TierSpec        `yaml:"tiers" json:"tiers,omitempty"`

	// Legacy version: 1 level keys. Decoded and normalized into Tiers.
	L0 *LevelSpec `yaml:"L0" json:"L0,omitempty"`
	L1 *LevelSpec `yaml:"L1" json:"L1,omitempty"`
	L2 *LevelSpec `yaml:"L2" json:"L2,omitempty"`
	L3 *LevelSpec `yaml:"L3" json:"L3,omitempty"`
}

type EscalationsConfig struct {
	MultiOutcome    string `yaml:"multi_outcome" json:"multi_outcome"`
	ReleaseChannels string `yaml:"release_channels" json:"release_channels"`
	IndependentFlag string `yaml:"independent_flag" json:"independent_flag"`
}

// TierSpec defines one ordered risk tier in levels.tiers (lowest index 0 -> highest index N-1).
type TierSpec struct {
	ID            string      `yaml:"id" json:"id"`
	Kind          string      `yaml:"kind" json:"kind"`
	Description   string      `yaml:"description" json:"description,omitempty"`
	Match         LevelMatch  `yaml:"match" json:"match"`
	Policy        LevelPolicy `yaml:"policy" json:"policy"`
	matchDisabled bool
}

// PRGuard defines an orthogonal path-matched PR constraint composed onto any resolved tier.
type PRGuard struct {
	ID                string   `yaml:"id" json:"id"`
	Description       string   `yaml:"description" json:"description,omitempty"`
	MatchPaths        []string `yaml:"match_paths" json:"match_paths"`
	ExcludePaths      []string `yaml:"exclude_paths" json:"exclude_paths,omitempty"`
	RequirePRMedia    bool     `yaml:"require_pr_media" json:"require_pr_media,omitempty"`
	RequireHumanGate4 bool     `yaml:"require_human_gate4" json:"require_human_gate4,omitempty"`
}

type LevelSpec struct {
	Description string      `yaml:"description" json:"description,omitempty"`
	Match       LevelMatch  `yaml:"match" json:"match"`
	Policy      LevelPolicy `yaml:"policy" json:"policy"`
}

type LevelMatch struct {
	AllPathsMatch         bool     `yaml:"all_paths_match" json:"all_paths_match,omitempty"`
	Paths                 []string `yaml:"paths" json:"paths,omitempty"`
	PathRegexes           []string `yaml:"path_regexes" json:"path_regexes,omitempty"`
	ExcludePaths          []string `yaml:"exclude_paths" json:"exclude_paths,omitempty"`
	Branches              []string `yaml:"branches" json:"branches,omitempty"`
	MinFiles              int      `yaml:"min_files" json:"min_files,omitempty"`
	MaxFiles              int      `yaml:"max_files" json:"max_files,omitempty"`
	MinDirs               int      `yaml:"min_dirs" json:"min_dirs,omitempty"`
	MaxDirs               int      `yaml:"max_dirs" json:"max_dirs,omitempty"`
	IgnoreLowerAllowlists bool     `yaml:"ignore_lower_allowlists" json:"ignore_lower_allowlists,omitempty"`
	IgnoreL0Dirs          bool     `yaml:"ignore_l0_dirs" json:"ignore_l0_dirs,omitempty"`
	AllowLowerAllowlist   bool     `yaml:"allow_lower_allowlist" json:"allow_lower_allowlist,omitempty"`
}

func (m LevelMatch) ignoreLower() bool {
	return m.IgnoreLowerAllowlists || m.IgnoreL0Dirs
}

type LevelPolicy struct {
	Intake    string      `yaml:"intake" json:"intake"`
	AgentTier string      `yaml:"agent_tier" json:"agent_tier"`
	Batch     bool        `yaml:"batch" json:"batch"`
	Gates     GatesPolicy `yaml:"gates" json:"gates"`
}

type GatesPolicy struct {
	Gate1 string      `yaml:"gate1" json:"gate1"`
	Gate2 Gate2Policy `yaml:"gate2" json:"gate2"`
	Gate3 Gate3Policy `yaml:"gate3" json:"gate3"`
	Gate4 Gate4Policy `yaml:"gate4" json:"gate4"`
}

type Gate2Policy struct {
	Mode    string `yaml:"mode" json:"mode"`
	Command string `yaml:"command" json:"command,omitempty"`
}

type Gate3Policy struct {
	Mode         string `yaml:"mode" json:"mode"`
	VerifierTier string `yaml:"verifier_tier" json:"verifier_tier,omitempty"`
}

type Gate4Policy struct {
	Approve        string `yaml:"approve" json:"approve"`
	Merge          string `yaml:"merge" json:"merge"`
	RequirePRMedia bool   `yaml:"require_pr_media" json:"require_pr_media,omitempty"`
}

type VerificationConfig struct {
	Profiles []VerificationProfile `yaml:"profiles" json:"profiles,omitempty"`
}

type VerificationProfile struct {
	ID            string   `yaml:"id" json:"id"`
	MatchPaths    []string `yaml:"match_paths" json:"match_paths"`
	AppliesTo     []string `yaml:"applies_to" json:"applies_to"`
	Requires      []string `yaml:"requires" json:"requires"`
	Network       string   `yaml:"network" json:"network,omitempty"`
	Command       string   `yaml:"command" json:"command,omitempty"`
	OnUnavailable string   `yaml:"on_unavailable" json:"on_unavailable,omitempty"`
}

type Invariant struct {
	ID             string   `yaml:"id" json:"id"`
	WhenChanged    []string `yaml:"when_changed" json:"when_changed"`
	RequireChanged []string `yaml:"require_changed" json:"require_changed"`
	OnViolation    string   `yaml:"on_violation" json:"on_violation"`
	EscalateTo     string   `yaml:"escalate_to" json:"escalate_to,omitempty"`
	Message        string   `yaml:"message" json:"message,omitempty"`
}

type CIConfig struct {
	RequiredWorkflows []WorkflowRef          `yaml:"required_workflows" json:"required_workflows,omitempty"`
	AdvisoryChecks    []AdvisoryCheck        `yaml:"advisory_checks" json:"advisory_checks,omitempty"`
	ConditionalSkips  ConditionalSkipsConfig `yaml:"conditional_skips" json:"conditional_skips"`
}

type WorkflowRef struct {
	Name string `yaml:"name" json:"name"`
	Path string `yaml:"path" json:"path"`
}

type AdvisoryCheck struct {
	Name    string `yaml:"name" json:"name"`
	AppSlug string `yaml:"app_slug" json:"app_slug,omitempty"`
	BotID   int    `yaml:"bot_id" json:"bot_id,omitempty"`
}

type ConditionalSkipsConfig struct {
	AllowGitHubActionsSkipped *bool               `yaml:"allow_github_actions_skipped" json:"allow_github_actions_skipped,omitempty"`
	CodeQLLanguageMap         map[string][]string `yaml:"codeql_language_map" json:"codeql_language_map,omitempty"`
}

type LifecycleConfig struct {
	LeaseMinutes          int    `yaml:"lease_minutes" json:"lease_minutes"`
	WarnGraceMinutes      int    `yaml:"warn_grace_minutes" json:"warn_grace_minutes"`
	MaxRepairsPerProblem  int    `yaml:"max_repairs_per_problem" json:"max_repairs_per_problem"`
	RefreshIntervalActive string `yaml:"refresh_interval_active" json:"refresh_interval_active,omitempty"`
	RefreshIntervalIdle   string `yaml:"refresh_interval_idle" json:"refresh_interval_idle,omitempty"`
}

type ReviewsConfig struct {
	Enabled    bool     `yaml:"enabled" json:"enabled"`
	BotID      int      `yaml:"bot_id" json:"bot_id,omitempty"`
	Marker     string   `yaml:"marker" json:"marker,omitempty"`
	Severities []string `yaml:"severities" json:"severities,omitempty"`
	AutoEnroll bool     `yaml:"auto_enroll" json:"auto_enroll,omitempty"`
}

var (
	validV1Levels = []string{"L0", "L1", "L2", "L3"}
	validTierID   = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9._-]{0,31}$`)
	validCapName  = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,63}$`)
)

// IsValidTierID reports whether id matches the allowed tier identifier syntax.
func IsValidTierID(id string) bool {
	return validTierID.MatchString(id)
}

// Parse strictly decodes and validates a YAML policy document (version 1 or 2).
// Unknown fields are rejected fail-closed.
func Parse(data []byte) (*Config, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return nil, errors.New("empty policy document")
	}
	var cfg Config
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(&cfg); err != nil {
		return nil, fmt.Errorf("invalid policy YAML: %w", err)
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return nil, errors.New("policy YAML must contain a single document")
	}
	if cfg.Version == 1 && len(cfg.Levels.Tiers) > 0 {
		cfg.v1HasTiers = true
	}
	cfg.applyDefaults()
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return &cfg, nil
}

func (c *Config) applyDefaults() {
	if c.Repository.DispatchLabel == "" {
		c.Repository.DispatchLabel = "devloop"
	}
	if c.Repository.TransitionWorkflow == "" {
		c.Repository.TransitionWorkflow = "devloop.yml"
	}
	if c.Repository.Evidence.Store == "" {
		c.Repository.Evidence.Store = "branch"
	}
	if c.Repository.Evidence.IssueFallback == "" {
		c.Repository.Evidence.IssueFallback = "none"
	}
	if c.Repository.StateLog.Store == "" {
		c.Repository.StateLog.Store = "comment_log"
	}
	if c.Repository.StateLog.Notifications == "" {
		c.Repository.StateLog.Notifications = "human_only"
	}
	if len(c.Repository.Capabilities.Platforms) == 0 {
		c.Repository.Capabilities.Platforms = []string{"darwin", "linux", "win32"}
	}
	if len(c.Repository.Capabilities.Tools) == 0 {
		c.Repository.Capabilities.Tools = []string{"git", "gh", "go", "bun"}
	}

	if c.Version == 1 && !c.v1HasTiers {
		c.normalizeV1Levels()
	} else if c.Version == 2 {
		c.applyV2LevelDefaults()
	}

	if c.CI.ConditionalSkips.AllowGitHubActionsSkipped == nil {
		t := true
		c.CI.ConditionalSkips.AllowGitHubActionsSkipped = &t
	}
	if c.Lifecycle.LeaseMinutes == 0 {
		c.Lifecycle.LeaseMinutes = 30
	}
	if c.Lifecycle.WarnGraceMinutes == 0 {
		c.Lifecycle.WarnGraceMinutes = 15
	}
	if c.Lifecycle.MaxRepairsPerProblem == 0 {
		c.Lifecycle.MaxRepairsPerProblem = 2
	}
	if c.Lifecycle.RefreshIntervalActive == "" {
		c.Lifecycle.RefreshIntervalActive = "30s"
	}
	if c.Lifecycle.RefreshIntervalIdle == "" {
		c.Lifecycle.RefreshIntervalIdle = "5m"
	}
	for i := range c.Verification.Profiles {
		p := &c.Verification.Profiles[i]
		if len(p.AppliesTo) == 0 {
			p.AppliesTo = []string{"gate2", "gate3"}
		}
		if p.Network == "" {
			p.Network = "online"
		}
		if p.OnUnavailable == "" {
			p.OnUnavailable = "queue"
		}
	}
	top := c.TopLevel()
	for i := range c.Invariants {
		inv := &c.Invariants[i]
		if inv.OnViolation == "" {
			inv.OnViolation = "escalate"
		}
		if inv.OnViolation == "escalate" && inv.EscalateTo == "" {
			inv.EscalateTo = top
		}
	}
}

func (c *Config) normalizeV1Levels() {
	referenced := map[string]bool{}
	for _, ref := range []string{
		c.Levels.Default,
		c.Levels.Escalations.MultiOutcome,
		c.Levels.Escalations.ReleaseChannels,
		c.Levels.Escalations.IndependentFlag,
	} {
		if ref != "" {
			referenced[ref] = true
		}
	}
	for _, inv := range c.Invariants {
		if inv.EscalateTo != "" {
			referenced[inv.EscalateTo] = true
		}
	}

	v1Entries := []struct {
		id   string
		kind string
		spec *LevelSpec
	}{
		{"L0", "allowlist", c.Levels.L0},
		{"L1", "allowlist", c.Levels.L1},
		{"L2", "escalate", c.Levels.L2},
		{"L3", "escalate", c.Levels.L3},
	}

	tiers := make([]TierSpec, 0, 4)
	for _, entry := range v1Entries {
		if entry.spec != nil {
			applyV1LevelPolicyDefaults(entry.id, &entry.spec.Policy)
			m := entry.spec.Match
			if m.IgnoreL0Dirs {
				m.IgnoreLowerAllowlists = true
			}
			if entry.id == "L2" {
				m.AllowLowerAllowlist = true
			}
			tiers = append(tiers, TierSpec{
				ID:          entry.id,
				Kind:        entry.kind,
				Description: entry.spec.Description,
				Match:       m,
				Policy:      entry.spec.Policy,
			})
		} else if referenced[entry.id] && entry.id != "L3" {
			// Preserve backward compatibility for v1 policies that explicitly reference
			// an omitted L0/L1/L2 level (e.g. default: L1 without an L1 block).
			var p LevelPolicy
			applyV1LevelPolicyDefaults(entry.id, &p)
			tiers = append(tiers, TierSpec{
				ID:            entry.id,
				Kind:          entry.kind,
				Policy:        p,
				matchDisabled: true,
			})
		}
	}
	c.Levels.Tiers = tiers

	if c.Levels.Default == "" {
		switch {
		case c.Levels.L1 != nil:
			c.Levels.Default = "L1"
		case c.Levels.L2 != nil:
			c.Levels.Default = "L2"
		case c.Levels.L0 != nil:
			c.Levels.Default = "L0"
		case c.Levels.L3 != nil:
			c.Levels.Default = "L3"
		default:
			c.Levels.Default = "L1"
		}
	}
	defaultEsc := "L3"
	if c.Levels.L2 != nil {
		defaultEsc = "L2"
	}
	if c.Levels.Escalations.MultiOutcome == "" {
		c.Levels.Escalations.MultiOutcome = defaultEsc
	}
	if c.Levels.Escalations.ReleaseChannels == "" {
		c.Levels.Escalations.ReleaseChannels = defaultEsc
	}
	if c.Levels.Escalations.IndependentFlag == "" {
		c.Levels.Escalations.IndependentFlag = defaultEsc
	}
}

func (c *Config) applyV2LevelDefaults() {
	for i := range c.Levels.Tiers {
		t := &c.Levels.Tiers[i]
		if t.Match.IgnoreL0Dirs {
			t.Match.IgnoreLowerAllowlists = true
		}
		isTop := i == len(c.Levels.Tiers)-1
		applyV2TierPolicyDefaults(t.Kind, isTop, &t.Policy)
	}
	if len(c.Levels.Tiers) == 0 {
		return
	}
	if c.Levels.Default == "" {
		c.Levels.Default = c.Levels.Tiers[0].ID
	}
	defaultEsc := c.lowestEscalateID()
	if defaultEsc == "" {
		defaultEsc = c.TopLevel()
	}
	if c.Levels.Escalations.MultiOutcome == "" {
		c.Levels.Escalations.MultiOutcome = defaultEsc
	}
	if c.Levels.Escalations.ReleaseChannels == "" {
		c.Levels.Escalations.ReleaseChannels = defaultEsc
	}
	if c.Levels.Escalations.IndependentFlag == "" {
		c.Levels.Escalations.IndependentFlag = defaultEsc
	}
}

func applyV2TierPolicyDefaults(kind string, isTop bool, p *LevelPolicy) {
	if isTop {
		if p.Intake == "" {
			p.Intake = "coordinator"
		}
		if p.AgentTier == "" {
			p.AgentTier = "reasoning"
		}
		if p.Gates.Gate1 == "" {
			p.Gates.Gate1 = "required_human"
		}
		if p.Gates.Gate2.Mode == "" {
			p.Gates.Gate2.Mode = "local_cmd"
		}
		if p.Gates.Gate3.Mode == "" {
			p.Gates.Gate3.Mode = "independent"
		}
		if p.Gates.Gate3.Mode == "independent" && p.Gates.Gate3.VerifierTier == "" {
			p.Gates.Gate3.VerifierTier = "verifier"
		}
		if p.Gates.Gate4.Approve == "" {
			p.Gates.Gate4.Approve = "human"
		}
		if p.Gates.Gate4.Merge == "" {
			p.Gates.Gate4.Merge = "manual"
		}
		return
	}
	if kind == "escalate" {
		if p.Intake == "" {
			p.Intake = "daemon"
		}
		if p.AgentTier == "" {
			p.AgentTier = "standard"
		}
		if p.Gates.Gate1 == "" {
			p.Gates.Gate1 = "on_plan"
		}
		if p.Gates.Gate2.Mode == "" {
			p.Gates.Gate2.Mode = "local_cmd"
		}
		if p.Gates.Gate3.Mode == "" {
			p.Gates.Gate3.Mode = "independent"
		}
		if p.Gates.Gate3.Mode == "independent" && p.Gates.Gate3.VerifierTier == "" {
			p.Gates.Gate3.VerifierTier = "verifier"
		}
		if p.Gates.Gate4.Approve == "" {
			p.Gates.Gate4.Approve = "auto"
		}
		if p.Gates.Gate4.Merge == "" {
			p.Gates.Gate4.Merge = "auto_squash"
		}
		return
	}
	// allowlist default
	if p.Intake == "" {
		p.Intake = "daemon"
	}
	if p.AgentTier == "" {
		p.AgentTier = "fast"
	}
	if p.Gates.Gate1 == "" {
		p.Gates.Gate1 = "on_plan"
	}
	if p.Gates.Gate2.Mode == "" {
		p.Gates.Gate2.Mode = "local_cmd"
	}
	if p.Gates.Gate3.Mode == "" {
		p.Gates.Gate3.Mode = "ci_only"
	}
	if p.Gates.Gate4.Approve == "" {
		p.Gates.Gate4.Approve = "auto"
	}
	if p.Gates.Gate4.Merge == "" {
		p.Gates.Gate4.Merge = "auto_squash"
	}
}

func applyV1LevelPolicyDefaults(level string, p *LevelPolicy) {
	switch level {
	case "L0":
		if p.Intake == "" {
			p.Intake = "daemon"
		}
		if p.AgentTier == "" {
			p.AgentTier = "fast"
		}
		if p.Gates.Gate1 == "" {
			p.Gates.Gate1 = "on_plan"
		}
		if p.Gates.Gate2.Mode == "" {
			p.Gates.Gate2.Mode = "ci_only"
		}
		if p.Gates.Gate3.Mode == "" {
			p.Gates.Gate3.Mode = "ci_only"
		}
		if p.Gates.Gate4.Approve == "" {
			p.Gates.Gate4.Approve = "auto"
		}
		if p.Gates.Gate4.Merge == "" {
			p.Gates.Gate4.Merge = "auto_squash"
		}
	case "L1":
		if p.Intake == "" {
			p.Intake = "daemon"
		}
		if p.AgentTier == "" {
			p.AgentTier = "fast"
		}
		if p.Gates.Gate1 == "" {
			p.Gates.Gate1 = "on_plan"
		}
		if p.Gates.Gate2.Mode == "" {
			p.Gates.Gate2.Mode = "local_cmd"
		}
		if p.Gates.Gate3.Mode == "" {
			p.Gates.Gate3.Mode = "ci_only"
		}
		if p.Gates.Gate4.Approve == "" {
			p.Gates.Gate4.Approve = "auto"
		}
		if p.Gates.Gate4.Merge == "" {
			p.Gates.Gate4.Merge = "auto_squash"
		}
	case "L2":
		if p.Intake == "" {
			p.Intake = "daemon"
		}
		if p.AgentTier == "" {
			p.AgentTier = "standard"
		}
		if p.Gates.Gate1 == "" {
			p.Gates.Gate1 = "on_plan"
		}
		if p.Gates.Gate2.Mode == "" {
			p.Gates.Gate2.Mode = "local_cmd"
		}
		if p.Gates.Gate3.Mode == "" {
			p.Gates.Gate3.Mode = "independent"
		}
		if p.Gates.Gate3.VerifierTier == "" {
			p.Gates.Gate3.VerifierTier = "verifier"
		}
		if p.Gates.Gate4.Approve == "" {
			p.Gates.Gate4.Approve = "auto"
		}
		if p.Gates.Gate4.Merge == "" {
			p.Gates.Gate4.Merge = "auto_squash"
		}
	case "L3":
		if p.Intake == "" {
			p.Intake = "coordinator"
		}
		if p.AgentTier == "" {
			p.AgentTier = "reasoning"
		}
		if p.Gates.Gate1 == "" {
			p.Gates.Gate1 = "required_human"
		}
		if p.Gates.Gate2.Mode == "" {
			p.Gates.Gate2.Mode = "local_cmd"
		}
		if p.Gates.Gate3.Mode == "" {
			p.Gates.Gate3.Mode = "same_actor"
		}
		if p.Gates.Gate4.Approve == "" {
			p.Gates.Gate4.Approve = "human"
		}
		if p.Gates.Gate4.Merge == "" {
			p.Gates.Gate4.Merge = "manual"
		}
	}
}

// Validate checks every constraint fail-closed.
func (c *Config) Validate() error {
	if c.Version != 1 && c.Version != 2 {
		return fmt.Errorf("unsupported policy version %d (expected 1 or 2)", c.Version)
	}
	if strings.TrimSpace(c.Repository.DispatchLabel) == "" {
		return errors.New("repository.dispatch_label must be non-empty")
	}
	if strings.TrimSpace(c.Repository.TransitionWorkflow) == "" || strings.Contains(c.Repository.TransitionWorkflow, "/") {
		return errors.New("repository.transition_workflow must be a workflow filename")
	}
	if c.Repository.Cutover != "" {
		if _, err := time.Parse(time.RFC3339Nano, c.Repository.Cutover); err != nil {
			return fmt.Errorf("invalid repository.cutover timestamp: %w", err)
		}
	}
	if !slices.Contains([]string{"branch", "artifact"}, c.Repository.Evidence.Store) {
		return fmt.Errorf("invalid repository.evidence.store %q (expected branch or artifact)", c.Repository.Evidence.Store)
	}
	if !slices.Contains([]string{"none", "branch"}, c.Repository.Evidence.IssueFallback) {
		return fmt.Errorf("invalid repository.evidence.issue_fallback %q (expected none or branch)", c.Repository.Evidence.IssueFallback)
	}
	if !slices.Contains([]string{"comment_log", "single_comment", "issue_artifact", "protected_branch"}, c.Repository.StateLog.Store) {
		return fmt.Errorf("invalid repository.state_log.store %q (expected comment_log, single_comment, issue_artifact or protected_branch)", c.Repository.StateLog.Store)
	}
	if !slices.Contains([]string{"human_only", "silent"}, c.Repository.StateLog.Notifications) {
		return fmt.Errorf("invalid repository.state_log.notifications %q (expected human_only or silent)", c.Repository.StateLog.Notifications)
	}
	knownCaps := map[string]bool{}
	for _, group := range []struct {
		name string
		vals []string
	}{
		{"platforms", c.Repository.Capabilities.Platforms},
		{"tools", c.Repository.Capabilities.Tools},
		{"environments", c.Repository.Capabilities.Environments},
	} {
		for _, v := range group.vals {
			if !validCapName.MatchString(v) {
				return fmt.Errorf("invalid capability %q in repository.capabilities.%s", v, group.name)
			}
			knownCaps[v] = true
		}
	}

	if c.Version == 1 {
		if c.v1HasTiers {
			return errors.New("levels.tiers requires policy version 2")
		}
		if c.Levels.L3 == nil {
			return errors.New("levels.L3 must be defined")
		}
		if !slices.Contains(validV1Levels, c.Levels.Default) {
			return fmt.Errorf("invalid levels.default %q", c.Levels.Default)
		}
		for name, lvl := range map[string]string{
			"multi_outcome":    c.Levels.Escalations.MultiOutcome,
			"release_channels": c.Levels.Escalations.ReleaseChannels,
			"independent_flag": c.Levels.Escalations.IndependentFlag,
		} {
			if !slices.Contains(validV1Levels, lvl) {
				return fmt.Errorf("invalid levels.escalations.%s %q", name, lvl)
			}
		}
		// Ensure Tiers is populated even when Config was constructed directly in Go.
		if len(c.Levels.Tiers) == 0 {
			c.normalizeV1Levels()
		}
	} else {
		if c.Levels.L0 != nil || c.Levels.L1 != nil || c.Levels.L2 != nil || c.Levels.L3 != nil {
			return errors.New("levels.L0-L3 keys require policy version 1; use levels.tiers in version 2")
		}
		if len(c.Levels.Tiers) == 0 {
			return errors.New("levels.tiers must contain at least one tier")
		}
	}

	seenTiers := map[string]bool{}
	for i := range c.Levels.Tiers {
		t := &c.Levels.Tiers[i]
		if !validTierID.MatchString(t.ID) {
			return fmt.Errorf("invalid tier id %q in levels.tiers[%d]", t.ID, i)
		}
		if seenTiers[t.ID] {
			return fmt.Errorf("duplicate tier id %q in levels.tiers", t.ID)
		}
		seenTiers[t.ID] = true
		if !slices.Contains([]string{"allowlist", "escalate"}, t.Kind) {
			return fmt.Errorf("levels.%s.kind invalid: %q (expected allowlist or escalate)", t.ID, t.Kind)
		}
		if t.Match.AllowLowerAllowlist && t.Kind != "escalate" {
			return fmt.Errorf("levels.%s.match.allow_lower_allowlist is only valid on escalate tiers", t.ID)
		}
		if err := validateLevelSpec(t.ID, &LevelSpec{
			Description: t.Description,
			Match:       t.Match,
			Policy:      t.Policy,
		}); err != nil {
			return err
		}
	}

	if !c.HasLevel(c.Levels.Default) {
		return fmt.Errorf("invalid levels.default %q (not a declared tier)", c.Levels.Default)
	}
	for name, lvl := range map[string]string{
		"multi_outcome":    c.Levels.Escalations.MultiOutcome,
		"release_channels": c.Levels.Escalations.ReleaseChannels,
		"independent_flag": c.Levels.Escalations.IndependentFlag,
	} {
		if !c.HasLevel(lvl) {
			return fmt.Errorf("invalid levels.escalations.%s %q (not a declared tier)", name, lvl)
		}
	}

	// Security invariants on the highest-ranked tier.
	top := c.Levels.Tiers[len(c.Levels.Tiers)-1]
	if top.Policy.Gates.Gate4.Merge != "manual" {
		return fmt.Errorf("top level %s policy.gates.gate4.merge must be manual", top.ID)
	}
	if top.Policy.Gates.Gate4.Approve != "human" {
		return fmt.Errorf("top level %s policy.gates.gate4.approve must be human", top.ID)
	}
	if top.Policy.Batch {
		return fmt.Errorf("top level %s policy.batch cannot be true", top.ID)
	}

	// Validate orthogonal pr_guards.
	seenGuards := map[string]bool{}
	for _, g := range c.PRGuards {
		if !validCapName.MatchString(g.ID) {
			return fmt.Errorf("invalid pr_guard id %q", g.ID)
		}
		if seenGuards[g.ID] {
			return fmt.Errorf("duplicate pr_guard id %q", g.ID)
		}
		seenGuards[g.ID] = true
		if len(g.MatchPaths) == 0 {
			return fmt.Errorf("pr_guard %q requires at least one match_paths pattern", g.ID)
		}
		for _, pat := range g.MatchPaths {
			if err := ValidateGlob(pat); err != nil {
				return fmt.Errorf("pr_guard %q match_paths: %w", g.ID, err)
			}
		}
		for _, pat := range g.ExcludePaths {
			if err := ValidateGlob(pat); err != nil {
				return fmt.Errorf("pr_guard %q exclude_paths: %w", g.ID, err)
			}
		}
	}

	seenProfiles := map[string]bool{}
	for _, p := range c.Verification.Profiles {
		if !validCapName.MatchString(p.ID) {
			return fmt.Errorf("invalid verification profile id %q", p.ID)
		}
		if seenProfiles[p.ID] {
			return fmt.Errorf("duplicate verification profile id %q", p.ID)
		}
		seenProfiles[p.ID] = true
		if len(p.MatchPaths) == 0 {
			return fmt.Errorf("verification profile %q requires at least one match_paths pattern", p.ID)
		}
		for _, pat := range p.MatchPaths {
			if err := ValidateGlob(pat); err != nil {
				return fmt.Errorf("verification profile %q: %w", p.ID, err)
			}
		}
		for _, g := range p.AppliesTo {
			if !slices.Contains([]string{"gate2", "gate3"}, g) {
				return fmt.Errorf("verification profile %q has invalid applies_to %q", p.ID, g)
			}
		}
		if len(p.Requires) == 0 {
			return fmt.Errorf("verification profile %q must require at least one capability", p.ID)
		}
		for _, req := range p.Requires {
			if !knownCaps[req] {
				return fmt.Errorf("verification profile %q requires undeclared capability %q", p.ID, req)
			}
		}
		if !slices.Contains([]string{"offline", "online"}, p.Network) {
			return fmt.Errorf("verification profile %q has invalid network %q", p.ID, p.Network)
		}
		if !slices.Contains([]string{"queue", "block_environment", "block_device", "skip_with_reason"}, p.OnUnavailable) {
			return fmt.Errorf("verification profile %q has invalid on_unavailable %q", p.ID, p.OnUnavailable)
		}
	}

	seenInv := map[string]bool{}
	for _, inv := range c.Invariants {
		if !validCapName.MatchString(inv.ID) {
			return fmt.Errorf("invalid invariant id %q", inv.ID)
		}
		if seenInv[inv.ID] {
			return fmt.Errorf("duplicate invariant id %q", inv.ID)
		}
		seenInv[inv.ID] = true
		if len(inv.WhenChanged) == 0 || len(inv.RequireChanged) == 0 {
			return fmt.Errorf("invariant %q requires when_changed and require_changed", inv.ID)
		}
		for _, pat := range append(slices.Clone(inv.WhenChanged), inv.RequireChanged...) {
			if err := ValidateGlob(pat); err != nil {
				return fmt.Errorf("invariant %q: %w", inv.ID, err)
			}
		}
		if !slices.Contains([]string{"escalate", "block"}, inv.OnViolation) {
			return fmt.Errorf("invariant %q has invalid on_violation %q", inv.ID, inv.OnViolation)
		}
		if inv.OnViolation == "escalate" && !c.HasLevel(inv.EscalateTo) {
			return fmt.Errorf("invariant %q has invalid escalate_to %q", inv.ID, inv.EscalateTo)
		}
	}

	for _, wf := range c.CI.RequiredWorkflows {
		if strings.TrimSpace(wf.Name) == "" || strings.TrimSpace(wf.Path) == "" {
			return errors.New("ci.required_workflows entries require name and path")
		}
	}
	for _, adv := range c.CI.AdvisoryChecks {
		if strings.TrimSpace(adv.Name) == "" {
			return errors.New("ci.advisory_checks entries require name")
		}
	}

	if c.Lifecycle.LeaseMinutes <= 0 || c.Lifecycle.WarnGraceMinutes <= 0 || c.Lifecycle.MaxRepairsPerProblem <= 0 {
		return errors.New("lifecycle durations and max_repairs_per_problem must be positive")
	}
	if d, err := time.ParseDuration(c.Lifecycle.RefreshIntervalActive); err != nil || d <= 0 {
		return fmt.Errorf("invalid lifecycle.refresh_interval_active %q", c.Lifecycle.RefreshIntervalActive)
	}
	if d, err := time.ParseDuration(c.Lifecycle.RefreshIntervalIdle); err != nil || d <= 0 {
		return fmt.Errorf("invalid lifecycle.refresh_interval_idle %q", c.Lifecycle.RefreshIntervalIdle)
	}
	if c.Reviews.Enabled && c.Reviews.BotID <= 0 {
		return errors.New("reviews.bot_id must be positive when reviews.enabled is true")
	}
	return nil
}

func validateLevelSpec(name string, s *LevelSpec) error {
	for _, pat := range s.Match.Paths {
		if err := ValidateGlob(pat); err != nil {
			return fmt.Errorf("levels.%s.match.paths: %w", name, err)
		}
	}
	for _, expr := range s.Match.PathRegexes {
		if _, err := regexp.Compile(expr); err != nil {
			return fmt.Errorf("levels.%s.match.path_regexes %q: %w", name, expr, err)
		}
	}
	for _, pat := range s.Match.ExcludePaths {
		if err := ValidateGlob(pat); err != nil {
			return fmt.Errorf("levels.%s.match.exclude_paths: %w", name, err)
		}
	}
	for _, pat := range s.Match.Branches {
		if err := ValidateGlob(pat); err != nil {
			return fmt.Errorf("levels.%s.match.branches: %w", name, err)
		}
	}
	if s.Match.MinFiles < 0 || s.Match.MaxFiles < 0 || s.Match.MinDirs < 0 || s.Match.MaxDirs < 0 {
		return fmt.Errorf("levels.%s.match counts cannot be negative", name)
	}
	p := s.Policy
	if !slices.Contains([]string{"daemon", "coordinator"}, p.Intake) {
		return fmt.Errorf("levels.%s.policy.intake invalid: %q", name, p.Intake)
	}
	if !validCapName.MatchString(p.AgentTier) {
		return fmt.Errorf("levels.%s.policy.agent_tier invalid: %q", name, p.AgentTier)
	}
	if !slices.Contains([]string{"off", "on_plan", "required_human"}, p.Gates.Gate1) {
		return fmt.Errorf("levels.%s.policy.gates.gate1 invalid: %q", name, p.Gates.Gate1)
	}
	if !slices.Contains([]string{"ci_only", "local_cmd"}, p.Gates.Gate2.Mode) {
		return fmt.Errorf("levels.%s.policy.gates.gate2.mode invalid: %q", name, p.Gates.Gate2.Mode)
	}
	if !slices.Contains([]string{"ci_only", "same_actor", "independent"}, p.Gates.Gate3.Mode) {
		return fmt.Errorf("levels.%s.policy.gates.gate3.mode invalid: %q", name, p.Gates.Gate3.Mode)
	}
	if p.Gates.Gate3.VerifierTier != "" && !validCapName.MatchString(p.Gates.Gate3.VerifierTier) {
		return fmt.Errorf("levels.%s.policy.gates.gate3.verifier_tier invalid: %q", name, p.Gates.Gate3.VerifierTier)
	}
	if !slices.Contains([]string{"auto", "human"}, p.Gates.Gate4.Approve) {
		return fmt.Errorf("levels.%s.policy.gates.gate4.approve invalid: %q", name, p.Gates.Gate4.Approve)
	}
	if !slices.Contains([]string{"auto_squash", "manual"}, p.Gates.Gate4.Merge) {
		return fmt.Errorf("levels.%s.policy.gates.gate4.merge invalid: %q", name, p.Gates.Gate4.Merge)
	}
	return nil
}

// RankOf returns the 0-based ordered index of tier id, or -1 if not declared.
func (c *Config) RankOf(id string) int {
	for i := range c.Levels.Tiers {
		if c.Levels.Tiers[i].ID == id {
			return i
		}
	}
	return -1
}

// HasLevel reports whether id is a declared tier in c.
func (c *Config) HasLevel(id string) bool {
	return c.RankOf(id) >= 0
}

// LowestLevel returns the lowest-ranked tier ID.
func (c *Config) LowestLevel() string {
	if len(c.Levels.Tiers) == 0 {
		return ""
	}
	return c.Levels.Tiers[0].ID
}

// TopLevel returns the highest-ranked tier ID.
func (c *Config) TopLevel() string {
	if len(c.Levels.Tiers) == 0 {
		return ""
	}
	return c.Levels.Tiers[len(c.Levels.Tiers)-1].ID
}

// MaxLevel returns the higher-ranked tier ID according to c.Levels.Tiers order.
func (c *Config) MaxLevel(a, b string) string {
	ra, rb := c.RankOf(a), c.RankOf(b)
	if ra < 0 {
		return b
	}
	if rb < 0 {
		return a
	}
	if ra >= rb {
		return a
	}
	return b
}

// TierIDs returns the ordered slice of declared tier IDs (lowest to highest).
func (c *Config) TierIDs() []string {
	ids := make([]string, 0, len(c.Levels.Tiers))
	for _, t := range c.Levels.Tiers {
		if t.matchDisabled {
			continue
		}
		ids = append(ids, t.ID)
	}
	return ids
}

func (c *Config) lowestEscalateRank() int {
	for i, t := range c.Levels.Tiers {
		if !t.matchDisabled && t.Kind == "escalate" {
			return i
		}
	}
	return -1
}

func (c *Config) lowestEscalateID() string {
	if idx := c.lowestEscalateRank(); idx >= 0 {
		return c.Levels.Tiers[idx].ID
	}
	return ""
}

func (c *Config) hasActiveAllowlist() bool {
	for _, t := range c.Levels.Tiers {
		if !t.matchDisabled && t.Kind == "allowlist" {
			return true
		}
	}
	return false
}

// MayRequirePRMedia reports whether any declared tier or PR guard can require PR visual media.
func (c *Config) MayRequirePRMedia() bool {
	for _, t := range c.Levels.Tiers {
		if t.Policy.Gates.Gate4.RequirePRMedia {
			return true
		}
	}
	for _, g := range c.PRGuards {
		if g.RequirePRMedia {
			return true
		}
	}
	return false
}

// LevelSpecFor returns the LevelSpec for level, falling back fail-closed to the top tier if unknown.
func (c *Config) LevelSpecFor(level string) LevelSpec {
	for _, t := range c.Levels.Tiers {
		if t.ID == level {
			return LevelSpec{
				Description: t.Description,
				Match:       t.Match,
				Policy:      t.Policy,
			}
		}
	}
	if len(c.Levels.Tiers) > 0 {
		top := c.Levels.Tiers[len(c.Levels.Tiers)-1]
		return LevelSpec{
			Description: top.Description,
			Match:       top.Match,
			Policy:      top.Policy,
		}
	}
	var out LevelSpec
	applyV2TierPolicyDefaults("escalate", true, &out.Policy)
	return out
}

// ActiveRefreshDuration returns the parsed active refresh duration.
func (c *Config) ActiveRefreshDuration() time.Duration {
	d, err := time.ParseDuration(c.Lifecycle.RefreshIntervalActive)
	if err != nil || d <= 0 {
		return 30 * time.Second
	}
	return d
}

// IdleRefreshDuration returns the parsed idle refresh duration.
func (c *Config) IdleRefreshDuration() time.Duration {
	d, err := time.ParseDuration(c.Lifecycle.RefreshIntervalIdle)
	if err != nil || d <= 0 {
		return 5 * time.Minute
	}
	return d
}

// AllCapabilities returns the deduplicated union of declared platforms, tools, and environments.
func (c *Config) AllCapabilities() []string {
	all := make([]string, 0, len(c.Repository.Capabilities.Platforms)+len(c.Repository.Capabilities.Tools)+len(c.Repository.Capabilities.Environments))
	all = append(all, c.Repository.Capabilities.Platforms...)
	all = append(all, c.Repository.Capabilities.Tools...)
	all = append(all, c.Repository.Capabilities.Environments...)
	slices.Sort(all)
	return slices.Compact(all)
}

// AllowConditionalSkips reports whether optional GitHub Actions skipped jobs may be auto-explained.
func (c *Config) AllowConditionalSkips() bool {
	return c.CI.ConditionalSkips.AllowGitHubActionsSkipped == nil || *c.CI.ConditionalSkips.AllowGitHubActionsSkipped
}

// BuiltinDefault returns the backward-compatible built-in policy used when a repository
// has not yet added .github/devloop.yml. It preserves existing UniClipboard classification
// and CI parity so existing tests and repositories continue working seamlessly.
func BuiltinDefault() *Config {
	allowSkips := true
	cfg := &Config{
		Version: 1,
		Repository: RepositoryConfig{
			DispatchLabel:      "devloop",
			TransitionWorkflow: "devloop.yml",
			Evidence: EvidenceConfig{
				Store:         "branch",
				IssueFallback: "none",
			},
			StateLog: StateLogConfig{
				Store:         "comment_log",
				Notifications: "human_only",
			},
			Capabilities: CapabilitiesConfig{
				Platforms: []string{"darwin", "linux", "win32"},
				Tools:     []string{"git", "gh", "go", "bun"},
			},
		},
		Levels: LevelsConfig{
			Default: "L1",
			Escalations: EscalationsConfig{
				MultiOutcome:    "L2",
				ReleaseChannels: "L2",
				IndependentFlag: "L2",
			},
			L0: &LevelSpec{
				Description: "Allowlisted documentation and localization files",
				Match: LevelMatch{
					AllPathsMatch: true,
					MaxFiles:      7,
					PathRegexes: []string{
						`^((docs/guidelines|docs-site/content/docs)/.*\.mdx?|docs-site/public/images/docs/.*\.png|app/expo/src/i18n/locales/.*\.json|app/desktop/internal/i18n/locales\.json|(LESSONS|README|README_zh|CONTRIBUTING)\.md)$`,
					},
				},
				Policy: LevelPolicy{
					Intake:    "daemon",
					AgentTier: "fast",
					Batch:     true,
					Gates: GatesPolicy{
						Gate1: "on_plan",
						Gate2: Gate2Policy{Mode: "local_cmd"},
						Gate3: Gate3Policy{Mode: "ci_only"},
						Gate4: Gate4Policy{Approve: "auto", Merge: "auto_squash"},
					},
				},
			},
			L1: &LevelSpec{
				Description: "Small single-directory local changes",
				Match: LevelMatch{
					MaxFiles:     4,
					MaxDirs:      1,
					IgnoreL0Dirs: true,
					ExcludePaths: []string{
						".github/**",
						"release/**",
						"engine/**",
						"app/**",
					},
				},
				Policy: LevelPolicy{
					Intake:    "daemon",
					AgentTier: "fast",
					Batch:     true,
					Gates: GatesPolicy{
						Gate1: "on_plan",
						Gate2: Gate2Policy{Mode: "local_cmd"},
						Gate3: Gate3Policy{Mode: "ci_only"},
						Gate4: Gate4Policy{Approve: "auto", Merge: "auto_squash"},
					},
				},
			},
			L2: &LevelSpec{
				Description: "Cross-module, UI, or larger functional changes",
				Match: LevelMatch{
					MinFiles:     5,
					MinDirs:      2,
					IgnoreL0Dirs: true,
					Paths: []string{
						"app/**",
						"engine/internal/**",
					},
					PathRegexes: []string{
						`(^|/)(ui|desktopui|boardui|views|screens|components)/|\.(tsx|jsx|css|vue|svelte)$`,
					},
				},
				Policy: LevelPolicy{
					Intake:    "daemon",
					AgentTier: "standard",
					Batch:     false,
					Gates: GatesPolicy{
						Gate1: "on_plan",
						Gate2: Gate2Policy{Mode: "local_cmd"},
						Gate3: Gate3Policy{Mode: "independent", VerifierTier: "verifier"},
						Gate4: Gate4Policy{Approve: "auto", Merge: "auto_squash"},
					},
				},
			},
			L3: &LevelSpec{
				Description: "Contracts, controls, security, dependencies, or large refactors",
				Match: LevelMatch{
					MinFiles: 25,
					Branches: []string{"release/*"},
					Paths: []string{
						DefaultPath,
						"devloop",
						"**/AGENTS.md",
						"**/go.mod", "**/go.sum", "**/go.work", "**/go.work.sum",
						"**/package.json", "**/package-lock.json", "**/bun.lock", "**/bun.lockb",
						"**/yarn.lock", "**/pnpm-lock.yaml",
						"**/Package.swift", "**/Package.resolved",
						"**/Gemfile", "**/Gemfile.lock", "**/libs.versions.toml",
						"**/Cargo.toml", "**/Cargo.lock",
						"**/requirements.txt", "**/pyproject.toml", "**/uv.lock",
						"**/flake.nix", "**/flake.lock", "**/skills-lock.json",
						"**/Podfile", "**/Podfile.lock",
						"engine/**",
					},
					ExcludePaths: []string{
						"engine/internal/**",
					},
					PathRegexes: []string{
						`(?i)(^|/)(architecture|auth|billing|cloudauth|crypto|e2ee|identity|metrics|observability|otlp|pairing|posthog|relay|relayclient|relaycrypto|relayserver|release|releaseinfo|secret|security|tailcat|telemetry|trust)([/_.-]|$)`,
						`^(docs/(contracts|decisions|architecture)|\.github/(workflows|actions)|tools/(issuebus|release|package|enginecheck)|\.agents/skills/dev-loop|release|nix|\.archify)/|\.(gradle(\.kts)?|podspec(\.json)?)$`,
					},
				},
				Policy: LevelPolicy{
					Intake:    "coordinator",
					AgentTier: "reasoning",
					Batch:     false,
					Gates: GatesPolicy{
						Gate1: "required_human",
						Gate2: Gate2Policy{Mode: "local_cmd"},
						Gate3: Gate3Policy{Mode: "same_actor"},
						Gate4: Gate4Policy{Approve: "human", Merge: "manual"},
					},
				},
			},
		},
		Invariants: []Invariant{
			{
				ID:             "missing_nix_vendor_hash_update",
				WhenChanged:    []string{"go.mod", "go.sum"},
				RequireChanged: []string{"nix/package.nix", "nix/unic.nix"},
				OnViolation:    "escalate",
				EscalateTo:     "L3",
				Message:        "missing_nix_vendor_hash_update:nix/package.nix,nix/unic.nix",
			},
		},
		CI: CIConfig{
			RequiredWorkflows: []WorkflowRef{
				{Name: "PR checks", Path: ".github/workflows/pr-checks.yml"},
			},
			AdvisoryChecks: []AdvisoryCheck{
				{Name: "CodeRabbit", AppSlug: "coderabbitai", BotID: 136622811},
			},
			ConditionalSkips: ConditionalSkipsConfig{
				AllowGitHubActionsSkipped: &allowSkips,
				CodeQLLanguageMap: map[string][]string{
					"go":                    {".go"},
					"csharp":                {".cs"},
					"java-kotlin":           {".java", ".kt"},
					"javascript-typescript": {".cjs", ".cts", ".js", ".jsx", ".mjs", ".mts", ".ts", ".tsx"},
					"python":                {".py", ".pyi", ".pyw"},
				},
			},
		},
		Lifecycle: LifecycleConfig{
			LeaseMinutes:          30,
			WarnGraceMinutes:      15,
			MaxRepairsPerProblem:  2,
			RefreshIntervalActive: "30s",
			RefreshIntervalIdle:   "5m",
		},
		Reviews: ReviewsConfig{
			Enabled:    true,
			BotID:      136622811,
			Marker:     "<!-- coderabbit-ai-generated:v1 -->",
			Severities: []string{"Minor", "Major", "Critical", "Trivial"},
			AutoEnroll: true,
		},
	}
	cfg.applyDefaults()
	return cfg
}

// StarterYAML returns a clean, repository-agnostic version: 2 starter .github/devloop.yml template.
func StarterYAML() string {
	return `# yaml-language-server: $schema=https://raw.githubusercontent.com/UniClipboard/devloop/main/schemas/devloop.schema.json
version: 2

repository:
  dispatch_label: devloop
  transition_workflow: devloop.yml
  capabilities:
    platforms: [darwin, linux, win32]
    tools: [git, gh, go, bun]
    environments: []

levels:
  default: L1
  escalations:
    multi_outcome: L2
    release_channels: L2
    independent_flag: L2

  tiers:
    - id: L0
      kind: allowlist
      description: "Safe documentation, copy, and localization updates"
      match:
        all_paths_match: true
        max_files: 7
        paths:
          - "docs/**/*.md"
          - "docs/**/*.mdx"
          - "README*.md"
          - "CONTRIBUTING.md"
          - "**/locales/*.json"
      policy:
        intake: daemon
        agent_tier: fast
        batch: true
        gates:
          gate1: on_plan
          gate2:
            mode: ci_only
          gate3:
            mode: ci_only
          gate4:
            approve: auto
            merge: auto_squash

    - id: L1
      kind: allowlist
      description: "Small single-directory local changes"
      match:
        max_files: 4
        max_dirs: 1
        ignore_lower_allowlists: true
        exclude_paths:
          - ".github/**"
          - "release/**"
      policy:
        intake: daemon
        agent_tier: fast
        batch: true
        gates:
          gate1: on_plan
          gate2:
            mode: local_cmd
          gate3:
            mode: ci_only
          gate4:
            approve: auto
            merge: auto_squash

    - id: L2
      kind: escalate
      description: "Cross-module, UI, or larger functional changes"
      match:
        allow_lower_allowlist: true
        min_files: 5
        min_dirs: 2
        ignore_lower_allowlists: true
        paths:
          - "**/ui/**"
          - "**/components/**"
          - "**/*.tsx"
          - "**/*.jsx"
          - "**/*.css"
      policy:
        intake: daemon
        agent_tier: standard
        batch: false
        gates:
          gate1: on_plan
          gate2:
            mode: local_cmd
          gate3:
            mode: independent
            verifier_tier: verifier
          gate4:
            approve: auto
            merge: auto_squash

    - id: L3
      kind: escalate
      description: "Contracts, security, CI/CD, dependencies, or large refactors"
      match:
        min_files: 25
        branches:
          - "release/*"
        paths:
          - ".github/devloop.yml"
          - ".github/workflows/**"
          - ".github/actions/**"
          - "docs/contracts/**"
          - "docs/architecture/**"
          - "**/go.mod"
          - "**/go.sum"
          - "**/package.json"
          - "**/package-lock.json"
          - "AGENTS.md"
      policy:
        intake: coordinator
        agent_tier: reasoning
        batch: false
        gates:
          gate1: required_human
          gate2:
            mode: local_cmd
          gate3:
            mode: independent
            verifier_tier: verifier
          gate4:
            approve: human
            merge: manual

pr_guards:
  - id: ui-visual
    description: "UI changes require uploaded visual media and human Gate 4 approval"
    match_paths:
      - "**/ui/**"
      - "**/components/**"
      - "**/*.tsx"
      - "**/*.jsx"
      - "**/*.css"
    require_pr_media: true
    require_human_gate4: true

ci:
  required_workflows:
    - name: "PR checks"
      path: ".github/workflows/pr-checks.yml"
  conditional_skips:
    allow_github_actions_skipped: true

lifecycle:
  lease_minutes: 30
  warn_grace_minutes: 15
  max_repairs_per_problem: 2
  refresh_interval_active: 30s
  refresh_interval_idle: 5m

reviews:
  enabled: false
`
}
