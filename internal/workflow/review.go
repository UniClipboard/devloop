package workflow

import (
	"fmt"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

const reviewerID = 136622811
const threadQuery = `query($owner:String!,$name:String!,$number:Int!,$endCursor:String){
repository(owner:$owner,name:$name){pullRequest(number:$number){
mergedAt baseRefName headRefOid reviewThreads(first:100,after:$endCursor){
pageInfo{endCursor hasNextPage} nodes{isOutdated isResolved comments(first:1){nodes{
body databaseId originalCommit{oid} author{... on Bot{databaseId}} pullRequestReview{submittedAt state}
}}}}}}}`

func (c *client) reviews() object {
	prs := []int{}
	path := "repos/" + c.repo
	if raw := os.Getenv("PR"); raw != "" {
		prs = append(prs, number(raw))
	} else if head := os.Getenv("REVIEW_SHA"); head != "" {
		require(sha(head), "invalid head")
		for _, pr := range pages(path + "/commits/" + head + "/pulls?per_page=100") {
			if text(pr["merged_at"]) && obj(pr["head"])["sha"] == head {
				prs = append(prs, num(pr["number"]))
			}
		}
	} else {
		since := url.QueryEscape(iso(time.Now().Add(-24 * time.Hour)))
		for _, comment := range pages(path + "/pulls/comments?since=" + since + "&per_page=100") {
			if num(obj(comment["user"])["id"]) == reviewerID && comment["in_reply_to_id"] == nil {
				parts := strings.Split(str(comment["pull_request_url"]), "/")
				prs = append(prs, number(parts[len(parts)-1]))
			}
		}
	}
	slices.Sort(prs)
	prs = slices.Compact(prs)
	for _, pr := range prs {
		c.collect(pr)
	}
	return object{"reviewed": prs}
}

var severity = regexp.MustCompile(`\b(Minor|Major|Critical|Trivial)\*\*`)

func (c *client) collect(pr int) {
	pagesPR := c.graphql(threadQuery, pr, true)
	first := obj(pagesPR[0]["pullRequest"])
	merged := stamp(first["mergedAt"])
	if merged.IsZero() || first["baseRefName"] != c.branch() {
		return
	}
	endpoint := "repos/" + c.repo + "/issues?state=all&since=" + url.QueryEscape(str(first["mergedAt"])) + "&per_page=100"
	existing := map[int]object{}
	ids := []int{}
	app := c.identity()
	pattern := regexp.MustCompile(fmt.Sprintf(`<!-- devloop-review:%d:([0-9]+) -->$`, pr))
	for _, row := range pages(endpoint) {
		if num(obj(row["user"])["id"]) != app.bot || row["pull_request"] != nil {
			continue
		}
		m := pattern.FindStringSubmatch(str(row["body"]))
		if m == nil {
			continue
		}
		id := number(m[1])
		existing[id] = row
		if row["state"] == "open" {
			ids = append(ids, id)
		}
	}
	for index, page := range pagesPR {
		p := obj(page["pullRequest"])
		threads := obj(p["reviewThreads"])
		require(p["headRefOid"] == first["headRefOid"] && p["mergedAt"] == first["mergedAt"] && obj(threads["pageInfo"])["hasNextPage"] == (index+1 < len(pagesPR)), "incomplete review")
		for _, thread := range rows(threads["nodes"]) {
			if thread["isOutdated"] != false || thread["isResolved"] != false {
				continue
			}
			nodes := rows(obj(thread["comments"])["nodes"])
			if len(nodes) != 1 {
				continue
			}
			root := nodes[0]
			review := obj(root["pullRequestReview"])
			body := strings.TrimSpace(str(root["body"]))
			if num(obj(root["author"])["databaseId"]) == reviewerID && obj(root["originalCommit"])["oid"] == first["headRefOid"] && one(str(review["state"]), "COMMENTED", "CHANGES_REQUESTED") && stamp(review["submittedAt"]).After(merged) && strings.HasPrefix(body, "<!-- coderabbit-ai-generated:v1 -->") && severity.MatchString(body) && num(root["databaseId"]) > 0 {
				ids = append(ids, num(root["databaseId"]))
			}
		}
	}
	slices.Sort(ids)
	for _, id := range slices.Compact(ids) {
		row := existing[id]
		if row == nil {
			body := fmt.Sprintf("Verify [this finding](https://github.com/%s/pull/%d#discussion_r%d) on the current default branch before making changes.\n\n<!-- devloop-review:%d:%d -->", c.repo, pr, id, pr, id)
			row = obj(decode([]byte(gh(nil, "api", "-X", "POST", "repos/"+c.repo+"/issues", "-f", fmt.Sprintf("title=Review finding %d on merged PR #%d", id, pr), "-f", "body="+body, "-f", "labels[]=devloop"))))
			visible := false
			for _, delay := range []int{0, 2, 4, 8, 16} {
				time.Sleep(time.Duration(delay) * time.Second)
				for _, fresh := range pages(endpoint) {
					if fresh["number"] == row["number"] && fresh["body"] == body && num(obj(fresh["user"])["id"]) == app.bot {
						visible = true
						break
					}
				}
				if visible {
					break
				}
			}
			require(visible, "issue visibility unconfirmed")
		}
		if row["state"] != "open" {
			continue
		}
		i := c.read(num(row["number"]))
		events := c.events(i)
		key := "review-" + strconv.Itoa(id)
		if len(events) > 0 && (len(events) > 1 || events[0]["id"] != key || clean(c.inspect(i))) {
			continue
		}
		c.process(i, object{"id": key, "revision": 0, "action": "create", "v": 1, "data": object{"required": []string{"review-fix"}, "channels": []string{}}}, app.login, false, nil)
	}
}
