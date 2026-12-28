package workflow

import (
	"context"
	"encoding/json"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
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
		require(policy.ValidPlannedPath(file), "expected concrete repository-relative planned files")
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

// Ask GitHub for the run created by this POST. Older gh workflow run
// versions print no URL when stdout is a pipe.
func dispatchRun(repo, workflow, branch string, n int, p object) string {
	body := object{
		"ref": branch, "return_run_details": true,
		"inputs": object{"issue": strconv.Itoa(n), "request": string(encode(p))},
	}
	path := "repos/" + repo + "/actions/workflows/" + url.PathEscape(workflow) + "/dispatches"
	response := gh(body, "api", "-X", "POST", path, "--input", "-")
	return runID(repo, response)
}

func runID(repo, response string) string {
	var details struct {
		ID  int64  `json:"workflow_run_id"`
		URL string `json:"html_url"`
	}
	if json.Unmarshal([]byte(response), &details) != nil || details.ID <= 0 {
		return ""
	}
	id := strconv.FormatInt(details.ID, 10)
	if !strings.EqualFold(details.URL, "https://github.com/"+repo+"/actions/runs/"+id) {
		return ""
	}
	return id
}

func sameRequest(e, item object) bool {
	return e["id"] == item["id"] && e["action"] == item["action"] && equal(e["revision"], item["revision"]) && equal(e["data"], item["data"])
}

func (c *client) preflightClaim(paths, caps []string) {
	missing, ready := c.placement(paths, missingCapsWithPolicy(caps, c.policy()))
	require(ready, "Gate 2 or 3 resource preflight failed before claim")
	require(len(missing) == 0, "local capability unavailable")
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
			c.preflightClaim(sorted(append(planned, list(data["paths"])...)), list(data["capabilities"]))
		}
	}
	branch := str(api("repos/" + c.repo)["default_branch"])
	require(branch != "", "missing default branch")
	run := dispatchRun(c.repo, pol.Repository.TransitionWorkflow, branch, n, p)
	result := object{"status": "pending", "number": n, "id": p["id"], "run": nil}
	if run == "" {
		return result
	}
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
			if sameRequest(e, item) {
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
