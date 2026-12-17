package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

const dispatchLabel = "devloop"

var repository = regexp.MustCompile(`^[A-Za-z0-9-]+/[A-Za-z0-9_.-]+$`)

func validRepo(name string) bool {
	return repository.MatchString(name) && !strings.HasSuffix(name, "/.") && !strings.HasSuffix(name, "/..")
}

var fields = []string{"type", "title", "context", "reproduction", "actual", "expected", "scope"}

type payload struct {
	Title  string   `json:"title"`
	Body   string   `json:"body"`
	Labels []string `json:"labels"`
}

func create(repo string, args []string) (any, error) {
	if len(args) == 1 && args[0] == "--template" {
		template := map[string]any{"acceptance": []string{}}
		for _, key := range fields {
			template[key] = ""
		}
		return template, nil
	}
	preview, dispatch := false, false
	path := ""
	for _, arg := range args {
		switch {
		case arg == "--dry-run" && !preview:
			preview = true
		case arg == "--dispatch" && !dispatch:
			dispatch = true
		case !strings.HasPrefix(arg, "-") && path == "":
			path = arg
		default:
			return nil, errors.New("unexpected arguments, see devloop issue create --help")
		}
	}
	if path == "" {
		return nil, errors.New("expected a JSON file or --template")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var envelope map[string]json.RawMessage
	if json.Unmarshal(raw, &envelope) == nil && envelope["issues"] != nil {
		return createBatch(repo, raw, preview)
	}
	draft, err := render(raw)
	if err != nil {
		return nil, err
	}
	if preview {
		if dispatch && !slices.Contains(draft.Labels, dispatchLabel) {
			draft.Labels = append(draft.Labels, dispatchLabel)
		}
		return draft, nil
	}
	return post(repo, draft, dispatch)
}

func singleLine(value string) bool {
	return value != "" && !strings.ContainsAny(value, "\r\n\v\f\x1c\x1d\x1e\u0085\u2028\u2029")
}

func render(raw []byte) (payload, error) {
	var input map[string]any
	var empty payload
	if !utf8.Valid(raw) || json.Unmarshal(raw, &input) != nil || input == nil {
		return empty, errors.New("expected a JSON object")
	}
	values := map[string]string{}
	for key, item := range input {
		if key == "acceptance" {
			continue
		}
		text, ok := item.(string)
		if !slices.Contains(fields, key) || !ok {
			return empty, errors.New("unknown issue field or invalid text")
		}
		values[key] = strings.TrimSpace(text)
	}
	kind, title := values["type"], values["title"]
	if kind != "bug" && kind != "documentation" && kind != "enhancement" {
		return empty, errors.New("unsupported issue type")
	}
	if !singleLine(title) || utf8.RuneCountInString(title) > 256 {
		return empty, errors.New("invalid issue title")
	}
	var sections []string
	for _, key := range fields[2:] {
		if values[key] != "" {
			sections = append(sections, "## "+strings.ToUpper(key[:1])+key[1:]+"\n\n"+values[key])
		} else if key == "context" || key == "expected" || (kind == "bug" && key != "scope") {
			return empty, fmt.Errorf("missing %s", key)
		}
	}
	checks, _ := input["acceptance"].([]any)
	if len(checks) == 0 {
		return empty, errors.New("expected acceptance criteria")
	}
	var lines []string
	for _, value := range checks {
		check, _ := value.(string)
		check = strings.TrimSpace(check)
		if !singleLine(check) {
			return empty, errors.New("expected single-line acceptance criteria")
		}
		lines = append(lines, "- [ ] "+check)
	}
	sections = append(sections, "## Acceptance criteria\n\n"+strings.Join(lines, "\n"))
	body := strings.Join(sections, "\n\n")
	if utf8.RuneCountInString(body) > 65536 {
		return empty, errors.New("issue body too long")
	}
	return payload{title, body, []string{"devloop", "status:triage", kind}}, nil
}

func post(repo string, draft payload, dispatch bool) (any, error) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	repo, err := targetRepo(ctx, repo)
	if err != nil {
		return nil, err
	}
	data, err := json.Marshal(draft)
	if err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, "gh", "api", "--method", "POST", "repos/"+repo+"/issues", "--input", "-")
	cmd.Stdin = bytes.NewReader(data)
	raw, err := cmd.Output()
	type label struct{ Name string }
	var issue struct {
		Number int
		URL    string `json:"html_url"`
		Labels []label
	}
	if err != nil || json.Unmarshal(raw, &issue) != nil || issue.Number <= 0 || issue.URL == "" {
		return nil, errors.New("creation unconfirmed, check GitHub before retrying")
	}
	confirmed := func(current []label, expected []string) ([]string, error) {
		labels := []string{}
		for _, label := range current {
			labels = append(labels, label.Name)
		}
		slices.Sort(labels)
		var missing []string
		for _, name := range expected {
			if !slices.Contains(labels, name) {
				missing = append(missing, name)
			}
		}
		if len(missing) > 0 {
			return nil, fmt.Errorf("created #%d, missing labels %v, do not recreate", issue.Number, missing)
		}
		return labels, nil
	}
	labels, err := confirmed(issue.Labels, draft.Labels)
	if err != nil {
		return nil, err
	}
	if dispatch && !slices.Contains(labels, dispatchLabel) {
		// The relay listens for a labeled event on an existing issue.
		endpoint := fmt.Sprintf("repos/%s/issues/%d/labels", repo, issue.Number)
		raw, err := exec.CommandContext(ctx, "gh", "api", "--method", "POST", endpoint, "-f", "labels[]="+dispatchLabel).Output()
		var current []label
		if err != nil || json.Unmarshal(raw, &current) != nil {
			return nil, fmt.Errorf("created #%d, %s unconfirmed, check GitHub, do not recreate", issue.Number, dispatchLabel)
		}
		updated, err := confirmed(current, append(draft.Labels, dispatchLabel))
		if err != nil {
			return nil, err
		}
		labels = updated
	}
	return map[string]any{"number": issue.Number, "url": issue.URL, "labels": labels}, nil
}

func targetRepo(ctx context.Context, repo string) (string, error) {
	if repo == "" {
		name, err := exec.CommandContext(ctx, "gh", "repo", "view", "--json", "nameWithOwner", "-q", ".nameWithOwner").Output()
		repo = strings.TrimSpace(string(name))
		if err != nil || !validRepo(repo) {
			return "", errors.New("cannot determine repository, specify --repo OWNER/NAME")
		}
	}
	return repo, nil
}
