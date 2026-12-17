package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"os/exec"
	"sort"
	"strconv"
	"strings"
	"time"

	pol "github.com/UniClipboard/devloop/internal/policy"
	"github.com/UniClipboard/devloop/internal/workflow"
)

const (
	devloopCommentMarker  = "<!-- unic-devloop: "
	devloopStateLogMarker = "<!-- unic-devloop-log-v1: "
)

// issueEnrichment holds real GitHub Issue + DevLoop workflow metadata cached in SQLite.
type issueEnrichment struct {
	Issue        int                 `json:"issue"`
	Title        string              `json:"title"`
	State        string              `json:"state"` // OPEN | CLOSED
	Labels       []string            `json:"labels"`
	Level        string              `json:"level"` // L1 | L2 | L3 | ""
	Phase        string              `json:"phase"`
	Revision     int                 `json:"revision"`
	Generation   int                 `json:"generation,omitempty"`
	Owner        string              `json:"owner,omitempty"`
	LeaseUntil   string              `json:"lease_until,omitempty"`
	ActivityAt   string              `json:"activity_at,omitempty"`
	Plan         string              `json:"plan,omitempty"`
	PR           string              `json:"pr"`
	Gate1Passed  bool                `json:"gate1_passed"`
	Blockers     []string            `json:"blockers"`
	MissingCaps  []string            `json:"missing_caps"`
	MissingChans []string            `json:"missing_chans"`
	Actions      []string            `json:"actions,omitempty"`
	FirstFailure string              `json:"first_failure,omitempty"`
	Repairs      map[string]int      `json:"repairs,omitempty"`
	Gates        []UIGateObservation `json:"gates,omitempty"`
	Events       []UIWorkflowEvent   `json:"events,omitempty"`
	RevHistory   []UIRevision        `json:"rev_history"`
	FetchedAt    int64               `json:"fetched_at"`
}

type enrichmentFetcher func(ctx context.Context, repo string, issue int) (issueEnrichment, error)

type issueEnricher struct {
	db      *sql.DB
	repo    string
	fetcher enrichmentFetcher
	now     func() time.Time
}

func newIssueEnricher(db *sql.DB, repo string, fetcher enrichmentFetcher) (*issueEnricher, error) {
	if _, err := db.Exec(`
		CREATE TABLE IF NOT EXISTS ui_issue_cache (
			issue INTEGER PRIMARY KEY,
			repo TEXT NOT NULL,
			data_json TEXT NOT NULL,
			fetched_at INTEGER NOT NULL
		)`); err != nil {
		return nil, err
	}
	if fetcher == nil {
		fetcher = defaultFetchIssueEnrichment
	}
	return &issueEnricher{
		db:      db,
		repo:    strings.TrimSpace(repo),
		fetcher: fetcher,
		now:     time.Now,
	}, nil
}

func (e *issueEnricher) enrichTasks(ctx context.Context, tasks []UITask) []UITask {
	if e == nil || e.repo == "" || len(tasks) == 0 {
		return tasks
	}
	out := make([]UITask, len(tasks))
	for i, t := range tasks {
		enr, ok := e.getOrFetch(ctx, t.ID, t.Group == "completed")
		if ok {
			out[i] = applyEnrichment(t, enr)
		} else {
			out[i] = t
		}
	}
	return out
}

// enrichTasksCachedOnly applies already-cached SQLite enrichment without shelling out on HTTP requests.
func (e *issueEnricher) enrichTasksCachedOnly(tasks []UITask) []UITask {
	if e == nil || e.repo == "" || len(tasks) == 0 {
		return tasks
	}
	out := make([]UITask, len(tasks))
	for i, t := range tasks {
		var raw string
		var cached issueEnrichment
		if err := e.db.QueryRow(
			`SELECT data_json FROM ui_issue_cache WHERE issue = ? AND repo = ?`,
			t.ID, e.repo,
		).Scan(&raw); err == nil && json.Unmarshal([]byte(raw), &cached) == nil && cached.Title != "" {
			out[i] = applyEnrichment(t, cached)
		} else {
			out[i] = t
		}
	}
	return out
}

func (e *issueEnricher) getOrFetch(ctx context.Context, issue int, isClosed bool) (issueEnrichment, bool) {
	if issue <= 0 {
		return issueEnrichment{}, false
	}
	ttl := int64(120) // 2 minutes for active/queued issues
	if isClosed {
		ttl = 1800 // 30 minutes for closed issues
	}

	var cached issueEnrichment
	var hasCached bool
	var raw string
	var fetchedAt int64
	if err := e.db.QueryRow(
		`SELECT data_json, fetched_at FROM ui_issue_cache WHERE issue = ? AND repo = ?`,
		issue, e.repo,
	).Scan(&raw, &fetchedAt); err == nil {
		if json.Unmarshal([]byte(raw), &cached) == nil && cached.Title != "" {
			hasCached = true
			if e.now().Unix()-fetchedAt < ttl {
				return cached, true
			}
		}
	}

	fetchCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	fresh, err := e.fetcher(fetchCtx, e.repo, issue)
	if err != nil || (fresh.Title == "" && fresh.Revision == 0 && fresh.Level == "") {
		if hasCached {
			return cached, true
		}
		return issueEnrichment{}, false
	}
	fresh.Issue = issue
	fresh.FetchedAt = e.now().Unix()
	if data, err := json.Marshal(fresh); err == nil {
		_, _ = e.db.Exec(
			`INSERT INTO ui_issue_cache(issue, repo, data_json, fetched_at) VALUES(?, ?, ?, ?)
			 ON CONFLICT(issue) DO UPDATE SET repo=excluded.repo, data_json=excluded.data_json, fetched_at=excluded.fetched_at`,
			issue, e.repo, string(data), fresh.FetchedAt,
		)
	}
	return fresh, true
}

func applyEnrichment(t UITask, e issueEnrichment) UITask {
	if e.Title != "" && (t.Title == "" || strings.HasPrefix(t.Title, fmt.Sprintf("Issue #%d", t.ID))) {
		t.Title = e.Title
	}
	if pol.IsValidTierID(e.Level) {
		t.Level = e.Level
	}
	if e.Revision > t.Revisions {
		t.Revisions = e.Revision
	}
	if e.PR != "" && (t.PR == "" || t.PR == "—") {
		t.PR = e.PR
	}
	if e.Gate1Passed {
		t.Gate1Approved = true
	}
	if e.Phase != "" {
		t.Phase = e.Phase
	}
	if len(e.RevHistory) > 0 {
		t.RevHistory = e.RevHistory
	}

	// Surface blocked issues in attention instead of showing them as actively running.
	if t.Group == "running" && len(e.Blockers) > 0 {
		t.Group = "attention"
	}

	// Build structured progress payload while preserving any already attached live session state.
	var prevLive *UILiveSession
	var prevChildren []UILiveSession
	if t.Progress != nil {
		prevLive = t.Progress.LiveSession
		prevChildren = t.Progress.ChildSessions
	}
	t.Progress = &UITaskProgress{
		Phase:               firstNonEmpty(e.Phase, t.Phase),
		Owner:               e.Owner,
		Generation:          e.Generation,
		LeaseUntil:          e.LeaseUntil,
		ActivityAt:          e.ActivityAt,
		Plan:                e.Plan,
		Blockers:            e.Blockers,
		MissingCapabilities: e.MissingCaps,
		MissingChannels:     e.MissingChans,
		Actions:             e.Actions,
		FirstFailure:        e.FirstFailure,
		Repairs:             e.Repairs,
		Gates:               e.Gates,
		Events:              e.Events,
		LiveSession:         prevLive,
		ChildSessions:       prevChildren,
	}

	// Build a clean, readable Chinese subtitle instead of raw internal machine enums.
	var parts []string
	if t.PR != "" && t.PR != "—" {
		parts = append(parts, "PR "+t.PR)
	}
	if e.Phase != "" {
		parts = append(parts, humanWorkflowPhase(e.Phase))
	} else {
		parts = append(parts, humanReasonFromSubtitle(t.Subtitle, t.Group))
	}
	if len(e.Blockers) > 0 {
		if len(e.MissingChans) > 0 {
			parts = append(parts, "外部阻塞（缺少通道: "+strings.Join(e.MissingChans, ", ")+"）")
		} else {
			parts = append(parts, "阻塞: "+strings.Join(e.Blockers, ", "))
		}
	} else if len(e.MissingCaps) > 0 {
		parts = append(parts, "待能力: "+strings.Join(e.MissingCaps, ", "))
	}
	if e.State == "CLOSED" && t.Group == "completed" && !containsPart(parts, "已合并") && !containsPart(parts, "已关闭") {
		parts = append(parts, "Issue 已关闭")
	}
	if len(parts) > 0 {
		t.Subtitle = strings.Join(parts, " · ")
	}
	return t
}

func containsPart(parts []string, needle string) bool {
	for _, p := range parts {
		if strings.Contains(p, needle) {
			return true
		}
	}
	return false
}

func humanWorkflowPhase(phase string) string {
	switch strings.ToLower(strings.TrimSpace(phase)) {
	case "triage":
		return "待分诊"
	case "planning":
		return "方案规划中"
	case "ready":
		return "方案已批准，待实施"
	case "in-progress", "in_progress":
		return "开发实施中"
	case "in-review", "in_review":
		return "评审中"
	case "verifying":
		return "验证与检查中"
	case "verified":
		return "校验通过"
	case "merged":
		return "已合并"
	case "blocked":
		return "已阻塞"
	case "closed":
		return "已关闭"
	default:
		return phase
	}
}

func humanReason(phase, reason string) string {
	switch strings.TrimSpace(reason) {
	case "planning":
		return "方案规划中"
	case "planning_turn_finished":
		return "方案已生成，待 Gate 1 审批"
	case "human_decision":
		return "等待人工决策或外部条件"
	case "awaiting_repository_closure":
		return "已派发执行，等待仓库合入关闭"
	case "closure_observed_integration_unverified":
		return "Issue 已关闭，集成结果待核验"
	case "create_uncertain":
		return "启动结果未知，需人工核对会话"
	case "stale_session":
		return "会话超时未回报"
	case "capacity_reached":
		return "等待并发槽位释放"
	case "":
		switch phase {
		case "bound":
			return "执行中"
		case "waiting":
			return "等待人工处理"
		case "pending", "queued":
			return "等待派发"
		case "closed":
			return "已关闭"
		case "starting":
			return "正在启动会话"
		default:
			return phase
		}
	default:
		return reason
	}
}

func humanReasonFromSubtitle(sub, group string) string {
	if sub == "" {
		switch group {
		case "running":
			return "执行中"
		case "completed":
			return "已完成"
		case "attention":
			return "待人工处理"
		default:
			return "等待派发"
		}
	}
	return sub
}

func parseDevLoopControlComment(body, createdAt string) (UIWorkflowEvent, bool) {
	idx := strings.Index(body, devloopCommentMarker)
	if idx < 0 {
		return UIWorkflowEvent{}, false
	}
	rest := body[idx+len(devloopCommentMarker):]
	end := strings.Index(rest, " -->")
	if end < 0 {
		return UIWorkflowEvent{}, false
	}
	rawJSON := strings.TrimSpace(rest[:end])
	var payload struct {
		Action   string `json:"action"`
		Actor    string `json:"actor"`
		At       string `json:"at"`
		Revision int    `json:"revision"`
		Data     struct {
			Reason   string `json:"reason"`
			Gate     int    `json:"gate"`
			Plan     string `json:"plan"`
			Evidence struct {
				Result    string `json:"result"`
				Execution string `json:"execution"`
			} `json:"evidence"`
		} `json:"data"`
	}
	if json.Unmarshal([]byte(rawJSON), &payload) != nil || payload.Action == "" {
		return UIWorkflowEvent{}, false
	}

	ev := UIWorkflowEvent{
		Revision: payload.Revision + 1,
		Action:   strings.TrimSpace(payload.Action),
		Actor:    strings.TrimSpace(payload.Actor),
		At:       firstNonEmpty(strings.TrimSpace(payload.At), strings.TrimSpace(createdAt)),
		Reason:   strings.TrimSpace(payload.Data.Reason),
		Gate:     payload.Data.Gate,
		Result:   strings.TrimSpace(payload.Data.Evidence.Result),
		Summary:  clipText(firstNonEmpty(payload.Data.Evidence.Execution, payload.Data.Plan), 240),
	}

	// Parse transition arrow from header line (`@actor · action · from → to · revision N`).
	headerLine := strings.TrimSpace(strings.SplitN(body, "\n", 2)[0])
	for _, seg := range strings.Split(headerLine, "·") {
		if strings.Contains(seg, "→") {
			parts := strings.SplitN(seg, "→", 2)
			ev.FromPhase = strings.TrimSpace(parts[0])
			ev.ToPhase = strings.TrimSpace(parts[1])
			break
		}
	}
	return ev, true
}

func parseDevLoopStateLogComment(body, createdAt string) []UIWorkflowEvent {
	idx := strings.Index(body, devloopStateLogMarker)
	if idx < 0 {
		return nil
	}
	rest := body[idx+len(devloopStateLogMarker):]
	end := strings.Index(rest, " -->")
	if end < 0 {
		return nil
	}
	var doc struct {
		Entries []struct {
			Event struct {
				Action   string `json:"action"`
				Actor    string `json:"actor"`
				At       string `json:"at"`
				Revision int    `json:"revision"`
				Data     struct {
					Reason   string `json:"reason"`
					Gate     int    `json:"gate"`
					Plan     string `json:"plan"`
					Evidence struct {
						Result    string `json:"result"`
						Execution string `json:"execution"`
					} `json:"evidence"`
				} `json:"data"`
			} `json:"event"`
		} `json:"entries"`
	}
	if json.Unmarshal([]byte(strings.TrimSpace(rest[:end])), &doc) != nil {
		return nil
	}
	out := make([]UIWorkflowEvent, 0, len(doc.Entries))
	for _, entry := range doc.Entries {
		p := entry.Event
		if p.Action == "" {
			continue
		}
		out = append(out, UIWorkflowEvent{
			Revision: p.Revision + 1,
			Action:   strings.TrimSpace(p.Action),
			Actor:    strings.TrimSpace(p.Actor),
			At:       firstNonEmpty(strings.TrimSpace(p.At), strings.TrimSpace(createdAt)),
			Reason:   strings.TrimSpace(p.Data.Reason),
			Gate:     p.Data.Gate,
			Result:   strings.TrimSpace(p.Data.Evidence.Result),
			Summary:  clipText(firstNonEmpty(p.Data.Evidence.Execution, p.Data.Plan), 240),
		})
	}
	return out
}

func defaultFetchIssueEnrichment(ctx context.Context, repo string, issue int) (issueEnrichment, error) {
	enr := issueEnrichment{Issue: issue}

	// 1. Fetch real GitHub Issue title, labels, state & control comments via `gh issue view`
	if ghBin, err := exec.LookPath("gh"); err == nil {
		cmd := exec.CommandContext(ctx, ghBin, "issue", "view", strconv.Itoa(issue),
			"--repo", repo, "--json", "title,state,labels,comments")
		if out, err := cmd.Output(); err == nil {
			var ghIssue struct {
				Title  string `json:"title"`
				State  string `json:"state"`
				Labels []struct {
					Name string `json:"name"`
				} `json:"labels"`
				Comments []struct {
					Body      string `json:"body"`
					CreatedAt string `json:"createdAt"`
				} `json:"comments"`
			}
			if json.Unmarshal(out, &ghIssue) == nil {
				enr.Title = strings.TrimSpace(ghIssue.Title)
				enr.State = strings.TrimSpace(ghIssue.State)
				for _, l := range ghIssue.Labels {
					enr.Labels = append(enr.Labels, l.Name)
					low := strings.ToLower(l.Name)
					if strings.HasPrefix(low, "level:") {
						cand := strings.TrimSpace(l.Name[len("level:"):])
						if pol.IsValidTierID(cand) {
							enr.Level = cand
						}
					} else if len(l.Name) == 2 && (l.Name[0] == 'L' || l.Name[0] == 'l') && l.Name[1] >= '0' && l.Name[1] <= '9' {
						enr.Level = "L" + string(l.Name[1])
					}
					if strings.HasPrefix(low, "status:") && enr.Phase == "" {
						enr.Phase = strings.TrimPrefix(low, "status:")
					}
				}
				for _, c := range ghIssue.Comments {
					if ev, ok := parseDevLoopControlComment(c.Body, c.CreatedAt); ok {
						enr.Events = append(enr.Events, ev)
					} else if evs := parseDevLoopStateLogComment(c.Body, c.CreatedAt); len(evs) > 0 {
						enr.Events = append(enr.Events, evs...)
					}
				}
			}
		}
	}

	// 2. Fetch real DevLoop App workflow status (level, revision, PR, plan, blockers, Gate observations)
	if wfRes, err := workflow.Run(repo, "", "status", []string{strconv.Itoa(issue)}); err == nil {
		if raw, err := json.Marshal(wfRes); err == nil {
			var st struct {
				Actions             []string `json:"actions"`
				MissingCapabilities []string `json:"missing_capabilities"`
				MissingChannels     []string `json:"missing_channels"`
				State               struct {
					Level        string         `json:"level"`
					Phase        string         `json:"phase"`
					Revision     int            `json:"revision"`
					Generation   int            `json:"generation"`
					Owner        string         `json:"owner"`
					Activity     string         `json:"activity"`
					Until        string         `json:"until"`
					Plan         string         `json:"plan"`
					Blockers     []string       `json:"blockers"`
					Labels       []string       `json:"labels"`
					Repairs      map[string]int `json:"repairs"`
					FirstFailure map[string]any `json:"first_failure"`
					Candidate    struct {
						PR   int    `json:"pr"`
						Head string `json:"head"`
					} `json:"candidate"`
					Observations map[string]struct {
						Actor       string `json:"actor"`
						Environment string `json:"environment"`
						Execution   string `json:"execution"`
						Harness     string `json:"harness"`
						Head        string `json:"head"`
						Result      string `json:"result"`
						Time        string `json:"time"`
					} `json:"observations"`
				} `json:"state"`
			}
			if json.Unmarshal(raw, &st) == nil {
				if pol.IsValidTierID(st.State.Level) {
					enr.Level = st.State.Level
				}
				if st.State.Revision > 0 {
					enr.Revision = st.State.Revision
				}
				if st.State.Generation > 0 {
					enr.Generation = st.State.Generation
				}
				enr.Owner = strings.TrimSpace(st.State.Owner)
				enr.ActivityAt = strings.TrimSpace(st.State.Activity)
				enr.LeaseUntil = strings.TrimSpace(st.State.Until)
				enr.Plan = clipText(st.State.Plan, 600)
				if st.State.Candidate.PR > 0 {
					enr.PR = fmt.Sprintf("#%d", st.State.Candidate.PR)
				}
				if st.State.Phase != "" {
					enr.Phase = st.State.Phase
				} else {
					for _, l := range st.State.Labels {
						if strings.HasPrefix(l, "status:") {
							enr.Phase = strings.TrimPrefix(l, "status:")
							break
						}
					}
				}
				enr.Blockers = st.State.Blockers
				enr.MissingCaps = st.MissingCapabilities
				enr.MissingChans = st.MissingChannels
				enr.Actions = st.Actions
				if len(st.State.Repairs) > 0 {
					enr.Repairs = st.State.Repairs
				}
				if len(st.State.FirstFailure) > 0 {
					if msg, ok := st.State.FirstFailure["summary"].(string); ok && strings.TrimSpace(msg) != "" {
						enr.FirstFailure = clipText(msg, 240)
					} else if msg, ok := st.State.FirstFailure["reason"].(string); ok && strings.TrimSpace(msg) != "" {
						enr.FirstFailure = clipText(msg, 240)
					}
				}

				// Convert real Gate observations into structured Gates & fallback Revision cards
				gateKeys := make([]int, 0, len(st.State.Observations))
				for k := range st.State.Observations {
					if n, err := strconv.Atoi(k); err == nil {
						gateKeys = append(gateKeys, n)
					}
				}
				sort.Ints(gateKeys)
				for _, g := range gateKeys {
					obs := st.State.Observations[strconv.Itoa(g)]
					res := strings.ToLower(strings.TrimSpace(obs.Result))
					if res == "" {
						res = "running"
					}
					if g == 1 && res == "passed" {
						enr.Gate1Passed = true
					}
					fullExec := clipText(obs.Execution, 600)
					enr.Gates = append(enr.Gates, UIGateObservation{
						Gate:        g,
						Result:      res,
						Harness:     strings.TrimSpace(obs.Harness),
						Execution:   fullExec,
						Environment: strings.TrimSpace(obs.Environment),
						Head:        strings.TrimSpace(obs.Head),
						Actor:       strings.TrimSpace(obs.Actor),
						Time:        strings.TrimSpace(obs.Time),
					})

					cardStatus := "running"
					errText := ""
					if res == "passed" {
						cardStatus = "success"
					} else if res == "failed" || res == "blocked" {
						cardStatus = "error"
						if res == "blocked" {
							errText = firstNonEmpty(fullExec, "blocked")
						}
					}
					summary := clipText(obs.Execution, 140)
					enr.RevHistory = append(enr.RevHistory, UIRevision{
						Rev:     g,
						Name:    fmt.Sprintf("Gate %d · %s", g, firstStr(obs.Harness, res)),
						Summary: summary,
						Status:  cardStatus,
						Tokens:  0,
						Args: map[string]any{
							"environment": obs.Environment,
							"head":        obs.Head,
							"time":        obs.Time,
						},
						Result: map[string]any{
							"actor":     obs.Actor,
							"result":    res,
							"execution": fullExec,
						},
						Error: errText,
					})
				}
			}
		}
	}

	// Also fetch workflow summary if revision was not inside status.state
	if enr.Revision == 0 {
		if sumRes, err := workflow.Run(repo, "", "summary", []string{strconv.Itoa(issue)}); err == nil {
			if raw, err := json.Marshal(sumRes); err == nil {
				var sm struct {
					Revision int    `json:"revision"`
					PR       int    `json:"pr"`
					Phase    string `json:"phase"`
				}
				if json.Unmarshal(raw, &sm) == nil {
					if sm.Revision > 0 {
						enr.Revision = sm.Revision
					}
					if sm.PR > 0 && enr.PR == "" {
						enr.PR = fmt.Sprintf("#%d", sm.PR)
					}
					if sm.Phase != "" && enr.Phase == "" {
						enr.Phase = sm.Phase
					}
				}
			}
		}
	}

	return enr, nil
}

func clipText(s string, max int) string {
	s = strings.TrimSpace(s)
	if max <= 0 || len(s) <= max {
		return s
	}
	runes := []rune(s)
	if len(runes) <= max {
		return s
	}
	if max <= 3 {
		return string(runes[:max])
	}
	return strings.TrimSpace(string(runes[:max-3])) + "..."
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return ""
}

func firstStr(vals ...string) string {
	if s := firstNonEmpty(vals...); s != "" {
		return s
	}
	return "recorded"
}
