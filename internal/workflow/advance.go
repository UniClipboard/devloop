package workflow

import "time"

// Project only confirmed workflow facts. A recommendation never authorizes
// a transition. The writer rechecks the exact request against current policy.
func (c *client) advanceStatus(i, r object) object {
	s := obj(r["state"])
	phase := str(s["phase"])
	out := compact(r)
	wait := func(reason string) object { out["wait"] = reason; return out }
	step := func(action string) object {
		if !one(action, list(r["actions"])...) {
			return wait("action_unavailable")
		}
		out["step"] = action
		return out
	}
	if phase == "cancelled" {
		return wait("cancelled")
	}
	if !clean(r) {
		return wait("projection_pending")
	}
	if s["closed"] == true {
		return wait("app_closed")
	}
	if i["state"] != "open" || i["locked"] == true || len(list(r["holds"])) > 0 || !one(c.policy().Repository.DispatchLabel, labels(i)...) {
		return wait("manual_hold")
	}
	for _, e := range c.events(i) {
		if acquire(str(e["action"])) {
			out["acquisition"] = e["id"]
		}
		if e["action"] == "unblock" && obj(e["data"])["reason"] == "decision" {
			out["decisionRevision"] = num(e["revision"]) + 1
		}
	}
	if text(s["owner"]) {
		if !stamp(s["until"]).After(time.Now()) || s["takeover_at"] != nil {
			return wait("lease_invalid")
		}
		if !c.offline && gh(nil, "api", "user", "--jq", ".login") != s["owner"] {
			return wait("foreign_owner")
		}
	}
	if len(list(s["blockers"])) > 0 {
		if c.proof(i, r) != "" {
			return step("unblock")
		}
		return wait("blocked_" + list(s["blockers"])[0])
	}
	if len(r["pending_dependencies"].([]int)) > 0 {
		return wait("dependencies_pending")
	}
	if len(list(r["missing_capabilities"])) > 0 {
		return wait("capabilities_pending")
	}
	gates := c.policy().LevelSpecFor(str(s["level"])).Policy.Gates
	switch phase {
	case "triage":
		return step("plan")
	case "planning":
		if gates.Gate1 == "required_human" {
			return wait("gate1_human_plan")
		}
		return step("ready")
	case "ready":
		if s["checkpoint"] != nil {
			return step("resume")
		}
		return step("claim")
	case "merged":
		return wait("administrator_release")
	}
	if !text(s["owner"]) {
		return wait("lease_invalid")
	}
	if phase == "in-progress" {
		return step("check")
	}
	candidate := obj(s["candidate"])
	var checks []object
	if c.offline {
		if i["checks"] != nil {
			checks = rows(i["checks"])
		}
	} else {
		eval, pr := c.evaluateCandidate(s)
		gates = eval.Policy.Gates
		if phase != "verified" && (obj(pr["base"])["sha"] != candidate["base"] || pr["state"] != "open") {
			return wait("candidate_changed")
		}
		if phase == "in-review" {
			view := c.pr(num(candidate["pr"]), "headRefOid,statusCheckRollup")
			if view["headRefOid"] != candidate["head"] {
				return wait("candidate_changed")
			}
			if view["statusCheckRollup"] != nil {
				checks = rows(view["statusCheckRollup"])
			}
			if len(checks) >= 100 {
				checks = c.checks(candidate)
			}
		}
	}
	switch phase {
	case "verifying":
		if gates.Gate3.Mode == "independent" || s["independent"] == true {
			return wait("gate3_independent_verifier")
		}
		return step("verify")
	case "in-review":
		if gates.Gate4.Approve == "human" {
			return wait("gate4_human_approval")
		}
		if len(checks) == 0 {
			return wait("ci_pending")
		}
		for _, row := range checks {
			if passed(row) || c.advisory(row) {
				continue
			}
			if one(str(row["conclusion"]), "FAILURE", "TIMED_OUT", "CANCELLED") || one(str(row["state"]), "FAILURE", "ERROR") {
				return step("repair")
			}
			if row["status"] != "COMPLETED" {
				return wait("ci_pending")
			}
		}
		return step("approve")
	case "verified":
		if gates.Gate4.Merge == "manual" {
			return wait("gate4_manual_merge")
		}
		return wait("integration_pending")
	}
	return wait("action_unavailable")
}
