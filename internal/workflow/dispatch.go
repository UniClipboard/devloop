package workflow

import (
	"context"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/UniClipboard/devloop/internal/devhome"
	"github.com/UniClipboard/devloop/internal/policy"
	"github.com/UniClipboard/devloop/internal/resource"
)

// Check planned files locally before submitting any ownership transition.
// Neither the inventory nor placement results belong in the GitHub request.
func (c *client) checkPlacement(paths []string) {
	cfg := c.policy()
	if len(cfg.Verification.Profiles) == 0 {
		return
	}
	home := must(devhome.Resolve(""))
	_, err := os.Stat(filepath.Join(home, "resources.toml"))
	if os.IsNotExist(err) {
		return
	}
	require(err == nil && inMatchingGitRepo(c.repo), "check resource inventory and use the matching clone")
	require(len(paths) > 0, "supply planned repository-relative data.paths for Gate 2 and 3 resource preflight")
	for _, file := range paths {
		require(path.Clean(file) == file && file == strings.TrimSpace(file) && file != "." && file != ".." &&
			!strings.HasPrefix(file, "../") && !path.IsAbs(file) && !strings.ContainsAny(file, "\\*?"), "expected concrete repository-relative planned files")
	}
	profiles := cfg.Evaluate(policy.EvalInput{Files: paths}).VerificationProfiles
	if len(profiles) > 0 {
		require(resource.Run(context.Background(), home, []string{"preflight", "--claim"}, encode(profiles)) == nil, "Gate 2 or 3 resource preflight failed before claim")
	}
}

func (c *client) dispatch(n int, p object, wait bool) object {
	require(!c.offline, "offline inputs are read only")
	require(text(p["action"]), "missing action")
	pol := c.policy()
	var planned []string
	for _, p := range requests(p) {
		if p["action"] == "ready" {
			planned = list(obj(p["data"])["paths"])
		}
		if acquire(str(p["action"])) {
			require(len(missingCapsWithPolicy(list(obj(p["data"])["capabilities"]), pol)) == 0, "local capability unavailable")
			c.checkPlacement(append(planned, list(obj(p["data"])["paths"])...))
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
