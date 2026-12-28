package workflow

import (
	"maps"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/UniClipboard/devloop/internal/policy"
)

type edge struct {
	action, dest string
	from         []string
}

var edges = []edge{
	{"plan", "planning", []string{"triage", "verifying", "in-progress", "in-review"}},
	{"ready", "ready", []string{"triage", "planning"}},
	{"claim", "in-progress", []string{"ready"}}, {"handoff", "ready", []string{"in-progress"}}, {"resume", "in-progress", []string{"ready"}},
	{"check", "verifying", []string{"in-progress"}}, {"verify", "in-review", []string{"verifying"}},
	{"repair", "in-progress", []string{"verifying", "in-review", "verified"}}, {"approve", "verified", []string{"in-review"}},
	{"requeue", "ready", []string{"verifying", "verified", "in-review"}}, {"merge", "merged", []string{"verified"}}, {"release", "released", []string{"merged"}},
}
var gates = map[string]int{"ready": 1, "check": 2, "verify": 3, "approve": 4}
var reasons = []string{"decision", "dependency", "environment", "device", "external", "visual"}
var sha = regexp.MustCompile(`^[0-9a-f]{40}$`).MatchString
var digest = regexp.MustCompile(`^[0-9a-f]{64}$`).MatchString

func acquire(a string) bool { return one(a, "claim", "resume", "takeover") }
func lease(s, e object) {
	leaseWithPolicy(s, e, policy.BuiltinDefault())
}
func leaseWithPolicy(s, e object, pol *policy.Config) {
	if pol == nil {
		pol = policy.BuiltinDefault()
	}
	a, d := str(e["action"]), obj(e["data"])
	now := stamp(e["at"])
	require(!now.IsZero(), "invalid time")
	if !one(a, "claim", "resume") {
		require(text(s["owner"]) && num(d["generation"]) == num(s["generation"]), "stale generation")
		require(!now.Before(stamp(s["activity"])), "clock regression")
		switch a {
		case "warn":
			require(s["takeover_at"] == nil && !now.Before(stamp(s["until"])), "lease active")
			s["takeover_at"] = iso(now.Add(time.Duration(pol.Lifecycle.WarnGraceMinutes) * time.Minute))
			s["activity"] = e["at"]
			return
		case "takeover":
			require(s["takeover_at"] != nil && !now.Before(stamp(s["takeover_at"])), "grace active")
		default:
			require(s["owner"] == e["actor"], "wrong owner")
		}
	}
	if acquire(a) {
		for _, cap := range list(s["capabilities"]) {
			require(one(cap, list(d["capabilities"])...), "required capability unavailable")
		}
		s["generation"] = num(s["generation"]) + 1
	}
	s["owner"] = e["actor"]
	s["until"] = iso(now.Add(time.Duration(pol.Lifecycle.LeaseMinutes) * time.Minute))
	s["activity"] = e["at"]
	s["takeover_at"] = nil
}
func record(s, e object, g int) {
	d := obj(e["data"])
	o := obj(d["evidence"])
	result := str(o["result"])
	require(g >= 1 && g <= 4 && one(result, "passed", "failed", "running", "pending", "stale", "blocked", "skipped"), "missing result")
	require(text(o["environment"]) && text(o["execution"]) && text(o["harness"]) && !stamp(o["time"]).IsZero(), "missing execution details")
	require(sha(str(o["head"])) && (g != 2 || sha(str(o["base"]))), "invalid commit")
	switch evidenceStore(o) {
	case "branch":
		require(sha(str(o["blob"])) && o["artifact"] == nil, "invalid commit")
	case "artifact":
		require(o["blob"] == nil && validArtifactRef(obj(o["artifact"])), "invalid artifact reference")
	default:
		require(false, "unsupported evidence store")
	}
	require(digest(str(o["sha256"])), "invalid checksum")
	if result == "skipped" {
		require(text(o["policy"]) && text(o["reason"]), "unexplained skip")
	}
	obs := obj(s["observations"])
	if e["action"] != "evidence" {
		require(result == "passed", "gate unresolved")
		if g == 2 {
			require(o["head"] == d["head"], "stale evidence")
			require(o["base"] == d["base"], "stale base")
		}
		candidate := obj(s["candidate"])
		if g > 2 {
			require(o["head"] == candidate["head"], "stale evidence")
		}
		for i := 2; i < g; i++ {
			require(obj(obs[strconv.Itoa(i)])["result"] == "passed", "earlier gate unresolved")
		}
		if g == 3 && d["session_proof"] != nil {
			candidate["session_verified"] = true
		} else if g == 3 && s["independent"] == true {
			require(!strings.EqualFold(str(e["actor"]), str(candidate["author"])), "independent verifier required")
		}
	}
	k := strconv.Itoa(g)
	copy := maps.Clone(o)
	copy["actor"] = e["actor"]
	obs[k] = copy
	first := obj(s["first_failure"])
	if result == "failed" && first[k] == nil {
		first[k] = maps.Clone(copy)
	}
}
func enroll(s, d object) {
	enrollWithPolicy(s, d, policy.BuiltinDefault())
}
func enrollWithPolicy(s, d object, pol *policy.Config) {
	if pol == nil {
		pol = policy.BuiltinDefault()
	}
	deps := []int{}
	if raw, ok := d["dependencies"]; ok {
		for _, v := range array(raw) {
			n := num(v)
			require(n > 0 && !slices.Contains(deps, n), "invalid dependencies")
			deps = append(deps, n)
		}
	}
	s["dependencies"] = deps
	caps := sorted(list(d["capabilities"]))
	platforms := 0
	allowedOther := append(slices.Clone(pol.Repository.Capabilities.Tools), pol.Repository.Capabilities.Environments...)
	for _, v := range caps {
		if one(v, pol.Repository.Capabilities.Platforms...) {
			platforms++
		} else {
			require(one(v, allowedOther...), "invalid capabilities")
		}
	}
	require(platforms <= 1, "invalid capabilities")
	s["capabilities"] = caps
	for _, k := range []string{"required", "channels"} {
		items := list(d[k])
		require(d[k] != nil && (k != "required" || len(items) > 0) && len(sorted(slices.Clone(items))) == len(items), "invalid "+k)
		s[k] = items
	}
	level, ok := d["level"]
	if !ok {
		level = pol.LowestLevel()
	}
	require(pol.HasLevel(str(level)), "invalid merge level")
	s["level"] = level
	s["phase"] = "triage"
	s["independent"] = d["independent"] == true
	s["blockers"] = []string{}
	for _, k := range []string{"prs", "repairs", "published", "observations", "first_failure"} {
		s[k] = object{}
	}
}
func advance(s, e object) {
	advanceWithPolicy(s, e, policy.BuiltinDefault())
}
func advanceWithPolicy(s, e object, pol *policy.Config) {
	if pol == nil {
		pol = policy.BuiltinDefault()
	}
	p, a, d := str(s["phase"]), str(e["action"]), obj(e["data"])
	candidate := obj(s["candidate"])
	dest := ""
	for _, edge := range edges {
		if edge.action == a && one(p, edge.from...) {
			dest = edge.dest
		}
	}
	require(dest != "", "illegal "+p+" -> "+a)
	if one(a, "verify", "approve", "repair", "requeue", "merge") {
		require(num(d["generation"]) > 0 && num(d["generation"]) == num(s["generation"]), "stale generation")
	}
	if g := gates[a]; g != 0 && (g != 1 || p == "planning") {
		record(s, e, g)
	}
	switch a {
	case "ready":
		if p == "planning" {
			require(text(d["plan"]), "missing accepted plan")
		}
		if text(d["plan"]) {
			s["plan"] = d["plan"]
		}
	case "claim", "resume":
		require((s["checkpoint"] != nil) == (a == "resume"), "checkpoint required for resume")
		leaseWithPolicy(s, e, pol)
		if a == "resume" {
			require(d["head"] == obj(s["checkpoint"])["head"], "wrong checkpoint")
			s["resumed"] = s["checkpoint"]
			delete(s, "checkpoint")
		}
	case "handoff":
		leaseWithPolicy(s, e, pol)
		require(sha(str(d["head"])) && sha(str(d["blob"])), "invalid commit")
		s["checkpoint"] = object{"head": d["head"], "blob": d["blob"]}
		s["owner"] = nil
	case "check":
		leaseWithPolicy(s, e, pol)
		require(num(d["pr"]) > 0, "invalid PR")
		out := str(d["outcome"])
		require(one(out, list(s["required"])...) && obj(s["prs"])[out] == nil, "unexpected outcome")
		s["candidate"] = object{"outcome": out, "author": e["actor"], "pr": d["pr"], "base": d["base"], "head": d["head"]}
	case "repair":
		if d["session_proof"] != nil {
			require(p == "verifying" && obj(d["evidence"])["result"] == "failed", "expected failed verification")
			record(s, object{"action": "evidence", "data": d, "actor": e["actor"]}, 3)
		}
		k := str(d["problem"])
		require(text(k), "missing problem")
		r := obj(s["repairs"])
		r[k] = num(r[k]) + 1
		if num(r[k]) > pol.Lifecycle.MaxRepairsPerProblem || d["architecture"] == true {
			a = "plan"
			dest = "planning"
		}
	case "approve":
		if postMergeApproval(e) {
			candidate["approved_commit"] = d["commit"]
		}
		skips := object{}
		if v, ok := d["skips"]; ok {
			skips = obj(v)
			require(skips != nil, "skip policy missing")
		}
		for name, v := range skips {
			require(text(name) && text(obj(v)["reason"]) && text(obj(v)["policy"]), "skip policy missing")
		}
		candidate["skips"] = skips
	case "requeue":
		s["owner"] = nil
		delete(s, "candidate")
	case "merge":
		require(sha(str(d["commit"])), "invalid commit")
		require(candidate["approved_commit"] == nil || candidate["approved_commit"] == d["commit"], "different approved merge")
		pr := maps.Clone(candidate)
		pr["commit"] = d["commit"]
		prs := obj(s["prs"])
		prs[str(pr["outcome"])] = pr
		s["owner"] = nil
		if len(prs) < len(list(s["required"])) {
			dest = "ready"
		} else {
			s["closed"] = len(list(s["channels"])) == 0
		}
	case "release":
		versions := object{}
		for k, v := range obj(s["published"]) {
			versions[k] = obj(v)["version"]
		}
		require(len(versions) == len(list(s["channels"])), "missing channel")
		require(reflect.DeepEqual(d["versions"], versions) && obj(d["evidence"])["result"] == "passed", "post-release verification missing")
		s["closed"] = true
	}
	if one(a, "repair", "plan", "merge", "requeue") {
		for k, v := range obj(s["observations"]) {
			if a == "plan" || k != "1" {
				obj(v)["result"] = "stale"
			}
		}
	}
	if a == "plan" {
		s["owner"] = nil
		s["repairs"] = object{}
	}
	s["phase"] = dest
}
func apply(s, e object) {
	applyWithPolicy(s, e, policy.BuiltinDefault())
}
func applyWithPolicy(s, e object, pol *policy.Config) {
	if pol == nil {
		pol = policy.BuiltinDefault()
	}
	a, d, p := str(e["action"]), obj(e["data"]), str(s["phase"])
	require(num(e["v"]) == 1 && e["revision"] != nil && num(e["revision"]) == num(s["revision"]) && reflect.DeepEqual(encode(e["revision"]), encode(s["revision"])), "stale revision or version")
	require(text(e["id"]) && text(e["actor"]), "missing request identity")
	require(d != nil && s["closed"] == false, "invalid payload or closed issue")
	b := list(s["blockers"])
	if p == "" {
		require(a == "create", "missing creation")
	}
	if len(b) > 0 {
		require(one(a, "renew", "evidence", "block", "unblock", "cancel"), "blocked")
	}
	switch a {
	case "create":
		require(p == "", "duplicate creation")
		enrollWithPolicy(s, d, pol)
	case "evidence":
		require(one(p, "in-progress", "verifying", "in-review"), "unexpected observation")
		require(num(d["generation"]) > 0 && num(d["generation"]) == num(s["generation"]), "stale generation")
		g := num(d["gate"])
		require(g > 0 && g == map[string]int{"in-progress": 2, "verifying": 3, "in-review": 4}[p], "wrong observation phase")
		require(obj(d["evidence"])["result"] != "passed", "pass through gate action")
		record(s, e, g)
	case "renew", "warn", "takeover":
		leaseWithPolicy(s, e, pol)
	case "block", "unblock":
		k := str(d["reason"])
		require(one(k, reasons...), "unknown blocker")
		i := slices.Index(b, k)
		require((i >= 0) == (a == "unblock"), "blocker conflict")
		if i < 0 {
			b = append(b, k)
		} else {
			b = slices.Delete(b, i, i+1)
		}
		s["blockers"] = sorted(b)
	case "cancel":
		s["closed"] = true
		s["phase"] = "cancelled"
		s["owner"] = nil
		s["blockers"] = []string{}
	case "publish":
		channel := str(d["channel"])
		require(p == "merged" && one(channel, list(s["channels"])...) && text(d["version"]), "invalid publication")
		require(one(str(d["provider"]), "github", "attested") && text(d["product"]) && text(d["platform"]), "invalid release identity")
		o := obj(d["evidence"])
		require(o["result"] == "passed" && sha(str(d["source"])) && o["head"] == d["source"], "publication not verified")
		obj(s["published"])[channel] = d
	default:
		advanceWithPolicy(s, e, pol)
	}
	labels := []string{"status:" + str(s["phase"])}
	for _, r := range list(s["blockers"]) {
		labels = append(labels, "blocked:"+r)
	}
	s["labels"] = labels
	s["revision"] = num(s["revision"]) + 1
}
func replay(events []object) object {
	return replayWithPolicy(events, policy.BuiltinDefault())
}
func replayWithPolicy(events []object, pol *policy.Config) object {
	s := object{"closed": false, "phase": nil, "revision": 0}
	seen := map[string]bool{}
	for _, e := range events {
		id := str(e["id"])
		require(!seen[id], "ambiguous history")
		applyWithPolicy(s, e, pol)
		seen[id] = true
	}
	return s
}
