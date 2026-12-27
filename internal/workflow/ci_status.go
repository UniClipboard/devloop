package workflow

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/UniClipboard/devloop/internal/policy"
)

const CIProblem = "required-pr-ci"

// CIStatus contains only the fields needed to bind a repair to signed App
// history. Never pass a PR description, a log or an arbitrary URL to an agent.
type CIStatus struct {
	ExternalMerge                                     *ExternalMerge `json:",omitempty"`
	Number, PR, Generation, Revision, CheckRevision   int
	Repository                                        int64
	Owner, Phase, Base, Head, Gate2, RepairID, Reason string
	Level, Gate3Mode                                  string
	Independent                                       bool
	Until                                             time.Time
	Failures                                          []CIFailure
}

type CIFailure struct {
	Run, Attempt int
	Jobs         []string
}

func (c *client) ciStatus(n int) CIStatus {
	repo := api("repos/" + c.repo)
	c.defaultBranch = str(repo["default_branch"])
	require(text(c.defaultBranch) && strings.EqualFold(str(repo["full_name"]), c.repo) && num(repo["id"]) > 0 && repo["archived"] == false, "repository changed")
	cfg, found, err := c.fetchRemotePolicy()
	require(err == nil && found, "unconfirmed default branch policy")
	c.pol = cfg
	i := c.read(n)
	r := c.inspect(i)
	s := obj(r["state"])
	k := obj(s["candidate"])
	v := CIStatus{Number: n, Repository: int64(num(repo["id"])), PR: num(k["pr"]), Generation: num(s["generation"]), Revision: num(s["revision"]), Phase: str(s["phase"]), Owner: str(s["owner"]), Until: stamp(s["until"]), Base: str(k["base"]), Head: str(k["head"])}
	stop := func(reason string) CIStatus { v.Reason = reason; return v }
	_, _, _, _, entries := c.findCompactStateLog(i)
	if len(entries) == 0 {
		return stop("unsigned_history")
	}
	if v.Phase == "planning" {
		return stop("planning")
	}
	var pr object
	if pendingCandidate(s) {
		pr = c.pull(s)
		if m := c.externalMerge(s, pr); m != nil {
			require(num(nested(pr, "base", "repo")["id"]) == int(v.Repository), "wrong PR")
			v.ExternalMerge = m
			return stop("external_merge")
		}
	}
	if !clean(r) || i["state"] != "open" || i["locked"] != false || len(list(r["holds"])) != 0 || len(list(s["blockers"])) != 0 || len(r["pending_dependencies"].([]int)) != 0 || len(list(r["missing_capabilities"])) != 0 {
		return stop("held_or_inconsistent")
	}
	if !v.Until.After(time.Now()) || s["takeover_at"] != nil {
		return stop("lease_expired")
	}
	if v.Owner == "" || k["author"] != v.Owner || gh(nil, "api", "user", "--jq", ".login") != v.Owner {
		return stop("owner_changed")
	}
	var check object
	for _, entry := range entries {
		e := obj(entry["event"])
		if e["action"] == "check" {
			check = e
		}
	}
	data := obj(check["data"])
	if check == nil || num(data["generation"]) != v.Generation || check["actor"] != v.Owner || num(data["pr"]) != v.PR || data["head"] != v.Head || data["base"] != v.Base {
		return stop("candidate_changed")
	}
	v.CheckRevision = num(check["revision"]) + 1
	if v.Phase == "in-progress" {
		last := obj(entries[len(entries)-1]["event"])
		if last["action"] != "repair" || last["actor"] != v.Owner || !equal(last["data"], object{"generation": v.Generation, "problem": CIProblem}) || !one("check", list(r["actions"])...) {
			return stop("repair_unconfirmed")
		}
		v.RepairID = str(last["id"])
	} else if !one(v.Phase, "verifying", "in-review", "verified") || !one("repair", list(r["actions"])...) || nested(s, "observations", "2")["result"] != "passed" {
		return stop("repair_unavailable")
	}
	if pr == nil {
		pr = c.pull(s)
	}
	if pr["state"] != "open" || pr["merged"] != false || num(pr["number"]) != v.PR {
		return stop("pr_closed")
	}
	if obj(pr["head"])["sha"] != v.Head || obj(pr["base"])["sha"] != v.Base || num(nested(pr, "base", "repo")["id"]) != int(v.Repository) || num(nested(pr, "head", "repo")["id"]) != int(v.Repository) {
		return stop("candidate_changed")
	}
	eval := c.evaluatePR(s, pr)
	v.Level, v.Gate3Mode = eval.Level, eval.Policy.Gates.Gate3.Mode
	v.Independent = s["independent"] == true || v.Gate3Mode == "independent" || slices.ContainsFunc(eval.VerificationProfiles, func(p policy.VerificationProfile) bool { return slices.Contains(p.AppliesTo, "gate3") })
	for _, violation := range eval.InvariantViolations {
		if violation.Action == "block" {
			return stop("invariant_blocked")
		}
	}
	c.verifyConfirmedEvidence(n, "check", data, s)
	// Expose a binding only after the PR and receipt match. The daemon can
	// record this assignment even while required jobs are still running.
	v.Gate2 = str(obj(data["evidence"])["sha256"])
	v.Failures, v.Reason = c.failedChecks(k)
	return v
}

var safeJob = regexp.MustCompile(`^[a-zA-Z0-9_ .()+,/@:-]{1,96}$`)

func (c *client) failedChecks(k object) ([]CIFailure, string) {
	checks := c.checks(k)
	names := c.requiredNames()
	seen := map[string]bool{}
	runs := map[int]int{}
	var failures []CIFailure
	prefix := "https://github.com/" + c.repo + "/actions/runs/"
	for _, row := range checks {
		if row["isRequired"] == false {
			continue
		}
		name := checkName(row)
		if row["isRequired"] != true || name == "" || seen[name] {
			return nil, "ambiguous_checks"
		}
		seen[name] = true
		if passed(row) {
			continue
		}
		if row["status"] != "COMPLETED" || row["conclusion"] != "FAILURE" || nested(row, "checkSuite", "app")["slug"] != "github-actions" {
			return nil, "checks_unresolved"
		}
		suffix, ok := strings.CutPrefix(str(row["detailsUrl"]), prefix)
		id, j, jobURL := strings.Cut(suffix, "/job/")
		if !ok || !jobURL || !safeJob.MatchString(name) {
			return nil, "unsupported_job"
		}
		run, job := number(id), number(j)
		index, known := runs[run]
		if !known {
			facts := api("repos/" + c.repo + "/actions/runs/" + id)
			validateRun(k, facts)
			attempt := num(facts["run_attempt"])
			if num(facts["id"]) != run || attempt < 1 || facts["status"] != "completed" || facts["conclusion"] != "failure" {
				return nil, "superseded_run"
			}
			index = len(failures)
			runs[run] = index
			failures = append(failures, CIFailure{Run: run, Attempt: attempt})
		}
		f := &failures[index]
		actual := api(fmt.Sprintf("repos/%s/actions/jobs/%d", c.repo, job))
		if num(actual["id"]) != job || num(actual["run_id"]) != run || num(actual["run_attempt"]) != f.Attempt || actual["name"] != name || actual["status"] != "completed" || actual["conclusion"] != "failure" {
			return nil, "superseded_job"
		}
		f.Jobs = append(f.Jobs, name)
	}
	for _, name := range names {
		if !seen[name] {
			return nil, "missing_check"
		}
	}
	if len(failures) == 0 {
		return nil, "no_required_failure"
	}
	for _, f := range failures {
		slices.Sort(f.Jobs)
	}
	slices.SortFunc(failures, func(a, b CIFailure) int { return a.Run - b.Run })
	return failures, ""
}
