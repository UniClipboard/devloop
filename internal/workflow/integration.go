package workflow

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"time"
)

func (c *client) requiredWorkflow() (string, string) {
	wfs := c.policy().CI.RequiredWorkflows
	if len(wfs) > 0 {
		return wfs[0].Name, wfs[0].Path
	}
	return "PR checks", ".github/workflows/pr-checks.yml"
}

func (c *client) ci(k, p object, wait bool) string {
	wfName, wfPath := c.requiredWorkflow()
	prefix := "https://github.com/" + c.repo + "/actions/runs/"
	run := 0
	for _, v := range rows(p["statusCheckRollup"]) {
		if v["workflowName"] == wfName && strings.HasPrefix(str(v["detailsUrl"]), prefix) {
			id, _, _ := strings.Cut(strings.TrimPrefix(str(v["detailsUrl"]), prefix), "/")
			run = max(run, number(id))
		}
	}
	require(run > 0, "missing PR checks")
	id := strconv.Itoa(run)
	facts := api("repos/" + c.repo + "/actions/runs/" + id)
	validateRun(k, facts)
	require(facts["path"] == wfPath, "wrong CI run")
	if wait && facts["status"] != "completed" {
		ctx, cancel := context.WithTimeout(context.Background(), time.Hour)
		defer cancel()
		require(exec.CommandContext(ctx, "gh", "run", "watch", id, "--repo", c.repo, "--interval", "10", "--exit-status").Run() == nil, "inspect CI run "+id)
	} else {
		require(facts["status"] == "completed" && facts["conclusion"] == "success", "PR checks incomplete")
	}
	return id
}
func (c *client) squash(k object, token string, daily bool) {
	args := []string{"pr", "merge", strconv.Itoa(num(k["pr"])), "--repo", c.repo}
	if daily {
		args = append(args, "--auto")
	} else {
		require(token != "", "missing merge executor")
	}
	args = append(args, "--squash", "--match-head-commit", str(k["head"]))
	cmd := exec.Command("gh", args...)
	if token != "" {
		cmd.Env = append(os.Environ(), "GH_TOKEN="+token)
	}
	require(cmd.Run() == nil, "merge response uncertain, inspect PR")
}
func (c *client) integrate(n int, p object, actor, token string) object {
	batch := requests(p)
	approval := batch[len(batch)-1]
	i := c.read(n)
	events := c.events(i)
	var matched object
	for _, e := range events {
		if e["action"] == "approve" {
			matched = e
		}
	}
	require(matched != nil && matched["actor"] == actor && approval["action"] == "approve" && matched["id"] == approval["id"] && equal(matched["data"], approval["data"]) && equal(matched["revision"], approval["revision"]), "unconfirmed approval")
	r := c.inspect(i)
	s := obj(r["state"])
	if s["phase"] == "merged" {
		return compact(r)
	}
	require(s["phase"] == "verified" && one("merge", list(r["actions"])...), "stale approval")
	k := obj(s["candidate"])
	pol := c.policy()
	eval, prREST := c.decisionWithPR(s, str(nested(s, "observations", "3")["actor"]))
	if eval.Policy.Gates.Gate4.Merge == "manual" {
		return object{"level": eval.Level, "status": "manual integration required"}
	}
	// Integration can resume under stricter PR guards than the writer saw.
	// A human approval may be required even when squash is still automatic.
	if eval.Policy.Gates.Gate4.Approve == "human" {
		data := obj(matched["data"])
		require(data["automatic_token"] == nil && data["human_approval"] == k["head"], "maintainer must confirm approved head")
		c.requireAdministrator(actor)
	}
	pr := num(k["pr"])
	current := func() object { return c.pr(pr, "state,mergeCommit") }
	if current()["state"] == "OPEN" {
		advisoryLogins := []string{}
		for _, adv := range pol.CI.AdvisoryChecks {
			if adv.AppSlug != "" {
				advisoryLogins = append(advisoryLogins, adv.AppSlug+"[bot]")
			}
		}
		latest := map[string]string{}
		for _, review := range pages(fmt.Sprintf("repos/%s/pulls/%d/reviews?per_page=100", c.repo, pr)) {
			login := str(obj(review["user"])["login"])
			state := str(review["state"])
			if !one(login, advisoryLogins...) && !one(state, "COMMENTED", "PENDING") {
				latest[login] = state
			}
		}
		for _, state := range latest {
			require(state != "CHANGES_REQUESTED", "requested changes")
		}
		view := c.validatePR(n, k, "approve", nil)
		validatePRMedia(view, prREST, eval)
		c.ci(k, view, false)
		c.issues = map[int]object{}
		c.pulls = nil
		fresh := c.inspect(c.read(n))
		require(clean(fresh) && equal(fresh["state"], s) && one("merge", list(fresh["actions"])...), "issue changed")
		c.squash(k, token, false)
	}
	merged := current()
	require(merged["state"] == "MERGED", "integration pending")
	// GitHub may enqueue conditional jobs as a side effect of the merge.
	// Only poll reads. Never repeat squash or a signed write.
	checks := c.checks(k)
	for delay := time.Second; delay <= 8*time.Second && c.pendingConditional(checks); delay *= 2 {
		time.Sleep(delay)
		checks = c.checks(k)
	}
	skips := c.conditional(checks)
	for name := range obj(k["skips"]) {
		delete(skips, name)
	}
	c.issues = map[int]object{}
	c.pulls = nil
	data := object{"generation": s["generation"], "commit": obj(merged["mergeCommit"])["oid"], "skips": skips}
	c.process(c.read(n), object{"v": 1, "action": "merge", "data": data, "id": fmt.Sprintf("integration-%d", s["revision"]), "revision": s["revision"]}, actor, false, checks)
	return object{"status": "merged", "commit": data["commit"]}
}

func (c *client) pendingConditional(checks []object) bool {
	return c.policy().AllowConditionalSkips() && slices.ContainsFunc(checks, func(r object) bool {
		return r["isRequired"] == false && nested(r, "checkSuite", "app")["slug"] == "github-actions" &&
			one(str(r["status"]), "QUEUED", "REQUESTED", "WAITING", "PENDING", "IN_PROGRESS") && !c.advisory(r)
	})
}

func action(args []string) any {
	require(len(args) > 0, "missing action")
	repo := os.Getenv("GITHUB_REPOSITORY")
	require(validRepo(repo), "invalid action repository")
	token := os.Getenv("REPO_BOT_TOKEN")
	os.Unsetenv("REPO_BOT_TOKEN")
	c := &client{repo: repo, issues: map[int]object{}}
	if len(args) == 1 {
		switch args[0] {
		case "review":
			return c.reviews()
		case "daily-alpha":
			return c.daily()
		}
	}
	require(len(args) == 1 && slices.Contains([]string{"transition", "integrate"}, args[0]), "unknown action")
	n := number(os.Getenv("ISSUE"))
	actor := os.Getenv("GITHUB_ACTOR")
	require(text(actor), "missing actor")
	p := obj(decode([]byte(os.Getenv("REQUEST"))))
	if args[0] == "transition" {
		return c.writer(n, p, actor)
	}
	return c.integrate(n, p, actor, token)
}

func validateRun(k, facts object) {
	linked := false
	for _, v := range rows(facts["pull_requests"]) {
		if num(v["number"]) == num(k["pr"]) && obj(v["head"])["sha"] == k["head"] && obj(v["base"])["sha"] == k["base"] {
			linked = true
		}
	}
	require(linked && facts["event"] == "pull_request" && facts["head_sha"] == k["head"], "wrong CI run")
}
