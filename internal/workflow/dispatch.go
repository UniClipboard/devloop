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

// placement returns remaining local requirements and whether all matched
// profiles passed preflight. Keep inventory and placement out of App events.
func (c *client) placement(paths, missing []string) ([]string, bool) {
	cfg := c.policy()
	if len(cfg.Verification.Profiles) == 0 {
		return missing, true
	}
	home := must(devhome.Resolve(""))
	_, err := os.Stat(filepath.Join(home, "resources.toml"))
	if os.IsNotExist(err) {
		return missing, true
	}
	require(err == nil && inMatchingGitRepo(c.repo), "check resource inventory and use the matching clone")
	require(len(paths) > 0, "supply planned repository-relative data.paths for Gate 2 and 3 resource preflight")
	for _, file := range paths {
		require(path.Clean(file) == file && file == strings.TrimSpace(file) && file != "." && file != ".." &&
			!strings.HasPrefix(file, "../") && !path.IsAbs(file) && !strings.ContainsAny(file, "\\*?"), "expected concrete repository-relative planned files")
	}
	plan := cfg.Evaluate(policy.EvalInput{Files: paths})
	if len(plan.VerificationProfiles) == 0 {
		return missing, true
	}
	args := []string{"preflight", "--claim"}
	for _, cap := range missing {
		// The operator still needs the local tools to run the workflow.
		declared := cfg.Repository.Capabilities
		portable := one(cap, declared.Platforms...) || one(cap, declared.Environments...)
		if !portable || one(cap, declared.Tools...) || !one(cap, plan.RequiredCapabilities...) {
			return missing, true
		}
		args = append(args, "--remote-required="+cap)
	}
	if len(missing) > 0 {
		require(strings.TrimSpace(os.Getenv("DEVLOOP_POLICY_FILE")) == "" &&
			c.branch() == str(api("repos/" + c.repo)["default_branch"]),
			"remote capability requires trusted default branch policy")
	}
	if resource.Run(context.Background(), home, args, encode(plan.VerificationProfiles)) != nil {
		return missing, false
	}
	return []string{}, true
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
			data := obj(p["data"])
			missing := missingCapsWithPolicy(list(data["capabilities"]), pol)
			missing, ready := c.placement(append(planned, list(data["paths"])...), missing)
			require(ready, "Gate 2 or 3 resource preflight failed before claim")
			require(len(missing) == 0, "local capability unavailable")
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
