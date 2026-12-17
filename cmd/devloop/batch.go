package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"regexp"
	"slices"
	"time"
	"unicode/utf8"

	"github.com/UniClipboard/devloop/internal/workflow"
)

type batchItem struct {
	Key          string   `json:"key"`
	Parent       string   `json:"parent,omitempty"`
	Dependencies []string `json:"dependencies"`
	Issue        payload  `json:"issue"`
	Number       int      `json:"number,omitempty"`
	URL          string   `json:"url,omitempty"`
	id           int64
}

var issueKey = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]*$`)

func planBatch(raw []byte) ([]*batchItem, error) {
	var input struct {
		Issues []struct {
			Key          string          `json:"key"`
			Parent       string          `json:"parent"`
			Dependencies []string        `json:"dependencies"`
			Issue        json.RawMessage `json:"issue"`
		} `json:"issues"`
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if !utf8.Valid(raw) || dec.Decode(&input) != nil || len(input.Issues) == 0 {
		return nil, errors.New("expected a nonempty issues array with key, dependencies, optional parent and issue")
	}
	items := map[string]*batchItem{}
	for _, row := range input.Issues {
		if !issueKey.MatchString(row.Key) || items[row.Key] != nil || row.Dependencies == nil {
			return nil, fmt.Errorf("invalid or duplicate key, or missing dependencies: %q", row.Key)
		}
		draft, err := render(row.Issue)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", row.Key, err)
		}
		items[row.Key] = &batchItem{Key: row.Key, Parent: row.Parent, Dependencies: row.Dependencies, Issue: draft}
	}
	// A parent is the final integration task for its children.
	for _, row := range input.Issues {
		if row.Parent != "" {
			parent := items[row.Parent]
			if parent == nil {
				return nil, fmt.Errorf("%s: unknown parent %s", row.Key, row.Parent)
			}
			if !slices.Contains(parent.Dependencies, row.Key) {
				parent.Dependencies = append(parent.Dependencies, row.Key)
			}
		}
	}
	var plan []*batchItem
	visited := map[string]bool{}
	var visit func(string) error
	visit = func(key string) error {
		if done, ok := visited[key]; ok {
			if !done {
				return fmt.Errorf("dependency cycle at %s", key)
			}
			return nil
		}
		item := items[key]
		if item == nil {
			return fmt.Errorf("unknown dependency %q", key)
		}
		visited[key] = false
		for j, dep := range item.Dependencies {
			if slices.Contains(item.Dependencies[:j], dep) {
				return fmt.Errorf("%s: duplicate dependency %s", key, dep)
			}
			if err := visit(dep); err != nil {
				return err
			}
		}
		// Reserve space for the largest possible decimal issue numbers.
		if utf8.RuneCountInString(item.Issue.Body)+len(workflow.BatchPrefix)+8+20*len(item.Dependencies) > 65536 {
			return fmt.Errorf("%s: issue body too long", key)
		}
		visited[key] = true
		plan = append(plan, item)
		return nil
	}
	for _, row := range input.Issues {
		if err := visit(row.Key); err != nil {
			return nil, err
		}
	}
	return plan, nil
}

func batchPost(path string, data, result any) error {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	raw, err := json.Marshal(data)
	if err != nil {
		return err
	}
	cmd := exec.CommandContext(ctx, "gh", "api", "--method", "POST", path, "--input", "-")
	cmd.Stdin = bytes.NewReader(raw)
	out, err := cmd.Output()
	if err != nil || json.Unmarshal(out, result) != nil {
		return fmt.Errorf("unconfirmed POST %s", path)
	}
	return nil
}

func createBatch(repo string, raw []byte, preview bool) (any, error) {
	plan, err := planBatch(raw)
	if err != nil || preview {
		return plan, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	repo, err = targetRepo(ctx, repo)
	if err != nil {
		return nil, err
	}
	base := "repos/" + repo + "/issues"
	created := map[string]*batchItem{}
	numbers := map[string]int{}
	fail := func(key, step string) (any, error) {
		return nil, fmt.Errorf("%s: %s unconfirmed in %s, known issues %v; inspect GitHub, do not recreate", key, step, repo, numbers)
	}
	for _, item := range plan {
		deps := []int{}
		for _, key := range item.Dependencies {
			deps = append(deps, created[key].Number)
		}
		header, _ := json.Marshal(deps)
		item.Issue.Body = workflow.BatchPrefix + string(header) + " -->\n\n" + item.Issue.Body
		draft := item.Issue
		draft.Labels = slices.DeleteFunc(slices.Clone(draft.Labels), func(name string) bool { return name == dispatchLabel })
		var issue struct {
			ID     int64
			Number int
			URL    string `json:"html_url"`
			Body   string
			Labels []struct{ Name string }
		}
		if batchPost(base, draft, &issue) != nil || issue.Number <= 0 {
			return fail(item.Key, "creation")
		}
		numbers[item.Key] = issue.Number
		if issue.ID <= 0 || issue.URL == "" || issue.Body != draft.Body {
			return fail(item.Key, "issue identity or body")
		}
		var names []string
		for _, l := range issue.Labels {
			names = append(names, l.Name)
		}
		if slices.Contains(names, dispatchLabel) || !slices.Contains(names, draft.Labels[0]) || !slices.Contains(names, draft.Labels[1]) {
			return fail(item.Key, "staging labels")
		}
		item.id, item.Number, item.URL = issue.ID, issue.Number, issue.URL
		created[item.Key] = item
	}
	for _, item := range plan {
		if item.Parent != "" {
			path := fmt.Sprintf("%s/%d/sub_issues", base, created[item.Parent].Number)
			var linked struct{ ID int64 }
			if batchPost(path, map[string]int64{"sub_issue_id": item.id}, &linked) != nil || (linked.ID != item.id && linked.ID != created[item.Parent].id) {
				return fail(item.Key, "parent link")
			}
		}
		for _, key := range item.Dependencies {
			path := fmt.Sprintf("%s/%d/dependencies/blocked_by", base, item.Number)
			var linked struct{ ID int64 }
			if batchPost(path, map[string]int64{"issue_id": created[key].id}, &linked) != nil || (linked.ID != item.id && linked.ID != created[key].id) {
				return fail(item.Key, "dependency "+key)
			}
		}
	}
	for _, item := range plan {
		var labels []struct{ Name string }
		if batchPost(fmt.Sprintf("%s/%d/labels", base, item.Number), map[string][]string{"labels": {dispatchLabel}}, &labels) != nil || !slices.ContainsFunc(labels, func(l struct{ Name string }) bool { return l.Name == dispatchLabel }) {
			return fail(item.Key, "dispatch label")
		}
	}
	return plan, nil
}
