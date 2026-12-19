package main

import (
	"context"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

type lodyObservation struct {
	Live     *UILiveSession
	Children []UILiveSession
}

type lodySessionFetcher func(ctx context.Context, cfg Config, sessionID string) (lodyObservation, bool)

type lodyCacheEntry struct {
	obs       lodyObservation
	fetchedAt time.Time
}

type lodySessionEnricher struct {
	mu      sync.Mutex
	cfg     Config
	fetcher lodySessionFetcher
	now     func() time.Time
	ttl     time.Duration
	cache   map[string]lodyCacheEntry
}

func newLodySessionEnricher(cfg Config, fetcher lodySessionFetcher) *lodySessionEnricher {
	if fetcher == nil {
		if cfg.Backend != "" || cfg.Workspace == "" || len(cfg.CLI) == 0 || !filepath.IsAbs(cfg.CLI[0]) {
			return nil
		}
		fetcher = defaultFetchLodyObservation
	}
	return &lodySessionEnricher{
		cfg:     cfg,
		fetcher: fetcher,
		now:     time.Now,
		ttl:     30 * time.Second,
		cache:   map[string]lodyCacheEntry{},
	}
}

var validSessionIDRe = regexp.MustCompile(`^[a-zA-Z0-9_-]{6,80}$`)

func (e *lodySessionEnricher) enrichTasks(ctx context.Context, tasks []UITask) []UITask {
	if e == nil || len(tasks) == 0 {
		return tasks
	}
	out := make([]UITask, len(tasks))
	for i, t := range tasks {
		out[i] = t
		if t.Group == "completed" || t.Group == "queued" {
			continue
		}
		sid := strings.TrimSpace(t.Session)
		if !validSessionIDRe.MatchString(sid) {
			continue
		}
		obs, ok := e.getOrFetch(ctx, sid)
		if !ok {
			continue
		}
		if out[i].Progress == nil {
			out[i].Progress = &UITaskProgress{Phase: out[i].Phase}
		} else {
			cp := *out[i].Progress
			out[i].Progress = &cp
		}
		if obs.Live != nil {
			out[i].Progress.LiveSession = obs.Live
		}
		if len(obs.Children) > 0 {
			out[i].Progress.ChildSessions = obs.Children
		}
	}
	return out
}

func (e *lodySessionEnricher) getOrFetch(ctx context.Context, sessionID string) (lodyObservation, bool) {
	e.mu.Lock()
	cached, hasCached := e.cache[sessionID]
	now := e.now()
	e.mu.Unlock()
	if hasCached && now.Sub(cached.fetchedAt) < e.ttl {
		return cached.obs, true
	}

	probeCtx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	fresh, ok := e.fetcher(probeCtx, e.cfg, sessionID)
	if !ok {
		if hasCached {
			return cached.obs, true
		}
		return lodyObservation{}, false
	}

	e.mu.Lock()
	e.cache[sessionID] = lodyCacheEntry{obs: fresh, fetchedAt: e.now()}
	e.mu.Unlock()
	return fresh, true
}

func defaultFetchLodyObservation(ctx context.Context, cfg Config, sessionID string) (lodyObservation, bool) {
	nowStr := time.Now().UTC().Format(time.RFC3339)

	// 1. Query coordinator session status via argument-vector CLI.
	var st struct {
		OK                   bool   `json:"ok"`
		SessionID            string `json:"sessionId"`
		MachineOnline        *bool  `json:"machineOnline"`
		LatestUserMsgID      string `json:"latestUserMsgId"`
		LastHandledUserMsgID string `json:"lastHandledUserMsgId"`
		Status               struct {
			Type string `json:"type"`
		} `json:"status"`
		LiveStatus struct {
			State string `json:"state"`
		} `json:"liveStatus"`
		Branch         string `json:"branch"`
		LastActivityAt string `json:"lastActivityAt"`
	}
	statusCtx, cancelStatus := context.WithTimeout(ctx, 5*time.Second)
	okStatus := cli(statusCtx, cfg, &st, "status", sessionID)
	cancelStatus()
	if !okStatus || !st.OK {
		return lodyObservation{}, false
	}

	liveState := normalizeLodyState(st.Status.Type, st.LiveStatus.State, st.LatestUserMsgID, st.LastHandledUserMsgID)
	live := &UILiveSession{
		ID:             sessionID,
		State:          liveState,
		MachineOnline:  st.MachineOnline,
		Branch:         strings.TrimSpace(st.Branch),
		LastActivityAt: strings.TrimSpace(st.LastActivityAt),
		ObservedAt:     nowStr,
	}

	// Best-effort brief headline from the coordinator's latest assistant turn.
	if summary, completedAt := fetchBriefAssistantSummary(ctx, cfg, sessionID); summary != "" {
		live.LatestSummary = summary
		if live.LastActivityAt == "" {
			live.LastActivityAt = completedAt
		}
	}

	// 2. Discover linked sub-agent sessions opened by this coordinator.
	var childList struct {
		OK       bool `json:"ok"`
		Sessions []struct {
			ID             string `json:"id"`
			Title          string `json:"title"`
			Branch         string `json:"branch"`
			ExecutionState string `json:"executionState"`
			Status         struct {
				Type string `json:"type"`
			} `json:"status"`
			Live struct {
				Working bool   `json:"working"`
				Status  string `json:"status"`
			} `json:"live"`
			LastActivityAt string `json:"lastActivityAt"`
			SettledAt      string `json:"settledAt"`
		} `json:"sessions"`
	}
	listCtx, cancelList := context.WithTimeout(ctx, 5*time.Second)
	okList := cli(listCtx, cfg, &childList, "list", "--opened-by", sessionID, "--limit", "10")
	cancelList()

	var children []UILiveSession
	if okList && childList.OK {
		for _, c := range childList.Sessions {
			if c.ID == "" || c.ID == sessionID {
				continue
			}
			cState := normalizeLodyState(firstNonEmpty(c.ExecutionState, c.Status.Type), c.Live.Status, "", "")
			if c.Live.Working {
				cState = "busy"
			}
			child := UILiveSession{
				ID:             c.ID,
				Title:          clipText(c.Title, 100),
				State:          cState,
				Branch:         strings.TrimSpace(c.Branch),
				LastActivityAt: strings.TrimSpace(c.LastActivityAt),
				SettledAt:      strings.TrimSpace(c.SettledAt),
				ObservedAt:     nowStr,
			}
			// Keep history lookups bounded to at most the 2 most recent child sessions.
			if len(children) < 2 {
				if summary, completedAt := fetchBriefAssistantSummary(ctx, cfg, c.ID); summary != "" {
					child.LatestSummary = summary
					if child.LastActivityAt == "" {
						child.LastActivityAt = completedAt
					}
				}
			}
			children = append(children, child)
		}
	}

	return lodyObservation{Live: live, Children: children}, true
}

func fetchBriefAssistantSummary(ctx context.Context, cfg Config, sessionID string) (string, string) {
	var h struct {
		OK      bool `json:"ok"`
		Entries []struct {
			Role        string `json:"role"`
			Text        string `json:"text"`
			CompletedAt string `json:"completedAt"`
		} `json:"entries"`
	}
	hCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	if !cli(hCtx, cfg, &h, "history", sessionID, "--limit", "4") || !h.OK {
		return "", ""
	}
	for i := len(h.Entries) - 1; i >= 0; i-- {
		ent := h.Entries[i]
		if ent.Role != "assistant" {
			continue
		}
		if s := sanitizeBriefSummary(ent.Text, 160); s != "" {
			return s, strings.TrimSpace(ent.CompletedAt)
		}
	}
	return "", ""
}

func normalizeLodyState(statusType, liveState, latestUser, handledUser string) string {
	s := strings.ToLower(strings.TrimSpace(statusType))
	l := strings.ToLower(strings.TrimSpace(liveState))
	if s == "busy" || s == "running" || l == "busy" || l == "running" {
		return "busy"
	}
	if latestUser != "" && handledUser != "" && latestUser != handledUser {
		return "busy"
	}
	if s == "idle" || l == "idle" {
		return "idle"
	}
	return "unknown"
}

var (
	mdLinkRe    = regexp.MustCompile(`\[([^\]]+)\]\([^)]+\)`)
	mdHeadingRe = regexp.MustCompile(`^(?:#{1,6}\s+|[-*•>]\s+)`)
)

// sanitizeBriefSummary extracts a single short headline from an assistant turn without storing transcripts.
func sanitizeBriefSummary(raw string, max int) string {
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "|") || strings.HasPrefix(line, "```") || strings.HasPrefix(line, "---") {
			continue
		}
		line = mdHeadingRe.ReplaceAllString(line, "")
		line = mdLinkRe.ReplaceAllString(line, "$1")
		line = strings.ReplaceAll(line, "**", "")
		line = strings.ReplaceAll(line, "`", "")
		line = strings.TrimSpace(line)
		if line != "" {
			return clipText(line, max)
		}
	}
	return ""
}
