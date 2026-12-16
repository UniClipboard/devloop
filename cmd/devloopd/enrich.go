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

	"github.com/UniClipboard/devloop/internal/workflow"
)

// issueEnrichment holds real GitHub Issue + DevLoop workflow metadata cached in SQLite.
type issueEnrichment struct {
	Issue        int          `json:"issue"`
	Title        string       `json:"title"`
	State        string       `json:"state"` // OPEN | CLOSED
	Labels       []string     `json:"labels"`
	Level        string       `json:"level"` // L1 | L2 | L3 | ""
	Phase        string       `json:"phase"`
	Revision     int          `json:"revision"`
	PR           string       `json:"pr"`
	Gate1Passed  bool         `json:"gate1_passed"`
	Blockers     []string     `json:"blockers"`
	MissingCaps  []string     `json:"missing_caps"`
	MissingChans []string     `json:"missing_chans"`
	RevHistory   []UIRevision `json:"rev_history"`
	FetchedAt    int64        `json:"fetched_at"`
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
	if e.Level == "L1" || e.Level == "L2" || e.Level == "L3" {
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
	if len(e.RevHistory) > 0 {
		t.RevHistory = e.RevHistory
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

func defaultFetchIssueEnrichment(ctx context.Context, repo string, issue int) (issueEnrichment, error) {
	enr := issueEnrichment{Issue: issue}

	// 1. Fetch real GitHub Issue title, labels & state via `gh issue view`
	if ghBin, err := exec.LookPath("gh"); err == nil {
		cmd := exec.CommandContext(ctx, ghBin, "issue", "view", strconv.Itoa(issue),
			"--repo", repo, "--json", "title,state,labels")
		if out, err := cmd.Output(); err == nil {
			var ghIssue struct {
				Title  string `json:"title"`
				State  string `json:"state"`
				Labels []struct {
					Name string `json:"name"`
				} `json:"labels"`
			}
			if json.Unmarshal(out, &ghIssue) == nil {
				enr.Title = strings.TrimSpace(ghIssue.Title)
				enr.State = strings.TrimSpace(ghIssue.State)
				for _, l := range ghIssue.Labels {
					enr.Labels = append(enr.Labels, l.Name)
					low := strings.ToLower(l.Name)
					if low == "l1" || low == "level:l1" {
						enr.Level = "L1"
					} else if low == "l2" || low == "level:l2" {
						enr.Level = "L2"
					} else if low == "l3" || low == "level:l3" {
						enr.Level = "L3"
					}
					if strings.HasPrefix(low, "status:") && enr.Phase == "" {
						enr.Phase = strings.TrimPrefix(low, "status:")
					}
				}
			}
		}
	}

	// 2. Fetch real DevLoop App workflow status (level, revision, PR, blockers, Gate observations)
	if wfRes, err := workflow.Run(repo, "", "status", []string{strconv.Itoa(issue)}); err == nil {
		if raw, err := json.Marshal(wfRes); err == nil {
			var st struct {
				MissingCapabilities []string `json:"missing_capabilities"`
				MissingChannels     []string `json:"missing_channels"`
				State               struct {
					Level        string   `json:"level"`
					Phase        string   `json:"phase"`
					Revision     int      `json:"revision"`
					Blockers     []string `json:"blockers"`
					Labels       []string `json:"labels"`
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
				if st.State.Level == "L1" || st.State.Level == "L2" || st.State.Level == "L3" {
					enr.Level = st.State.Level
				}
				if st.State.Revision > 0 {
					enr.Revision = st.State.Revision
				}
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

				// Convert real Gate observations into structured Revision/Gate cards
				gateKeys := make([]int, 0, len(st.State.Observations))
				for k := range st.State.Observations {
					if n, err := strconv.Atoi(k); err == nil {
						gateKeys = append(gateKeys, n)
					}
				}
				sort.Ints(gateKeys)
				for _, g := range gateKeys {
					obs := st.State.Observations[strconv.Itoa(g)]
					if g == 1 && obs.Result == "passed" {
						enr.Gate1Passed = true
					}
					cardStatus := "running"
					if obs.Result == "passed" {
						cardStatus = "success"
					} else if obs.Result == "failed" {
						cardStatus = "error"
					}
					summary := strings.TrimSpace(obs.Execution)
					if len(summary) > 140 {
						summary = summary[:137] + "..."
					}
					enr.RevHistory = append(enr.RevHistory, UIRevision{
						Rev:     g,
						Name:    fmt.Sprintf("Gate %d · %s", g, firstStr(obs.Harness, obs.Result)),
						Summary: summary,
						Status:  cardStatus,
						Tokens:  0,
						Args: map[string]any{
							"environment": obs.Environment,
							"head":        obs.Head,
							"time":        obs.Time,
						},
						Result: map[string]any{
							"actor":  obs.Actor,
							"result": obs.Result,
						},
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

func firstStr(vals ...string) string {
	for _, v := range vals {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return "recorded"
}
