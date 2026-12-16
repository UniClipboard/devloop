package workflow

import (
	"context"
	"os/exec"

	"regexp"
	"strconv"
	"time"
)

func (c *client) dispatch(n int, p object, wait bool) object {
	require(!c.offline, "offline inputs are read only")
	require(text(p["action"]), "missing action")
	pol := c.policy()
	for _, p := range requests(p) {
		if acquire(str(p["action"])) {
			require(len(missingCapsWithPolicy(list(obj(p["data"])["capabilities"]), pol)) == 0, "local capability unavailable")
		}
	}
	branch := str(api("repos/" + c.repo)["default_branch"])
	require(branch != "", "missing default branch")
	response := gh(nil, "workflow", "run", pol.Repository.TransitionWorkflow, "--repo", c.repo, "--ref", branch, "-f", "issue="+strconv.Itoa(n), "-f", "request="+string(encode(p)))
	match := regexp.MustCompile(`(?i)^https://github\.com/` + regexp.QuoteMeta(c.repo) + `/actions/runs/([0-9]+)$`).FindStringSubmatch(response)
	result := object{"status": "pending", "number": n, "id": p["id"], "run": nil}
	if match == nil {
		return result
	}
	run := match[1]
	result["run"] = run
	if !wait {
		return result
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Hour)
	defer cancel()
	err := exec.CommandContext(ctx, "gh", "run", "watch", run, "--repo", c.repo, "--exit-status", "--interval", "8").Run()
	require(err == nil, "inspect workflow run "+run+" before retrying")
	c.issues = map[int]object{}
	c.pulls = nil
	i := c.read(n)
	events := c.events(i)
	for _, item := range requests(p) {
		if item["action"] == "reconcile" {
			continue
		}
		found := false
		for _, e := range events {
			if e["id"] == item["id"] && e["action"] == item["action"] && equal(e["revision"], item["revision"]) && equal(e["data"], item["data"]) {
				found = true
				break
			}
		}
		require(found, "unconfirmed request")
	}
	r := compact(c.inspect(i))
	d := obj(r["drift"])
	require(len(list(d["add"]))+len(list(d["remove"])) == 0 && d["closure"] == false, "projection incomplete")
	r["metrics"] = metrics(events, samples(nil))
	r["status"] = "confirmed"
	r["run"] = run
	r["id"] = p["id"]
	return r
}
