package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

const (
	maxReconcileIssuePages = 10
	maxReconcileEventPages = 20
)

func requestMeta(ctx context.Context, method, endpoint, token, ifNoneMatch string, out any) (int, string, string) {
	r, e := http.NewRequestWithContext(ctx, method, endpoint, nil)
	if e != nil {
		return 0, "", ""
	}
	r.Header.Set("Accept", "application/vnd.github+json")
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	if ifNoneMatch != "" {
		r.Header.Set("If-None-Match", ifNoneMatch)
	}
	resp, e := client.Do(r)
	if e != nil {
		return 0, "", ""
	}
	defer resp.Body.Close()
	etag := strings.TrimSpace(resp.Header.Get("ETag"))
	nextURL := parseNextLink(resp.Header.Get("Link"))
	if resp.StatusCode == 200 && out != nil {
		b, e := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
		if e != nil || len(b) >= 2<<20 || json.Unmarshal(b, out) != nil {
			return 0, "", ""
		}
	}
	return resp.StatusCode, etag, nextURL
}

func parseNextLink(header string) string {
	for _, part := range strings.Split(header, ",") {
		sections := strings.Split(strings.TrimSpace(part), ";")
		if len(sections) < 2 {
			continue
		}
		rawURL := strings.TrimSpace(sections[0])
		if !strings.HasPrefix(rawURL, "<") || !strings.HasSuffix(rawURL, ">") {
			continue
		}
		for _, param := range sections[1:] {
			if strings.TrimSpace(param) == `rel="next"` {
				return rawURL[1 : len(rawURL)-1]
			}
		}
	}
	return ""
}

func sameOrigin(base, candidate string) bool {
	bu, err1 := url.Parse(base)
	cu, err2 := url.Parse(candidate)
	if err1 != nil || err2 != nil || bu.Scheme == "" || bu.Host == "" {
		return false
	}
	return strings.EqualFold(bu.Scheme, cu.Scheme) && strings.EqualFold(bu.Host, cu.Host)
}

func hasLabel(labels []struct{ Name string }, target string) bool {
	for _, l := range labels {
		if l.Name == target {
			return true
		}
	}
	return false
}

func hasBlockingOrActiveStatus(labels []struct{ Name string }) bool {
	for _, l := range labels {
		if strings.HasPrefix(l.Name, "blocked:") {
			return true
		}
		if strings.HasPrefix(l.Name, "status:") && l.Name != "status:triage" {
			return true
		}
	}
	return false
}

// verifyOperatorLabel scans the full issue event timeline and confirms that
// the latest labeled/unlabeled event for c.Label was applied by c.Operator.
func verifyOperatorLabel(ctx context.Context, api, repo, token string, c Config, issueNum int) (eventID int64, received int64, ok bool, transient bool) {
	next := fmt.Sprintf("%s/issues/%d/events?per_page=100", repo, issueNum)
	var (
		found         bool
		lastEvent     string
		lastID        int64
		lastActorID   int64
		lastActorType string
		lastAt        time.Time
	)
	for page := 0; next != ""; page++ {
		if page >= maxReconcileEventPages {
			return 0, 0, false, true
		}
		if page > 0 && !sameOrigin(api, next) {
			return 0, 0, false, true
		}
		var events []struct {
			ID        int64
			Event     string
			CreatedAt string `json:"created_at"`
			Label     struct{ Name string }
			Actor     struct {
				ID   int64
				Type string
			}
		}
		code, _, linkNext := requestMeta(ctx, "GET", next, token, "", &events)
		if code != 200 {
			return 0, 0, false, true
		}
		for _, ev := range events {
			if (ev.Event != "labeled" && ev.Event != "unlabeled") || ev.Label.Name != c.Label {
				continue
			}
			ts, err := time.Parse(time.RFC3339, ev.CreatedAt)
			if err != nil {
				found = false
				continue
			}
			found = true
			lastEvent = ev.Event
			lastID = ev.ID
			lastActorID = ev.Actor.ID
			lastActorType = ev.Actor.Type
			lastAt = ts
		}
		next = linkNext
	}
	if !found || lastEvent != "labeled" || lastActorID != c.Operator || lastActorType != "User" || lastID <= 0 || lastAt.IsZero() {
		return 0, 0, false, false
	}
	return lastID, lastAt.Unix(), true, false
}

// reconcileMissed discovers open issues carrying c.Label that were missed by
// webhook delivery (e.g., during relay downtime or access misconfiguration),
// verifies repository identity and the pinned Operator's label event, and
// inserts them into local intake as pending.
func reconcileMissed(ctx context.Context, db *sql.DB, c Config, path string, etag *string) (added bool, hasETag bool) {
	if c.Operator <= 0 || c.Label == "" {
		return false, false
	}
	// A pinned issue has one durable intake slot, even after closure.
	if c.Issue != 0 {
		var exists bool
		if err := db.QueryRow("SELECT EXISTS(SELECT 1 FROM intake WHERE issue=?)", c.Issue).Scan(&exists); err != nil || exists {
			return false, false
		}
	}
	api := c.FixtureAPI
	if api == "" {
		api = "https://api.github.com"
	}
	repo := api + "/repos/" + c.Name
	token := os.Getenv("DEVLOOP_GITHUB")
	firstURL := fmt.Sprintf("%s/issues?state=open&labels=%s&sort=created&direction=asc&per_page=100", repo, url.QueryEscape(c.Label))

	type ghIssue struct {
		RepositoryURL string `json:"repository_url"`
		Number        int
		State         string
		PR            json.RawMessage `json:"pull_request"`
		Locked        bool
		Assignees     []json.RawMessage
		Labels        []struct{ Name string }
	}

	var firstETag string
	singlePage := true
	var candidates []int
	seen := map[int]bool{}
	next := firstURL
	for page := 0; next != ""; page++ {
		if page >= maxReconcileIssuePages {
			return false, false
		}
		if page > 0 {
			singlePage = false
			if !sameOrigin(api, next) {
				return false, false
			}
		}
		inm := ""
		if page == 0 && etag != nil {
			inm = *etag
		}
		var pageIssues []ghIssue
		code, respETag, linkNext := requestMeta(ctx, "GET", next, token, inm, &pageIssues)
		if page == 0 && code == http.StatusNotModified {
			return false, true
		}
		if code != http.StatusOK {
			if code != http.StatusNotFound && ctx.Err() == nil {
				fmt.Fprintln(os.Stderr, "missed dispatch reconcile unavailable", code)
			}
			return false, false
		}
		if page == 0 {
			firstETag = respETag
		}
		for _, issue := range pageIssues {
			if c.Issue != 0 && c.Issue != issue.Number {
				continue
			}
			if issue.Number <= 0 || seen[issue.Number] || issue.RepositoryURL != repo || issue.State != "open" || issue.PR != nil || issue.Locked || len(issue.Assignees) > 0 || !hasLabel(issue.Labels, c.Label) || hasBlockingOrActiveStatus(issue.Labels) {
				continue
			}
			seen[issue.Number] = true
			var existing int
			if err := db.QueryRow("SELECT 1 FROM intake WHERE issue=?", issue.Number).Scan(&existing); err == nil {
				continue
			} else if err != sql.ErrNoRows {
				return false, false
			}
			candidates = append(candidates, issue.Number)
		}
		next = linkNext
	}

	allComplete := true
	if len(candidates) > 0 {
		var target struct {
			ID       int64
			Name     string `json:"full_name"`
			Archived bool
		}
		code, _, _ := requestMeta(ctx, "GET", repo, token, "", &target)
		if code != http.StatusOK {
			if ctx.Err() == nil {
				fmt.Fprintln(os.Stderr, "missed dispatch repo check unavailable", code)
			}
			return false, false
		}
		if target.ID != c.Repository || target.Name != c.Name || target.Archived {
			return false, false
		}

		mode := "dispatch"
		if c.FixtureAPI != "" {
			mode = "dispatch-fixture"
		}
		for _, num := range candidates {
			if ctx.Err() != nil {
				allComplete = false
				break
			}
			eventID, received, ok, transient := verifyOperatorLabel(ctx, api, repo, token, c, num)
			if transient {
				allComplete = false
				continue
			}
			if !ok {
				continue
			}
			t := intake{issue: num, Receipt: Receipt{
				Mode:         mode,
				Key:          fmt.Sprintf("%d:%d:intake", c.Repository, num),
				Delivery:     fmt.Sprintf("github-event-%d", eventID),
				Received:     received,
				Phase:        "pending",
				Result:       "unknown",
				Acknowledged: false,
			}}
			b, err := json.Marshal(t.Receipt)
			if err != nil {
				allComplete = false
				continue
			}
			res, err := db.Exec("INSERT INTO intake VALUES(?,?,?) ON CONFLICT(issue) DO NOTHING", t.issue, t.Phase, string(b))
			if err != nil {
				allComplete = false
				continue
			}
			if n, _ := res.RowsAffected(); n == 1 {
				if err := t.save(db, path, "pending", 0); err != nil {
					allComplete = false
					continue
				}
				added = true
			}
		}
	}

	if allComplete && singlePage && firstETag != "" && etag != nil {
		*etag = firstETag
	}
	return added, singlePage && firstETag != ""
}
