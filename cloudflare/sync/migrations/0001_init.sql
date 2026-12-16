-- DevLoop Cloud-First Multi-Device D1 Schema (0001_init.sql)

CREATE TABLE IF NOT EXISTS devices (
  id TEXT PRIMARY KEY,
  org_id TEXT NOT NULL DEFAULT 'org-default',
  name TEXT NOT NULL,
  hostname TEXT NOT NULL DEFAULT '',
  os TEXT NOT NULL DEFAULT '',
  arch TEXT NOT NULL DEFAULT '',
  token_hash TEXT NOT NULL UNIQUE,
  status TEXT NOT NULL DEFAULT 'online',
  paused INTEGER NOT NULL DEFAULT 0,
  max_parallel INTEGER NOT NULL DEFAULT 4,
  last_seen_at TEXT NOT NULL,
  sync_cursor INTEGER NOT NULL DEFAULT 0,
  created_at TEXT NOT NULL,
  revoked_at TEXT
);

CREATE TABLE IF NOT EXISTS device_enrollments (
  id TEXT PRIMARY KEY,
  org_id TEXT NOT NULL DEFAULT 'org-default',
  token_hash TEXT NOT NULL UNIQUE,
  label TEXT NOT NULL DEFAULT '',
  created_by TEXT NOT NULL,
  expires_at TEXT NOT NULL,
  used_at TEXT,
  device_id TEXT,
  created_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS projects (
  id TEXT PRIMARY KEY,
  org_id TEXT NOT NULL DEFAULT 'org-default',
  name TEXT NOT NULL,
  description TEXT NOT NULL DEFAULT '',
  created_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS repos (
  id TEXT PRIMARY KEY,
  project_id TEXT NOT NULL,
  name TEXT NOT NULL,
  full_name TEXT NOT NULL,
  repo_num_id INTEGER NOT NULL DEFAULT 0,
  default_branch TEXT NOT NULL DEFAULT 'main',
  created_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS tasks (
  task_key TEXT PRIMARY KEY,
  device_id TEXT NOT NULL,
  issue_id INTEGER NOT NULL,
  project_id TEXT NOT NULL,
  repo_id TEXT NOT NULL,
  level TEXT NOT NULL DEFAULT 'L2',
  task_group TEXT NOT NULL DEFAULT 'queued',
  phase TEXT NOT NULL DEFAULT '',
  title TEXT NOT NULL,
  subtitle TEXT NOT NULL DEFAULT '',
  session TEXT NOT NULL DEFAULT '—',
  pr TEXT NOT NULL DEFAULT '—',
  execution_key TEXT NOT NULL DEFAULT '',
  delivery_guid TEXT NOT NULL DEFAULT '',
  revisions INTEGER NOT NULL DEFAULT 0,
  tokens INTEGER,
  elapsed TEXT NOT NULL DEFAULT '—',
  gui_confirmed INTEGER NOT NULL DEFAULT 0,
  gate1_approved INTEGER NOT NULL DEFAULT 0,
  rev_history_json TEXT NOT NULL DEFAULT '[]',
  updated_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS sync_events (
  device_id TEXT NOT NULL,
  event_id TEXT NOT NULL,
  seq INTEGER NOT NULL,
  received_at TEXT NOT NULL,
  PRIMARY KEY (device_id, event_id)
);

CREATE TABLE IF NOT EXISTS device_commands (
  id TEXT PRIMARY KEY,
  device_id TEXT NOT NULL,
  command TEXT NOT NULL,
  payload_json TEXT NOT NULL DEFAULT '{}',
  status TEXT NOT NULL DEFAULT 'pending',
  result_json TEXT,
  created_by TEXT NOT NULL,
  created_at TEXT NOT NULL,
  acked_at TEXT
);

CREATE INDEX IF NOT EXISTS idx_tasks_device ON tasks(device_id);
CREATE INDEX IF NOT EXISTS idx_tasks_project ON tasks(project_id);
CREATE INDEX IF NOT EXISTS idx_repos_project ON repos(project_id);
CREATE INDEX IF NOT EXISTS idx_commands_device_status ON device_commands(device_id, status);
CREATE INDEX IF NOT EXISTS idx_enrollments_expires ON device_enrollments(expires_at);
