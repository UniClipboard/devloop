package workflow

import (
	"fmt"
	"maps"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/UniClipboard/devloop/internal/policy"
)

func nested(o object, keys ...string) object {
	for _, k := range keys {
		o = obj(o[k])
	}
	return o
}
func (c *client) branch() string {
	if c.defaultBranch != "" {
		return c.defaultBranch
	}
	if b := os.Getenv("DEFAULT_BRANCH"); b != "" {
		return b
	}
	return "main"
}
func (c *client) pr(pr int, fields string) object {
	return obj(decode([]byte(gh(nil, "pr", "view", strconv.Itoa(pr), "--repo", c.repo, "--json", fields))))
}
func (c *client) graphql(query string, n int, paginate bool) []object {
	owner, name, _ := strings.Cut(c.repo, "/")
	args := []string{"api", "graphql"}
	if paginate {
		args = append(args, "--paginate", "--slurp")
	}
	args = append(args, "-f", "query="+query, "-f", "owner="+owner, "-f", "name="+name, "-F", fmt.Sprintf("number=%d", n))
	v := decode([]byte(gh(nil, args...)))
	if !paginate {
		v = []any{v}
	}
	result := []object{}
	for _, page := range rows(v) {
		require(page["errors"] == nil && nested(page, "data", "repository") != nil, "incomplete GraphQL response")
		result = append(result, nested(page, "data", "repository"))
	}
	require(len(result) > 0, "missing GraphQL response")
	return result
}

const checkQuery = `query($owner:String!,$name:String!,$number:Int!,$endCursor:String){
repository(owner:$owner,name:$name){pullRequest(number:$number){headRefOid commits(last:1){nodes{commit{oid statusCheckRollup{
contexts(first:100,after:$endCursor){totalCount pageInfo{endCursor hasNextPage} nodes{
... on CheckRun{status conclusion name detailsUrl isRequired(pullRequestNumber:$number) checkSuite{app{slug}}}
... on StatusContext{context state isRequired(pullRequestNumber:$number) creator{... on Bot{databaseId}}}
}}}}}}}}}`

func (c *client) checks(candidate object) []object {
	result := []object{}
	total := -1
	data := c.graphql(checkQuery, num(candidate["pr"]), true)
	for index, r := range data {
		p := obj(r["pullRequest"])
		nodes := rows(obj(p["commits"])["nodes"])
		require(len(nodes) == 1, "missing candidate commit")
		commit := obj(nodes[0]["commit"])
		require(p["headRefOid"] == candidate["head"] && commit["oid"] == candidate["head"], "changed PR head")
		ctx := nested(commit, "statusCheckRollup", "contexts")
		if index == 0 {
			total = num(ctx["totalCount"])
		}
		require(total > 0 && total == num(ctx["totalCount"]) && obj(ctx["pageInfo"])["hasNextPage"] == (index < len(data)-1), "incomplete checks")
		result = append(result, rows(ctx["nodes"])...)
	}
	require(len(result) == total, "incomplete checks")
	return result
}
func passed(row object) bool {
	return row["state"] == "SUCCESS" || row["status"] == "COMPLETED" && row["conclusion"] == "SUCCESS"
}
func (c *client) advisory(row object) bool {
	if row["isRequired"] != false {
		return false
	}
	checks := c.policy().CI.AdvisoryChecks
	for _, adv := range checks {
		if row["context"] != nil {
			if row["context"] == adv.Name && (adv.BotID == 0 || num(obj(row["creator"])["databaseId"]) == adv.BotID) && one(str(row["state"]), "PENDING", "ERROR", "FAILURE") {
				return true
			}
			continue
		}
		if row["name"] != adv.Name {
			continue
		}
		if adv.AppSlug != "" && nested(row, "checkSuite", "app")["slug"] != adv.AppSlug {
			continue
		}
		if row["status"] == "COMPLETED" {
			return one(str(row["conclusion"]), "ACTION_REQUIRED", "CANCELLED", "FAILURE", "NEUTRAL", "SKIPPED", "STALE", "STARTUP_FAILURE", "TIMED_OUT")
		}
		return one(str(row["status"]), "IN_PROGRESS", "PENDING", "QUEUED", "REQUESTED", "WAITING") && str(row["conclusion"]) == ""
	}
	return false
}
func (c *client) conditional(checks []object) object {
	skips := object{}
	if !c.policy().AllowConditionalSkips() {
		return skips
	}
	for _, r := range checks {
		if r["isRequired"] == false && r["conclusion"] == "SKIPPED" && nested(r, "checkSuite", "app")["slug"] == "github-actions" && text(r["name"]) {
			skips[str(r["name"])] = object{"policy": "Conditional GitHub Actions jobs", "reason": "Job condition excluded this change or event"}
		}
	}
	return skips
}
func (c *client) requiredNames() []string {
	base := "repos/" + c.repo
	name := url.PathEscape(c.branch())
	protection := nested(api(base+"/branches/"+name), "protection", "required_status_checks")
	require(protection != nil, "missing protection")
	required := list(protection["contexts"])
	rules := array(decode([]byte(gh(nil, "api", "--paginate", "--slurp", base+"/rules/branches/"+name))))
	require(len(rules) > 0, "missing rules")
	for _, page := range rules {
		for _, rule := range rows(page) {
			require(rule["type"] != "workflows", "workflow readiness unconfirmed")
			if rule["type"] == "required_status_checks" {
				for _, r := range rows(obj(rule["parameters"])["required_status_checks"]) {
					required = append(required, str(r["context"]))
				}
			}
		}
	}
	return sorted(required)
}
func checkName(row object) string {
	if text(row["name"]) {
		return str(row["name"])
	}
	return str(row["context"])
}
func (c *client) required(checks []object) {
	_, problem := c.requiredCheckStatus(checks)
	require(problem == "", problem)
}
func (c *client) requiredCheckStatus(checks []object) ([]string, string) {
	names := []string{}
	seen := map[string]bool{}
	for _, r := range checks {
		if r["isRequired"] == false {
			continue
		}
		name := checkName(r)
		if r["isRequired"] != true || name == "" || seen[name] || !passed(r) {
			return nil, "checks unresolved"
		}
		seen[name] = true
		names = append(names, name)
	}
	for _, name := range c.requiredNames() {
		if !seen[name] {
			return nil, "required checks missing"
		}
	}
	return sorted(names), ""
}
func (c *client) evaluateCandidate(s object) (policy.EvalResult, object) {
	pr := c.pull(s)
	return c.evaluatePR(s, pr), pr
}
func (c *client) evaluatePR(s, pr object) policy.EvalResult {
	k := obj(s["candidate"])
	path := fmt.Sprintf("repos/%s/pulls/%d", c.repo, num(k["pr"]))
	head := obj(pr["head"])
	require(head["sha"] == k["head"] && obj(pr["base"])["ref"] == c.branch() && strings.EqualFold(str(obj(head["repo"])["full_name"]), c.repo), "foreign or changed PR")
	files := pages(path + "/files?per_page=100")
	require(len(files) > 0 && len(files) <= 3000 && len(files) == num(pr["changed_files"]), "incomplete PR files")
	paths := []string{}
	for _, row := range files {
		require(text(row["filename"]) && !one(str(row["filename"]), paths...), "duplicate or missing PR file")
		paths = append(paths, str(row["filename"]))
	}
	for _, row := range files {
		if row["status"] == "renamed" {
			require(text(row["previous_filename"]), "missing original path")
			paths = append(paths, str(row["previous_filename"]))
		}
	}
	res := levelWithPolicy(
		c.policy(),
		sorted(paths),
		str(s["level"]),
		str(head["ref"]),
		len(list(s["required"])) > 1,
		len(list(s["channels"])) > 0,
		s["independent"] == true,
	)
	return res
}

func (c *client) decisionWithPR(s object, verifier string) (policy.EvalResult, object) {
	res, pr := c.evaluateCandidate(s)
	c.requireVerifier(s, pr, res, verifier)
	return res, pr
}
func (c *client) requireVerifier(s, pr object, res policy.EvalResult, verifier string) {
	k := obj(s["candidate"])
	if res.Policy.Gates.Gate3.Mode == "independent" && k["session_verified"] != true {
		for _, login := range []any{obj(pr["user"])["login"], s["owner"], k["author"]} {
			require(text(verifier) && text(login) && !strings.EqualFold(verifier, str(login)), "independent Gate 3 required")
		}
	}
}

func (c *client) decisionResult(s object, verifier string) policy.EvalResult {
	res, _ := c.decisionWithPR(s, verifier)
	return res
}

func (c *client) decision(s object, verifier string) string {
	return c.decisionResult(s, verifier).Level
}

func validatePRMedia(p, prREST object, eval policy.EvalResult) {
	if !eval.Policy.Gates.Gate4.RequirePRMedia {
		return
	}
	body := str(p["body"])
	if _, hasBody := p["body"]; !hasBody && prREST != nil {
		body = str(prREST["body"])
	}
	require(policy.HasUploadedPRMedia(body), policy.PRMediaMissingError)
}

func (c *client) validatePR(n int, k object, a string, d object) object {
	return c.validatePRWithChecks(n, k, a, d, nil)
}

func (c *client) validatePRWithChecks(n int, k object, a string, d object, checks []object) object {
	fields := "baseRefName,headRefOid,baseRefOid,reviewDecision,statusCheckRollup,state,mergeCommit,isDraft,closingIssuesReferences,body"
	if a == "approve" {
		fields += ",mergeStateStatus"
	}
	p := c.pr(num(k["pr"]), fields)
	if a == "requeue" {
		require(p["state"] == "CLOSED" && !c.related(object{"number": n}, 0, time.Time{}), "PR open or replaced")
		r := c.graphql(`query($owner:String!,$name:String!,$number:Int!){repository(owner:$owner,name:$name){issue(number:$number){closedByPullRequestsReferences(first:1,includeClosedPrs:false){totalCount}}}}`, n, false)
		require(nested(r[0], "issue", "closedByPullRequestsReferences")["totalCount"] == float64(0), "active or unknown replacement")
		return p
	}
	require(p["headRefOid"] == k["head"] && p["baseRefName"] == c.branch(), "wrong PR source")
	postMerge := a == "approve" && d["post_merge"] == true || a == "merge" && k["approved_commit"] != nil
	if a != "merge" && !postMerge {
		require(p["state"] == "OPEN" && p["baseRefOid"] == k["base"], "changed base or closed PR")
	}
	if !one(a, "approve", "merge") {
		return p
	}
	require(p["isDraft"] == false && (p["reviewDecision"] == nil || one(str(p["reviewDecision"]), "", "APPROVED")), "review unresolved")
	unstable := a == "approve" && !postMerge && p["mergeStateStatus"] == "UNSTABLE"
	skips := object{}
	maps.Copy(skips, obj(k["skips"]))
	if a == "approve" && !postMerge {
		require(unstable || one(str(p["mergeStateStatus"]), "CLEAN", "HAS_HOOKS"), "merge readiness unconfirmed")
	} else {
		require(p["state"] == "MERGED" && obj(p["mergeCommit"])["oid"] == d["commit"], "unconfirmed merge")
	}
	if a == "merge" {
		for name, v := range obj(d["skips"]) {
			require(text(name) && skips[name] == nil && text(obj(v)["reason"]) && text(obj(v)["policy"]), "invalid skip policy")
			skips[name] = v
		}
	}
	if checks == nil {
		checks = c.checks(k)
	}
	success, optional := false, false
	for _, v := range checks {
		if passed(v) {
			success = true
			continue
		}
		if c.advisory(v) {
			optional = true
			continue
		}
		require(v["isRequired"] == false && v["status"] == "COMPLETED" && one(str(v["conclusion"]), "SKIPPED", "NEUTRAL") && skips[str(v["name"])] != nil, "checks unresolved")
	}
	require(success, "no passed checks")
	if unstable {
		require(optional, "merge readiness unconfirmed")
	}
	c.required(checks)
	return p
}
