// DevLoop Cloud Sync Worker + SyncHub Durable Object
// Handles machine enrollment, idempotent offline/realtime task sync, and cloud->device commands.

function json(body, status = 200) {
  return new Response(JSON.stringify(body), {
    status,
    headers: {
      "Content-Type": "application/json; charset=utf-8",
      "Cache-Control": "no-store",
    },
  });
}

export async function sha256Hex(input) {
  const bytes = new TextEncoder().encode(String(input));
  const digest = await crypto.subtle.digest("SHA-256", bytes);
  return Array.from(new Uint8Array(digest))
    .map((b) => b.toString(16).padStart(2, "0"))
    .join("");
}

function randomHex(byteLen) {
  const arr = new Uint8Array(byteLen);
  crypto.getRandomValues(arr);
  return Array.from(arr)
    .map((b) => b.toString(16).padStart(2, "0"))
    .join("");
}

function parseBearer(request) {
  const auth = request.headers.get("Authorization") || "";
  if (!auth.toLowerCase().startsWith("bearer ")) return "";
  return auth.slice(7).trim();
}

function nowISO(nowFn) {
  return new Date(nowFn ? nowFn() : Date.now()).toISOString();
}

async function authenticateDevice(db, request) {
  const token = parseBearer(request);
  if (!token) return null;
  const hash = await sha256Hex(token);
  const row = await db
    .prepare(
      `SELECT id, org_id, name, hostname, os, arch, status, paused, max_parallel, desired_max_parallel, last_seen_at, sync_cursor
       FROM devices
       WHERE token_hash = ? AND revoked_at IS NULL`,
    )
    .bind(hash)
    .first();
  return row || null;
}

async function ensureProjectAndRepo(db, orgId, deviceMeta, timestamp) {
  const fullName = (deviceMeta?.repo_full_name || "").trim();
  const repoNumId = Number(deviceMeta?.repo_num_id) || 0;
  const orgName = (deviceMeta?.org_name || "").trim();

  let projectId = "proj-primary";
  let repoId = repoNumId > 0 ? `repo-${repoNumId}` : "repo-default";

  if (fullName && fullName.includes("/")) {
    const [owner, repoShort] = fullName.split("/", 2);
    const projName = `${orgName || owner} Workspace`;
    await db
      .prepare(
        `INSERT OR IGNORE INTO projects(id, org_id, name, description, created_at)
         VALUES(?, ?, ?, ?, ?)`,
      )
      .bind(projectId, orgId, projName, "Auto-registered from enrolled DevLoop device", timestamp)
      .run();

    const existingRepo = await db
      .prepare(`SELECT id, project_id FROM repos WHERE full_name = ? LIMIT 1`)
      .bind(fullName)
      .first();
    if (existingRepo) {
      projectId = existingRepo.project_id;
      repoId = existingRepo.id;
    } else {
      await db
        .prepare(
          `INSERT OR IGNORE INTO repos(id, project_id, name, full_name, repo_num_id, default_branch, created_at)
           VALUES(?, ?, ?, ?, ?, 'main', ?)`,
        )
        .bind(repoId, projectId, repoShort, fullName, repoNumId, timestamp)
        .run();
    }
    return { projectId, repoId };
  }

  const existingProj = await db.prepare(`SELECT id FROM projects ORDER BY created_at ASC LIMIT 1`).first();
  if (existingProj) {
    projectId = existingProj.id;
    const existingRepo = await db
      .prepare(`SELECT id FROM repos WHERE project_id = ? ORDER BY created_at ASC LIMIT 1`)
      .bind(projectId)
      .first();
    if (existingRepo) {
      repoId = existingRepo.id;
      return { projectId, repoId };
    }
  } else {
    await db
      .prepare(
        `INSERT OR IGNORE INTO projects(id, org_id, name, description, created_at)
         VALUES(?, ?, ?, ?, ?)`,
      )
      .bind(projectId, orgId, "Default Workspace", "DevLoop cloud workspace", timestamp)
      .run();
  }
  await db
    .prepare(
      `INSERT OR IGNORE INTO repos(id, project_id, name, full_name, repo_num_id, default_branch, created_at)
       VALUES(?, ?, ?, ?, ?, 'main', ?)`,
    )
    .bind(repoId, projectId, "default", "local-org/default", repoNumId, timestamp)
    .run();
  return { projectId, repoId };
}

async function upsertTask(db, deviceId, task, defaultProjId, defaultRepoId, timestamp) {
  const issueId = Number(task?.id ?? task?.issue_id);
  if (!Number.isFinite(issueId) || issueId <= 0) return;

  const taskKey = `${deviceId}:${issueId}`;
  const projectId = task.projectId || task.project_id || defaultProjId;
  const repoId = task.repoId || task.repo_id || defaultRepoId;
  const level = ["L1", "L2", "L3"].includes(task.level) ? task.level : "L2";
  const group = ["running", "attention", "completed", "queued"].includes(task.group || task.task_group)
    ? task.group || task.task_group
    : "queued";
  const phase = String(task.phase || "");
  const title = String(task.title || `Issue #${issueId}`);
  const subtitle = String(task.subtitle || "");
  const session = String(task.session || "—");
  const pr = String(task.pr || "—");
  const executionKey = String(task.executionKey || task.execution_key || "");
  const deliveryGuid = String(task.deliveryGuid || task.delivery_guid || "");
  const revisions = Math.max(0, Number(task.revisions) || 0);
  const tokens = task.tokens === null || task.tokens === undefined ? null : Math.max(0, Number(task.tokens) || 0);
  const elapsed = String(task.elapsed || "—");
  const gate1Approved = task.gate1Approved || task.gate1_approved ? 1 : 0;
  const revHistoryJson = JSON.stringify(Array.isArray(task.revHistory) ? task.revHistory : []);
  const progressJson =
    task.progress && typeof task.progress === "object" ? JSON.stringify(task.progress) : null;

  await db
    .prepare(
      `INSERT INTO tasks(
         task_key, device_id, issue_id, project_id, repo_id,
         level, task_group, phase, title, subtitle, session, lody_workspace_id, lody_workspace_slug, pr,
         execution_key, delivery_guid, revisions, tokens, elapsed,
         gate1_approved, rev_history_json, progress_json, updated_at
       ) VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
       ON CONFLICT(task_key) DO UPDATE SET
         project_id = excluded.project_id,
         repo_id = excluded.repo_id,
         level = excluded.level,
         task_group = excluded.task_group,
         phase = excluded.phase,
         title = excluded.title,
         subtitle = excluded.subtitle,
         session = excluded.session,
         lody_workspace_id = excluded.lody_workspace_id,
         lody_workspace_slug = excluded.lody_workspace_slug,
         pr = excluded.pr,
         execution_key = excluded.execution_key,
         delivery_guid = excluded.delivery_guid,
         revisions = excluded.revisions,
         tokens = excluded.tokens,
         elapsed = excluded.elapsed,
         gate1_approved = MAX(tasks.gate1_approved, excluded.gate1_approved),
         rev_history_json = excluded.rev_history_json,
         progress_json = excluded.progress_json,
         updated_at = excluded.updated_at`,
    )
    .bind(
      taskKey,
      deviceId,
      issueId,
      projectId,
      repoId,
      level,
      group,
      phase,
      title,
      subtitle,
      session,
      task.lodyWorkspaceId || null,
      task.lodyWorkspaceSlug || null,
      pr,
      executionKey,
      deliveryGuid,
      revisions,
      tokens,
      elapsed,
      gate1Approved,
      revHistoryJson,
      progressJson,
      timestamp,
    )
    .run();
}

async function notifyHub(env, orgId, payload) {
  if (!env.SYNC_HUB) return;
  try {
    const id = env.SYNC_HUB.idFromName(orgId || "org-default");
    const stub = env.SYNC_HUB.get(id);
    await stub.fetch("https://sync-hub/broadcast", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(payload),
    });
  } catch {
    // Non-fatal: D1 remains source of truth and clients reconcile on next poll/heartbeat.
  }
}

export function createSyncHandler(options = {}) {
  const nowFn = options.nowFn || (() => Date.now());

  return async function handle(request, env) {
    const url = new URL(request.url);
    const path = url.pathname.replace(/\/+$/, "");
    const method = request.method.toUpperCase();

    if (path === "/v1/health" && method === "GET") {
      return json({ ok: true, service: "devloop-sync", hasDB: Boolean(env.DB), hasHub: Boolean(env.SYNC_HUB) });
    }

    if (!env.DB) {
      return json({ error: "D1 database binding DB is not configured" }, 500);
    }

    // 1. Device Enrollment (one-time token exchange)
    if (path === "/v1/devices/enroll" && method === "POST") {
      const body = await request.json().catch(() => null);
      if (!body || typeof body.token !== "string" || !body.token.trim()) {
        return json({ error: "missing enrollment token" }, 400);
      }

      const tokenHash = await sha256Hex(body.token.trim());
      const ts = nowISO(nowFn);
      const enrollment = await env.DB.prepare(
        `SELECT id, org_id, label, expires_at, used_at
         FROM device_enrollments
         WHERE token_hash = ?`,
      )
        .bind(tokenHash)
        .first();

      if (!enrollment) {
        return json({ error: "invalid enrollment token" }, 401);
      }
      if (enrollment.used_at) {
        return json({ error: "enrollment token already used" }, 401);
      }
      if (Date.parse(enrollment.expires_at) <= nowFn()) {
        return json({ error: "enrollment token expired" }, 401);
      }

      const deviceId = `dev_${randomHex(8)}`;
      const deviceToken = `dlv_dev_${randomHex(24)}`;
      const deviceTokenHash = await sha256Hex(deviceToken);
      const hostname = String(body.hostname || "").trim();
      const name = String(body.name || enrollment.label || hostname || deviceId).trim();
      const osName = String(body.os || "").trim();
      const arch = String(body.arch || "").trim();

      // Atomically claim the one-time token (prevents concurrent double-use race).
      const claim = await env.DB.prepare(
        `UPDATE device_enrollments
         SET used_at = ?, device_id = ?
         WHERE id = ? AND used_at IS NULL AND expires_at > ?`,
      )
        .bind(ts, deviceId, enrollment.id, ts)
        .run();

      const changed = claim?.meta?.changes ?? claim?.changes ?? 0;
      if (changed !== 1) {
        return json({ error: "enrollment token already consumed or expired" }, 401);
      }

      await env.DB.prepare(
        `INSERT INTO devices(id, org_id, name, hostname, os, arch, token_hash, status, paused, max_parallel, last_seen_at, sync_cursor, created_at)
         VALUES(?, ?, ?, ?, ?, ?, ?, 'online', 0, ?, ?, 0, ?)`,
      )
        .bind(
          deviceId,
          enrollment.org_id || "org-default",
          name,
          hostname,
          osName,
          arch,
          deviceTokenHash,
          Math.max(1, Number(body.max_parallel) || 4),
          ts,
          ts,
        )
        .run();

      await notifyHub(env, enrollment.org_id, {
        type: "device_enrolled",
        device_id: deviceId,
        name,
        ts,
      });

      return json(
        {
          ok: true,
          device_id: deviceId,
          device_token: deviceToken,
          org_id: enrollment.org_id || "org-default",
          name,
        },
        201,
      );
    }

    // Internal notify endpoint for Pages Functions when operator queues a command
    if (path === "/v1/internal/notify" && method === "POST") {
      const secret = (env.SYNC_INTERNAL_SECRET || "").trim();
      if (!secret || parseBearer(request) !== secret) {
        return json({ error: "unauthorized" }, 401);
      }
      const body = await request.json().catch(() => ({}));
      await notifyHub(env, body.org_id || "org-default", body);
      return json({ ok: true });
    }

    // All remaining /v1/sync/* routes require valid device Bearer token
    const device = await authenticateDevice(env.DB, request);
    if (!device) {
      return json({ error: "invalid or revoked device token" }, 401);
    }

    // 2. Real-time WebSocket stream via SyncHub Durable Object
    if (path === "/v1/sync/stream" && method === "GET") {
      if (!env.SYNC_HUB) {
        return json({ error: "realtime SyncHub not bound" }, 503);
      }
      const id = env.SYNC_HUB.idFromName(device.org_id || "org-default");
      const stub = env.SYNC_HUB.get(id);
      const forwardUrl = new URL(request.url);
      forwardUrl.pathname = "/ws";
      forwardUrl.searchParams.set("device_id", device.id);
      return stub.fetch(new Request(forwardUrl.toString(), request));
    }

    // 3. Batch idempotent push (offline outbox drain + realtime delta push)
    if (path === "/v1/sync/push" && method === "POST") {
      const body = await request.json().catch(() => null);
      if (!body || typeof body !== "object") {
        return json({ error: "invalid JSON body" }, 400);
      }
      const ts = nowISO(nowFn);
      const meta = body.device || {};
      const events = Array.isArray(body.events) ? body.events : [];

      const { projectId: defaultProjId, repoId: defaultRepoId } = await ensureProjectAndRepo(
        env.DB,
        device.org_id || "org-default",
        meta,
        ts,
      );

      let maxSeq = Number(device.sync_cursor) || 0;
      let accepted = 0;
      let deduplicated = 0;

      for (const ev of events) {
        if (!ev || typeof ev.event_id !== "string" || !ev.event_id.trim()) continue;
        const seq = Math.max(0, Number(ev.seq) || 0);
        const ins = await env.DB.prepare(
          `INSERT OR IGNORE INTO sync_events(device_id, event_id, seq, received_at)
           VALUES(?, ?, ?, ?)`,
        )
          .bind(device.id, ev.event_id.trim(), seq, ts)
          .run();

        const inserted = ins?.meta?.changes ?? ins?.changes ?? 0;
        if (inserted === 0) {
          deduplicated++;
          continue;
        }
        accepted++;
        if (seq > maxSeq) maxSeq = seq;

        if (ev.kind === "task_snapshot" && Array.isArray(ev.tasks)) {
          for (const t of ev.tasks) {
            await upsertTask(env.DB, device.id, t, defaultProjId, defaultRepoId, ts);
          }
        } else if (ev.kind === "task_upsert" && ev.task) {
          await upsertTask(env.DB, device.id, ev.task, defaultProjId, defaultRepoId, ts);
        }
      }

      const paused = meta.paused === undefined ? device.paused : meta.paused ? 1 : 0;
      const maxParallel = Math.max(1, Number(meta.max_parallel) || Number(device.max_parallel) || 4);
      const hostname = String(meta.hostname || device.hostname || "");
      const osName = String(meta.os || device.os || "");
      const arch = String(meta.arch || device.arch || "");

      await env.DB.prepare(
        `UPDATE devices
         SET status = 'online',
             last_seen_at = ?,
             paused = ?,
             max_parallel = ?,
             hostname = ?,
             os = ?,
             arch = ?,
             sync_cursor = ?
         WHERE id = ?`,
      )
        .bind(ts, paused, maxParallel, hostname, osName, arch, maxSeq, device.id)
        .run();

      const pendingRows = await env.DB.prepare(
        `SELECT id, command, payload_json, created_at
         FROM device_commands
         WHERE device_id = ? AND status = 'pending'
         ORDER BY created_at ASC
         LIMIT 20`,
      )
        .bind(device.id)
        .all();

      const commands = (pendingRows?.results || []).map((r) => ({
        id: r.id,
        command: r.command,
        payload: safeJsonParse(r.payload_json, {}),
        created_at: r.created_at,
      }));

      if (accepted > 0) {
        await notifyHub(env, device.org_id, {
          type: "sync_updated",
          device_id: device.id,
          accepted,
          sync_cursor: maxSeq,
          ts,
        });
      }

      return json({
        ok: true,
        device_id: device.id,
        accepted,
        deduplicated,
        desired_max_parallel: device.desired_max_parallel,
        sync_cursor: maxSeq,
        commands,
        server_time: ts,
      });
    }

    // 4. Pull pending cloud->device commands
    if (path === "/v1/sync/commands" && method === "GET") {
      const ts = nowISO(nowFn);
      await env.DB.prepare(`UPDATE devices SET status = 'online', last_seen_at = ? WHERE id = ?`)
        .bind(ts, device.id)
        .run();
      const rows = await env.DB.prepare(
        `SELECT id, command, payload_json, created_at
         FROM device_commands
         WHERE device_id = ? AND status = 'pending'
         ORDER BY created_at ASC
         LIMIT 20`,
      )
        .bind(device.id)
        .all();
      return json({
        ok: true,
        commands: (rows?.results || []).map((r) => ({
          id: r.id,
          command: r.command,
          payload: safeJsonParse(r.payload_json, {}),
          created_at: r.created_at,
        })),
      });
    }

    // 5. Acknowledge executed cloud->device command
    const ackMatch = path.match(/^\/v1\/sync\/commands\/([^/]+)\/ack$/);
    if (ackMatch && method === "POST") {
      const cmdId = ackMatch[1];
      const body = await request.json().catch(() => ({}));
      const status = body.status === "failed" ? "failed" : "acked";
      const resultJson = JSON.stringify(body.result ?? {});
      const ts = nowISO(nowFn);
      const res = await env.DB.prepare(
        `UPDATE device_commands
         SET status = ?, result_json = ?, acked_at = ?
         WHERE id = ? AND device_id = ?`,
      )
        .bind(status, resultJson, ts, cmdId, device.id)
        .run();
      const changed = res?.meta?.changes ?? res?.changes ?? 0;
      if (changed === 0) {
        return json({ error: "command not found" }, 404);
      }
      return json({ ok: true, id: cmdId, status });
    }

    return json({ error: `not found: ${path}` }, 404);
  };
}

function safeJsonParse(raw, fallback) {
  try {
    return JSON.parse(raw);
  } catch {
    return fallback;
  }
}

// Durable Object managing live WebSocket connections per org/device.
export class SyncHub {
  constructor(state, env) {
    this.state = state;
    this.env = env;
  }

  async fetch(request) {
    const url = new URL(request.url);
    if (url.pathname === "/ws" && request.headers.get("Upgrade") === "websocket") {
      const deviceId = url.searchParams.get("device_id") || "unknown";
      const pair = new WebSocketPair();
      const [client, server] = Object.values(pair);
      this.state.acceptWebSocket(server, [deviceId]);
      server.send(JSON.stringify({ type: "connected", device_id: deviceId }));
      return new Response(null, { status: 101, webSocket: client });
    }

    if (url.pathname === "/broadcast" && request.method === "POST") {
      const msg = await request.text();
      let targetDevice = "";
      try {
        const parsed = JSON.parse(msg);
        if (parsed.target_device_id) targetDevice = String(parsed.target_device_id);
      } catch {
        // broadcast to all
      }
      const sockets = targetDevice
        ? this.state.getWebSockets(targetDevice)
        : this.state.getWebSockets();
      for (const ws of sockets) {
        try {
          ws.send(msg);
        } catch {
          // ignore closed socket
        }
      }
      return json({ ok: true, delivered: sockets.length });
    }

    return json({ error: "not found" }, 404);
  }

  async webSocketMessage(ws, message) {
    if (message === "ping") {
      ws.send("pong");
      return;
    }
    try {
      const data = JSON.parse(String(message));
      if (data.type === "ping") {
        ws.send(JSON.stringify({ type: "pong", ts: new Date().toISOString() }));
      }
    } catch {
      // ignore malformed frames
    }
  }

  async webSocketClose(ws) {
    try {
      ws.close(1000, "closed");
    } catch {
      // ignore
    }
  }
}

const defaultHandler = createSyncHandler();

export default {
  fetch(request, env, ctx) {
    return defaultHandler(request, env, ctx);
  },
};
