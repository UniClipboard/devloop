package workflow

import (
	"encoding/base64"
	"fmt"
)

// The protected ref is the authoritative high-water mark. Never interpret
// a missing branch, a partial tree or a failed content read as revision zero.
func (c *client) loadBranchLog(i object) {
	root := "repos/" + c.repo
	n := num(i["number"])
	rules := map[string]bool{}
	for _, rule := range rows(decode([]byte(gh(nil, "api", root+"/rules/branches/devloop-state")))) {
		rules[str(rule["type"])] = true
	}
	require(rules["update"] && rules["deletion"] && rules["non_fast_forward"], "missing state branch protections")
	ref := api(root + "/git/ref/heads/devloop-state")
	head := obj(ref["object"])
	require(ref["ref"] == "refs/heads/devloop-state" && head["type"] == "commit" && sha(str(head["sha"])), "missing state branch")
	commit := api(root + "/git/commits/" + str(head["sha"]))
	treeID := str(obj(commit["tree"])["sha"])
	require(commit["sha"] == head["sha"] && sha(treeID), "invalid state commit")
	tree := api(root + "/git/trees/" + treeID)
	require(tree["sha"] == treeID && tree["truncated"] == false && tree["tree"] != nil, "incomplete state tree")
	delete(i, "branch_log")
	delete(i, "branch_blob")
	for _, file := range rows(tree["tree"]) {
		if file["path"] != fmt.Sprintf("%d.json", n) {
			continue
		}
		id := str(file["sha"])
		require(i["branch_blob"] == nil && file["type"] == "blob" && file["mode"] == "100644" && sha(id), "ambiguous state file")
		blob := api(root + "/git/blobs/" + id)
		require(blob["sha"] == id && blob["encoding"] == "base64", "invalid state blob")
		doc := obj(decode(must(base64.StdEncoding.DecodeString(str(blob["content"])))))
		require(doc["repo"] == c.repo && num(doc["issue"]) == n && num(doc["v"]) == 1 && len(rows(doc["events"])) > 0 && num(doc["revision"]) == len(rows(doc["events"])), "invalid branch history")
		i["branch_log"], i["branch_blob"] = doc, id
	}
}

func (c *client) writeBranchLog(i object, events []object) {
	n := num(i["number"])
	prefix := len(events) - 1
	if old := obj(i["branch_log"]); old != nil {
		prefix = num(old["prefix"])
	}
	doc := object{"prefix": prefix, "v": 1, "repo": c.repo, "issue": n, "revision": len(events), "events": events}
	body := object{"branch": "devloop-state", "message": fmt.Sprintf("Record issue #%d revision %d", n, len(events)), "content": base64.StdEncoding.EncodeToString(encode(doc))}
	if old := i["branch_blob"]; old != nil {
		body["sha"] = old
	}
	gh(body, "api", "-X", "PUT", fmt.Sprintf("repos/%s/contents/%d.json", c.repo, n), "--input", "-")
	c.loadBranchLog(i)
	require(equal(c.events(i), events), "unconfirmed state branch")
}
