package workflow

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

type sample struct {
	at            time.Time
	amount        int
	before, after object
}

func samples(paths []string) []sample {
	if len(paths) == 0 {
		thread := os.Getenv("CODEX_THREAD_ID")
		if !regexp.MustCompile(`(?i)^[a-f0-9]{8}(-[a-f0-9]{4}){3}-[a-f0-9]{12}$`).MatchString(thread) {
			return nil
		}
		home := os.Getenv("CODEX_HOME")
		if home == "" {
			home = filepath.Join(must(os.UserHomeDir()), ".codex")
		}
		matches, _ := filepath.Glob(filepath.Join(home, "sessions", "????", "??", "??", "rollout-*-"+thread+".jsonl"))
		for _, p := range matches {
			if info, err := os.Lstat(p); err == nil && info.Mode().IsRegular() {
				paths = append(paths, p)
			}
		}
	}
	var out []sample
	var seen []os.FileInfo
	for _, path := range paths {
		info, err := os.Stat(path)
		if err != nil || !info.Mode().IsRegular() || slices.ContainsFunc(seen, func(prev os.FileInfo) bool { return os.SameFile(prev, info) }) {
			continue
		}
		f, err := os.Open(path)
		if err != nil {
			continue
		}
		seen = append(seen, info)
		scan := bufio.NewScanner(f)
		scan.Buffer(nil, 64<<20)
		var prev object
		observed := map[time.Time]map[int]bool{}
		for scan.Scan() {
			if !strings.Contains(scan.Text(), "token_count") {
				continue
			}
			var item object
			if json.Unmarshal(scan.Bytes(), &item) != nil || item["type"] != "event_msg" {
				continue
			}
			p := obj(item["payload"])
			if p["type"] != "token_count" {
				continue
			}
			u := obj(obj(p["info"])["total_token_usage"])
			at := stamp(item["timestamp"])
			total := num(u["total_tokens"])
			if at.IsZero() || total < 0 || u["total_tokens"] != float64(total) || observed[at][total] {
				continue
			}
			if observed[at] == nil {
				observed[at] = map[int]bool{}
			}
			observed[at][total] = true
			if prev != nil {
				delta := total - num(prev["total_tokens"])
				if delta < 0 {
					prev = nil
					delta = total
				}
				out = append(out, sample{at, delta, prev, u})
				if delta == 0 && prev != nil {
					continue
				}
			}
			prev = u
		}
		f.Close()
	}
	return out
}
func budget(i object, usage []sample) object {
	start, end := stamp(i["created_at"]), stamp(i["closed_at"])
	require(!start.IsZero(), "invalid budget start")
	require(i["closed_at"] == nil || !end.Before(start), "invalid budget end")
	r := object{"calls": nil, "total_tokens": nil, "cached_input_tokens": nil, "uncached_input_tokens": nil, "output_tokens": nil}
	counts := object{"input_tokens": 0, "cached_input_tokens": 0, "output_tokens": 0}
	for _, s := range usage {
		if !s.at.After(start) || !end.IsZero() && s.at.After(end) || s.amount == 0 {
			continue
		}
		r["calls"] = num(r["calls"]) + 1
		r["total_tokens"] = num(r["total_tokens"]) + s.amount
		for k, v := range counts {
			a, b := num(s.before[k]), num(s.after[k])
			if v == nil || s.before != nil && s.before[k] != float64(a) || s.after[k] != float64(b) || a < 0 || b < a {
				counts[k] = nil
			} else {
				counts[k] = num(v) + b - a
			}
		}
	}
	if r["calls"] != nil {
		r["cached_input_tokens"] = counts["cached_input_tokens"]
		r["output_tokens"] = counts["output_tokens"]
		a, b := counts["input_tokens"], counts["cached_input_tokens"]
		if a != nil && b != nil && num(a) >= num(b) {
			r["uncached_input_tokens"] = num(a) - num(b)
		}
	}
	over := []string{}
	for j, k := range []string{"calls", "total_tokens", "uncached_input_tokens"} {
		if num(r[k]) > []int{30, 1000000, 50000}[j] {
			over = append(over, k)
		}
	}
	r["over"] = over
	return r
}
func metrics(events []object, usage []sample) object {
	attempts, merges := []object{}, []object{}
	gate := 0
	var start time.Time
	repairs := map[string]int{}
	for _, e := range append(slices.Clone(events), nil) {
		a, d, at := str(e["action"]), obj(e["data"]), stamp(e["at"])
		if e == nil {
			at = time.Now().UTC()
		} else if a == "evidence" {
			gate = num(d["gate"])
			if obj(d["evidence"])["result"] != "failed" {
				continue
			}
			a = "failed"
		} else if gates[a] == 0 && !acquire(a) && !one(a, "create", "plan", "repair", "handoff", "requeue", "cancel", "merge") {
			continue
		} else if gate == 0 {
			gate = gates[a]
		}
		if gate != 0 && !(gate == 1 && a == "plan") {
			row := object{"seconds": nil, "tokens": nil, "end": nil}
			if a != "" {
				row["end"] = a
			}
			if !start.IsZero() && !at.Before(start) {
				row["seconds"] = int(at.Sub(start).Seconds())
				for _, s := range usage {
					if s.at.After(start) && !s.at.After(at) {
						row["tokens"] = num(row["tokens"]) + s.amount
					}
				}
			}
			if gate == 5 {
				merges = append(merges, row)
			} else {
				row["gate"] = gate
				attempts = append(attempts, row)
			}
		}
		start = at
		switch a {
		case "create", "plan":
			gate = 1
			clear(repairs)
		case "repair":
			k := str(d["problem"])
			repairs[k]++
			gate = 2
			if repairs[k] > 2 || d["architecture"] == true {
				gate = 1
				clear(repairs)
			}
		case "takeover":
			continue
		case "claim", "resume":
			gate = 2
		default:
			gate = map[string]int{"check": 3, "verify": 4, "approve": 5}[a]
		}
	}
	return object{"gates": attempts, "merge": merges}
}
