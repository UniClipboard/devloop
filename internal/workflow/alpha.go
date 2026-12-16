package workflow

import (
	"os"
	"regexp"
	"time"
)

func (c *client) daily() object {
	ref, head := os.Getenv("RELEASE_BRANCH"), os.Getenv("RELEASE_HEAD")
	pr := number(os.Getenv("PR"))
	require(c.branch() == "main" && sha(head) && regexp.MustCompile(`^release/(desktop|android|ios)-alpha-v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)-build\.[1-9][0-9]{0,8}$`).MatchString(ref), "invalid daily Alpha candidate")
	deadline := time.Now().Add(25 * time.Minute)
	for {
		latest := map[string]object{}
		path := "repos/" + c.repo + "/actions/runs?event=pull_request&head_sha=" + head + "&per_page=100"
		for _, page := range rows(decode([]byte(gh(nil, "api", "--paginate", "--slurp", path)))) {
			for _, run := range rows(page["workflow_runs"]) {
				k := str(run["path"])
				if run["head_sha"] == head && run["head_branch"] == ref && num(run["id"]) > num(latest[k]["id"]) {
					latest[k] = run
				}
			}
		}
		const checks = ".github/workflows/pr-checks.yml"
		const release = ".github/workflows/release-checks.yml"
		ready := latest[checks] != nil && latest[release] != nil
		for name, run := range latest {
			if run["status"] != "completed" {
				ready = false
				continue
			}
			require(run["conclusion"] == "success" || !one(name, checks, release) && one(str(run["conclusion"]), "neutral", "skipped"), "daily Alpha checks failed")
		}
		if ready {
			break
		}
		require(time.Now().Before(deadline), "daily Alpha checks timed out")
		time.Sleep(15 * time.Second)
	}
	p := c.pr(pr, "headRefOid,headRefName,baseRefName,state,isDraft,isCrossRepository,reviewDecision")
	require(p["headRefOid"] == head && p["headRefName"] == ref && p["baseRefName"] == "main" && p["state"] == "OPEN" && p["isDraft"] == false && p["isCrossRepository"] == false && p["reviewDecision"] != "CHANGES_REQUESTED", "daily Alpha candidate changed")
	c.squash(object{"pr": pr, "head": head}, "", true)
	return object{"status": "auto-merge requested", "pr": pr, "head": head}
}
