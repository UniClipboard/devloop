package workflow

import (
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/UniClipboard/devloop/internal/devhome"
)

// Gate4Review contains no PR prose or executable instructions.
type Gate4Review struct {
	automaticToken                                                string
	skips                                                         object
	ExternalMerge                                                 *ExternalMerge `json:",omitempty"`
	BranchEvidence                                                [2]bool
	Repository                                                    int64
	Repo, Owner, Head, Base, Gate2, Gate3, Key, Token             string
	Issue, Generation, PR, Revision                               int
	Level, Merge, Mode, Status, Blocker, Delivery, Commit, Checks string
	Guards                                                        []string
	MediaRequired                                                 bool
	Until                                                         time.Time
}

type gate4Reviewer int

const (
	localReviewer gate4Reviewer = iota
	appReviewer
)

func (c *client) gate4(args []string) any {
	require(!c.offline && validRepo(c.repo) && (len(args) == 1 || len(args) == 3 && one(args[1], "notify", "advance") || len(args) == 4 && one(args[1], "approve", "repair")), "expected NUMBER [approve|repair HEAD TOKEN]")
	n := number(args[0])
	repo := api("repos/" + c.repo)
	c.defaultBranch = str(repo["default_branch"])
	require(text(c.defaultBranch) && strings.EqualFold(str(repo["full_name"]), c.repo) && num(repo["id"]) > 0 && repo["archived"] == false, "repository changed")
	cfg, found, err := c.fetchRemotePolicy()
	require(err == nil && found, "unconfirmed default branch policy")
	c.pol = cfg
	i := c.read(n)
	v := c.reviewGate4(i, int64(num(repo["id"])), localReviewer)
	if len(args) == 3 {
		require(number(args[2]) == int(v.Repository), "repository changed")
	}
	if len(args) == 4 {
		require(v.Status == "pending" && v.Token != "" && args[2] == v.Head && args[3] == v.Token, "stale or blocked decision: "+v.Blocker)
		return c.submitGate4(v, args[1])
	}
	if len(args) == 3 && args[1] == "advance" && v.Status == "automatic" && v.automaticToken != "" {
		result, err := attempt(func() any { return c.submitGate4(v, "approve") })
		if err != nil {
			v.Blocker = err.Error()
		} else {
			v.Status = "integrating"
			v.Delivery = str(obj(result)["status"])
		}
	}
	if len(args) == 3 && v.Status == "pending" && v.Token != "" {
		v.Delivery = c.notifyGate4(i, v)
	}
	return v
}

func (c *client) reviewGate4(i object, repository int64, reviewer gate4Reviewer) Gate4Review {
	n := num(i["number"])
	_, _, _, _, entries := c.findCompactStateLog(i)
	require(len(entries) > 0, "signed history required")
	r := c.inspect(i)
	s := obj(r["state"])
	k := obj(s["candidate"])
	v := Gate4Review{Repo: c.repo, Repository: repository, Issue: n, PR: num(k["pr"]), Generation: num(s["generation"]), Revision: num(s["revision"]), Head: str(k["head"]), Base: str(k["base"]), Owner: str(s["owner"]), Until: stamp(s["until"]), Checks: "NOT_RUN"}
	if !pendingCandidate(s) && !one(str(s["phase"]), "verified", "merged", "released") {
		return v
	}
	pr := c.pull(s)
	require(num(pr["number"]) == v.PR && num(nested(pr, "base", "repo")["id"]) == int(v.Repository), "wrong PR")
	if m := c.externalMerge(s, pr); m != nil {
		v.Status, v.Commit, v.ExternalMerge = "external", m.Commit, m
		v.Blocker = "Merged externally. Audit the actual commit and original gates. Do not replay approval or merge."
		return v
	}
	if one(str(s["phase"]), "in-progress", "verifying") {
		return v
	}
	var check, verify object
	for _, entry := range entries {
		e := obj(entry["event"])
		switch e["action"] {
		case "check":
			check = e
			verify = nil
		case "verify":
			verify = e
		case "repair", "plan", "requeue":
			check = nil
			verify = nil
		}
	}
	d := obj(check["data"])
	vd := obj(verify["data"])
	v.BranchEvidence = [2]bool{evidenceStore(obj(d["evidence"])) == "branch", evidenceStore(obj(vd["evidence"])) == "branch"}
	v.Gate2 = str(obj(d["evidence"])["sha256"])
	v.Gate3 = str(obj(vd["evidence"])["sha256"])
	require(num(d["generation"]) == v.Generation && num(vd["generation"]) == v.Generation && num(d["pr"]) == v.PR && d["head"] == v.Head && d["base"] == v.Base && digest(v.Gate3) && digest(v.Gate2), "signed candidate missing")
	v.Key = sha256Hex(encode([]any{v.Repository, v.Repo, n, v.Generation, v.PR, v.Head, v.Base, v.Gate3}))
	if pr["merged"] == true {
		v.Commit = str(pr["merge_commit_sha"])
		v.Status = "external"
		v.Blocker = "Merged externally — reconciliation required. Administrator must audit the actual commit and original gates."
		record := nested(s, "prs", str(k["outcome"]))
		if sha(v.Commit) && record["commit"] == v.Commit && record["head"] == v.Head && obj(pr["head"])["sha"] == v.Head && obj(pr["base"])["ref"] == c.branch() {
			v.Status = "merged"
			v.Blocker = ""
		} else if s["phase"] == "verified" {
			v.Status = "integrating"
			v.Blocker = "Awaiting signed merge record. Inspect the original integration run."
		}
		return v
	}
	if s["phase"] == "verified" {
		v.Status = "integrating"
		v.Blocker = "Approval recorded. Inspect the original integration run."
		eval := c.evaluatePR(s, pr)
		c.requireVerifier(s, pr, eval, str(verify["actor"]))
		v.Merge = eval.Policy.Gates.Gate4.Merge
		if v.Merge == "manual" {
			v.Blocker = "Approval recorded. Manual integration required."
		}
		return v
	}
	require(s["phase"] == "in-review", "merge not confirmed")
	v.Status = "pending"
	_, err := attempt(func() any {
		require(pr["state"] == "open" && pr["merged"] == false && obj(pr["head"])["sha"] == v.Head && obj(pr["base"])["sha"] == v.Base && num(nested(pr, "head", "repo")["id"]) == int(v.Repository), "PR closed or head/base changed")
		eval := c.evaluatePR(s, pr)
		g := eval.Policy.Gates.Gate4
		if g.Approve == "auto" {
			v.Status = "automatic"
			require(g.Merge == "auto_squash", "manual integration required")
			require(v.Generation == 1, "assignment changed after initial dispatch")
		}
		v.Level, v.Merge, v.Mode, v.Guards, v.MediaRequired = eval.Level, g.Merge, eval.Policy.Gates.Gate3.Mode, eval.PRGuards, g.RequirePRMedia
		require(clean(r) && i["locked"] == false && one("approve", list(r["actions"])...) && len(r["pending_dependencies"].([]int)) == 0, "issue held or inconsistent")
		// inspect replays the signed lease and validates its capabilities in
		// leaseWithPolicy. The Actions writer can run on a different platform.
		if reviewer != appReviewer {
			require(len(list(r["missing_capabilities"])) == 0, "local implementation capabilities missing")
		}
		require(v.Owner != "" && v.Owner == check["actor"] && s["takeover_at"] == nil, "owner changed")
		require(v.Until.After(time.Now()), "lease expired")
		for _, violation := range eval.InvariantViolations {
			require(violation.Action != "block", "invariant blocked")
		}
		require(nested(s, "observations", "3")["result"] == "passed" && nested(s, "observations", "3")["sha256"] == v.Gate3 && nested(s, "observations", "2")["sha256"] == v.Gate2 && obj(vd["evidence"])["base"] == v.Base, "stale gate receipts")
		c.requireVerifier(s, pr, eval, str(verify["actor"]))
		c.verifyConfirmedEvidence(n, "check", d, s)
		c.verifyConfirmedEvidence(n, "verify", vd, s)
		checks := c.checks(k)
		v.skips = c.conditional(checks)
		k["skips"] = v.skips
		view := c.validatePRWithChecks(n, k, "approve", nil, checks)
		c.ci(k, view, false)
		v.Checks = "PASS"
		validatePRMedia(view, pr, eval)
		token := sha256Hex(encode([]any{v.Key, v.Revision, v.Owner, eval, pr["body"], view["body"], v.skips}))
		if g.Approve == "auto" {
			v.automaticToken = token
		} else {
			v.Token = token
		}
		return nil
	})
	if err != nil {
		v.Blocker = err.Error()
		if strings.Contains(v.Blocker, "checks unresolved") {
			v.Checks = "FAIL"
		}
	}
	return v
}

func (c *client) notifyGate4(i object, v Gate4Review) string {
	if c.policy().Repository.StateLog.Notifications != "human_only" {
		return "silent"
	}
	note := fmt.Sprintf("**Action required (Gate 4):** Review PR #%d at `%s` before integration (`%s`). Run `devloop --repo %s gate4 %d`.\n\n<!-- gate4-%s -->", v.PR, v.Head, v.Merge, v.Repo, v.Issue, v.Key)
	_, err := attempt(func() any {
		login := gh(nil, "api", "user", "--jq", ".login")
		for _, comment := range rows(i["history"]) {
			body := str(comment["body"])
			author := obj(comment["user"])["login"]
			if author == login && body == note || author == c.identity().login && strings.Contains(body, "<!-- gate4-"+v.Gate3+" -->") {
				return nil
			}
		}
		require(login == v.Owner, "only owner daemon can notify")
		fresh := c.readFresh(v.Issue)
		require(num(obj(fresh["state"])["revision"]) == v.Revision, "revision changed")
		require(c.write(v.Issue, "POST", "/comments", "body="+note)["body"] == note, "unconfirmed notification")
		return nil
	})
	if err != nil {
		return "retry"
	}
	return "sent"
}

func (c *client) readFresh(n int) object {
	c.issues = map[int]object{}
	c.pulls = nil
	return c.inspect(c.read(n))
}

func (c *client) requireAdministrator(login string) {
	perm := api("repos/" + c.repo + "/collaborators/" + url.PathEscape(login) + "/permission")
	require(perm["permission"] == "admin" && obj(perm["user"])["type"] == "User", "GitHub administrator required")
}

func (c *client) submitGate4(v Gate4Review, action string) object {
	login := gh(nil, "api", "user", "--jq", ".login")
	data := object{"generation": v.Generation}
	key := v.Token
	harness := "Human review"
	if v.Status == "automatic" {
		require(action == "approve" && v.automaticToken != "" && v.Owner == login, "only the lease owner can submit automatic approval")
		key = "auto-" + sha256Hex(encode([]any{v.Key, v.Revision}))
		data["automatic_token"] = v.automaticToken
		harness = "Repository automatic approval"
	} else {
		c.requireAdministrator(login)
		data["gate4_token"] = v.Token
	}
	id := "gate4-" + action + "-" + key
	dir := filepath.Join(must(devhome.Resolve("")), "gate4")
	require(os.MkdirAll(dir, 0700) == nil, "cannot save decision")
	path := filepath.Join(dir, key)
	_, statErr := os.Stat(path)
	require(os.IsNotExist(statErr), "decision already submitted or unavailable. Inspect original workflow and signed history")
	if action == "repair" {
		data["problem"] = "human-review"
	} else {
		dir := must(os.MkdirTemp("", "gate4-*"))
		defer os.RemoveAll(dir)
		file := filepath.Join(dir, "review.json")
		receipt := object{"issue": v.Issue, "pr": v.PR, "gate": 4, "head": v.Head, "base": v.Base, "result": "passed", "environment": "GitHub", "execution": id, "harness": harness, "time": iso(time.Now()), "reviewer": login, "gate3": v.Gate3}
		require(os.WriteFile(file, encode(receipt), 0600) == nil, "cannot save approval")
		data["evidence"] = c.publish(v.Issue, []string{file})[0]
		if v.Status != "automatic" {
			data["human_approval"] = v.Head
		}
		if len(v.skips) > 0 {
			data["skips"] = v.skips
		}
	}
	fresh := c.readFresh(v.Issue)
	require(clean(fresh) && num(obj(fresh["state"])["revision"]) == v.Revision && v.Until.After(time.Now()), "stale decision")
	p := object{"v": 1, "id": id, "revision": v.Revision, "action": action, "data": data}
	// Serialize submissions from this installation. After a lost response only
	// a signed event can establish the outcome. Never dispatch on a retry.
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	require(err == nil, "decision already submitted or unavailable. Inspect original workflow and signed history")
	_, err = f.WriteString(id)
	require(f.Close() == nil && err == nil, "cannot record decision")
	result, err := attempt(func() any { return c.dispatch(v.Issue, p, false) })
	if err == nil {
		return obj(result)
	}
	c.issues = map[int]object{}
	for _, e := range c.events(c.read(v.Issue)) {
		if e["id"] == id && e["actor"] == login && e["action"] == action && equal(e["data"], data) && num(e["revision"]) == v.Revision {
			return object{"status": "confirmed", "id": id, "action": action}
		}
	}
	require(false, "dispatch uncertain. Inspect original workflow and signed history for "+id)
	return nil
}
