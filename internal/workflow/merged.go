package workflow

import "fmt"

// ExternalMerge describes GitHub's observation, never an approval or a
// substitute for the App's merge event. Compare both sides of the candidate.
type ExternalMerge struct {
	PR                 int
	Commit, Head, Base string
	Matches            bool
}

func pendingCandidate(s object) bool {
	return one(str(s["phase"]), "in-progress", "verifying", "in-review") && num(obj(s["candidate"])["pr"]) > 0
}

func (c *client) pull(s object) object {
	return api(fmt.Sprintf("repos/%s/pulls/%d", c.repo, num(obj(s["candidate"])["pr"])))
}

func (c *client) externalMerge(s, pr object) *ExternalMerge {
	if !pendingCandidate(s) || pr["merged"] != true {
		return nil
	}
	k := obj(s["candidate"])
	m := &ExternalMerge{PR: num(pr["number"]), Commit: str(pr["merge_commit_sha"]), Head: str(obj(pr["head"])["sha"]), Base: str(obj(pr["base"])["sha"])}
	require(m.PR == num(k["pr"]) && pr["state"] == "closed" && sha(m.Commit) && sha(m.Head) && sha(m.Base), "incomplete merged PR")
	// Status and scan may reach this comparison without a repository lookup.
	// Use the repository's default branch, never infer it from the target ref.
	if c.defaultBranch == "" {
		c.defaultBranch = str(nested(pr, "base", "repo")["default_branch"])
		if !text(c.defaultBranch) {
			c.defaultBranch = str(api("repos/" + c.repo)["default_branch"])
			require(text(c.defaultBranch), "missing repository default branch")
		}
	}
	m.Matches = m.Head == k["head"] && m.Base == k["base"] && str(obj(pr["base"])["ref"]) == c.defaultBranch
	return m
}

// Keep the confirmed phase intact. Do not offer lease recovery for work
// already merged outside the recorded flow.
func (c *client) observeCandidate(r object) object {
	s := obj(r["state"])
	if c.offline || !pendingCandidate(s) {
		return nil
	}
	pr := c.pull(s)
	if m := c.externalMerge(s, pr); m != nil {
		r["external_merge"], r["actions"] = m, []string{}
	}
	return pr
}
