package workflow

import (
	"maps"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/UniClipboard/devloop/internal/policy"
)

const marker = "<!-- unic-devloop: "

type identity struct {
	login    string
	bot, app int
}

func (c *client) identity() identity {
	if c.offline || strings.EqualFold(c.repo, "UniClipboard/UniClipboard") {
		return identity{"uniclipboard-devloop[bot]", 369410763, 6231015}
	}
	id := identity{os.Getenv("DEVLOOP_BOT_LOGIN"), number(os.Getenv("DEVLOOP_BOT_ID")), number(os.Getenv("DEVLOOP_APP_ID"))}
	require(strings.HasSuffix(id.login, "[bot]"), "invalid DevLoop bot login")
	return id
}
func (c *client) events(i object) []object {
	id := c.identity()
	n := num(i["number"])
	out := []object{}
	var compactDoc object
	for _, comment := range rows(i["history"]) {
		user := obj(comment["user"])
		body := str(comment["body"])
		if user["login"] != id.login {
			continue
		}
		hasLegacy := strings.Contains(body, marker)
		hasCompact := strings.Contains(body, stateLogMarker)
		if !hasLegacy && !hasCompact {
			continue
		}
		require(!(hasLegacy && hasCompact), "ambiguous control comment")
		if hasLegacy {
			require(user["type"] == "Bot" && num(user["id"]) == id.bot && num(obj(comment["performed_via_github_app"])["id"]) == id.app && strings.Count(body, marker) == 1 && strings.HasSuffix(body, " -->") && text(comment["created_at"]) && str(comment["created_at"]) == str(comment["updated_at"]), "ambiguous control comment")
			_, raw, _ := strings.Cut(body, marker)
			e := obj(decode([]byte(strings.TrimSuffix(raw, " -->"))))
			require(num(e["issue"]) == n, "wrong issue")
			out = append(out, e)
		} else {
			require(compactDoc == nil, "ambiguous state log")
			require(user["type"] == "Bot" && num(user["id"]) == id.bot && num(obj(comment["performed_via_github_app"])["id"]) == id.app, "ambiguous state log")
			compactDoc = extractStateLog(body)
		}
	}
	if art := obj(i["state_artifact"]); art != nil {
		require(compactDoc == nil, "ambiguous state log")
		require(str(art["name"]) == stateArtifactName && str(art["type"]) == "generic", "ambiguous state log")
		compactDoc = extractStateLog(str(art["body"]))
	}
	if compactDoc != nil {
		firstPrev := ""
		if len(out) > 0 {
			firstPrev = sha256Hex(encode(out[len(out)-1]))
		}
		compactEvents, _ := c.verifyStateLog(n, compactDoc, firstPrev)
		out = append(out, compactEvents...)
	}
	if doc := obj(i["branch_log"]); doc != nil {
		all := rows(doc["events"])
		require(num(doc["prefix"]) == len(out) && len(all) > len(out) && equal(all[:len(out)], out), "legacy history changed")
		return all
	}
	return out
}
func labels(i object) []string {
	out := []string{}
	for _, l := range rows(i["labels"]) {
		require(text(l["name"]), "missing label")
		out = append(out, str(l["name"]))
	}
	return sorted(out)
}
func managed(label string) bool {
	if strings.HasPrefix(label, "blocked:") {
		return one(strings.TrimPrefix(label, "blocked:"), reasons...)
	}
	if one(label, "status:triage", "status:cancelled") {
		return true
	}
	for _, e := range edges {
		if label == "status:"+e.dest {
			return true
		}
	}
	return false
}
func (c *client) read(n int) object {
	if i := c.issues[n]; i != nil {
		return i
	}
	require(!c.offline, "invalid or unavailable input")
	path := c.path(n)
	for range 2 {
		i := api(path)
		require(num(i["number"]) == n && i["pull_request"] == nil, "expected issue")
		history := pages(path + "/comments?per_page=100")
		if i["comments"] == nil || len(history) != num(i["comments"]) {
			continue
		}
		i["history"] = history
		store := c.policy().Repository.StateLog.Store
		if store == "protected_branch" {
			c.loadBranchLog(i)
		}
		if store == "issue_artifact" || store == "protected_branch" {
			c.loadStateArtifact(i)
		}
		need := false
		events := c.events(i)
		cut := c.cutover()
		preCutover := !cut.IsZero() && !stamp(i["created_at"]).IsZero() && stamp(i["created_at"]).Before(cut)
		for _, l := range labels(i) {
			if strings.HasPrefix(l, "blocked:") || (l == "devloop" && len(events) == 0 && preCutover) {
				need = true
			}
		}
		for _, e := range events {
			if e["action"] == "block" {
				need = true
			}
		}
		if need {
			c.labelEvents(i)
		}
		c.issues[n] = i
		return i
	}
	require(false, "issue changed during read")
	return nil
}
func (c *client) labelEvents(i object) {
	id := c.identity()
	latest := object{}
	manual := map[string]bool{}
	for _, e := range pages(c.path(num(i["number"])) + "/events?per_page=100") {
		if !one(str(e["event"]), "labeled", "unlabeled") {
			continue
		}
		name := str(obj(e["label"])["name"])
		actor := obj(e["actor"])
		if name == "devloop" {
			i["dispatch_event"] = e
		}
		if !strings.HasPrefix(name, "blocked:") || !managed(name) {
			continue
		}
		delete(latest, name)
		if num(actor["id"]) != id.bot || e["performed_via_github_app"] != nil && num(obj(e["performed_via_github_app"])["id"]) != id.app {
			manual[name] = e["event"] == "labeled"
		} else if e["event"] == "labeled" && num(e["id"]) > 0 {
			latest[name] = e["id"]
		}
	}
	names := []string{}
	for name, set := range manual {
		if set {
			names = append(names, name)
		}
	}
	i["manual"] = names
	i["blocker_events"] = latest
}
func holds(i object, history []object) []string {
	result := slices.Clone(list(i["manual"]))
	recorded := map[string]bool{}
	for _, e := range history {
		if e["action"] == "block" {
			recorded["blocked:"+str(obj(e["data"])["reason"])] = true
		}
	}
	for _, name := range labels(i) {
		if one(name, "status:blocked", "status:needs-decision", "status:ready-for-test", "duplicate", "wontfix") || strings.HasPrefix(name, "blocked:") && (!recorded[name] || obj(i["blocker_events"])[name] == nil) {
			result = append(result, name)
		}
	}
	return sorted(result)
}
func (c *client) pending(n int, deps []int) []int {
	visited := map[int]bool{n: false}
	out := []int{}
	var visit func(int)
	visit = func(k int) {
		if done, ok := visited[k]; ok {
			require(done, "dependency cycle")
			return
		}
		visited[k] = false
		i := c.read(k)
		events := c.events(i)
		s := replayWithPolicy(events, c.policy())
		require(len(events) > 0, "unmanaged dependency")
		if s["closed"] != true || s["phase"] == "cancelled" || i["state"] != "closed" || len(holds(i, events)) > 0 {
			out = append(out, k)
		}
		for _, child := range s["dependencies"].([]int) {
			visit(child)
		}
		visited[k] = true
	}
	for _, k := range deps {
		visit(k)
	}
	slices.Sort(out)
	return out
}
func (c *client) related(i object, pr int, since time.Time) bool {
	var pulls []object
	if c.offline {
		if i["prs"] == nil {
			return true
		}
		pulls = rows(i["prs"])
	} else {
		if c.pulls == nil {
			c.pulls = pages("repos/" + c.repo + "/pulls?state=open&per_page=100")
			for _, p := range c.pulls {
				p["headRefName"] = obj(p["head"])["ref"]
				p["updatedAt"] = p["updated_at"]
			}
		}
		pulls = c.pulls
	}
	n := strconv.Itoa(num(i["number"]))
	pattern := `(?i)(?:close[sd]?|fix(?:e[sd])?|resolve[sd]?|refs?|issue)\s+#` + n + `\b`
	if c.repo != "" {
		slug := regexp.QuoteMeta(c.repo)
		pattern = `(?i)(?:^|[^\w./-])(?:#|` + slug + `#|https?://github\.com/` + slug + `/issues/)` + n + `\b`
	}
	ref := regexp.MustCompile(pattern)
	branch := regexp.MustCompile(`(?:^|[-_/])(?:issue-)?` + n + `(?:$|[-_/])`)
	for _, p := range pulls {
		if pr > 0 && num(p["number"]) == pr || ref.MatchString(str(p["title"])+"\n"+str(p["body"])) || branch.MatchString(str(p["headRefName"])) {
			at := stamp(p["updatedAt"])
			if at.IsZero() || !at.Before(since) {
				return true
			}
		}
	}
	return false
}
func localDeclaredCapabilities() []string {
	raw := strings.TrimSpace(os.Getenv("DEVLOOP_CAPABILITIES"))
	if raw == "" {
		return nil
	}
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if t := strings.TrimSpace(p); t != "" {
			out = append(out, t)
		}
	}
	return sorted(out)
}

func missingCaps(caps []string) []string {
	return missingCapsWithPolicy(caps, policy.BuiltinDefault())
}

func missingCapsWithPolicy(caps []string, pol *policy.Config) []string {
	if pol == nil {
		pol = policy.BuiltinDefault()
	}
	declared := localDeclaredCapabilities()
	out := []string{}
	for _, cap := range caps {
		if one(cap, pol.Repository.Capabilities.Platforms...) {
			if cap != platform() && !one(cap, declared...) {
				out = append(out, cap)
			}
		} else if one(cap, pol.Repository.Capabilities.Environments...) {
			if !one(cap, declared...) {
				out = append(out, cap)
			}
		} else if !one(cap, declared...) {
			if _, err := exec.LookPath(cap); err != nil {
				out = append(out, cap)
			}
		}
	}
	return sorted(out)
}
func (c *client) inspect(i object) object {
	return c.inspectPaths(i, nil)
}

func (c *client) inspectPaths(i object, paths []string) object {
	pol := c.policy()
	events := c.events(i)
	s := replayWithPolicy(events, pol)
	require(len(events) > 0, "no confirmed history")
	actual := labels(i)
	desired := append(slices.Clone(list(s["labels"])), pol.Repository.DispatchLabel)
	h := holds(i, events)
	n := num(i["number"])
	add, remove := []string{}, []string{}
	for _, l := range desired {
		if !one(l, actual...) {
			add = append(add, l)
		}
	}
	for _, l := range actual {
		if managed(l) && !one(l, desired...) && !one(l, h...) {
			remove = append(remove, l)
		}
	}
	drift := object{"add": sorted(add), "remove": remove, "closure": s["closed"] != (i["state"] == "closed")}
	missing := []string{}
	for _, ch := range list(s["channels"]) {
		if obj(s["published"])[ch] == nil {
			missing = append(missing, ch)
		}
	}
	deps := c.pending(n, s["dependencies"].([]int))
	caps := missingCapsWithPolicy(list(s["capabilities"]), pol)
	p := str(s["phase"])
	actions := []string{}
	blocked := len(list(s["blockers"])) > 0
	if len(h) == 0 && i["state"] == "closed" && p == "verified" && !blocked && len(list(s["channels"])) == 0 && len(obj(s["prs"]))+1 == len(list(s["required"])) {
		actions = append(actions, "merge")
	}
	if len(h) == 0 && s["closed"] == false && i["state"] == "open" {
		switch {
		case blocked:
			actions = append(actions, "unblock")
		case p == "merged" && len(missing) > 0:
			actions = append(actions, "publish")
		case p == "ready":
			if s["checkpoint"] != nil {
				actions = append(actions, "resume")
			} else {
				actions = append(actions, "claim")
			}
		default:
			for _, edge := range edges {
				if one(p, edge.from...) {
					actions = append(actions, edge.action)
				}
			}
		}
		if len(actions) > 0 && text(s["owner"]) && !blocked {
			deadline, a, minutes := stamp(s["until"]), "warn", pol.Lifecycle.LeaseMinutes
			if s["takeover_at"] != nil {
				deadline, a, minutes = stamp(s["takeover_at"]), "takeover", pol.Lifecycle.WarnGraceMinutes
			}
			now := time.Now().UTC().Truncate(time.Second)
			since := now.Add(-time.Duration(minutes) * time.Minute)
			if at := stamp(s["activity"]); at.After(since) {
				since = at
			}
			if !now.Before(deadline) && !c.related(i, num(obj(s["candidate"])["pr"]), since) {
				actions = append(actions, a)
			}
		}
	}
	ready := true
	if len(paths) > 0 && slices.ContainsFunc(actions, acquire) {
		caps, ready = c.placement(paths, caps)
	}
	actions = slices.DeleteFunc(actions, func(a string) bool {
		return acquire(a) && (!ready || len(deps) > 0 || len(caps) > 0) || len(deps) > 0 && one(a, "merge", "release")
	})
	return object{"number": n, "state": s, "actions": actions, "holds": h, "drift": drift, "missing_channels": sorted(missing), "missing_capabilities": caps, "pending_dependencies": deps}
}
func compact(r object) object {
	out := maps.Clone(r)
	delete(out, "state")
	delete(out, "missing_channels")
	s := obj(r["state"])
	for _, k := range []string{"phase", "revision", "generation", "owner", "until"} {
		out[k] = s[k]
	}
	for _, k := range []string{"pr", "head", "base"} {
		out[k] = obj(s["candidate"])[k]
	}
	h := slices.Clone(list(out["holds"]))
	for _, b := range list(s["blockers"]) {
		h = append(h, "blocked:"+b)
	}
	out["holds"] = sorted(h)
	return out
}
