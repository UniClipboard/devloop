package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// DeviceCredentials is persisted in $DEVLOOP_HOME/device.json (0600) by `devloop enroll`.
type DeviceCredentials struct {
	Server      string `json:"server"`
	DeviceID    string `json:"device_id"`
	DeviceToken string `json:"device_token"`
	OrgID       string `json:"org_id,omitempty"`
	Name        string `json:"name,omitempty"`
}

type syncDeviceMeta struct {
	Hostname     string `json:"hostname"`
	OS           string `json:"os"`
	Arch         string `json:"arch"`
	Paused       bool   `json:"paused"`
	MaxParallel  int    `json:"max_parallel"`
	OrgName      string `json:"org_name,omitempty"`
	RepoFullName string `json:"repo_full_name,omitempty"`
	RepoNumID    int64  `json:"repo_num_id,omitempty"`
}

type syncOutboxEvent struct {
	Seq     int64    `json:"seq"`
	EventID string   `json:"event_id"`
	Kind    string   `json:"kind"`
	Tasks   []UITask `json:"tasks,omitempty"`
}

type syncPushRequest struct {
	Device syncDeviceMeta    `json:"device"`
	Events []syncOutboxEvent `json:"events"`
}

type cloudDeviceCommand struct {
	ID        string         `json:"id"`
	Command   string         `json:"command"`
	Payload   map[string]any `json:"payload"`
	CreatedAt string         `json:"created_at"`
}

type syncPushResponse struct {
	DesiredMaxParallel *int                 `json:"desired_max_parallel"`
	OK                 bool                 `json:"ok"`
	DeviceID           string               `json:"device_id"`
	Accepted           int                  `json:"accepted"`
	Deduplicated       int                  `json:"deduplicated"`
	SyncCursor         int64                `json:"sync_cursor"`
	Commands           []cloudDeviceCommand `json:"commands"`
	Error              string               `json:"error,omitempty"`
}

var errDeviceRevoked = errors.New("device token invalid or revoked; re-run `devloop enroll`")

type cloudSyncAgent struct {
	creds        DeviceCredentials
	db           *sql.DB
	store        *SQLiteWorkspaceStore
	enricher     *issueEnricher
	httpClient   *http.Client
	maxParallel  int
	orgName      string
	repoFullName string
	repoNumID    int64
	lastHash     string
	lastPushAt   time.Time
}

func newCloudSyncAgent(creds DeviceCredentials, db *sql.DB, store *SQLiteWorkspaceStore, cfg Config, maxParallel int, hc *http.Client) (*cloudSyncAgent, error) {
	creds.Server = strings.TrimRight(strings.TrimSpace(creds.Server), "/")
	if creds.Server == "" || creds.DeviceToken == "" {
		return nil, errors.New("device credentials missing server or device_token")
	}
	if hc == nil {
		hc = &http.Client{Timeout: 15 * time.Second}
	}
	if maxParallel <= 0 {
		maxParallel = 4
	}
	if _, err := db.Exec(`
		CREATE TABLE IF NOT EXISTS sync_outbox (
			seq INTEGER PRIMARY KEY AUTOINCREMENT,
			event_id TEXT NOT NULL UNIQUE,
			kind TEXT NOT NULL,
			payload_json TEXT NOT NULL,
			created_at TEXT NOT NULL,
			sent_at TEXT
		)`); err != nil {
		return nil, err
	}
	if _, err := db.Exec(`UPDATE dispatch_limit SET device_id=?, desired=NULL WHERE id=1 AND device_id IS NOT ?`, creds.DeviceID, creds.DeviceID); err != nil {
		return nil, err
	}
	orgName := ""
	if cfg.Name != "" && strings.Contains(cfg.Name, "/") {
		orgName = strings.SplitN(cfg.Name, "/", 2)[0]
	}
	return &cloudSyncAgent{
		creds:        creds,
		db:           db,
		store:        store,
		httpClient:   hc,
		maxParallel:  maxParallel,
		orgName:      orgName,
		repoFullName: cfg.Name,
		repoNumID:    cfg.Repository,
	}, nil
}

func newEventID() string {
	var b [12]byte
	_, _ = rand.Read(b[:])
	return "evt_" + hex.EncodeToString(b[:])
}

func (a *cloudSyncAgent) stageIfChanged(ctx context.Context, force bool) (bool, error) {
	snap, err := a.store.Snapshot()
	if err != nil {
		return false, err
	}
	tasks := snap.Tasks
	if a.enricher != nil {
		tasks = a.enricher.enrichTasks(ctx, tasks)
	}
	// Hash tasks + paused state (ignoring volatile syncedAt timestamp).
	hashInput, err := json.Marshal(struct {
		Paused bool     `json:"paused"`
		Tasks  []UITask `json:"tasks"`
	}{
		Paused: snap.Daemon.Paused,
		Tasks:  tasks,
	})
	if err != nil {
		return false, err
	}
	sum := sha256.Sum256(hashInput)
	h := hex.EncodeToString(sum[:])
	if !force && h == a.lastHash {
		return false, nil
	}

	payload, err := json.Marshal(tasks)
	if err != nil {
		return false, err
	}
	evID := newEventID()
	ts := time.Now().UTC().Format(time.RFC3339Nano)
	if _, err := a.db.Exec(
		`INSERT INTO sync_outbox(event_id, kind, payload_json, created_at) VALUES(?, 'task_snapshot', ?, ?)`,
		evID, string(payload), ts,
	); err != nil {
		return false, err
	}
	a.lastHash = h
	return true, nil
}

func (a *cloudSyncAgent) pendingOutbox(limit int) ([]syncOutboxEvent, error) {
	rows, err := a.db.Query(
		`SELECT seq, event_id, kind, payload_json FROM sync_outbox WHERE sent_at IS NULL ORDER BY seq ASC LIMIT ?`,
		limit,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var events []syncOutboxEvent
	for rows.Next() {
		var ev syncOutboxEvent
		var payloadJSON string
		if err := rows.Scan(&ev.Seq, &ev.EventID, &ev.Kind, &payloadJSON); err != nil {
			return nil, err
		}
		if ev.Kind == "task_snapshot" {
			_ = json.Unmarshal([]byte(payloadJSON), &ev.Tasks)
		}
		events = append(events, ev)
	}
	return events, nil
}

func (a *cloudSyncAgent) markSent(seqs []int64) error {
	if len(seqs) == 0 {
		return nil
	}
	ts := time.Now().UTC().Format(time.RFC3339Nano)
	tx, err := a.db.Begin()
	if err != nil {
		return err
	}
	stmt, err := tx.Prepare(`UPDATE sync_outbox SET sent_at = ? WHERE seq = ?`)
	if err != nil {
		_ = tx.Rollback()
		return err
	}
	defer stmt.Close()
	for _, s := range seqs {
		if _, err := stmt.Exec(ts, s); err != nil {
			_ = tx.Rollback()
			return err
		}
	}
	// Keep staging table lightweight by pruning old acknowledged rows beyond the last 100.
	_, _ = tx.Exec(`DELETE FROM sync_outbox WHERE sent_at IS NOT NULL AND seq NOT IN (SELECT seq FROM sync_outbox WHERE sent_at IS NOT NULL ORDER BY seq DESC LIMIT 100)`)
	return tx.Commit()
}

func (a *cloudSyncAgent) syncOnce(ctx context.Context, forceSnapshot bool) (syncPushResponse, error) {
	if _, err := a.stageIfChanged(ctx, forceSnapshot); err != nil {
		return syncPushResponse{}, err
	}

	events, err := a.pendingOutbox(50)
	if err != nil {
		return syncPushResponse{}, err
	}
	// Skip network round-trip if nothing pending and recent heartbeat already sent.
	if len(events) == 0 && !forceSnapshot && time.Since(a.lastPushAt) < 25*time.Second {
		return syncPushResponse{OK: true}, nil
	}

	snap, _ := a.store.Snapshot()
	var reported int
	if err := a.db.QueryRow(`SELECT coalesce(applied, ?) FROM dispatch_limit WHERE id=1`, a.maxParallel).Scan(&reported); err != nil {
		return syncPushResponse{}, err
	}
	host, _ := os.Hostname()
	reqBody := syncPushRequest{
		Device: syncDeviceMeta{
			Hostname:     host,
			OS:           runtime.GOOS,
			Arch:         runtime.GOARCH,
			Paused:       snap.Daemon.Paused,
			MaxParallel:  reported,
			OrgName:      a.orgName,
			RepoFullName: a.repoFullName,
			RepoNumID:    a.repoNumID,
		},
		Events: events,
	}

	raw, err := json.Marshal(reqBody)
	if err != nil {
		return syncPushResponse{}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, a.creds.Server+"/v1/sync/push", bytes.NewReader(raw))
	if err != nil {
		return syncPushResponse{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+a.creds.DeviceToken)

	resp, err := a.httpClient.Do(req)
	if err != nil {
		return syncPushResponse{}, err
	}
	defer resp.Body.Close()

	respBytes, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return syncPushResponse{}, errDeviceRevoked
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return syncPushResponse{}, fmt.Errorf("sync push HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(respBytes)))
	}

	var parsed syncPushResponse
	if err := json.Unmarshal(respBytes, &parsed); err != nil {
		return syncPushResponse{}, fmt.Errorf("invalid sync push response: %w", err)
	}

	if limit := parsed.DesiredMaxParallel; limit != nil {
		if *limit < 1 || parsed.DeviceID != a.creds.DeviceID {
			return parsed, errors.New("invalid device limit response")
		}
		if _, err := a.db.Exec(`UPDATE dispatch_limit SET desired=? WHERE id=1 AND device_id=? AND desired IS NOT ?`, *limit, parsed.DeviceID, *limit); err != nil {
			return parsed, err
		}
	}

	seqs := make([]int64, 0, len(events))
	for _, ev := range events {
		seqs = append(seqs, ev.Seq)
	}
	if err := a.markSent(seqs); err != nil {
		return parsed, err
	}
	a.lastPushAt = time.Now()

	// Execute any cloud->device commands returned in the sync response.
	mutated := false
	for _, cmd := range parsed.Commands {
		result, cmdErr := a.applyCommand(cmd)
		status := "acked"
		if cmdErr != nil {
			status = "failed"
			result = map[string]any{"error": cmdErr.Error()}
		} else {
			mutated = true
		}
		_ = a.ackCommand(ctx, cmd.ID, status, result)
	}

	// If a command mutated local state, stage & flush immediately so Web UI sees updated state fast.
	if mutated {
		_, _ = a.stageIfChanged(ctx, true)
	}

	return parsed, nil
}

func (a *cloudSyncAgent) applyCommand(cmd cloudDeviceCommand) (map[string]any, error) {
	switch cmd.Command {
	case "pause":
		paused := true
		if v, ok := cmd.Payload["paused"].(bool); ok {
			paused = v
		}
		if err := a.store.SetPaused(paused); err != nil {
			return nil, err
		}
		return map[string]any{"paused": paused}, nil
	case "resume":
		if err := a.store.SetPaused(false); err != nil {
			return nil, err
		}
		return map[string]any{"paused": false}, nil
	case "gui_confirm":
		id := jsonInt(cmd.Payload["task_id"])
		if id <= 0 {
			return nil, errors.New("missing task_id")
		}
		confirmed, err := a.store.ToggleGUIConfirm(id)
		if err != nil {
			return nil, err
		}
		return map[string]any{"task_id": id, "guiConfirmed": confirmed}, nil
	case "resolve":
		id := jsonInt(cmd.Payload["task_id"])
		action, _ := cmd.Payload["action"].(string)
		if id <= 0 || (action != "rebind" && action != "stop") {
			return nil, errors.New("invalid resolve payload")
		}
		if err := a.store.ResolveUncertain(id, action); err != nil {
			return nil, err
		}
		return map[string]any{"task_id": id, "action": action}, nil
	case "dispatch":
		projID, _ := cmd.Payload["project_id"].(string)
		repoID, _ := cmd.Payload["repo_id"].(string)
		title, _ := cmd.Payload["title"].(string)
		level, _ := cmd.Payload["level"].(string)
		created, err := a.store.DispatchTask(projID, repoID, title, level)
		if err != nil {
			return nil, err
		}
		return map[string]any{"task_id": created.ID}, nil
	default:
		return nil, fmt.Errorf("unknown command %q", cmd.Command)
	}
}

func (a *cloudSyncAgent) ackCommand(ctx context.Context, cmdID, status string, result map[string]any) error {
	raw, _ := json.Marshal(map[string]any{"status": status, "result": result})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, a.creds.Server+"/v1/sync/commands/"+url.PathEscape(cmdID)+"/ack", bytes.NewReader(raw))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+a.creds.DeviceToken)
	resp, err := a.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, resp.Body)
	return nil
}

func jsonInt(v any) int {
	switch x := v.(type) {
	case float64:
		return int(x)
	case int:
		return x
	case string:
		n, _ := strconv.Atoi(x)
		return n
	default:
		return 0
	}
}

func runSyncLoop(devicePath, statePath, reportPath, configPath string, maxParallel int, interval time.Duration, once bool) error {
	if devicePath == "" {
		return errors.New("sync mode requires -device path")
	}
	if statePath == "" {
		return errors.New("sync mode requires -state path")
	}
	rawCreds, err := os.ReadFile(devicePath)
	if err != nil {
		return fmt.Errorf("cannot read device credentials %s: %w", devicePath, err)
	}
	var creds DeviceCredentials
	if err := json.Unmarshal(rawCreds, &creds); err != nil {
		return fmt.Errorf("invalid device.json: %w", err)
	}

	var cfg Config
	if configPath != "" {
		if rawCfg, err := os.ReadFile(configPath); err == nil {
			_ = json.Unmarshal(rawCfg, &cfg)
		}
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

	org := UIOrg{ID: "org-default", Name: "DevLoop Org", Slug: "devloop", OwnerEmail: "operator@example.org"}
	var seedProjects []UIProject
	if cfg.Name != "" && strings.Contains(cfg.Name, "/") {
		parts := strings.SplitN(cfg.Name, "/", 2)
		org.Name = parts[0]
		org.Slug = strings.ToLower(parts[0])
		seedProjects = []UIProject{{
			ID:          "proj-primary",
			Name:        parts[0] + " Workspace",
			Description: "Local devloopd staging workspace",
			Repos: []UIRepo{{
				ID:            "repo-" + strconv.FormatInt(cfg.Repository, 10),
				Name:          parts[1],
				FullName:      cfg.Name,
				RepoNumID:     cfg.Repository,
				DefaultBranch: "main",
			}},
		}}
	}

	store, err := NewSQLiteWorkspaceStore(db, reportPath, org, seedProjects)
	if err != nil {
		return err
	}

	store.lodyWorkspaceID = cfg.Workspace
	store.lodyWorkspaceSlug = lodyWorkspaceSlug(cfg)
	agent, err := newCloudSyncAgent(creds, db, store, cfg, maxParallel, nil)
	if err != nil {
		return err
	}
	if cfg.Name != "" {
		if enr, err := newIssueEnricher(db, cfg.Name, nil); err == nil {
			agent.enricher = enr
		}
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if once {
		res, err := agent.syncOnce(ctx, true)
		if err != nil {
			return err
		}
		fmt.Fprintf(os.Stderr, "sync once ok (device=%s accepted=%d deduplicated=%d cursor=%d)\n",
			creds.DeviceID, res.Accepted, res.Deduplicated, res.SyncCursor)
		return nil
	}

	if interval <= 0 {
		interval = 3 * time.Second
	}
	fmt.Fprintf(os.Stderr, "devloopd sync started (device=%s server=%s interval=%s)\n",
		creds.DeviceID, creds.Server, interval)

	backoff := time.Duration(0)
	first := true
	for {
		res, err := agent.syncOnce(ctx, first)
		if err == nil {
			if first || res.Accepted > 0 {
				fmt.Fprintf(os.Stderr, "synced to cloud (device=%s accepted=%d cursor=%d commands=%d)\n",
					creds.DeviceID, res.Accepted, res.SyncCursor, len(res.Commands))
			}
			first = false
			backoff = 0
		} else if errors.Is(err, errDeviceRevoked) {
			return err
		} else {
			if backoff == 0 {
				backoff = 2 * time.Second
			} else if backoff < 30*time.Second {
				backoff *= 2
				if backoff > 30*time.Second {
					backoff = 30 * time.Second
				}
			}
			fmt.Fprintf(os.Stderr, "offline/sync retry in %s (%v)\n", backoff, err)
		}

		wait := interval
		if backoff > wait {
			wait = backoff
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(wait):
		}
	}
}
