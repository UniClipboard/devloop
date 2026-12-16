package main

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	pol "github.com/UniClipboard/devloop/internal/policy"
)

// ============================================================
// Workspace API Domain Types (1 Account = 1 Org -> Projects -> Multi-Repo -> Tasks)
// ============================================================

type UIOrg struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Slug       string `json:"slug"`
	OwnerEmail string `json:"ownerEmail"`
}

type UIRepo struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	FullName      string `json:"fullName"`
	RepoNumID     int64  `json:"repoNumId"`
	DefaultBranch string `json:"defaultBranch"`
}

type UIProject struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Repos       []UIRepo `json:"repos"`
}

type UIRevision struct {
	Rev        int            `json:"rev"`
	Name       string         `json:"name"`
	Summary    string         `json:"summary"`
	Status     string         `json:"status"` // "running" | "success" | "error"
	Tokens     int            `json:"tokens"`
	DurationMs int64          `json:"durationMs"`
	Args       map[string]any `json:"args,omitempty"`
	Result     map[string]any `json:"result,omitempty"`
	Error      string         `json:"error,omitempty"`
}

type UIGateObservation struct {
	Gate        int    `json:"gate"`
	Result      string `json:"result"` // "passed" | "failed" | "blocked" | "running"
	Harness     string `json:"harness,omitempty"`
	Execution   string `json:"execution,omitempty"`
	Environment string `json:"environment,omitempty"`
	Head        string `json:"head,omitempty"`
	Actor       string `json:"actor,omitempty"`
	Time        string `json:"time,omitempty"`
}

type UIWorkflowEvent struct {
	Revision  int    `json:"revision"`
	Action    string `json:"action"`
	FromPhase string `json:"fromPhase,omitempty"`
	ToPhase   string `json:"toPhase,omitempty"`
	Actor     string `json:"actor,omitempty"`
	At        string `json:"at,omitempty"`
	Reason    string `json:"reason,omitempty"`
	Gate      int    `json:"gate,omitempty"`
	Result    string `json:"result,omitempty"`
	Summary   string `json:"summary,omitempty"`
}

type UILiveSession struct {
	ID             string `json:"id"`
	Title          string `json:"title,omitempty"`
	State          string `json:"state"` // "busy" | "idle" | "unknown"
	MachineOnline  *bool  `json:"machineOnline,omitempty"`
	Branch         string `json:"branch,omitempty"`
	LastActivityAt string `json:"lastActivityAt,omitempty"`
	SettledAt      string `json:"settledAt,omitempty"`
	LatestSummary  string `json:"latestSummary,omitempty"`
	ObservedAt     string `json:"observedAt,omitempty"`
}

type UITaskProgress struct {
	Phase               string              `json:"phase,omitempty"`
	Owner               string              `json:"owner,omitempty"`
	Generation          int                 `json:"generation,omitempty"`
	LeaseUntil          string              `json:"leaseUntil,omitempty"`
	ActivityAt          string              `json:"activityAt,omitempty"`
	Plan                string              `json:"plan,omitempty"`
	Blockers            []string            `json:"blockers,omitempty"`
	MissingCapabilities []string            `json:"missingCapabilities,omitempty"`
	MissingChannels     []string            `json:"missingChannels,omitempty"`
	Actions             []string            `json:"actions,omitempty"`
	FirstFailure        string              `json:"firstFailure,omitempty"`
	Repairs             map[string]int      `json:"repairs,omitempty"`
	Gates               []UIGateObservation `json:"gates,omitempty"`
	Events              []UIWorkflowEvent   `json:"events,omitempty"`
	LiveSession         *UILiveSession      `json:"liveSession,omitempty"`
	ChildSessions       []UILiveSession     `json:"childSessions,omitempty"`
}

type UITask struct {
	ID                int             `json:"id"`
	ProjectID         string          `json:"projectId"`
	RepoID            string          `json:"repoId"`
	Level             string          `json:"level"` // policy tier ID (e.g. "L0".."L4" or custom)
	Group             string          `json:"group"` // "running" | "attention" | "completed" | "queued"
	Phase             string          `json:"phase,omitempty"`
	Title             string          `json:"title"`
	Subtitle          string          `json:"subtitle"`
	Session           string          `json:"session"`
	LodyWorkspaceSlug string          `json:"lodyWorkspaceSlug,omitempty"`
	LodyWorkspaceID   string          `json:"lodyWorkspaceId,omitempty"`
	PR                string          `json:"pr"`
	ExecutionKey      string          `json:"executionKey"`
	DeliveryGuid      string          `json:"deliveryGuid"`
	Revisions         int             `json:"revisions"`
	Tokens            *int            `json:"tokens"`
	Elapsed           string          `json:"elapsed"`
	Gate1Approved     bool            `json:"gate1Approved"`
	RevHistory        []UIRevision    `json:"revHistory"`
	Progress          *UITaskProgress `json:"progress,omitempty"`
}

type UIDaemonStatus struct {
	Running    bool   `json:"running"`
	Paused     bool   `json:"paused"`
	IdleTokens int    `json:"idleTokens"`
	ActiveSlot int    `json:"activeSlot"`
	MaxSlot    int    `json:"maxSlot"`
	SyncedAt   string `json:"syncedAt"`
}

type UIWorkspaceSnapshot struct {
	Source   string         `json:"source"` // "sqlite" | "fixture"
	Org      UIOrg          `json:"org"`
	Projects []UIProject    `json:"projects"`
	Tasks    []UITask       `json:"tasks"`
	Daemon   UIDaemonStatus `json:"daemon"`
}

// WorkspaceStore abstracts real SQLite persistence vs in-memory fixture stores
// so E2E tests and UI automation can swap datasources cleanly.
type WorkspaceStore interface {
	Snapshot() (UIWorkspaceSnapshot, error)
	SetPaused(paused bool) error
	ResolveUncertain(taskID int, action string) error
	DispatchTask(projectID, repoID, title, level string) (UITask, error)
	AddRepo(projectID, fullName string) (UIRepo, error)
	RemoveRepo(projectID, repoID string) error
}

// ============================================================
// 1. Real SQLite WorkspaceStore (reads devloopd intake.sqlite + status.json)
// ============================================================

type SQLiteWorkspaceStore struct {
	mu                sync.Mutex
	db                *sql.DB
	reportPath        string
	org               UIOrg
	defaultDef        []UIProject
	lodyWorkspaceSlug string
	lodyWorkspaceID   string
}

func NewSQLiteWorkspaceStore(db *sql.DB, reportPath string, org UIOrg, seedProjects []UIProject) (*SQLiteWorkspaceStore, error) {
	if org.ID == "" {
		org = UIOrg{ID: "org-local", Name: "DevLoop Org", Slug: "local-org", OwnerEmail: "operator@example.org"}
	}
	if len(seedProjects) == 0 {
		seedProjects = []UIProject{
			{
				ID:          "proj-default",
				Name:        "Default Project",
				Description: "Local devloopd SQLite workspace",
				Repos: []UIRepo{
					{ID: "repo-default", Name: "demo", FullName: "example-org/demo", RepoNumID: 202, DefaultBranch: "main"},
				},
			},
		}
	}
	s := &SQLiteWorkspaceStore{
		db:         db,
		reportPath: reportPath,
		org:        org,
		defaultDef: seedProjects,
	}
	if err := s.initTables(); err != nil {
		return nil, err
	}
	return s, nil
}

func (s *SQLiteWorkspaceStore) initTables() error {
	stmts := []string{
		limitSchema,
		`CREATE TABLE IF NOT EXISTS ui_state (key TEXT PRIMARY KEY, value TEXT NOT NULL)`,
		`CREATE TABLE IF NOT EXISTS ui_projects (id TEXT PRIMARY KEY, name TEXT NOT NULL, description TEXT NOT NULL)`,
		`CREATE TABLE IF NOT EXISTS ui_repos (id TEXT PRIMARY KEY, project_id TEXT NOT NULL, name TEXT NOT NULL, full_name TEXT NOT NULL, repo_num_id INTEGER NOT NULL, default_branch TEXT NOT NULL)`,
		`CREATE TABLE IF NOT EXISTS ui_annotations (issue INTEGER PRIMARY KEY, project_id TEXT, repo_id TEXT, title TEXT, level TEXT, gui_confirmed INTEGER DEFAULT 0, gate1_approved INTEGER DEFAULT 0)`,
	}
	for _, q := range stmts {
		if _, err := s.db.Exec(q); err != nil {
			return err
		}
	}
	var cnt int
	if err := s.db.QueryRow(`SELECT count(*) FROM ui_projects`).Scan(&cnt); err != nil {
		return err
	}
	if cnt == 0 {
		for _, p := range s.defaultDef {
			if _, err := s.db.Exec(`INSERT OR IGNORE INTO ui_projects(id,name,description) VALUES(?,?,?)`, p.ID, p.Name, p.Description); err != nil {
				return err
			}
			for _, r := range p.Repos {
				if _, err := s.db.Exec(`INSERT OR IGNORE INTO ui_repos(id,project_id,name,full_name,repo_num_id,default_branch) VALUES(?,?,?,?,?,?)`,
					r.ID, p.ID, r.Name, r.FullName, r.RepoNumID, r.DefaultBranch); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func (s *SQLiteWorkspaceStore) loadProjectsLocked() ([]UIProject, error) {
	rows, err := s.db.Query(`SELECT id, name, description FROM ui_projects ORDER BY rowid`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var projs []UIProject
	for rows.Next() {
		var p UIProject
		if err := rows.Scan(&p.ID, &p.Name, &p.Description); err != nil {
			return nil, err
		}
		p.Repos = []UIRepo{}
		projs = append(projs, p)
	}
	rrows, err := s.db.Query(`SELECT id, project_id, name, full_name, repo_num_id, default_branch FROM ui_repos ORDER BY rowid`)
	if err != nil {
		return nil, err
	}
	defer rrows.Close()
	byProj := map[string][]UIRepo{}
	for rrows.Next() {
		var r UIRepo
		var pid string
		if err := rrows.Scan(&r.ID, &pid, &r.Name, &r.FullName, &r.RepoNumID, &r.DefaultBranch); err != nil {
			return nil, err
		}
		byProj[pid] = append(byProj[pid], r)
	}
	for i := range projs {
		if list, ok := byProj[projs[i].ID]; ok {
			projs[i].Repos = list
		}
	}
	return projs, nil
}

type taskAnnotation struct {
	ProjectID     string
	RepoID        string
	Title         string
	Level         string
	Gate1Approved bool
}

func (s *SQLiteWorkspaceStore) loadAnnotationsLocked() map[int]taskAnnotation {
	out := map[int]taskAnnotation{}
	rows, err := s.db.Query(`SELECT issue, coalesce(project_id,''), coalesce(repo_id,''), coalesce(title,''), coalesce(level,''), gate1_approved FROM ui_annotations`)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var issue int
		var a taskAnnotation
		var gate int
		if rows.Scan(&issue, &a.ProjectID, &a.RepoID, &a.Title, &a.Level, &gate) == nil {
			a.Gate1Approved = gate == 1
			out[issue] = a
		}
	}
	return out
}

func (s *SQLiteWorkspaceStore) Snapshot() (UIWorkspaceSnapshot, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	projects, err := s.loadProjectsLocked()
	if err != nil {
		return UIWorkspaceSnapshot{}, err
	}
	defaultProjID := ""
	defaultRepoID := ""
	repoByNum := map[int64]struct{ projID, repoID string }{}
	for _, p := range projects {
		if defaultProjID == "" {
			defaultProjID = p.ID
		}
		for _, r := range p.Repos {
			if defaultRepoID == "" {
				defaultRepoID = r.ID
			}
			repoByNum[r.RepoNumID] = struct{ projID, repoID string }{p.ID, r.ID}
		}
	}

	ann := s.loadAnnotationsLocked()
	var tasks []UITask

	// 1) Read real dispatch table (`intake`) if present
	if rows, err := s.db.Query(`SELECT issue, phase, receipt FROM intake ORDER BY issue DESC`); err == nil {
		defer rows.Close()
		for rows.Next() {
			var issue int
			var phase, raw string
			if rows.Scan(&issue, &phase, &raw) != nil {
				continue
			}
			var r Receipt
			_ = json.Unmarshal([]byte(raw), &r)
			tasks = append(tasks, receiptToUITask(issue, phase, r, ann[issue], defaultProjID, defaultRepoID, repoByNum))
		}
	}

	// 2) Fallback/also read smoke `execution` table if no intake rows exist
	if len(tasks) == 0 {
		if rows, err := s.db.Query(`SELECT id, phase, receipt FROM execution ORDER BY id DESC`); err == nil {
			defer rows.Close()
			for rows.Next() {
				var id int
				var phase, raw string
				if rows.Scan(&id, &phase, &raw) != nil {
					continue
				}
				var r Receipt
				_ = json.Unmarshal([]byte(raw), &r)
				issue := parseIssueFromKey(r.Key)
				if issue == 0 {
					issue = id
				}
				tasks = append(tasks, receiptToUITask(issue, phase, r, ann[issue], defaultProjID, defaultRepoID, repoByNum))
			}
		}
	}

	// 3) Also read standalone status.json report if DB had zero records
	if len(tasks) == 0 && s.reportPath != "" {
		if raw, err := os.ReadFile(s.reportPath); err == nil {
			var r Receipt
			if json.Unmarshal(raw, &r) == nil && r.Key != "" {
				issue := parseIssueFromKey(r.Key)
				if issue > 0 {
					tasks = append(tasks, receiptToUITask(issue, r.Phase, r, ann[issue], defaultProjID, defaultRepoID, repoByNum))
				}
			}
		}
	}

	if tasks == nil {
		tasks = []UITask{}
	}

	var maxSlot int
	if err := s.db.QueryRow(`SELECT coalesce(applied, 1) FROM dispatch_limit WHERE id=1`).Scan(&maxSlot); err != nil {
		return UIWorkspaceSnapshot{}, err
	}
	var pausedVal string
	paused := s.db.QueryRow(`SELECT value FROM ui_state WHERE key='paused'`).Scan(&pausedVal) == nil && pausedVal == "1"

	activeCount := 0
	for i, t := range tasks {
		tasks[i].LodyWorkspaceID = s.lodyWorkspaceID
		tasks[i].LodyWorkspaceSlug = s.lodyWorkspaceSlug
		if t.Group == "running" {
			activeCount++
		}
	}

	return UIWorkspaceSnapshot{
		Source:   "sqlite",
		Org:      s.org,
		Projects: projects,
		Tasks:    tasks,
		Daemon: UIDaemonStatus{
			Running:    !paused,
			Paused:     paused,
			IdleTokens: 0,
			ActiveSlot: activeCount,
			MaxSlot:    maxSlot,
			SyncedAt:   time.Now().UTC().Format(time.RFC3339),
		},
	}, nil
}

func parseIssueFromKey(key string) int {
	parts := strings.Split(key, ":")
	if len(parts) >= 2 {
		n, err := strconv.Atoi(parts[1])
		if err == nil && n > 0 {
			return n
		}
	}
	return 0
}

func parseRepoNumFromKey(key string) int64 {
	parts := strings.Split(key, ":")
	if len(parts) >= 1 {
		n, err := strconv.ParseInt(parts[0], 10, 64)
		if err == nil && n > 0 {
			return n
		}
	}
	return 0
}

func receiptToUITask(
	issue int,
	phase string,
	r Receipt,
	a taskAnnotation,
	defaultProjID, defaultRepoID string,
	repoByNum map[int64]struct{ projID, repoID string },
) UITask {
	if phase == "" {
		phase = r.Phase
	}
	group := "queued"
	switch phase {
	case "bound":
		group = "running"
	case "starting", "waiting":
		group = "attention"
	case "closed", "passed", "skipped", "stopped":
		group = "completed"
	case "pending", "queued", "idle":
		group = "queued"
	}

	projID, repoID := defaultProjID, defaultRepoID
	if m, ok := repoByNum[parseRepoNumFromKey(r.Key)]; ok {
		projID, repoID = m.projID, m.repoID
	}
	if a.ProjectID != "" {
		projID = a.ProjectID
	}
	if a.RepoID != "" {
		repoID = a.RepoID
	}

	level := a.Level
	if level == "" {
		level = "L2"
	}
	title := a.Title
	if title == "" {
		title = fmt.Sprintf("Issue #%d (%s)", issue, r.Mode)
	}
	session := r.SessionID
	if session == "" {
		if group == "attention" {
			session = "待人工核对目录"
		} else {
			session = "—"
		}
	}
	subtitle := humanReason(phase, r.Reason)

	revs := 0
	var revHist []UIRevision
	if phase != "pending" && phase != "queued" && phase != "idle" {
		revs = 1
		st := "success"
		errMsg := ""
		if phase == "bound" {
			st = "running"
		} else if phase == "starting" || phase == "stopped" || phase == "skipped" {
			st = "error"
			errMsg = r.Reason
		}
		tokVal := 0
		if r.Tokens != nil {
			tokVal = *r.Tokens
		}
		summary := fmt.Sprintf("phase=%s", phase)
		if r.Tokens != nil {
			summary = fmt.Sprintf("%d tok · %s", *r.Tokens, phase)
		} else if r.Reason != "" {
			summary = fmt.Sprintf("tokens=unknown · %s", r.Reason)
		}
		revHist = []UIRevision{{
			Rev:        1,
			Name:       fmt.Sprintf("Rev 1 · %s", phase),
			Summary:    summary,
			Status:     st,
			Tokens:     tokVal,
			DurationMs: 0,
			Args:       map[string]any{"key": r.Key, "delivery": r.Delivery, "acknowledged": r.Acknowledged},
			Result:     map[string]any{"sessionId": r.SessionID, "userTurnId": r.UserTurnID, "result": r.Result},
			Error:      errMsg,
		}}
	}
	if revHist == nil {
		revHist = []UIRevision{}
	}

	elapsed := "—"
	if r.Received > 0 {
		mins := int(time.Since(time.Unix(r.Received, 0)).Minutes())
		if mins < 1 {
			elapsed = "<1m"
		} else if mins < 60 {
			elapsed = fmt.Sprintf("%dm", mins)
		} else {
			elapsed = fmt.Sprintf("%dh", mins/60)
		}
	}

	return UITask{
		ID:            issue,
		ProjectID:     projID,
		RepoID:        repoID,
		Level:         level,
		Group:         group,
		Phase:         phase,
		Title:         title,
		Subtitle:      subtitle,
		Session:       session,
		PR:            "—",
		ExecutionKey:  r.Key,
		DeliveryGuid:  r.Delivery,
		Revisions:     revs,
		Tokens:        r.Tokens,
		Elapsed:       elapsed,
		Gate1Approved: a.Gate1Approved,
		RevHistory:    revHist,
	}
}

func (s *SQLiteWorkspaceStore) SetPaused(paused bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	v := "0"
	if paused {
		v = "1"
	}
	_, err := s.db.Exec(`INSERT INTO ui_state(key,value) VALUES('paused',?) ON CONFLICT(key) DO UPDATE SET value=excluded.value`, v)
	return err
}

func (s *SQLiteWorkspaceStore) ResolveUncertain(taskID int, action string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	var raw string
	err := s.db.QueryRow(`SELECT receipt FROM intake WHERE issue=? AND phase='starting'`, taskID).Scan(&raw)
	if err != nil {
		return errors.New("task not in starting phase")
	}
	var r Receipt
	if json.Unmarshal([]byte(raw), &r) != nil {
		return errors.New("corrupt receipt")
	}
	if action == "rebind" {
		r.Phase = "bound"
		r.Reason = "operator_rebound_session"
		if r.SessionID == "" {
			r.SessionID = fmt.Sprintf("lody-rebound-%d", taskID)
		}
	} else if action == "stop" {
		r.Phase = "stopped"
		r.Reason = "operator_resolved_stopped"
		r.Result = "cancelled"
	} else {
		return errors.New("invalid resolve action")
	}
	r.Updated = time.Now().UTC()
	b, _ := json.Marshal(r)
	_, err = s.db.Exec(`UPDATE intake SET phase=?, receipt=? WHERE issue=? AND phase='starting'`, r.Phase, string(b), taskID)
	return err
}

func (s *SQLiteWorkspaceStore) DispatchTask(projectID, repoID, title, level string) (UITask, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if strings.TrimSpace(title) == "" {
		return UITask{}, errors.New("title required")
	}
	if !pol.IsValidTierID(level) {
		level = "L2"
	}
	if _, err := s.db.Exec(`CREATE TABLE IF NOT EXISTS intake(issue INTEGER PRIMARY KEY, phase TEXT NOT NULL, receipt TEXT NOT NULL)`); err != nil {
		return UITask{}, err
	}
	var maxIssue int
	_ = s.db.QueryRow(`SELECT coalesce(max(issue), 100) FROM intake`).Scan(&maxIssue)
	nextID := maxIssue + 1

	var repoNum int64 = 202
	_ = s.db.QueryRow(`SELECT repo_num_id FROM ui_repos WHERE id=?`, repoID).Scan(&repoNum)

	r := Receipt{
		Mode:         "dispatch-ui",
		Key:          fmt.Sprintf("%d:%d:intake", repoNum, nextID),
		Delivery:     fmt.Sprintf("ui-dispatch-%d", nextID),
		Phase:        "queued",
		Reason:       "queued_from_ui",
		Result:       "unknown",
		Received:     time.Now().Unix(),
		Acknowledged: true,
		Updated:      time.Now().UTC(),
	}
	b, _ := json.Marshal(r)
	if _, err := s.db.Exec(`INSERT INTO intake(issue,phase,receipt) VALUES(?,?,?)`, nextID, r.Phase, string(b)); err != nil {
		return UITask{}, err
	}
	_, err := s.db.Exec(`INSERT INTO ui_annotations(issue,project_id,repo_id,title,level,gate1_approved) VALUES(?,?,?,?,?,0)
		ON CONFLICT(issue) DO UPDATE SET project_id=excluded.project_id, repo_id=excluded.repo_id, title=excluded.title, level=excluded.level`,
		nextID, projectID, repoID, title, level)
	if err != nil {
		return UITask{}, err
	}
	return UITask{
		ID: nextID, ProjectID: projectID, RepoID: repoID, Level: level, Group: "queued",
		Title: title, Subtitle: "queued · queued_from_ui", Session: "—", PR: "—",
		ExecutionKey: r.Key, DeliveryGuid: r.Delivery, Revisions: 0, Tokens: nil,
		Elapsed: "<1m", RevHistory: []UIRevision{},
	}, nil
}

func (s *SQLiteWorkspaceStore) AddRepo(projectID, fullName string) (UIRepo, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	cleaned := strings.Trim(strings.TrimSpace(fullName), "/")
	if cleaned == "" {
		return UIRepo{}, errors.New("repo name required")
	}
	short := cleaned
	if idx := strings.LastIndex(cleaned, "/"); idx >= 0 {
		short = cleaned[idx+1:]
	} else {
		cleaned = s.org.Slug + "/" + cleaned
	}
	repo := UIRepo{
		ID:            fmt.Sprintf("repo-%d", time.Now().UnixNano()),
		Name:          short,
		FullName:      cleaned,
		RepoNumID:     400 + (time.Now().Unix() % 500),
		DefaultBranch: "main",
	}
	_, err := s.db.Exec(`INSERT INTO ui_repos(id,project_id,name,full_name,repo_num_id,default_branch) VALUES(?,?,?,?,?,?)`,
		repo.ID, projectID, repo.Name, repo.FullName, repo.RepoNumID, repo.DefaultBranch)
	return repo, err
}

func (s *SQLiteWorkspaceStore) RemoveRepo(projectID, repoID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	var cnt int
	if err := s.db.QueryRow(`SELECT count(*) FROM ui_repos WHERE project_id=?`, projectID).Scan(&cnt); err != nil {
		return err
	}
	if cnt <= 1 {
		return errors.New("project must retain at least one repository")
	}
	_, err := s.db.Exec(`DELETE FROM ui_repos WHERE id=? AND project_id=?`, repoID, projectID)
	return err
}

// ============================================================
// 2. Fixture WorkspaceStore (in-memory, swappable & resettable for E2E/AI tests)
// ============================================================

type FixtureWorkspaceStore struct {
	mu      sync.Mutex
	initial UIWorkspaceSnapshot
	current UIWorkspaceSnapshot
}

func NewFixtureWorkspaceStore(seed UIWorkspaceSnapshot) *FixtureWorkspaceStore {
	seed.Source = "fixture"
	if seed.Daemon.MaxSlot == 0 {
		seed.Daemon.MaxSlot = 1
	}
	cp := cloneSnapshot(seed)
	return &FixtureWorkspaceStore{initial: seed, current: cp}
}

func cloneSnapshot(in UIWorkspaceSnapshot) UIWorkspaceSnapshot {
	b, _ := json.Marshal(in)
	var out UIWorkspaceSnapshot
	_ = json.Unmarshal(b, &out)
	return out
}

func (f *FixtureWorkspaceStore) Reset(seed *UIWorkspaceSnapshot) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if seed != nil {
		cp := cloneSnapshot(*seed)
		cp.Source = "fixture"
		f.current = cp
	} else {
		f.current = cloneSnapshot(f.initial)
	}
}

func (f *FixtureWorkspaceStore) Snapshot() (UIWorkspaceSnapshot, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	cp := cloneSnapshot(f.current)
	cp.Daemon.SyncedAt = time.Now().UTC().Format(time.RFC3339)
	return cp, nil
}

func (f *FixtureWorkspaceStore) SetPaused(paused bool) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.current.Daemon.Paused = paused
	f.current.Daemon.Running = !paused
	return nil
}

func (f *FixtureWorkspaceStore) ResolveUncertain(taskID int, action string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i := range f.current.Tasks {
		t := &f.current.Tasks[i]
		if t.ID != taskID {
			continue
		}
		if action == "rebind" {
			t.Group = "running"
			t.Session = fmt.Sprintf("lody-rebound-%d", taskID)
			t.Subtitle = "已重新绑定 · " + t.Session
			for j := range t.RevHistory {
				t.RevHistory[j].Status = "running"
				t.RevHistory[j].Error = ""
			}
			return nil
		}
		if action == "stop" {
			t.Group = "completed"
			t.Session = "—"
			t.Subtitle = "已由人工标记停止"
			return nil
		}
		return errors.New("invalid action")
	}
	return errors.New("task not found")
}

func (f *FixtureWorkspaceStore) DispatchTask(projectID, repoID, title, level string) (UITask, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if strings.TrimSpace(title) == "" {
		return UITask{}, errors.New("title required")
	}
	if !pol.IsValidTierID(level) {
		level = "L2"
	}
	maxID := 40
	for _, t := range f.current.Tasks {
		if t.ID > maxID {
			maxID = t.ID
		}
	}
	nextID := maxID + 1
	task := UITask{
		ID: nextID, ProjectID: projectID, RepoID: repoID, Level: level, Group: "queued",
		Title: title, Subtitle: "排队中 · 等待 1/1 槽位释放", Session: "—", PR: "—",
		ExecutionKey: fmt.Sprintf("202:%d:intake", nextID), DeliveryGuid: fmt.Sprintf("deliv-ui-%d", nextID),
		Revisions: 0, Tokens: nil, Elapsed: "—", RevHistory: []UIRevision{},
	}
	f.current.Tasks = append(f.current.Tasks, task)
	return task, nil
}

func (f *FixtureWorkspaceStore) AddRepo(projectID, fullName string) (UIRepo, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	cleaned := strings.Trim(strings.TrimSpace(fullName), "/")
	if cleaned == "" {
		return UIRepo{}, errors.New("repo name required")
	}
	short := cleaned
	if idx := strings.LastIndex(cleaned, "/"); idx >= 0 {
		short = cleaned[idx+1:]
	} else {
		cleaned = f.current.Org.Slug + "/" + cleaned
	}
	repo := UIRepo{
		ID:            fmt.Sprintf("repo-%d", time.Now().UnixNano()),
		Name:          short,
		FullName:      cleaned,
		RepoNumID:     400 + int64(len(f.current.Projects)*10+1),
		DefaultBranch: "main",
	}
	for i := range f.current.Projects {
		if f.current.Projects[i].ID == projectID {
			f.current.Projects[i].Repos = append(f.current.Projects[i].Repos, repo)
			return repo, nil
		}
	}
	return UIRepo{}, errors.New("project not found")
}

func (f *FixtureWorkspaceStore) RemoveRepo(projectID, repoID string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i := range f.current.Projects {
		if f.current.Projects[i].ID != projectID {
			continue
		}
		if len(f.current.Projects[i].Repos) <= 1 {
			return errors.New("project must retain at least one repository")
		}
		out := make([]UIRepo, 0, len(f.current.Projects[i].Repos))
		for _, r := range f.current.Projects[i].Repos {
			if r.ID != repoID {
				out = append(out, r)
			}
		}
		f.current.Projects[i].Repos = out
		return nil
	}
	return errors.New("project not found")
}

// ============================================================
// HTTP Handler (serves REST API + static web/dist + optional test override)
// ============================================================

type UIServerOptions struct {
	Store             WorkspaceStore
	Auth              *uiAuthenticator
	StaticDir         string
	AllowTestOverride bool // MUST only be enabled on loopback test runs
	Org               UIOrg
	Enricher          *issueEnricher
	LodyEnricher      *lodySessionEnricher
}

type uiServer struct {
	mu           sync.RWMutex
	store        WorkspaceStore
	primaryStore WorkspaceStore
	fixtureStore *FixtureWorkspaceStore
	auth         *uiAuthenticator
	staticDir    string
	allowTest    bool
	org          UIOrg
	enricher     *issueEnricher
	lodyEnricher *lodySessionEnricher
}

func newUIHandler(opts UIServerOptions) http.Handler {
	s := &uiServer{
		store:        opts.Store,
		primaryStore: opts.Store,
		auth:         opts.Auth,
		staticDir:    opts.StaticDir,
		allowTest:    opts.AllowTestOverride,
		org:          opts.Org,
		enricher:     opts.Enricher,
		lodyEnricher: opts.LodyEnricher,
	}
	if fs, ok := opts.Store.(*FixtureWorkspaceStore); ok {
		s.fixtureStore = fs
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/health", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, map[string]any{"ok": true, "authMode": s.auth.cfg.Mode})
	})

	// Auth endpoints
	mux.HandleFunc("GET /api/v1/auth/session", func(w http.ResponseWriter, r *http.Request) {
		email, err := s.auth.authenticate(r)
		if err != nil {
			writeJSON(w, 200, map[string]any{
				"authenticated": false,
				"mode":          s.auth.cfg.Mode,
				"org":           s.org,
			})
			return
		}
		writeJSON(w, 200, map[string]any{
			"authenticated": true,
			"mode":          s.auth.cfg.Mode,
			"email":         email,
			"org":           s.org,
			"logoutUrl":     logoutURLForMode(s.auth.cfg.Mode),
		})
	})

	mux.HandleFunc("POST /api/v1/auth/otp/request", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Email string `json:"email"`
		}
		if json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&body) != nil {
			writeJSON(w, 400, map[string]string{"error": "invalid json"})
			return
		}
		if err := s.auth.requestDevOTP(body.Email); err != nil {
			writeJSON(w, 403, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, 200, map[string]any{"sent": true})
	})

	mux.HandleFunc("POST /api/v1/auth/otp/verify", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Email string `json:"email"`
			Code  string `json:"code"`
		}
		if json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&body) != nil {
			writeJSON(w, 400, map[string]string{"error": "invalid json"})
			return
		}
		tok, err := s.auth.verifyDevOTP(body.Email, body.Code)
		if err != nil {
			writeJSON(w, 401, map[string]string{"error": err.Error()})
			return
		}
		http.SetCookie(w, &http.Cookie{
			Name:     "devloop_session",
			Value:    tok,
			Path:     "/",
			HttpOnly: true,
			SameSite: http.SameSiteLaxMode,
			MaxAge:   12 * 3600,
		})
		writeJSON(w, 200, map[string]any{"authenticated": true, "email": strings.ToLower(strings.TrimSpace(body.Email))})
	})

	mux.HandleFunc("POST /api/v1/auth/logout", func(w http.ResponseWriter, r *http.Request) {
		if c, err := r.Cookie("devloop_session"); err == nil {
			s.auth.revokeDevSession(c.Value)
		}
		http.SetCookie(w, &http.Cookie{
			Name:     "devloop_session",
			Value:    "",
			Path:     "/",
			HttpOnly: true,
			MaxAge:   -1,
		})
		writeJSON(w, 200, map[string]any{"ok": true, "logoutUrl": logoutURLForMode(s.auth.cfg.Mode)})
	})

	// Protected API wrapper
	guard := func(h func(http.ResponseWriter, *http.Request, string)) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			email, err := s.auth.authenticate(r)
			if err != nil {
				writeJSON(w, 401, map[string]string{"error": err.Error()})
				return
			}
			h(w, r, email)
		}
	}

	mux.HandleFunc("GET /api/v1/workspace", guard(func(w http.ResponseWriter, r *http.Request, email string) {
		snap, err := s.activeStore().Snapshot()
		if err != nil {
			writeJSON(w, 500, map[string]string{"error": err.Error()})
			return
		}
		if snap.Source == "sqlite" && s.enricher != nil {
			snap.Tasks = s.enricher.enrichTasksCachedOnly(snap.Tasks)
		}
		snap.Org.OwnerEmail = email
		sort.SliceStable(snap.Tasks, func(i, j int) bool { return snap.Tasks[i].ID > snap.Tasks[j].ID })
		writeJSON(w, 200, snap)
	}))

	mux.HandleFunc("POST /api/v1/daemon/pause", guard(func(w http.ResponseWriter, r *http.Request, _ string) {
		var body struct {
			Paused bool `json:"paused"`
		}
		if json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&body) != nil {
			writeJSON(w, 400, map[string]string{"error": "invalid json"})
			return
		}
		if err := s.activeStore().SetPaused(body.Paused); err != nil {
			writeJSON(w, 500, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, 200, map[string]bool{"paused": body.Paused})
	}))

	mux.HandleFunc("POST /api/v1/tasks/{id}/resolve", guard(func(w http.ResponseWriter, r *http.Request, _ string) {
		id, err := strconv.Atoi(r.PathValue("id"))
		if err != nil || id <= 0 {
			writeJSON(w, 400, map[string]string{"error": "invalid task id"})
			return
		}
		var body struct {
			Action string `json:"action"` // "rebind" | "stop"
		}
		if json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&body) != nil {
			writeJSON(w, 400, map[string]string{"error": "invalid json"})
			return
		}
		if err := s.activeStore().ResolveUncertain(id, body.Action); err != nil {
			writeJSON(w, 409, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true})
	}))

	mux.HandleFunc("POST /api/v1/tasks/dispatch", guard(func(w http.ResponseWriter, r *http.Request, _ string) {
		var body struct {
			ProjectID string `json:"projectId"`
			RepoID    string `json:"repoId"`
			Title     string `json:"title"`
			Level     string `json:"level"`
		}
		if json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192)).Decode(&body) != nil {
			writeJSON(w, 400, map[string]string{"error": "invalid json"})
			return
		}
		task, err := s.activeStore().DispatchTask(body.ProjectID, body.RepoID, body.Title, body.Level)
		if err != nil {
			writeJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, 201, task)
	}))

	mux.HandleFunc("POST /api/v1/projects/{id}/repos", guard(func(w http.ResponseWriter, r *http.Request, _ string) {
		var body struct {
			FullName string `json:"fullName"`
		}
		if json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&body) != nil {
			writeJSON(w, 400, map[string]string{"error": "invalid json"})
			return
		}
		repo, err := s.activeStore().AddRepo(r.PathValue("id"), body.FullName)
		if err != nil {
			writeJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, 201, repo)
	}))

	mux.HandleFunc("DELETE /api/v1/projects/{id}/repos/{repoId}", guard(func(w http.ResponseWriter, r *http.Request, _ string) {
		if err := s.activeStore().RemoveRepo(r.PathValue("id"), r.PathValue("repoId")); err != nil {
			writeJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, 204, nil)
	}))

	// Runtime test datasource override (STRICTLY gated by AllowTestOverride on loopback)
	if s.allowTest {
		mux.HandleFunc("POST /api/v1/__test__/datasource", func(w http.ResponseWriter, r *http.Request) {
			var body struct {
				Mode     string               `json:"mode"` // "primary" | "fixture"
				Snapshot *UIWorkspaceSnapshot `json:"snapshot,omitempty"`
			}
			if json.NewDecoder(http.MaxBytesReader(w, r.Body, 2<<20)).Decode(&body) != nil {
				writeJSON(w, 400, map[string]string{"error": "invalid json"})
				return
			}
			s.mu.Lock()
			defer s.mu.Unlock()
			switch body.Mode {
			case "primary":
				s.store = s.primaryStore
			case "fixture":
				if body.Snapshot != nil {
					s.fixtureStore = NewFixtureWorkspaceStore(*body.Snapshot)
				} else if s.fixtureStore == nil {
					s.fixtureStore = NewFixtureWorkspaceStore(defaultFixtureSnapshot())
				} else {
					s.fixtureStore.Reset(nil)
				}
				s.store = s.fixtureStore
			default:
				writeJSON(w, 400, map[string]string{"error": "mode must be primary or fixture"})
				return
			}
			writeJSON(w, 200, map[string]string{"activeMode": body.Mode})
		})
	}

	// Serve built frontend static files (SPA fallback to index.html)
	if s.staticDir != "" {
		fs := http.FileServer(http.Dir(s.staticDir))
		mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
			if strings.HasPrefix(r.URL.Path, "/api/") {
				writeJSON(w, 404, map[string]string{"error": "not found"})
				return
			}
			target := filepath.Join(s.staticDir, filepath.Clean(r.URL.Path))
			if info, err := os.Stat(target); err == nil && !info.IsDir() {
				fs.ServeHTTP(w, r)
				return
			}
			http.ServeFile(w, r, filepath.Join(s.staticDir, "index.html"))
		})
	}

	return mux
}

func (s *uiServer) activeStore() WorkspaceStore {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.store
}

func logoutURLForMode(mode string) string {
	if mode == "cf-access" {
		return "/cdn-cgi/access/logout"
	}
	return ""
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	if status == 204 {
		w.WriteHeader(204)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func defaultFixtureSnapshot() UIWorkspaceSnapshot {
	tok42, tok43, tok41 := 142400, 18100, 284600
	return UIWorkspaceSnapshot{
		Source: "fixture",
		Org:    UIOrg{ID: "org-acme", Name: "Acme Org", Slug: "acme-org", OwnerEmail: "operator@example.org"},
		Projects: []UIProject{
			{
				ID: "proj-clipboard", Name: "Clipboard Suite", Description: "Synthetic multi-repo project",
				Repos: []UIRepo{
					{ID: "repo-core", Name: "core-daemon", FullName: "acme-org/core-daemon", RepoNumID: 202, DefaultBranch: "main"},
					{ID: "repo-macos", Name: "macos-client", FullName: "acme-org/macos-client", RepoNumID: 203, DefaultBranch: "main"},
				},
			},
		},
		Tasks: []UITask{
			{
				ID: 42, ProjectID: "proj-clipboard", RepoID: "repo-core", Level: "L3", Group: "running",
				Title: "为 Relay 轮询增加确定性重试预算控制", Subtitle: "编码实现中 · lody-sess-042a",
				Session: "lody-sess-042a", PR: "PR #122（草稿）", ExecutionKey: "202:42:intake", DeliveryGuid: "deliv-8f3a-0042",
				Revisions: 2, Tokens: &tok42, Elapsed: "14m", Gate1Approved: true,
				RevHistory: []UIRevision{
					{Rev: 1, Name: "Rev 1 · 方案与 Gate 1", Summary: "24.2k tok · 已放行", Status: "success", Tokens: 24200, DurationMs: 182000},
					{Rev: 2, Name: "Rev 2 · 编码与验证", Summary: "118.2k tok · 进行中", Status: "running", Tokens: 118200, DurationMs: 660000},
				},
			},
			{
				ID: 43, ProjectID: "proj-clipboard", RepoID: "repo-macos", Level: "L2", Group: "attention",
				Title: "修复主机休眠唤醒后的陈旧租约状态同步", Subtitle: "create_uncertain · 退出码 3",
				Session: "待人工核对目录", PR: "—", ExecutionKey: "203:43:intake", DeliveryGuid: "deliv-9b2c-0043",
				Revisions: 1, Tokens: &tok43, Elapsed: "4m",
				RevHistory: []UIRevision{
					{Rev: 1, Name: "Rev 1 · 创建会话", Summary: "18.1k tok · 启动超时", Status: "error", Tokens: 18100, DurationMs: 240000, Error: "create_uncertain"},
				},
			},
			{
				ID: 41, ProjectID: "proj-clipboard", RepoID: "repo-core", Level: "L2", Group: "completed",
				Title: "补齐 X-Hub-Signature-256 常量时间签名校验", Subtitle: "PR #119 已合并",
				Session: "lody-sess-041c", PR: "PR #119 · 已合并", ExecutionKey: "202:41:intake", DeliveryGuid: "deliv-7e11-0041",
				Revisions: 4, Tokens: &tok41, Elapsed: "34m", Gate1Approved: true,
				RevHistory: []UIRevision{
					{Rev: 1, Name: "Rev 1 · 方案", Summary: "22k tok", Status: "success", Tokens: 22000, DurationMs: 240000},
				},
			},
		},
		Daemon: UIDaemonStatus{Running: true, Paused: false, IdleTokens: 0, ActiveSlot: 1, MaxSlot: 1},
	}
}

func runUIServer(addr, statePath, reportPath, configPath, source, fixtureFile, staticDir, authMode string, allowTestOverride bool) error {
	host, _, err := net.SplitHostPort(addr)
	if err != nil || !local(host) {
		return errors.New("ui server must listen on loopback address")
	}
	allowlist := splitAllowlist(os.Getenv("DEVLOOP_UI_ALLOWLIST"))
	if len(allowlist) == 0 && authMode == "dev-otp" {
		allowlist = []string{"operator@example.org", "maintainer@example.org"}
	}
	authCfg := UIAuthConfig{
		Mode:      authMode,
		TeamURL:   os.Getenv("DEVLOOP_CF_TEAM_URL"),
		Aud:       os.Getenv("DEVLOOP_CF_AUD"),
		Allowlist: allowlist,
		DevPIN:    os.Getenv("DEVLOOP_UI_DEV_PIN"),
	}
	if authCfg.Mode == "cf-access" && (authCfg.TeamURL == "" || authCfg.Aud == "" || len(authCfg.Allowlist) == 0) {
		return errors.New("cf-access mode requires DEVLOOP_CF_TEAM_URL, DEVLOOP_CF_AUD and DEVLOOP_UI_ALLOWLIST")
	}

	org := UIOrg{ID: "org-acme", Name: "Acme Org", Slug: "acme-org", OwnerEmail: allowlist[0]}
	var seedProjects []UIProject
	var profile Config
	if configPath != "" {
		if raw, err := os.ReadFile(configPath); err == nil {
			var c Config
			if json.Unmarshal(raw, &c) == nil && c.Name != "" && c.Repository > 0 {
				profile = c
				parts := strings.SplitN(c.Name, "/", 2)
				if len(parts) == 2 {
					org.Name = parts[0]
					org.Slug = strings.ToLower(parts[0])
					seedProjects = []UIProject{{
						ID:          "proj-primary",
						Name:        parts[0] + " Workspace",
						Description: "Configured from worker profile",
						Repos: []UIRepo{{
							ID:            "repo-" + strconv.FormatInt(c.Repository, 10),
							Name:          parts[1],
							FullName:      c.Name,
							RepoNumID:     c.Repository,
							DefaultBranch: "main",
						}},
					}}
				}
			}
		}
	}

	var store WorkspaceStore
	var enricher *issueEnricher
	var lodyEnricher *lodySessionEnricher
	switch source {
	case "sqlite":
		if statePath == "" {
			return errors.New("sqlite source requires -state path")
		}
		abs, err := filepath.Abs(statePath)
		if err != nil {
			return err
		}
		f, err := os.OpenFile(abs, os.O_CREATE|os.O_RDWR, 0600)
		if err != nil {
			return err
		}
		f.Close()
		uri := url.URL{Scheme: "file", Path: abs}
		db, err := sql.Open("sqlite", uri.String()+"?_pragma=busy_timeout(5000)")
		if err != nil {
			return err
		}
		defer db.Close()
		db.SetMaxOpenConns(1)
		st, err := NewSQLiteWorkspaceStore(db, reportPath, org, seedProjects)
		if err != nil {
			return err
		}
		st.lodyWorkspaceID = profile.Workspace
		st.lodyWorkspaceSlug = lodyWorkspaceSlug(profile)
		if profile.Name != "" {
			if enr, err := newIssueEnricher(db, profile.Name, nil); err == nil {
				enricher = enr
			}
		}
		lodyEnricher = newLodySessionEnricher(profile, nil)
		store = st
	case "fixture":
		seed := defaultFixtureSnapshot()
		if fixtureFile != "" {
			raw, err := os.ReadFile(fixtureFile)
			if err != nil {
				return err
			}
			if err := json.Unmarshal(raw, &seed); err != nil {
				return fmt.Errorf("invalid fixture json: %w", err)
			}
		}
		store = NewFixtureWorkspaceStore(seed)
	default:
		return errors.New("source must be sqlite or fixture")
	}

	handler := newUIHandler(UIServerOptions{
		Store:             store,
		Auth:              newUIAuthenticator(authCfg, nil),
		StaticDir:         staticDir,
		AllowTestOverride: allowTestOverride,
		Org:               org,
		Enricher:          enricher,
		LodyEnricher:      lodyEnricher,
	})
	srv := http.Server{
		Addr:         addr,
		Handler:      handler,
		ReadTimeout:  15 * time.Second,
		WriteTimeout: 15 * time.Second,
		IdleTimeout:  60 * time.Second,
	}
	fmt.Fprintf(os.Stderr, "devloopd ui listening on http://%s (source=%s auth=%s testOverride=%v)\n", addr, source, authMode, allowTestOverride)
	return srv.ListenAndServe()
}

func splitAllowlist(raw string) []string {
	var out []string
	for _, part := range strings.Split(raw, ",") {
		if s := strings.ToLower(strings.TrimSpace(part)); s != "" {
			out = append(out, s)
		}
	}
	return out
}
