package workflow

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"maps"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/UniClipboard/devloop/internal/attestation"
	"github.com/UniClipboard/devloop/internal/policy"
)

func equal(a, b any) bool { return string(encode(a)) == string(encode(b)) }
func (c *client) write(n int, method, suffix string, fields ...string) object {
	args := []string{"api", "-X", method, c.path(n) + suffix}
	for _, field := range fields {
		args = append(args, "-f", field)
	}
	raw := gh(nil, args...)
	if raw == "" {
		return nil
	}
	return obj(decode([]byte(raw)))
}
func (c *client) preserve(i object, actual []string) {
	for _, name := range list(i["manual"]) {
		if !one(name, actual...) {
			c.write(num(i["number"]), "POST", "/labels", "labels[]="+name)
		}
	}
	require(len(list(i["manual"])) == 0, "explicit hold")
}
func clean(r object) bool {
	d := obj(r["drift"])
	return d["closure"] == false && len(list(d["add"])) == 0 && len(list(d["remove"])) == 0
}
func (c *client) project(i object) {
	r := c.inspect(i)
	d := obj(r["drift"])
	n := num(i["number"])
	add := []string{}
	for _, name := range list(d["add"]) {
		add = append(add, "labels[]="+name)
	}
	if len(add) > 0 {
		c.write(n, "POST", "/labels", add...)
	}
	for _, name := range list(d["remove"]) {
		blocker := strings.HasPrefix(name, "blocked:")
		if blocker {
			prev := obj(i["blocker_events"])[name]
			c.labelEvents(i)
			require(prev != nil && obj(i["blocker_events"])[name] == prev && len(list(i["manual"])) == 0, "explicit hold")
		}
		c.write(n, "DELETE", "/labels/"+url.QueryEscape(name))
		if blocker {
			c.labelEvents(i)
			c.preserve(i, slices.DeleteFunc(labels(i), func(l string) bool { return l == name }))
		}
	}
	if d["closure"] == true {
		require(obj(r["state"])["closed"] == true, "manual closure requires reconciliation")
		c.write(n, "PATCH", "", "state=closed")
	}
}
func (c *client) blob(o object) object {
	require(sha(str(o["blob"])), "invalid receipt blob")
	raw := must(base64.StdEncoding.DecodeString(str(api("repos/" + c.repo + "/git/blobs/" + str(o["blob"]))["content"])))
	require(fmt.Sprintf("%x", sha256.Sum256(raw)) == o["sha256"], "receipt mismatch")
	return obj(decode(raw))
}
func (c *client) publication(s, v object) {
	prefix := "repos/" + c.repo
	source := str(v["source"])
	require(sha(source), "invalid release source")
	for _, pr := range obj(s["prs"]) {
		compare := api(prefix + "/compare/" + str(obj(pr)["commit"]) + "..." + source)
		require(one(str(compare["status"]), "ahead", "identical"), "missing integration")
	}
	if v["provider"] == "github" {
		tag := url.PathEscape(str(v["version"]))
		rel := api(prefix + "/releases/tags/" + tag)
		require(text(rel["published_at"]) && rel["draft"] == false && rel["tag_name"] == v["version"] && api(prefix + "/commits/" + tag)["sha"] == source, "unconfirmed publication")
	}
}
func (c *client) loadReceipt(n int, a string, d, s, o object, enforcePolicy bool) object {
	if enforcePolicy {
		c.checkEvidenceStorePolicy(a, d, o)
	}
	switch evidenceStore(o) {
	case "branch":
		require(o["artifact"] == nil, "invalid receipt blob")
		return c.blob(o)
	case "artifact":
		require(o["blob"] == nil, "invalid artifact reference")
		return c.verifyArtifactEvidence(n, a, d, s, o)
	default:
		require(false, "unsupported evidence store")
		return nil
	}
}
func (c *client) verifyConfirmedEvidence(n int, a string, d, s object) object {
	return c.verifyEvidenceWithPolicy(n, a, d, s, false)
}
func (c *client) verifyEvidence(n int, a string, d, s object) {
	c.verifyEvidenceWithPolicy(n, a, d, s, true)
}
func (c *client) verifyEvidenceWithPolicy(n int, a string, d, s object, enforcePolicy bool) object {
	if a == "publish" {
		c.publication(s, d)
	}
	if a == "release" {
		for _, entry := range obj(s["published"]) {
			c.publication(s, obj(entry))
			c.loadReceipt(n, "publish", obj(entry), s, obj(obj(entry)["evidence"]), false)
		}
	}
	if d["evidence"] == nil {
		return nil
	}
	o := obj(d["evidence"])
	receipt := c.loadReceipt(n, a, d, s, o, enforcePolicy)
	require(num(receipt["issue"]) == n, "wrong receipt issue")
	if a == "publish" || a == "release" {
		keys := []string{"versions"}
		if a == "publish" {
			keys = strings.Fields("product platform channel source version provider")
		}
		require(receipt["action"] == a && receipt["result"] == "passed", "receipt scope mismatch")
		for _, k := range keys {
			require(equal(receipt[k], d[k]), "receipt scope mismatch")
		}
		return nil
	}
	gate := gates[a]
	if d["session_proof"] != nil {
		gate = 3
		require(receipt["base"] == o["base"] && text(receipt["findings"]) && text(receipt["checks"]), "missing verifier details")
	}
	if a == "evidence" {
		gate = num(d["gate"])
	}
	require(gate > 0 && num(receipt["gate"]) == gate && (gate != 2 && d["post_merge"] != true || receipt["base"] == o["base"]), "gate receipt mismatch")
	for _, k := range strings.Fields("head result time environment execution harness") {
		require(equal(receipt[k], o[k]), "gate receipt mismatch")
	}
	return receipt
}
func (c *client) validateTransition(i, prior, s, e object, admin bool, checks []object) {
	pol := c.policy()
	n := num(i["number"])
	a, d := str(e["action"]), obj(e["data"])
	if token, ok := d["automatic_token"]; ok {
		require(a == "approve" && digest(str(token)) && !postMergeApproval(e) && d["human_approval"] == nil && d["gate4_token"] == nil, "invalid automatic approval")
		repo := api("repos/" + c.repo)
		require(repo["archived"] == false && repo["default_branch"] == c.branch(), "repository changed")
		review := c.reviewGate4(i, int64(num(repo["id"])), appReviewer)
		require(review.Status == "automatic" && review.automaticToken == token && review.Owner == e["actor"] && review.Until.After(time.Now()), "stale automatic approval")
		require((len(review.skips) == 0 && d["skips"] == nil) || equal(review.skips, d["skips"]), "changed skip policy")
	}
	if token, ok := d["gate4_token"]; ok {
		require(admin && one(a, "approve", "repair") && digest(str(token)), "administrator decision required")
		repo := api("repos/" + c.repo)
		require(repo["archived"] == false && repo["default_branch"] == c.branch(), "repository changed")
		review := c.reviewGate4(i, int64(num(repo["id"])), appReviewer)
		require(review.Status == "pending" && review.Token == token && review.Until.After(time.Now()), "stale Gate 4 decision")
	}
	if a == "ready" && prior["phase"] == "triage" {
		spec := pol.LevelSpecFor(str(prior["level"]))
		require(spec.Policy.Gates.Gate1 != "required_human", str(prior["level"])+" requires an approved plan")
	}
	if (one(a, "warn", "takeover") || a == "unblock" && d["automatic"] == true) && pendingCandidate(prior) {
		require(c.externalMerge(prior, c.pull(prior)) == nil, "merged externally: audit required")
	}
	if one(a, "warn", "takeover") {
		since := time.Now().UTC().Truncate(time.Second).Add(-time.Duration(pol.Lifecycle.LeaseMinutes) * time.Minute)
		if a == "takeover" {
			since = time.Now().UTC().Truncate(time.Second).Add(-time.Duration(pol.Lifecycle.WarnGraceMinutes) * time.Minute)
		}
		if t := stamp(prior["activity"]); t.After(since) {
			since = t
		}
		require(!c.related(i, num(obj(prior["candidate"])["pr"]), since), "active PR or unavailable snapshot")
	}
	if a == "unblock" && d["automatic"] == true {
		r := c.inspect(i)
		missing := []string{}
		for _, cap := range list(prior["capabilities"]) {
			if !one(cap, list(d["capabilities"])...) {
				missing = append(missing, cap)
			}
		}
		r["missing_capabilities"] = missing
		require(c.proof(i, r) == d["reason"], "unverified recovery")
	}
	var evalRes *policy.EvalResult
	var evalPR object
	if postMergeApproval(e) {
		require(obj(d["evidence"])["base"] == obj(prior["candidate"])["base"], "wrong approval base")
		require(admin && d["human_approval"] == obj(prior["candidate"])["head"], "administrator must confirm approved head")
		res, prREST := c.decisionWithPR(prior, str(nested(prior, "observations", "3")["actor"]))
		evalRes, evalPR = &res, prREST
		require(res.Policy.Gates.Gate4.Merge == "manual", "post-merge approval requires a manual-merge level")
	}
	if a == "create" {
		declared := c.intakeDependencies(i)
		for _, dep := range declared {
			require(slices.Contains(s["dependencies"].([]int), dep), "missing declared dependency")
		}
		require(c.intakeReady(i, declared), "pending dependency")
		if !slices.Equal(declared, s["dependencies"].([]int)) {
			// Additional enrollment dependencies may still be pending, but must be valid.
			c.pending(n, s["dependencies"].([]int))
		}
	}
	if acquire(a) || one(a, "merge", "release") || postMergeApproval(e) {
		pending := c.pending(n, s["dependencies"].([]int))
		require(len(pending) == 0, "pending dependency")
	}
	if d["session_proof"] != nil {
		require(a == "verify" || a == "repair" || a == "evidence" && num(d["gate"]) == 3 && obj(d["evidence"])["result"] == "blocked", "invalid proof action")
		c.verifySession(n, prior, e)
		require(prior["takeover_at"] == nil && stamp(prior["until"]).After(time.Now()), "lease expired")
		if a == "verify" {
			c.required(c.checks(obj(prior["candidate"])))
		} else {
			c.validatePR(n, obj(prior["candidate"]), "verify", nil)
		}
	}
	if a == "verify" {
		c.decisionResult(s, str(e["actor"]))
	}
	if a == "approve" && !postMergeApproval(e) {
		res, prREST := c.decisionWithPR(prior, str(nested(prior, "observations", "3")["actor"]))
		evalRes, evalPR = &res, prREST
		if res.Policy.Gates.Gate4.Approve == "human" {
			require(admin && d["human_approval"] == obj(prior["candidate"])["head"], "maintainer must confirm approved head")
		}
	}
	if a == "merge" {
		res := c.decisionResult(prior, str(nested(prior, "observations", "3")["actor"]))
		if res.Policy.Gates.Gate4.Merge == "manual" {
			require(admin && d["human_approval"] == obj(prior["candidate"])["head"], "maintainer must confirm approved head")
		}
	}
	if one(a, "check", "verify", "approve", "merge", "requeue") {
		k := obj(s["candidate"])
		if a == "requeue" {
			k = obj(prior["candidate"])
		}
		// Integration must validate the snapshot that produced the skip reasons.
		p := c.validatePRWithChecks(n, k, a, d, checks)
		if a == "check" && pol.MayRequirePRMedia() {
			res, prREST := c.evaluateCandidate(s)
			validatePRMedia(p, prREST, res)
		}
		if a == "approve" && evalRes != nil {
			validatePRMedia(p, evalPR, *evalRes)
		}
		if a != "requeue" && (len(list(s["channels"])) > 0 || len(list(s["required"])) > 1) {
			for _, ref := range rows(p["closingIssuesReferences"]) {
				repo := obj(ref["repository"])
				if num(ref["number"]) == n {
					require(text(repo["name"]) && text(obj(repo["owner"])["login"]) && !strings.EqualFold(c.repo, str(obj(repo["owner"])["login"])+"/"+str(repo["name"])), "premature closing reference")
				}
			}
		}
	}
	if one(a, "handoff", "resume") {
		k := obj(s["checkpoint"])
		if a == "resume" {
			k = obj(s["resumed"])
		}
		base := "repos/" + c.repo
		head := str(k["head"])
		require(len(array(decode([]byte(gh(nil, "api", base+"/commits/"+head+"/branches-where-head"))))) > 0, "unpublished checkpoint")
		tree := api(base + "/git/trees/" + head + "?recursive=1")
		found := false
		for _, v := range rows(tree["tree"]) {
			if v["type"] == "blob" && v["sha"] == k["blob"] {
				found = true
			}
		}
		require(tree["truncated"] == false && found, "unreachable checkpoint evidence")
	}
	c.verifyEvidence(n, a, d, s)
}
func (c *client) process(i, p object, actor string, admin bool, checks []object) {
	pol := c.policy()
	n := num(i["number"])
	a := str(p["action"])
	events := c.events(i)
	id := c.identity()
	require(one(pol.Repository.DispatchLabel, labels(i)...) || len(events) == 0 && a == "create" || len(events) > 0 && a == "reconcile", "issue not enrolled")
	if len(events) == 0 {
		bot := num(obj(i["user"])["id"]) == id.bot
		if bot {
			require(actor == id.login, "reserved App enrollment")
		}
		require(c.eligible(i), "legacy status or ineligible issue")
		require(bot || !c.related(i, 0, time.Time{}), "linked PR")
	}
	if len(events) == 0 || acquire(a) {
		c.checkLegacyOwnership(i)
	}
	prior := replayWithPolicy(events, pol)
	c.preserve(i, labels(i))
	require(len(holds(i, events)) == 0, "explicit hold")
	require(len(p) == 5 && num(p["v"]) == 1 && text(p["id"]) && obj(p["data"]) != nil, "unexpected request fields")
	if a == "reconcile" {
		require(len(events) > 0 && equal(p["revision"], prior["revision"]), "stale reconciliation")
		c.project(i)
		return
	}
	e := maps.Clone(p)
	e["actor"] = actor
	e["issue"] = n
	lastOutcome := i["state"] == "closed" && len(list(prior["channels"])) == 0 && len(obj(prior["prs"]))+1 == len(list(prior["required"])) && len(list(prior["blockers"])) == 0
	recovery := lastOutcome && prior["phase"] == "verified"
	backfill := lastOutcome && prior["phase"] == "in-review" && postMergeApproval(e)
	for _, old := range events {
		if old["id"] == p["id"] {
			e["at"] = old["at"]
			require(equal(e, old), "conflicting request")
			if a != "approve" || !recovery {
				c.project(i)
			}
			return
		}
	}
	require(i["state"] == "open" || a == "merge" && recovery || backfill, "issue is closed")
	e["at"] = iso(time.Now())
	allEvents := append(slices.Clone(events), e)
	s := replayWithPolicy(allEvents, pol)
	c.validateTransition(i, prior, s, e, admin, checks)
	switch store := pol.Repository.StateLog.Store; store {
	case "", "comment_log":
		raw := strings.ReplaceAll(string(encode(e)), "-", `\u002d`)
		body := fmt.Sprintf("@%s · %s · %s · revision %d\n\n%s%s -->", actor, a, s["phase"], s["revision"], marker, raw)
		comment := c.write(n, "POST", "/comments", "body="+body)
		i["history"] = append(rows(i["history"]), comment)
		require(equal(replayWithPolicy(c.events(i), pol), s), "unconfirmed comment")
	case "protected_branch":
		c.writeBranchLog(i, allEvents)
	case "single_comment", "issue_artifact":
		src, commentIdx, commentID, artNum, entries := c.findCompactStateLog(i)
		require(src == "" || src == store, "conflicting state log store")
		prev := ""
		if len(entries) > 0 {
			prev = str(entries[len(entries)-1]["sha256"])
		} else if len(events) > 0 {
			prev = sha256Hex(encode(events[len(events)-1]))
		}
		msg := attestation.StateEntryMessage(c.repo, n, prev, encode(e))
		sig := must(attestation.SignState(stateSigningKey(), msg))
		entry := object{"event": e, "prev": prev, "sha256": sha256Hex(msg), "sig": hex.EncodeToString(sig)}
		doc := object{"v": 1, "repo": c.repo, "issue": n, "entries": append(entries, entry)}
		body := renderStateLogMarkdown(s, allEvents, doc)
		if store == "single_comment" {
			require(len(body) <= maxSingleCommentBytes, "state comment exceeds size limit; switch to issue_artifact")
			if commentID > 0 {
				updated := c.patchComment(commentID, body)
				hist := rows(i["history"])
				hist[commentIdx] = updated
				i["history"] = hist
			} else {
				created := c.write(n, "POST", "/comments", "body="+body)
				i["history"] = append(rows(i["history"]), created)
			}
		} else {
			if artNum > 0 {
				i["state_artifact"] = c.patchIssueArtifact(n, artNum, stateArtifactName, body)
			} else {
				i["state_artifact"] = c.createIssueArtifact(n, stateArtifactName, "generic", body)
			}
		}
		require(equal(replayWithPolicy(c.events(i), pol), s), "unconfirmed state log")
	default:
		require(false, "unsupported state log store")
	}
	if !one(pol.Repository.StateLog.Store, "", "comment_log") {
		if note := humanNotification(pol, a, obj(e["data"]), prior, s); note != "" {
			if a == "verify" {
				note += "\n\n<!-- gate4-" + str(nested(s, "observations", "3")["sha256"]) + " -->"
			}
			c.write(n, "POST", "/comments", "body="+note)
		}
	}
	// A manually merged PR may have closed the issue. Project the final
	// state only after its merge event, without reopening the issue.
	if !backfill {
		c.project(i)
	}
}

func postMergeApproval(p object) bool {
	return p["action"] == "approve" && obj(p["data"])["post_merge"] == true
}

func requests(p object) []object {
	if flag, ok := obj(p["data"])["post_merge"]; ok {
		require(p["action"] == "approve" && (flag == true || flag == false), "invalid post_merge flag")
	}
	if postMergeApproval(p) {
		// Keep both events in the serialized writer. The same expansion lets
		// request --wait confirm both records after a retry.
		d := obj(p["data"])
		require(sha(str(d["commit"])), "missing merge commit")
		merge := object{"v": 1, "id": "post-merge-" + str(p["id"]), "revision": num(p["revision"]) + 1, "action": "merge",
			"data": object{"generation": d["generation"], "human_approval": d["human_approval"], "commit": d["commit"]}}
		return []object{p, merge}
	}
	if p["action"] != "batch" {
		return []object{p}
	}
	batch := rows(p["requests"])
	require(len(p) == 2 && len(batch) == 3, "invalid batch")
	sequence := []string{}
	seen := map[string]bool{}
	for j, r := range batch {
		id := str(r["id"])
		require(obj(r["data"])["post_merge"] == nil && len(r) == 5 && num(r["v"]) == 1 && text(id) && !seen[id] && obj(r["data"]) != nil && num(r["revision"]) == num(batch[0]["revision"])+j, "invalid batch requests")
		sequence = append(sequence, str(r["action"]))
		seen[id] = true
	}
	require(one(strings.Join(sequence, " "), "create ready claim", "check verify approve"), "invalid batch sequence")
	return batch
}
func (c *client) writer(n int, p object, actor string) object {
	batch := requests(p)
	for _, item := range batch {
		perm := api("repos/" + c.repo + "/collaborators/" + url.PathEscape(actor) + "/permission")
		require(one(str(perm["permission"]), "admin", "write", "maintain") && obj(perm["user"])["type"] == "User", "unauthorized actor")
		admin := perm["permission"] == "admin"
		if one(str(item["action"]), "cancel", "release", "publish") {
			require(admin, "maintainer confirmation required")
		}
		c.issues = map[int]object{}
		c.pulls = nil
		i := c.read(n)
		if len(batch) > 1 && one(str(item["action"]), "create", "check") {
			pol := c.policy()
			scope := obj(item["data"])
			if item["action"] == "check" {
				scope = replayWithPolicy(c.events(i), pol)
			}
			lvl := str(scope["level"])
			if lvl == "" {
				lvl = pol.LowestLevel()
			}
			require(pol.LevelSpecFor(lvl).Policy.Batch && len(list(scope["required"])) == 1 && len(list(scope["channels"])) == 0 && (scope["dependencies"] == nil || equal(scope["dependencies"], []int{})) && scope["independent"] != true, "batch requires L1 scope")
		}
		c.process(i, item, actor, admin, nil)
	}
	integrate := batch[len(batch)-1]["action"] == "approve"
	if file := os.Getenv("GITHUB_OUTPUT"); integrate && file != "" {
		f := must(os.OpenFile(file, os.O_APPEND|os.O_WRONLY, 0600))
		_, err := fmt.Fprintln(f, "integrate=true")
		require(f.Close() == nil && err == nil, "failed to signal integration")
	}
	return object{"integrate": integrate}
}

func (c *client) checkLegacyOwnership(i object) {
	for _, comment := range rows(i["history"]) {
		if regexp.MustCompile(`<!--\s*unic-bus:`).MatchString(str(comment["body"])) {
			require(!c.offline, "unverified legacy ownership")
			login := str(obj(comment["user"])["login"])
			permission := api("repos/" + c.repo + "/collaborators/" + url.PathEscape(login) + "/permission")
			require(one(str(permission["permission"]), "read", "triage", "none"), "legacy ownership")
		}
	}
}
