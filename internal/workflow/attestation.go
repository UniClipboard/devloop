package workflow

import (
	"encoding/json"
	"fmt"
	"os"
	"strconv"

	"github.com/UniClipboard/devloop/internal/attestation"
)

// Only new transitions check the report. Replay uses the original App event.
func (c *client) verifySession(n int, prior, e object) {
	d := obj(e["data"])
	proof := obj(d["session_proof"])
	k := obj(prior["candidate"])
	o := obj(d["evidence"])
	s := attestation.Scope{
		Repository: c.repo, Issue: n, Revision: num(prior["revision"]), Generation: num(prior["generation"]),
		PR: num(k["pr"]), Base: str(k["base"]), Head: str(k["head"]),
		Gate2: str(nested(prior, "observations", "2")["sha256"]), Gate3: str(o["sha256"]), Result: str(o["result"]),
		Implementer: str(proof["implementer"]), Verifier: str(proof["verifier"]), Turn: str(proof["turn"]),
	}

	require(prior["phase"] == "verifying" && o["head"] == s.Head && o["base"] == s.Base &&
		digest(s.Implementer) && digest(s.Verifier) && digest(s.Turn) && s.Implementer != s.Verifier, "invalid Gate 3 session proof")
	if proof["check_run"] != nil || os.Getenv("DEVLOOP_CHECK_APP_ID") != "" {
		app, err := strconv.ParseInt(os.Getenv("DEVLOOP_CHECK_APP_ID"), 10, 64)
		id := num(proof["check_run"])
		require(err == nil && app > 0 && app != int64(c.identity().app) && id > 0 && len(proof) == 4, "invalid Gate 3 check proof")
		var run attestation.CheckRun
		raw := gh(nil, "api", fmt.Sprintf("repos/%s/check-runs/%d", c.repo, id))
		require(json.Unmarshal([]byte(raw), &run) == nil && run.ID == int64(id) && run.Matches(app, attestation.CheckName, s.Head, s.Digest()), "invalid Gate 3 check proof")
		return
	}
	// The local daemon separates contexts. The workflow trusts the existing
	// authorized GitHub actor only for that actor's own assignment.
	require(text(prior["owner"]) && e["actor"] == prior["owner"] && k["author"] == prior["owner"], "wrong review owner")
	require(len(proof) == 4 && proof["scope"] == s.Digest() && num(d["generation"]) == s.Generation, "invalid Gate 3 session proof")
}

// Derive an attempt from confirmed history. Lease renewals do not create workers.
func (c *client) gateStatus(n int, r object) object {
	s := obj(r["state"])
	events := c.events(c.read(n))
	// A lost --wait reply must be recoverable even if repair cleared the
	// observations or escalated to planning. Match the entire original request.
	requests := make(map[int]string)
	for _, e := range events {
		if obj(e["data"])["session_proof"] != nil {
			req := object{"v": e["v"], "id": e["id"], "action": e["action"], "revision": e["revision"], "data": e["data"]}
			requests[num(e["revision"])] = sha256Hex(encode(req))
		}
	}
	if len(requests) > 0 {
		r["gate3_requests"] = requests
	}
	observed := c.observeCandidate(r)
	if r["external_merge"] != nil || !one(str(s["phase"]), "in-progress", "verifying", "in-review") {
		return r
	}
	require(clean(r) && len(list(r["holds"])) == 0 && len(list(s["blockers"])) == 0 && len(r["pending_dependencies"].([]int)) == 0, "held or inconsistent task")
	if c.policy().Repository.Evidence.Store != "artifact" {
		c.origin()
	}
	for _, e := range events {
		switch e["action"] {
		case "claim", "takeover", "resume", "repair":
			r["attempt"] = num(e["revision"]) + 1
		case "check":
			r["check_revision"] = num(e["revision"]) + 1
			r["checked_at"] = e["at"]
			r["changed"] = num(obj(e["data"])["generation"]) != num(s["generation"])
		}
	}
	if s["phase"] == "in-progress" {
		delete(r, "changed")
		require(one("check", list(r["actions"])...) && gh(nil, "api", "user", "--jq", ".login") == s["owner"], "wrong implementation owner")
		// Only the original begin command can reuse the intake turn. A
		// takeover, handoff or repair has its own attempt and reservation.
		if r["attempt"] == 3 && events[2]["id"] == fmt.Sprintf("begin-%d-2-claim", n) &&
			events[0]["actor"] == s["owner"] && events[1]["actor"] == s["owner"] {
			r["started"] = true
		}
		spec := c.policy().LevelSpecFor(str(s["level"]))
		r["policy"] = object{
			"level":            str(s["level"]),
			"agent_tier":       spec.Policy.AgentTier,
			"gate2_mode":       spec.Policy.Gates.Gate2.Mode,
			"gate3_mode":       spec.Policy.Gates.Gate3.Mode,
			"verifier_tier":    spec.Policy.Gates.Gate3.VerifierTier,
			"gate4_approve":    spec.Policy.Gates.Gate4.Approve,
			"gate4_merge":      spec.Policy.Gates.Gate4.Merge,
			"require_pr_media": spec.Policy.Gates.Gate4.RequirePRMedia,
			"batch":            spec.Policy.Batch,
		}
	} else {
		require(s["phase"] == "in-review" || one("verify", list(r["actions"])...), "verification unavailable")
		k := obj(s["candidate"])
		pr := c.pr(num(k["pr"]), "headRefOid,baseRefOid,baseRefName,state")
		require(pr["state"] == "OPEN" && pr["baseRefName"] == c.branch() && sha(str(pr["headRefOid"])) && sha(str(pr["baseRefOid"])), "unavailable PR")
		if pr["headRefOid"] != k["head"] || pr["baseRefOid"] != k["base"] {
			r["changed"] = true
			return r
		}
		receipt := c.verifyConfirmedEvidence(n, "check", object{"evidence": nested(s, "observations", "2")}, s)
		if s["phase"] == "verifying" {
			r["required_checks"], r["ci_blocker"] = c.requiredCheckStatus(c.checks(k))
		}
		results := object{}
		for _, name := range []string{"result", "environment", "execution", "harness", "checks", "findings", "resources"} {
			if value := receipt[name]; value != nil {
				results[name] = value
			}
		}
		r["gate2_results"] = results
		eval := c.evaluatePR(s, observed)
		r["policy"] = object{
			"level":                 eval.Level,
			"agent_tier":            eval.Policy.AgentTier,
			"gate2_mode":            eval.Policy.Gates.Gate2.Mode,
			"gate3_mode":            eval.Policy.Gates.Gate3.Mode,
			"verifier_tier":         eval.Policy.Gates.Gate3.VerifierTier,
			"gate4_approve":         eval.Policy.Gates.Gate4.Approve,
			"gate4_merge":           eval.Policy.Gates.Gate4.Merge,
			"require_pr_media":      eval.Policy.Gates.Gate4.RequirePRMedia,
			"pr_guards":             eval.PRGuards,
			"batch":                 eval.Policy.Batch,
			"required_capabilities": eval.RequiredCapabilities,
			"verification_profiles": eval.VerificationProfiles,
		}
	}
	return r
}
