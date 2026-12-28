package workflow

import (
	"crypto/sha256"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/UniClipboard/devloop/internal/policy"
)

func event(n, rev int, a string, d object) object {
	return object{"v": 1, "id": fmt.Sprintf("l1-%d-%d-%s", n, rev, a), "revision": rev, "action": a, "data": d}
}
func (c *client) send(n int, items ...object) object {
	p := items[0]
	if len(items) > 1 {
		p = object{"action": "batch", "requests": items}
	}
	result := c.dispatch(n, p, true)
	require(result["status"] == "confirmed", "pending request, inspect history")
	return result
}
func (c *client) lane(cmd string, args []string) object {
	stage := "start"
	if cmd == "l1" {
		require(len(args) >= 2, "expected start or finish with issue number")
		stage, args = args[0], args[1:]
	}
	require(len(args) > 0 && !c.offline, "expected live issue number")
	n := number(args[0])
	args = args[1:]
	c.origin()
	c.defaultBranch = str(api("repos/" + c.repo)["default_branch"])
	require(text(c.defaultBranch), "missing repository default branch")
	i := c.read(n)
	events := c.events(i)
	usage := budget(i, samples(nil))
	head := git("rev-parse", "HEAD")
	if stage == "start" {
		r := c.begin(n, i, events, head, args, cmd == "l1")
		r["budget"] = usage
		return r
	}
	require(stage == "finish" && len(args) >= 2 && args[0] == "--pr" && (len(args) == 2 || args[2] == "--test"), "expected finish NUMBER --pr PR [--test COMMAND...]")
	pr := number(args[1])
	r := c.inspect(i)
	s := obj(r["state"])
	require(len(events) >= 3 && events[0]["id"] == fmt.Sprintf("l1-%d-0-create", n) && events[1]["action"] == "ready" && equal(s["required"], []string{"l1"}), "not an L1 task")
	require(clean(r) && len(list(r["holds"])) == 0 && len(list(s["blockers"])) == 0, "resolve holds or drift")
	ready := obj(events[1]["data"])
	base := str(ready["base"])
	require(sha(base), "invalid L1 base")
	k := object{"pr": pr, "base": base, "head": head}
	if s["phase"] != "merged" {
		require(s["owner"] == gh(nil, "api", "user", "--jq", ".login"), "wrong owner")
		switch s["phase"] {
		case "in-progress":
			pol := c.policy()
			require(git("status", "--porcelain") == "", "provide an E2E command on a clean checkout")
			files := scopeWithPolicy(pol, gitPaths("diff", "--no-renames", "--name-only", "-z", base, head))
			for _, p := range files {
				require(one(p, list(ready["paths"])...), "scope changed, reassess")
			}
			require(git("merge-base", base, head) == base, "wrong ancestry")
			eval := levelWithPolicy(pol, files, str(s["level"]), "", false, false, false)
			var testCmd []string
			if len(args) > 3 {
				testCmd = args[3:]
			} else {
				require(eval.Policy.Gates.Gate2.Mode == "ci_only", "provide an E2E command on a clean checkout")
			}
			view := c.validatePR(n, k, "check", nil)
			validatePRMedia(view, nil, eval)
			require(view["isDraft"] == false && len(rows(view["closingIssuesReferences"])) == 0, "use a ready PR with Refs only")
			c.finish(n, k, s, testCmd, files)
		case "verified":
			for key, v := range k {
				require(equal(obj(s["candidate"])[key], v), "wrong candidate")
			}
			for j := len(events) - 1; j >= 0; j-- {
				e := events[j]
				if e["action"] == "approve" {
					p := object{}
					for _, key := range strings.Fields("v id revision action data") {
						p[key] = e[key]
					}
					c.send(n, p)
					break
				}
			}
		default:
			require(false, "resume partial gates with standard requests")
		}
		delete(c.issues, n)
		s = replayWithPolicy(c.events(c.read(n)), c.policy())
	}
	require(s["phase"] == "merged" && num(nested(s, "prs", "l1")["pr"]) == pr, "inspect integration or manual approval")
	return object{"number": n, "phase": "merged", "budget": usage}
}

func (c *client) begin(n int, issue object, events []object, head string, args []string, l1 bool) object {
	pol := c.policy()
	floor := pol.LowestLevel()
	if !l1 && len(args) >= 2 && args[0] == "--level" {
		floor, args = args[1], args[2:]
		require(pol.HasLevel(floor), "invalid minimum level")
	}
	require(len(args) >= 4 && args[0] == "--plan" && args[2] == "--paths", "expected --plan TEXT --paths FILE...")
	plan, files := strings.TrimSpace(args[1]), sorted(args[3:])
	require(text(plan) && utf8.RuneCountInString(plan) <= 500, "invalid plan")
	for _, file := range files {
		require(policy.ValidPlannedPath(file), "expected concrete repository-relative planned files")
	}
	eval := levelWithPolicy(pol, files, floor, "", false, false, false)
	g := eval.Policy.Gates
	require(eval.Policy.Intake == "daemon" && g.Gate1 == "on_plan" && g.Gate3.Mode == "ci_only" && g.Gate4.Approve == "auto" &&
		g.Gate4.Merge == "auto_squash" && !g.Gate4.RequirePRMedia && len(eval.InvariantViolations) == 0 &&
		len(c.intakeDependencies(issue)) == 0, "scope needs standard review")
	if l1 {
		scopeWithPolicy(pol, files)
	}
	require(len(events) <= 3 && issue["state"] == "open", "inspect existing work")
	require(gh(nil, "api", "repos/"+c.repo+"/commits/"+c.branch(), "--jq", ".sha") == head && git("status", "--porcelain") == "", "start on clean default branch revision")
	login := gh(nil, "api", "user", "--jq", ".login")
	require(text(login), "unconfirmed GitHub account")
	// Preserve the original L1 event data so a partial batch can resume.
	caps, outcome := []string{"git", "gh"}, "l1"
	create, claim := object{"channels": []string{}}, object{}
	if !l1 {
		caps = sorted(append(caps, eval.RequiredCapabilities...))
		outcome, create["level"], claim["paths"] = "fix", eval.Level, files
	}
	create["required"], create["capabilities"], claim["capabilities"] = []string{outcome}, caps, caps
	items := []object{
		event(n, 0, "create", create),
		event(n, 1, "ready", object{"plan": plan, "paths": files, "base": head}),
		event(n, 2, "claim", claim),
	}
	for j, item := range items {
		if !l1 {
			item["id"] = fmt.Sprintf("begin-%d-%d-%s", n, j, item["action"])
		}
		if j < len(events) {
			e := events[j]
			require(e["actor"] == login && sameRequest(e, item), "inspect existing work")
		}
	}
	var r object
	if len(events) > 0 {
		r = compact(c.inspect(issue))
		require(clean(r) && len(list(r["holds"])) == 0, "resolve holds or drift")
	}
	// A legacy L1 claim has no paths of its own. Replay an incomplete
	// batch with its identical ready event to preserve resource preflight.
	if eval.Policy.Batch && (len(events) == 0 || l1 && len(events) < len(items)) {
		r = c.send(n, items...)
	} else {
		// Separate runs can be minutes apart. Catch missing capabilities
		// before enrollment and repeat the check at actual acquisition.
		if len(events) < 2 {
			c.preflightClaim(files, caps)
		}
		for _, item := range items[len(events):] {
			r = c.send(n, item)
		}
	}
	require(r["phase"] == "in-progress" && r["owner"] == login && num(r["generation"]) == 1 &&
		num(r["revision"]) == 3 && stamp(r["until"]).After(time.Now()) && len(list(r["holds"])) == 0, "unconfirmed lease")
	return object{"status": "confirmed", "number": n, "revision": r["revision"], "generation": r["generation"], "owner": login,
		"level": eval.Level, "outcome": outcome, "base": head, "plan": plan, "paths": files}
}

func (c *client) laneReceipts(n int, k object, test []string, run string, failed bool) []object {
	dir := must(os.MkdirTemp("", "devloop-gates-"))
	defer os.RemoveAll(dir)
	files := []string{}
	now := iso(time.Now())
	gate2Harness := "local E2E"
	if len(test) == 0 {
		gate2Harness = "ci_only"
	}
	wfName, _ := c.requiredWorkflow()
	for j, h := range []string{gate2Harness, wfName, "delivery"} {
		gate := j + 2
		env, result := "GitHub", "passed"
		if gate == 2 && len(test) > 0 {
			env = platform()
		}
		if failed {
			result = "failed"
		}
		v := object{"issue": n, "gate": gate, "base": k["base"], "head": k["head"], "pr": k["pr"], "result": result, "time": now, "harness": h, "execution": fmt.Sprintf("l1-%s-%d", run, gate), "environment": env, "ci_run": run, "test_sha256": fmt.Sprintf("%x", sha256.Sum256(encode(test)))}
		file := filepath.Join(dir, strconv.Itoa(gate)+".json")
		require(os.WriteFile(file, encode(v), 0600) == nil, "cannot save receipt")
		files = append(files, file)
		if failed {
			break
		}
	}
	return c.publish(n, files)
}
func (c *client) finish(n int, k, s object, test, files []string) {
	rev, generation, head := num(s["revision"]), s["generation"], str(k["head"])
	if len(test) > 0 {
		cmd := exec.Command(test[0], test[1:]...)
		cmd.Stdout = os.Stderr
		cmd.Stderr = os.Stderr
		if cmd.Run() != nil {
			if obj(s["first_failure"])["2"] == nil {
				obs := c.laneReceipts(n, k, test, "local-"+head[:12], true)
				c.send(n, event(n, rev, "evidence", object{"gate": 2, "generation": generation, "evidence": obs[0]}))
			}
			require(false, "local verification failed")
		}
		require(git("rev-parse", "HEAD") == head && git("status", "--porcelain") == "", "checkout changed")
	}
	wfName, _ := c.requiredWorkflow()
	var view object
	for attempt := 0; attempt < 24; attempt++ {
		view = c.validatePR(n, k, "check", nil)
		found := false
		for _, row := range rows(view["statusCheckRollup"]) {
			if row["workflowName"] == wfName {
				found = true
				break
			}
		}
		if found {
			break
		}
		time.Sleep(5 * time.Second)
	}
	run := c.ci(k, view, true)
	checks := c.checks(k)
	skips := c.conditional(checks)
	for _, row := range checks {
		if row["name"] == "CodeQL" && row["isRequired"] == false && row["conclusion"] == "NEUTRAL" {
			skips["CodeQL"] = c.languagePolicy(head, files, checks)
		}
	}
	k["skips"] = skips
	c.validatePR(n, k, "approve", nil)
	o := c.laneReceipts(n, k, test, run, false)
	c.send(n, event(n, rev, "check", object{"generation": generation, "pr": k["pr"], "head": head, "base": k["base"], "outcome": "l1", "evidence": o[0]}), event(n, rev+1, "verify", object{"generation": generation, "evidence": o[1]}), event(n, rev+2, "approve", object{"generation": generation, "evidence": o[2], "skips": skips}))
}
func (c *client) languagePolicy(head string, files []string, checks []object) object {
	pol := c.policy()
	languages := pol.CI.ConditionalSkips.CodeQLLanguageMap
	if len(languages) == 0 {
		languages = map[string][]string{"go": {".go"}, "csharp": {".cs"}, "java-kotlin": {".java", ".kt"}, "javascript-typescript": {".cjs", ".cts", ".js", ".jsx", ".mjs", ".mts", ".ts", ".tsx"}, "python": {".py", ".pyi", ".pyw"}}
	}
	selected := map[string]bool{}
	for _, p := range files {
		if strings.HasSuffix(p, ".md") || pol.MatchesStrictAllowlist(p) {
			continue
		}
		matched := false
		for l, exts := range languages {
			if one(filepath.Ext(p), exts...) {
				selected[l] = true
				matched = true
			}
		}
		require(matched, "unknown CodeQL coverage")
	}
	require(len(selected) > 0 && len(selected) < len(languages), "incomplete language coverage")
	included, omitted := []string{}, []string{}
	for l := range languages {
		if !selected[l] {
			omitted = append(omitted, l)
			continue
		}
		included = append(included, l)
		ok := false
		for _, row := range checks {
			if row["name"] == "codeql / Analyze ("+l+")" && passed(row) {
				ok = true
			}
		}
		require(ok, "missing language check")
	}
	runs := api("repos/" + c.repo + "/commits/" + head + "/check-runs?check_name=CodeQL&filter=latest")
	entries := rows(runs["check_runs"])
	require(num(runs["total_count"]) == 1 && len(entries) == 1, "ambiguous CodeQL result")
	r := entries[0]
	output := obj(r["output"])
	reported := []string{}
	for _, m := range regexp.MustCompile("/language:([^\x60]+)\x60").FindAllStringSubmatch(str(output["summary"]), -1) {
		reported = append(reported, m[1])
	}
	require(obj(r["app"])["slug"] == "github-advanced-security" && r["head_sha"] == head && r["conclusion"] == "neutral" && output["title"] == fmt.Sprintf("%d configurations not found", len(omitted)) && equal(sorted(reported), sorted(omitted)), "unexpected CodeQL summary")
	return object{"policy": "Affected CodeQL languages", "reason": "Passed " + strings.Join(sorted(included), ", ") + ". Outside scope: " + strings.Join(omitted, ", ")}
}
