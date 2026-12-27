package workflow

import (
	"fmt"
	"os"
	"regexp"
	"strings"
	"time"
)

var priority = []string{"warn", "takeover", "resume", "unblock", "claim", "triage", "create"}

func (c *client) scan() []object {
	if !c.offline {
		for _, i := range pages("repos/" + c.repo + "/issues?state=open&per_page=100") {
			if i["pull_request"] != nil {
				continue
			}
			names := labels(i)
			if one("devloop", names...) || c.eligible(i) {
				c.order = append(c.order, num(i["number"]))
			}
		}
	}
	buckets := make([][]object, len(priority))
	for _, n := range c.order {
		item, err := attempt(func() any { return c.offer(c.read(n)) })
		if err != nil {
			fmt.Fprintln(os.Stderr, string(encode(object{"number": n, "error": err.Error()})))
			continue
		}
		row := obj(item)
		for rank, a := range priority {
			if one(a, list(row["actions"])...) {
				buckets[rank] = append(buckets[rank], row)
				break
			}
		}
	}
	result := []object{}
	for _, b := range buckets {
		result = append(result, b...)
	}
	return result
}
func (c *client) maintainer(i object) bool {
	if c.offline {
		return i["maintainer_dispatch"] == true
	}
	e := obj(i["dispatch_event"])
	actor := obj(e["actor"])
	login := str(actor["login"])
	if e["event"] != "labeled" || actor["type"] != "User" || num(actor["id"]) <= 0 || !regexp.MustCompile(`^[A-Za-z0-9-]+$`).MatchString(login) {
		return false
	}
	permission := api("repos/" + c.repo + "/collaborators/" + login + "/permission")
	user := obj(permission["user"])
	return user["id"] == actor["id"] && user["type"] == "User" && (one(str(permission["permission"]), "admin", "maintain") || permission["permission"] == "write" && permission["role_name"] == "maintain")
}
func (c *client) cutover() time.Time {
	cutover := os.Getenv("DEVLOOP_CUTOVER")
	if c.offline || strings.EqualFold(c.repo, "UniClipboard/UniClipboard") {
		cutover = "2026-12-15T16:49:25Z"
	} else if cutover == "" {
		cutover = c.policy().Repository.Cutover
	}
	require(cutover == "" || !stamp(cutover).IsZero(), "invalid cutover")
	return stamp(cutover)
}
func (c *client) eligible(i object) bool {
	names := labels(i)
	if batchReport(i) && !one("devloop", names...) {
		return false
	}
	created := stamp(i["created_at"])
	if created.IsZero() || i["state"] != "open" || i["locked"] == true || len(holds(i, nil)) > 0 || i["assignees"] != nil && len(array(i["assignees"])) > 0 {
		return false
	}
	for _, l := range names {
		if managed(l) && l != "status:triage" {
			return false
		}
	}
	user := obj(i["user"])
	if user["type"] == "Bot" && !one("devloop", names...) {
		return false
	}
	if cut := c.cutover(); !cut.IsZero() && created.Before(cut) {
		return one("devloop", names...) && c.maintainer(i)
	}
	return true
}
func (c *client) offer(i object) object {
	if i["state"] != "open" {
		return nil
	}
	if len(c.events(i)) == 0 {
		require(!stamp(i["created_at"]).IsZero(), "invalid creation time")
		if num(obj(i["user"])["id"]) == c.identity().bot || !c.eligible(i) || c.related(i, 0, time.Time{}) {
			return nil
		}
		offer := object{"number": i["number"], "revision": 0, "actions": []string{"create"}}
		if deps := c.intakeDependencies(i); len(deps) > 0 {
			if !c.intakeReady(i, deps) {
				return nil
			}
			offer["dependencies"] = deps
		}
		return offer
	}
	require(one("devloop", labels(i)...), "missing enrollment label")
	r := c.inspect(i)
	s := obj(r["state"])
	actions := list(r["actions"])
	if one("warn", actions...) || one("takeover", actions...) || one("unblock", actions...) {
		c.observeCandidate(r)
		if r["external_merge"] != nil {
			return nil
		}
	}
	if len(list(s["blockers"])) > 0 {
		reason := c.proof(i, r)
		if reason == "" {
			return nil
		}
		r["reason"] = reason
	} else if s["phase"] == "triage" && one("ready", list(r["actions"])...) {
		r["actions"] = []string{"triage"}
	}
	return r
}
func (c *client) proof(i, r object) string {
	s := obj(r["state"])
	if len(list(r["holds"])) > 0 || s["closed"] == true {
		return ""
	}
	events := c.events(i)
	for _, reason := range list(s["blockers"]) {
		if reason == "dependency" && len(s["dependencies"].([]int)) > 0 && len(r["pending_dependencies"].([]int)) == 0 {
			return reason
		}
		if !one(reason, "device", "environment", "external") {
			continue
		}
		for j := len(events) - 1; j >= 0; j-- {
			e := events[j]
			d := obj(e["data"])
			if e["action"] != "block" || d["reason"] != reason {
				continue
			}
			if reason == "environment" && d["recovery"] == "capabilities" && len(list(s["capabilities"])) > 0 && len(list(r["missing_capabilities"])) == 0 {
				return reason
			}
			if n := num(d["recovery_issue"]); n > 0 && len(c.pending(num(i["number"]), []int{n})) == 0 {
				history := c.events(c.read(n))
				if stamp(history[len(history)-1]["at"]).After(stamp(e["at"])) {
					return reason
				}
			}
			break
		}
	}
	return ""
}
func (c *client) recover(n int) object {
	i := c.read(n)
	r := c.inspect(i)
	reason := c.proof(i, r)
	require(reason != "" && i["state"] == "open" && one("devloop", labels(i)...), "no verified recovery")
	s := obj(r["state"])
	rev := num(s["revision"])
	caps := []string{}
	if len(list(r["missing_capabilities"])) == 0 {
		caps = list(s["capabilities"])
	}
	return c.dispatch(n, object{"v": 1, "id": fmt.Sprintf("recover-%d-%d-%s", n, rev, reason), "revision": rev, "action": "unblock", "data": object{"automatic": true, "reason": reason, "capabilities": caps}}, true)
}

// Re-read only the selected issue and its prerequisites in a fresh CLI process.
// A create offer authorizes enrollment only. The App still owns the lease.
func (c *client) preflight(n int) []object {
	if !c.offline && c.policy().Repository.StateLog.Store == "single_comment" {
		// Enrollment would create a history this installation cannot replay.
		stateVerifyPublicKey(c.repo)
	}
	i := c.read(n)
	if i["pull_request"] != nil || !one(c.policy().Repository.DispatchLabel, labels(i)...) || len(c.events(i)) != 0 {
		return []object{}
	}
	offer := c.offer(i)
	if offer == nil {
		return []object{}
	}
	c.checkLegacyOwnership(i)
	offer["title"] = i["title"]
	if cfg := c.policy(); cfg.Repository.StateLog.Store == "protected_branch" {
		for _, tier := range cfg.TierIDs() {
			if cfg.LevelSpecFor(tier).Policy.Gates.Gate3.Mode == "independent" {
				offer["requires_verifier"] = true
			}
		}
		var profiles []string
		for _, p := range cfg.Verification.Profiles {
			if one("gate3", p.AppliesTo...) {
				profiles = append(profiles, p.ID)
			}
		}
		if len(profiles) > 0 {
			offer["requires_verifier"] = true
			offer["gate3_profiles"] = profiles
		}
	}
	return []object{offer}
}
