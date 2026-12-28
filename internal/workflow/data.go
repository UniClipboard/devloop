// Package workflow interprets confirmed repository events and GitHub snapshots.
package workflow

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/UniClipboard/devloop/internal/policy"
)

// Objects preserve optional fields from versioned JSON records.
type object = map[string]any
type failure struct{ error }

func require(ok bool, msg string) {
	if !ok {
		panic(failure{errors.New(msg)})
	}
}
func must[T any](v T, err error) T {
	if err != nil {
		panic(failure{err})
	}
	return v
}

// Contain invalid inputs at the command boundary and at each independent scan row.
func attempt(f func() any) (v any, err error) {
	defer func() {
		if x := recover(); x != nil {
			if e, ok := x.(failure); ok {
				err = e.error
			} else {
				panic(x)
			}
		}
	}()
	return f(), nil
}
func obj(v any) object { o, _ := v.(object); return o }
func str(v any) string { s, _ := v.(string); return s }
func text(v any) bool  { return strings.TrimSpace(str(v)) != "" }
func num(v any) int {
	switch n := v.(type) {
	case int:
		return n
	case float64:
		if float64(int(n)) == n {
			return int(n)
		}
	}
	return 0
}
func number(s string) int {
	n, err := strconv.Atoi(s)
	require(err == nil && n > 0 && strconv.Itoa(n) == s, "invalid issue number")
	return n
}
func array(v any) []any { a, ok := v.([]any); require(ok, "invalid or unavailable input"); return a }
func rows(v any) []object {
	if r, ok := v.([]object); ok {
		return r
	}
	out := []object{}
	for _, item := range array(v) {
		o := obj(item)
		require(o != nil, "expected object")
		out = append(out, o)
	}
	return out
}
func list(v any) []string {
	if v == nil {
		return []string{}
	}
	if s, ok := v.([]string); ok {
		return s
	}
	out := []string{}
	for _, item := range array(v) {
		require(text(item), "expected text")
		out = append(out, str(item))
	}
	return out
}
func sorted(a []string) []string           { slices.Sort(a); return slices.Compact(a) }
func one(s string, options ...string) bool { return slices.Contains(options, s) }
func stamp(v any) time.Time                { t, _ := time.Parse(time.RFC3339Nano, str(v)); return t.UTC() }
func iso(t time.Time) string               { return t.UTC().Format(time.RFC3339) }
func decode(b []byte) any                  { var v any; require(json.Unmarshal(b, &v) == nil, "invalid JSON"); return v }
func encode(v any) []byte                  { return must(json.Marshal(v)) }
func gh(input any, args ...string) string {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "gh", args...)
	if input != nil {
		cmd.Stdin = strings.NewReader(string(encode(input)))
	}
	b, err := cmd.Output()
	require(err == nil, "GitHub request failed")
	return strings.TrimSpace(string(b))
}
func api(path string) object {
	v := obj(decode([]byte(gh(nil, "api", path))))
	require(v != nil, "invalid GitHub response")
	return v
}
func pages(path string) []object {
	out := []object{}
	args := []string{"api", "--paginate", "--slurp"}
	// A Windows gh.cmd launcher treats '&' as a command separator. Pass
	// pagination filters as GET fields instead of building a shell command.
	if runtime.GOOS == "windows" && strings.Contains(path, "&") {
		if bin, _ := exec.LookPath("gh"); strings.HasSuffix(strings.ToLower(bin), ".cmd") || strings.HasSuffix(strings.ToLower(bin), ".bat") {
			endpoint, query, _ := strings.Cut(path, "?")
			args = append(args, "--method", "GET")
			for _, field := range strings.Split(query, "&") {
				args = append(args, "--raw-field", must(url.QueryUnescape(field)))
			}
			path = endpoint
		}
	}
	for _, page := range array(decode([]byte(gh(nil, append(args, path)...)))) {
		out = append(out, rows(page)...)
	}
	return out
}
func platform() string {
	if runtime.GOOS == "windows" {
		return "win32"
	}
	return runtime.GOOS
}

type client struct {
	defaultBranch string
	repo          string
	offline       bool
	pol           *policy.Config
	issues        map[int]object
	order         []int
	pulls         []object
}

func (c *client) path(n int) string { return fmt.Sprintf("repos/%s/issues/%d", c.repo, n) }
func Run(repo, fixture, cmd string, args []string) (any, error) {
	return attempt(func() any {
		if cmd == "action" {
			return action(args)
		}
		if cmd == "check-escalation" {
			return escalation(args)
		}
		c := &client{repo: repo, offline: fixture != "", issues: map[int]object{}}
		if c.offline {
			for _, i := range rows(decode(must(os.ReadFile(fixture)))) {
				n := num(i["number"])
				require(n > 0 && c.issues[n] == nil, "expected one issue")
				c.issues[n] = i
				c.order = append(c.order, n)
			}
		} else if repo == "" {
			c.repo = gh(nil, "repo", "view", "--json", "nameWithOwner", "-q", ".nameWithOwner")
			require(validRepo(c.repo), "invalid repository")
		}
		if cmd == "gate4" {
			return c.gate4(args)
		}
		if cmd == "l1" || cmd == "begin" {
			return c.lane(cmd, args)
		}
		if cmd == "scan" {
			if len(args) == 2 && args[0] == "--intake" {
				return c.preflight(number(args[1]))
			}
			require(len(args) == 0, "expected scan [--intake NUMBER]")
			return c.scan()
		}
		require(len(args) > 0, "expected one issue number")
		if cmd == "request" || cmd == "receipts" {
			require(!c.offline, "offline inputs are read only")
			n := number(args[0])
			if cmd == "receipts" {
				return c.publish(n, args[1:])
			}
			require(len(args) == 2 || len(args) == 3 && args[2] == "--wait", "expected NUMBER FILE [--wait]")
			return c.dispatch(n, obj(decode(must(os.ReadFile(args[1])))), len(args) == 3)
		}
		if cmd == "metrics" || cmd == "budget" {
			files := []string{}
			for j := 1; j < len(args); j += 2 {
				require(args[j] == "--usage-log" && j+1 < len(args), "expected --usage-log FILE")
				files = append(files, args[j+1])
			}
			i := c.read(number(args[0]))
			if cmd == "budget" {
				return budget(i, samples(files))
			}
			return metrics(c.events(i), samples(files))
		}
		var paths []string
		if one(cmd, "status", "next") && len(args) >= 3 && args[1] == "--paths" {
			require(!c.offline, "live repository required for resource preflight")
			paths, args = args[2:], args[:1]
		}
		require(len(args) == 1, "expected one issue number")
		n := number(args[0])
		if cmd == "recover" {
			require(!c.offline, "offline inputs are read only")
			return c.recover(n)
		}
		if cmd == "ci-status" {
			require(!c.offline, "live repository required")
			return c.ciStatus(n)
		}
		issue := c.read(n)
		if cmd == "enrollment" {
			require(issue["history"] != nil && issue["labels"] != nil && issue["state"] == "open" && issue["pull_request"] == nil, "incomplete issue")
			return object{"number": n, "withdrawn": !one("devloop", labels(issue)...) && len(c.events(issue)) == 0}
		}
		r := c.inspectPaths(issue, paths)
		if one(cmd, "status", "summary", "next") {
			c.observeCandidate(r)
		}
		switch cmd {
		case "gate-status":
			require(!c.offline, "live repository required")
			r["title"], r["body"] = issue["title"], issue["body"]
			return c.gateStatus(n, r)
		case "status":
			return r
		case "summary":
			return compact(r)
		case "next":
			return r["actions"]
		case "reconcile":
			return r["drift"]
		}
		require(false, "unsupported command")
		return nil
	})
}

var validRepo = regexp.MustCompile(`^[a-zA-Z0-9-]+\/[a-zA-Z0-9_.-]+$`).MatchString
