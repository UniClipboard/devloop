import assert from "node:assert/strict";
import fs from "node:fs";
import path from "node:path";
import { DatabaseSync } from "node:sqlite";
import { createSyncHandler, sha256Hex } from "../src/worker.js";

function createLocalD1(schemaPath) {
  const sqlite = new DatabaseSync(":memory:");
  sqlite.exec(fs.readFileSync(schemaPath, "utf8"));
  sqlite.exec(fs.readFileSync(path.join(path.dirname(schemaPath), "0002_lody_workspace.sql"), "utf8"));
  sqlite.exec(fs.readFileSync(path.join(path.dirname(schemaPath), "0003_device_limit.sql"), "utf8"));
  sqlite.exec(fs.readFileSync(path.join(path.dirname(schemaPath), "0004_lody_workspace_slug.sql"), "utf8"));
  sqlite.exec(fs.readFileSync(path.join(path.dirname(schemaPath), "0005_task_progress.sql"), "utf8"));

  return {
    sqlite,
    prepare(sql) {
      return {
        _params: [],
        bind(...params) {
          this._params = params;
          return this;
        },
        async first() {
          const stmt = sqlite.prepare(sql);
          return stmt.get(...this._params) ?? null;
        },
        async all() {
          const stmt = sqlite.prepare(sql);
          return { results: stmt.all(...this._params) };
        },
        async run() {
          const stmt = sqlite.prepare(sql);
          const info = stmt.run(...this._params);
          return { meta: { changes: Number(info.changes ?? 0) } };
        },
      };
    },
  };
}

const schemaPath = path.resolve(import.meta.dirname, "../migrations/0001_init.sql");
const db = createLocalD1(schemaPath);

let currentMs = Date.parse("2026-12-16T06:00:00.000Z");
const handler = createSyncHandler({ nowFn: () => currentMs });
const env = { DB: db };

// 1. Health endpoint
{
  const res = await handler(new Request("https://sync.example.org/v1/health"), env);
  assert.equal(res.status, 200);
  const body = await res.json();
  assert.equal(body.ok, true);
  assert.equal(body.hasDB, true);
}

// 2. Seed one-time enrollment token & test enrollment + single-use replay + expiry
const enrollToken = "dlv_enr_synthetic_token_001";
const enrollHash = await sha256Hex(enrollToken);
await db
  .prepare(
    `INSERT INTO device_enrollments(id, org_id, token_hash, label, created_by, expires_at, created_at)
     VALUES('enr_1', 'org-acme', ?, 'Office MacBook', 'operator@example.org', ?, ?)`,
  )
  .bind(enrollHash, "2026-12-16T06:15:00.000Z", "2026-12-16T06:00:00.000Z")
  .run();

const enrollRes = await handler(
  new Request("https://sync.example.org/v1/devices/enroll", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({
      token: enrollToken,
      hostname: "macbook-pro.local",
      os: "darwin",
      arch: "arm64",
      max_parallel: 4,
    }),
  }),
  env,
);
assert.equal(enrollRes.status, 201);
const enrolled = await enrollRes.json();
assert.equal(enrolled.ok, true);
assert.ok(enrolled.device_id.startsWith("dev_"));
assert.ok(enrolled.device_token.startsWith("dlv_dev_"));
assert.equal(enrolled.name, "Office MacBook");

// Reusing the same enrollment token MUST fail with 401
const replayRes = await handler(
  new Request("https://sync.example.org/v1/devices/enroll", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ token: enrollToken }),
  }),
  env,
);
assert.equal(replayRes.status, 401);

// Expired token MUST fail with 401
const expToken = "dlv_enr_expired_token";
await db
  .prepare(
    `INSERT INTO device_enrollments(id, org_id, token_hash, label, created_by, expires_at, created_at)
     VALUES('enr_exp', 'org-acme', ?, 'Old', 'operator@example.org', ?, ?)`,
  )
  .bind(await sha256Hex(expToken), "2026-12-16T05:59:00.000Z", "2026-12-16T05:44:00.000Z")
  .run();
const expRes = await handler(
  new Request("https://sync.example.org/v1/devices/enroll", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ token: expToken }),
  }),
  env,
);
assert.equal(expRes.status, 401);

// 3. Push snapshot + idempotent duplicate event deduplication
const pushPayload = {
  device: {
    hostname: "macbook-pro.local",
    os: "darwin",
    arch: "arm64",
    paused: false,
    max_parallel: 4,
    org_name: "ExampleOrg",
    repo_full_name: "example-org/demo",
    repo_num_id: 202,
  },
  events: [
    {
      event_id: "evt-001",
      seq: 1,
      kind: "task_snapshot",
      tasks: [
        {
          id: 42,
          level: "L2",
          group: "running",
          phase: "bound",
          title: "Issue #42 · Sync engine",
          subtitle: "running",
          session: "lody-sess-42",
          revisions: 2,
          tokens: 64000,
          elapsed: "4m",
          progress: {
            phase: "in-progress",
            blockers: ["external"],
            missingChannels: ["copr-stable"],
            actions: ["unblock"],
            liveSession: { id: "lody-sess-42", state: "idle", branch: "intake-42" },
          },
        },
        {
          id: 43,
          level: "L3",
          group: "queued",
          phase: "pending",
          title: "Issue #43 · Offline queue",
          revisions: 0,
          tokens: null,
        },
      ],
    },
  ],
};

const authHeaders = {
  "Content-Type": "application/json",
  Authorization: `Bearer ${enrolled.device_token}`,
};

const push1 = await handler(
  new Request("https://sync.example.org/v1/sync/push", {
    method: "POST",
    headers: authHeaders,
    body: JSON.stringify(pushPayload),
  }),
  env,
);
assert.equal(push1.status, 200);
const p1 = await push1.json();
assert.equal(p1.accepted, 1);
assert.equal(p1.deduplicated, 0);
assert.equal(p1.sync_cursor, 1);

// Re-sending the exact same event_id (simulating network drop after server commit) deduplicates cleanly
const push2 = await handler(
  new Request("https://sync.example.org/v1/sync/push", {
    method: "POST",
    headers: authHeaders,
    body: JSON.stringify(pushPayload),
  }),
  env,
);
const p2 = await push2.json();
assert.equal(p2.accepted, 0);
assert.equal(p2.deduplicated, 1);

// Verify structured progress persisted and unknown tokens stayed NULL in D1
const task42 = await db
  .prepare(`SELECT phase, progress_json FROM tasks WHERE task_key = ?`)
  .bind(`${enrolled.device_id}:42`)
  .first();
assert.equal(task42.phase, "bound");
const prog42 = JSON.parse(task42.progress_json);
assert.deepEqual(prog42.blockers, ["external"]);
assert.equal(prog42.liveSession.branch, "intake-42");

const task43 = await db
  .prepare(`SELECT tokens, task_group, progress_json FROM tasks WHERE task_key = ?`)
  .bind(`${enrolled.device_id}:43`)
  .first();
assert.equal(task43.tokens, null);
assert.equal(task43.task_group, "queued");
assert.equal(task43.progress_json, null);

// 4. Cloud -> Device offline command queue + delivery + ack
await db
  .prepare(
    `INSERT INTO device_commands(id, device_id, command, payload_json, status, created_by, created_at)
     VALUES('cmd_1', ?, 'pause', '{"paused":true}', 'pending', 'operator@example.org', ?)`,
  )
  .bind(enrolled.device_id, "2026-12-16T06:01:00.000Z")
  .run();

const cmdRes = await handler(
  new Request("https://sync.example.org/v1/sync/commands", {
    headers: { Authorization: `Bearer ${enrolled.device_token}` },
  }),
  env,
);
assert.equal(cmdRes.status, 200);
const cmdBody = await cmdRes.json();
assert.equal(cmdBody.commands.length, 1);
assert.equal(cmdBody.commands[0].command, "pause");

const ackRes = await handler(
  new Request("https://sync.example.org/v1/sync/commands/cmd_1/ack", {
    method: "POST",
    headers: authHeaders,
    body: JSON.stringify({ status: "acked", result: { paused: true } }),
  }),
  env,
);
assert.equal(ackRes.status, 200);

const afterAck = await handler(
  new Request("https://sync.example.org/v1/sync/commands", {
    headers: { Authorization: `Bearer ${enrolled.device_token}` },
  }),
  env,
);
assert.equal((await afterAck.json()).commands.length, 0);

// 5. Revoked device token is immediately rejected with 401
await db
  .prepare(`UPDATE devices SET revoked_at = ? WHERE id = ?`)
  .bind("2026-12-16T06:02:00.000Z", enrolled.device_id)
  .run();

const revokedRes = await handler(
  new Request("https://sync.example.org/v1/sync/commands", {
    headers: { Authorization: `Bearer ${enrolled.device_token}` },
  }),
  env,
);
assert.equal(revokedRes.status, 401);

console.log("CLOUD SYNC WORKER TESTS PASSED (5/5)");
