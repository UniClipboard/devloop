import {
  CURRENT_ORG,
  INITIAL_TASKS,
  PROJECTS,
  type DevLoopTask,
  type OrgProfile,
  type ProjectItem,
  type RepoItem,
  type TaskLevel,
} from "../../../src/data/tasks";

export interface D1PreparedStatementLike {
  bind(...values: unknown[]): D1PreparedStatementLike;
  first<T = Record<string, unknown>>(): Promise<T | null>;
  all<T = Record<string, unknown>>(): Promise<{ results?: T[] }>;
  run(): Promise<{ meta?: { changes?: number }; changes?: number }>;
}

export interface D1DatabaseLike {
  prepare(query: string): D1PreparedStatementLike;
}

export interface PagesEnv {
  DB?: D1DatabaseLike;
  SYNC_SERVER_URL?: string;
  CF_ACCESS_TEAM_URL?: string;
  CF_ACCESS_AUD?: string;
  DEVLOOP_CF_TEAM_URL?: string;
  DEVLOOP_CF_AUD?: string;
  DEVLOOP_UI_ALLOWLIST?: string;
  DEVLOOP_API_ORIGIN?: string;
}

export interface PagesContext {
  request: Request;
  env: PagesEnv;
  params?: { path?: string | string[] };
}

interface DeviceItem {
  id: string;
  name: string;
  hostname: string;
  os: string;
  arch: string;
  status: "online" | "offline" | "revoked";
  paused: boolean;
  maxParallel: number;
  desiredMaxParallel?: number;
  lastSeenAt: string;
  taskCount: number;
}

interface WorkspaceSnapshot {
  source: string;
  org: OrgProfile;
  projects: ProjectItem[];
  tasks: DevLoopTask[];
  devices: DeviceItem[];
  daemon: {
    running: boolean;
    paused: boolean;
    idleTokens: number;
    activeSlot: number;
    maxSlot: number;
    syncedAt: string;
  };
}

interface JwkKey {
  kid?: string;
  kty: string;
  n?: string;
  e?: string;
  alg?: string;
  use?: string;
}

interface JwtHeader {
  alg?: string;
  kid?: string;
}

interface JwtClaims {
  aud?: string | string[];
  iss?: string;
  email?: string;
  exp?: number;
  nbf?: number;
  sub?: string;
}

type VerifyResult =
  | { ok: true; email: string }
  | {
      ok: false;
      reason: "cf_access_unconfigured" | "missing_cf_access_jwt" | "invalid_cf_access_jwt";
      message: string;
    };

function jsonResponse(body: unknown, status = 200): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: {
      "Content-Type": "application/json; charset=utf-8",
      "Cache-Control": "no-store",
    },
  });
}

function clone<T>(value: T): T {
  return JSON.parse(JSON.stringify(value));
}

function base64UrlToBytes(input: string): Uint8Array<ArrayBuffer> {
  const padded = input.replace(/-/g, "+").replace(/_/g, "/") + "=".repeat((4 - (input.length % 4)) % 4);
  const binary = atob(padded);
  const bytes = new Uint8Array(new ArrayBuffer(binary.length));
  for (let i = 0; i < binary.length; i++) {
    bytes[i] = binary.charCodeAt(i);
  }
  return bytes;
}

function decodeJwtPart<T>(segment: string): T {
  const bytes = base64UrlToBytes(segment);
  const text = new TextDecoder().decode(bytes);
  return JSON.parse(text) as T;
}

async function sha256Hex(input: string): Promise<string> {
  const bytes = new TextEncoder().encode(input);
  const digest = await crypto.subtle.digest("SHA-256", bytes);
  return Array.from(new Uint8Array(digest))
    .map((b) => b.toString(16).padStart(2, "0"))
    .join("");
}

function randomHex(byteLen: number): string {
  const arr = new Uint8Array(byteLen);
  crypto.getRandomValues(arr);
  return Array.from(arr)
    .map((b) => b.toString(16).padStart(2, "0"))
    .join("");
}

function extractCookie(cookieHeader: string | null, name: string): string {
  if (!cookieHeader) return "";
  for (const part of cookieHeader.split(";")) {
    const idx = part.indexOf("=");
    if (idx <= 0) continue;
    const key = part.slice(0, idx).trim();
    if (key === name) {
      return decodeURIComponent(part.slice(idx + 1).trim());
    }
  }
  return "";
}

function extractCfAccessJwt(request: Request): string {
  const headerToken = request.headers.get("Cf-Access-Jwt-Assertion")?.trim();
  if (headerToken) return headerToken;
  return extractCookie(request.headers.get("Cookie"), "CF_Authorization");
}

function parseAllowlist(raw?: string): Set<string> {
  const set = new Set<string>();
  if (!raw) return set;
  for (const item of raw.split(",")) {
    const cleaned = item.trim().toLowerCase();
    if (cleaned) set.add(cleaned);
  }
  return set;
}

function normalizeTeamUrl(env: PagesEnv): string {
  return (env.CF_ACCESS_TEAM_URL || env.DEVLOOP_CF_TEAM_URL || "").trim().replace(/\/+$/, "");
}

function normalizeAud(env: PagesEnv): string {
  return (env.CF_ACCESS_AUD || env.DEVLOOP_CF_AUD || "").trim();
}

function safeJsonParse<T>(raw: unknown, fallback: T): T {
  if (typeof raw !== "string") return fallback;
  try {
    return JSON.parse(raw) as T;
  } catch {
    return fallback;
  }
}

function decodePathSegment(segment: string): string | null {
  try {
    return decodeURIComponent(segment);
  } catch {
    return null;
  }
}

function isMissingColumnError(err: unknown, column: string): boolean {
  const needle = `no such column: ${column.toLowerCase()}`;
  const seen = new Set<unknown>();
  let cur: unknown = err;
  while (cur && !seen.has(cur)) {
    seen.add(cur);
    const msg = cur instanceof Error ? cur.message : typeof cur === "string" ? cur : "";
    if (msg.toLowerCase().includes(needle)) {
      return true;
    }
    cur =
      typeof cur === "object" && cur !== null && "cause" in cur
        ? (cur as { cause?: unknown }).cause
        : undefined;
  }
  return false;
}

function initialSnapshot(): WorkspaceSnapshot {
  return {
    source: "pages:fixture",
    org: clone(CURRENT_ORG),
    projects: clone(PROJECTS),
    tasks: clone(INITIAL_TASKS),
    devices: [],
    daemon: {
      running: true,
      paused: false,
      idleTokens: 0,
      activeSlot: 1,
      maxSlot: 1,
      syncedAt: new Date().toISOString(),
    },
  };
}

export function createApiHandler(options?: {
  fetchImpl?: typeof fetch;
  nowSec?: () => number;
}) {
  const fetchImpl = options?.fetchImpl ?? fetch;
  const nowSec = options?.nowSec ?? (() => Math.floor(Date.now() / 1000));

  const jwksCache = new Map<string, { fetchedAt: number; keys: Map<string, CryptoKey> }>();
  let snapshot = initialSnapshot();

  async function loadJwks(teamUrl: string, forceRefresh = false): Promise<Map<string, CryptoKey>> {
    const cached = jwksCache.get(teamUrl);
    const now = nowSec();
    if (!forceRefresh && cached && now - cached.fetchedAt < 300) {
      return cached.keys;
    }

    const res = await fetchImpl(`${teamUrl}/cdn-cgi/access/certs`, {
      headers: { Accept: "application/json" },
    });
    if (!res.ok) {
      throw new Error(`failed to fetch Cloudflare Access JWKS (HTTP ${res.status})`);
    }
    const data = (await res.json()) as { keys?: JwkKey[] };
    const map = new Map<string, CryptoKey>();
    for (const jwk of data.keys || []) {
      if (jwk.kty !== "RSA" || !jwk.n || !jwk.e) continue;
      const key = await crypto.subtle.importKey(
        "jwk",
        { kty: "RSA", n: jwk.n, e: jwk.e, alg: "RS256", ext: true },
        { name: "RSASSA-PKCS1-v1_5", hash: "SHA-256" },
        false,
        ["verify"],
      );
      map.set(jwk.kid || "", key);
    }
    jwksCache.set(teamUrl, { fetchedAt: now, keys: map });
    return map;
  }

  async function verifyCfAccess(request: Request, env: PagesEnv): Promise<VerifyResult> {
    const teamUrl = normalizeTeamUrl(env);
    const aud = normalizeAud(env);
    const rawJwt = extractCfAccessJwt(request);

    if (!teamUrl || !aud) {
      return {
        ok: false,
        reason: "cf_access_unconfigured",
        message: rawJwt
          ? "检测到 Cf-Access-Jwt-Assertion 令牌头，但 Cloudflare Pages 环境变量尚未配置 CF_ACCESS_TEAM_URL 与 CF_ACCESS_AUD，服务端按 fail-closed 策略拒绝放行。请在 Pages Settings → Environment variables 配置这两项并重新部署。"
          : "Cloudflare Pages 环境变量尚未配置 CF_ACCESS_TEAM_URL 与 CF_ACCESS_AUD。请先在 Cloudflare Zero Trust Access 为当前域名启用 One-Time PIN，并在 Pages 中配置上述环境变量。",
      };
    }

    if (!rawJwt) {
      return {
        ok: false,
        reason: "missing_cf_access_jwt",
        message:
          "未检测到 Cf-Access-Jwt-Assertion 令牌。请确认 Cloudflare Zero Trust Access 应用的域名与当前访问域名完全一致（例如自定义域名或 *.pages.dev），然后刷新页面触发 Cloudflare 邮箱 PIN 登录。",
      };
    }

    const parts = rawJwt.split(".");
    if (parts.length !== 3) {
      return {
        ok: false,
        reason: "invalid_cf_access_jwt",
        message: "Cloudflare Access JWT 格式无效。",
      };
    }

    let header: JwtHeader;
    let claims: JwtClaims;
    try {
      header = decodeJwtPart<JwtHeader>(parts[0]);
      claims = decodeJwtPart<JwtClaims>(parts[1]);
    } catch {
      return {
        ok: false,
        reason: "invalid_cf_access_jwt",
        message: "无法解析 Cloudflare Access JWT 载荷。",
      };
    }

    if (header.alg !== "RS256") {
      return {
        ok: false,
        reason: "invalid_cf_access_jwt",
        message: `不支持的 JWT 签名算法：${header.alg || "unknown"}。`,
      };
    }

    let keys: Map<string, CryptoKey>;
    try {
      keys = await loadJwks(teamUrl, false);
      if (header.kid && !keys.has(header.kid)) {
        keys = await loadJwks(teamUrl, true);
      }
    } catch (err) {
      return {
        ok: false,
        reason: "invalid_cf_access_jwt",
        message: err instanceof Error ? err.message : "无法拉取 Cloudflare Access 公钥（JWKS）。",
      };
    }

    const key = (header.kid ? keys.get(header.kid) : undefined) || keys.get("");
    if (!key) {
      return {
        ok: false,
        reason: "invalid_cf_access_jwt",
        message: "未在 Cloudflare Access JWKS 中找到匹配的签名密钥（kid）。",
      };
    }

    const signedBytes = new TextEncoder().encode(`${parts[0]}.${parts[1]}`);
    const sigBytes = base64UrlToBytes(parts[2]);
    const sigOk = await crypto.subtle.verify("RSASSA-PKCS1-v1_5", key, sigBytes, signedBytes);
    if (!sigOk) {
      return {
        ok: false,
        reason: "invalid_cf_access_jwt",
        message: "Cloudflare Access JWT 签名校验失败。",
      };
    }

    const now = nowSec();
    const claimIss = (claims.iss || "").trim().replace(/\/+$/, "");
    if (claimIss !== teamUrl) {
      return {
        ok: false,
        reason: "invalid_cf_access_jwt",
        message: "Cloudflare Access JWT 签发者（iss）与 CF_ACCESS_TEAM_URL 不匹配。",
      };
    }

    const claimAuds = Array.isArray(claims.aud) ? claims.aud : claims.aud ? [claims.aud] : [];
    if (!claimAuds.includes(aud)) {
      return {
        ok: false,
        reason: "invalid_cf_access_jwt",
        message: "Cloudflare Access JWT 受众（aud）与 CF_ACCESS_AUD 不匹配。",
      };
    }

    if (typeof claims.exp !== "number" || now >= claims.exp) {
      return {
        ok: false,
        reason: "invalid_cf_access_jwt",
        message: "Cloudflare Access 会话已过期，请刷新页面重新验证邮箱 PIN。",
      };
    }

    if (typeof claims.nbf === "number" && now + 60 < claims.nbf) {
      return {
        ok: false,
        reason: "invalid_cf_access_jwt",
        message: "Cloudflare Access JWT 尚未生效。",
      };
    }

    const email = (claims.email || "").trim().toLowerCase();
    if (!email) {
      return {
        ok: false,
        reason: "invalid_cf_access_jwt",
        message: "Cloudflare Access JWT 缺少 email 声明。",
      };
    }

    const allowlist = parseAllowlist(env.DEVLOOP_UI_ALLOWLIST);
    if (allowlist.size > 0 && !allowlist.has(email)) {
      return {
        ok: false,
        reason: "invalid_cf_access_jwt",
        message: `邮箱 ${email} 不在 DEVLOOP_UI_ALLOWLIST 允许列表中。`,
      };
    }

    return { ok: true, email };
  }

  async function loadD1Workspace(db: D1DatabaseLike, email: string): Promise<WorkspaceSnapshot> {
    const nowMs = nowSec() * 1000;
    const nowIso = new Date(nowMs).toISOString();

    const [devRows, projRows, repoRows, taskRows] = await Promise.all([
      db
        .prepare(
          // Read pre-migration devices too. Only expose the DeviceItem fields mapped below.
          `SELECT * FROM devices
           WHERE revoked_at IS NULL
           ORDER BY created_at ASC`,
        )
        .all<Record<string, unknown>>(),
      db
        .prepare(`SELECT id, name, description FROM projects ORDER BY created_at ASC`)
        .all<Record<string, unknown>>(),
      db
        .prepare(
          `SELECT id, project_id, name, full_name, repo_num_id, default_branch
           FROM repos
           ORDER BY created_at ASC`,
        )
        .all<Record<string, unknown>>(),
      db
        .prepare(
          // Pages can update before D1 adds the optional Lody workspace columns.
          `SELECT * FROM tasks
           ORDER BY updated_at DESC, issue_id DESC`,
        )
        .all<Record<string, unknown>>(),
    ]);

    const taskCountByDev = new Map<string, number>();
    for (const r of taskRows.results || []) {
      const did = String(r.device_id || "");
      taskCountByDev.set(did, (taskCountByDev.get(did) || 0) + 1);
    }

    const deviceNameById = new Map<string, string>();
    const devices: DeviceItem[] = (devRows.results || []).map((r) => {
      const id = String(r.id);
      const name = String(r.name || id);
      deviceNameById.set(id, name);
      const lastSeenAt = String(r.last_seen_at || nowIso);
      const ageMs = nowMs - Date.parse(lastSeenAt);
      const status: "online" | "offline" | "revoked" = r.revoked_at
        ? "revoked"
        : Number.isFinite(ageMs) && ageMs <= 90_000
          ? "online"
          : "offline";
      return {
        id,
        name,
        hostname: String(r.hostname || ""),
        os: String(r.os || ""),
        arch: String(r.arch || ""),
        status,
        paused: Number(r.paused || 0) === 1,
        desiredMaxParallel: r.desired_max_parallel == null ? undefined : Number(r.desired_max_parallel),
        maxParallel: Math.max(1, Number(r.max_parallel) || 4),
        lastSeenAt,
        taskCount: taskCountByDev.get(id) || 0,
      };
    });

    const reposByProj = new Map<string, RepoItem[]>();
    for (const r of repoRows.results || []) {
      const pid = String(r.project_id || "");
      const list = reposByProj.get(pid) || [];
      list.push({
        id: String(r.id),
        name: String(r.name || "repo"),
        fullName: String(r.full_name || "org/repo"),
        repoNumId: Number(r.repo_num_id) || 0,
        defaultBranch: String(r.default_branch || "main"),
      });
      reposByProj.set(pid, list);
    }

    let projects: ProjectItem[] = (projRows.results || []).map((p) => ({
      id: String(p.id),
      name: String(p.name || "Workspace"),
      description: String(p.description || ""),
      repos: reposByProj.get(String(p.id)) || [],
    }));
    if (projects.length === 0) {
      projects = [
        {
          id: "proj-default",
          name: "Default Workspace",
          description: "添加设备并同步后将自动关联项目与仓库",
          repos: [
            {
              id: "repo-default",
              name: "default",
              fullName: "devloop/default",
              repoNumId: 0,
              defaultBranch: "main",
            },
          ],
        },
      ];
    }

    const tasks: DevLoopTask[] = (taskRows.results || []).map((r) => {
      const devId = String(r.device_id || "");
      const lvl = String(r.level || "L2");
      const grp = String(r.task_group || "queued");
      return {
        id: Number(r.issue_id) || 0,
        projectId: String(r.project_id || projects[0].id),
        repoId: String(r.repo_id || "repo-default"),
        deviceId: devId,
        deviceName: deviceNameById.get(devId) || devId,
        level: lvl === "L1" || lvl === "L3" ? lvl : "L2",
        group:
          grp === "running" || grp === "attention" || grp === "completed" || grp === "queued"
            ? grp
            : "queued",
        title: String(r.title || `Issue #${r.issue_id}`),
        subtitle: String(r.subtitle || ""),
        session: String(r.session || "—"),
        lodyWorkspaceSlug: String(r.lody_workspace_slug || "") || undefined,
        lodyWorkspaceId: String(r.lody_workspace_id || "") || undefined,
        pr: String(r.pr || "—"),
        executionKey: String(r.execution_key || ""),
        deliveryGuid: String(r.delivery_guid || ""),
        revisions: Math.max(0, Number(r.revisions) || 0),
        tokens: r.tokens === null || r.tokens === undefined ? null : Number(r.tokens),
        elapsed: String(r.elapsed || "—"),
        guiConfirmed: Number(r.gui_confirmed || 0) === 1,
        gate1Approved: Number(r.gate1_approved || 0) === 1,
        revHistory: safeJsonParse(r.rev_history_json, []),
      };
    });

    const activeSlot = tasks.filter((t) => t.group === "running").length;
    const onlineDevices = devices.filter((d) => d.status === "online");
    const maxSlot =
      onlineDevices.reduce((sum, d) => sum + d.maxParallel, 0) ||
      devices.reduce((sum, d) => sum + d.maxParallel, 0) ||
      4;
    const allPaused = devices.length > 0 && devices.every((d) => d.paused);

    const orgName =
      projects[0]?.repos[0]?.fullName.includes("/") && projects[0].repos[0].fullName !== "devloop/default"
        ? projects[0].repos[0].fullName.split("/")[0]
        : "DevLoop Cloud";

    return {
      source: "d1",
      org: {
        id: "org-default",
        name: orgName,
        slug: orgName.toLowerCase().replace(/[^a-z0-9-]+/g, "-"),
        ownerEmail: email,
      },
      projects,
      tasks,
      devices,
      daemon: {
        running: onlineDevices.length > 0 && !allPaused,
        paused: allPaused,
        idleTokens: 0,
        activeSlot,
        maxSlot,
        syncedAt: nowIso,
      },
    };
  }

  async function enqueueCommand(
    db: D1DatabaseLike,
    deviceId: string,
    command: string,
    payload: unknown,
    createdBy: string,
    nowIso: string,
  ) {
    if (!deviceId) return;
    await db
      .prepare(
        `INSERT INTO device_commands(id, device_id, command, payload_json, status, created_by, created_at)
         VALUES(?, ?, ?, ?, 'pending', ?, ?)`,
      )
      .bind(`cmd_${randomHex(8)}`, deviceId, command, JSON.stringify(payload), createdBy, nowIso)
      .run();
  }

  async function handleD1Route(
    db: D1DatabaseLike,
    rawPath: string,
    method: string,
    request: Request,
    env: PagesEnv,
    email: string,
  ): Promise<Response> {
    const nowIso = new Date(nowSec() * 1000).toISOString();

    if (rawPath === "workspace" && method === "GET") {
      return jsonResponse(await loadD1Workspace(db, email));
    }

    if (rawPath === "devices" && method === "GET") {
      const ws = await loadD1Workspace(db, email);
      return jsonResponse({ devices: ws.devices });
    }

    if (rawPath === "devices/enroll-token" && method === "POST") {
      const body = (await request.json().catch(() => ({}))) as { label?: string };
      const label = (body.label || "").trim().slice(0, 64);
      const id = `enr_${randomHex(8)}`;
      const token = `dlv_enr_${randomHex(20)}`;
      const tokenHash = await sha256Hex(token);
      const expiresAt = new Date((nowSec() + 15 * 60) * 1000).toISOString();

      await db
        .prepare(
          `INSERT INTO device_enrollments(id, org_id, token_hash, label, created_by, expires_at, created_at)
           VALUES(?, 'org-default', ?, ?, ?, ?, ?)`,
        )
        .bind(id, tokenHash, label, email, expiresAt, nowIso)
        .run();

      const server = (env.SYNC_SERVER_URL || "").trim().replace(/\/+$/, "") || "https://devloop-sync.workers.dev";
      const safeLabel = label.replace(/["\\$`]/g, "");
      const nameFlag = safeLabel ? ` --name "${safeLabel}"` : "";
      const command = `devloop enroll --server ${server} --token ${token}${nameFlag}`;

      return jsonResponse({ id, token, expiresAt, server, command }, 201);
    }

    const enrStatusMatch = rawPath.match(/^devices\/enroll-token\/([^/]+)$/);
    if (enrStatusMatch && method === "GET") {
      const id = decodeURIComponent(enrStatusMatch[1]);
      const row = await db
        .prepare(
          `SELECT e.id, e.expires_at, e.used_at, e.device_id, d.name AS device_name
           FROM device_enrollments e
           LEFT JOIN devices d ON d.id = e.device_id
           WHERE e.id = ?`,
        )
        .bind(id)
        .first<Record<string, unknown>>();
      if (!row) return jsonResponse({ error: "enrollment token not found" }, 404);
      return jsonResponse({
        id: String(row.id),
        used: Boolean(row.used_at),
        expired: !row.used_at && Date.parse(String(row.expires_at)) <= nowSec() * 1000,
        deviceId: row.device_id ? String(row.device_id) : undefined,
        deviceName: row.device_name ? String(row.device_name) : undefined,
      });
    }

    const limitMatch = rawPath.match(/^devices\/([^/]+)\/max-parallel$/);
    if (limitMatch && method === "POST") {
      const deviceId = decodePathSegment(limitMatch[1]);
      if (!deviceId) {
        return jsonResponse({ error: "无效的设备 ID" }, 400);
      }
      const body = (await request.json().catch(() => null)) as { maxParallel?: unknown } | null;
      const limit = body?.maxParallel;
      if (typeof limit !== "number" || !Number.isSafeInteger(limit) || limit < 1) {
        return jsonResponse({ error: "并发任务上限必须是正整数" }, 400);
      }
      let result: { meta?: { changes?: number }; changes?: number };
      try {
        result = await db
          .prepare("UPDATE devices SET desired_max_parallel = ? WHERE id = ? AND revoked_at IS NULL")
          .bind(limit, deviceId)
          .run();
      } catch (err) {
        if (isMissingColumnError(err, "desired_max_parallel")) {
          return jsonResponse(
            {
              error:
                "云端 D1 数据库尚未应用 0003_device_limit.sql 迁移，请先在 cloudflare/sync 执行 D1 迁移并重新部署 devloop-sync Worker。",
              code: "migration_required",
            },
            503,
          );
        }
        return jsonResponse({ error: "保存设备并发上限失败，请稍后重试" }, 500);
      }
      if (!(result.meta?.changes ?? result.changes)) {
        return jsonResponse({ error: "设备不存在或已吊销" }, 404);
      }
      return new Response(null, { status: 204 });
    }

    const delDevMatch = rawPath.match(/^devices\/([^/]+)$/);
    if (delDevMatch && method === "DELETE") {
      const deviceId = decodeURIComponent(delDevMatch[1]);
      await db
        .prepare(`UPDATE devices SET revoked_at = ?, status = 'revoked' WHERE id = ?`)
        .bind(nowIso, deviceId)
        .run();
      return new Response(null, { status: 204 });
    }

    if (rawPath === "daemon/pause" && method === "POST") {
      const body = (await request.json().catch(() => ({}))) as { paused?: boolean; deviceId?: string };
      const paused = Boolean(body.paused);
      if (body.deviceId) {
        await db.prepare(`UPDATE devices SET paused = ? WHERE id = ?`).bind(paused ? 1 : 0, body.deviceId).run();
        await enqueueCommand(db, body.deviceId, paused ? "pause" : "resume", { paused }, email, nowIso);
      } else {
        const devs = await db
          .prepare(`SELECT id FROM devices WHERE revoked_at IS NULL`)
          .all<{ id: string }>();
        await db.prepare(`UPDATE devices SET paused = ? WHERE revoked_at IS NULL`).bind(paused ? 1 : 0).run();
        for (const d of devs.results || []) {
          await enqueueCommand(db, d.id, paused ? "pause" : "resume", { paused }, email, nowIso);
        }
      }
      return jsonResponse({ paused });
    }

    const guiMatch = rawPath.match(/^tasks\/(\d+)\/gui-confirm$/);
    if (guiMatch && method === "POST") {
      const issueId = Number(guiMatch[1]);
      const row = await db
        .prepare(`SELECT task_key, device_id, gui_confirmed FROM tasks WHERE issue_id = ? LIMIT 1`)
        .bind(issueId)
        .first<{ task_key: string; device_id: string; gui_confirmed: number }>();
      if (!row) return jsonResponse({ error: "task not found" }, 404);
      const nextVal = row.gui_confirmed === 1 ? 0 : 1;
      await db
        .prepare(`UPDATE tasks SET gui_confirmed = ?, updated_at = ? WHERE task_key = ?`)
        .bind(nextVal, nowIso, row.task_key)
        .run();
      await enqueueCommand(db, row.device_id, "gui_confirm", { task_id: issueId }, email, nowIso);
      return jsonResponse({ guiConfirmed: nextVal === 1 });
    }

    const resolveMatch = rawPath.match(/^tasks\/(\d+)\/resolve$/);
    if (resolveMatch && method === "POST") {
      const issueId = Number(resolveMatch[1]);
      const body = (await request.json().catch(() => ({}))) as { action?: string };
      if (body.action !== "rebind" && body.action !== "stop") {
        return jsonResponse({ error: "invalid action" }, 400);
      }
      const row = await db
        .prepare(`SELECT task_key, device_id FROM tasks WHERE issue_id = ? LIMIT 1`)
        .bind(issueId)
        .first<{ task_key: string; device_id: string }>();
      if (!row) return jsonResponse({ error: "task not found" }, 404);
      const nextGroup = body.action === "rebind" ? "running" : "completed";
      const nextSub = body.action === "rebind" ? "已请求设备重新绑定会话" : "已由人工标记停止";
      await db
        .prepare(`UPDATE tasks SET task_group = ?, subtitle = ?, updated_at = ? WHERE task_key = ?`)
        .bind(nextGroup, nextSub, nowIso, row.task_key)
        .run();
      await enqueueCommand(db, row.device_id, "resolve", { task_id: issueId, action: body.action }, email, nowIso);
      return jsonResponse({ ok: true });
    }

    if (rawPath === "tasks/dispatch" && method === "POST") {
      const body = (await request.json().catch(() => ({}))) as {
        projectId?: string;
        repoId?: string;
        deviceId?: string;
        title?: string;
        level?: TaskLevel;
      };
      const title = (body.title || "").trim();
      if (!title) return jsonResponse({ error: "任务标题不能为空" }, 400);

      const targetDev = body.deviceId
        ? await db.prepare(`SELECT id, name FROM devices WHERE id = ? AND revoked_at IS NULL`).bind(body.deviceId).first<{ id: string; name: string }>()
        : await db
            .prepare(`SELECT id, name FROM devices WHERE revoked_at IS NULL ORDER BY last_seen_at DESC LIMIT 1`)
            .first<{ id: string; name: string }>();
      const deviceId = targetDev?.id || "cloud";
      const maxRow = await db.prepare(`SELECT MAX(issue_id) AS m FROM tasks`).first<{ m: number | null }>();
      const nextId = Math.max(40, Number(maxRow?.m || 40)) + 1;
      const level: TaskLevel = body.level === "L1" || body.level === "L3" ? body.level : "L2";
      const projId = body.projectId || "proj-default";
      const repoId = body.repoId || "repo-default";

      await db
        .prepare(
          `INSERT INTO tasks(task_key, device_id, issue_id, project_id, repo_id, level, task_group, phase, title, subtitle, session, pr, execution_key, delivery_guid, revisions, tokens, elapsed, gui_confirmed, gate1_approved, rev_history_json, updated_at)
           VALUES(?, ?, ?, ?, ?, ?, 'queued', 'queued', ?, '排队中 · 等待设备接收指令', '—', '—', ?, ?, 0, NULL, '—', 0, 0, '[]', ?)`,
        )
        .bind(
          `${deviceId}:${nextId}`,
          deviceId,
          nextId,
          projId,
          repoId,
          level,
          title,
          `cloud:${nextId}:intake`,
          `deliv-cloud-${nextId}`,
          nowIso,
        )
        .run();

      if (targetDev) {
        await enqueueCommand(db, targetDev.id, "dispatch", { project_id: projId, repo_id: repoId, title, level }, email, nowIso);
      }

      return jsonResponse(
        {
          id: nextId,
          projectId: projId,
          repoId,
          deviceId,
          deviceName: targetDev?.name || "Cloud",
          level,
          group: "queued",
          title,
          subtitle: "排队中 · 等待设备接收指令",
          session: "—",
          pr: "—",
          executionKey: `cloud:${nextId}:intake`,
          deliveryGuid: `deliv-cloud-${nextId}`,
          revisions: 0,
          tokens: null,
          elapsed: "—",
          guiConfirmed: false,
          gate1Approved: false,
          revHistory: [],
        },
        201,
      );
    }

    const addRepoMatch = rawPath.match(/^projects\/([^/]+)\/repos$/);
    if (addRepoMatch && method === "POST") {
      const projectId = decodeURIComponent(addRepoMatch[1]);
      const body = (await request.json().catch(() => ({}))) as { fullName?: string };
      const cleaned = (body.fullName || "").trim().replace(/^\/+|\/+$/g, "");
      if (!cleaned) return jsonResponse({ error: "仓库名不能为空" }, 400);
      const shortName = cleaned.includes("/") ? cleaned.split("/").pop()! : cleaned;
      const full = cleaned.includes("/") ? cleaned : `devloop/${cleaned}`;
      const repoId = `repo-${Date.now()}`;
      await db
        .prepare(
          `INSERT OR IGNORE INTO projects(id, org_id, name, description, created_at)
           VALUES(?, 'org-default', 'Default Workspace', '', ?)`,
        )
        .bind(projectId, nowIso)
        .run();
      await db
        .prepare(
          `INSERT INTO repos(id, project_id, name, full_name, repo_num_id, default_branch, created_at)
           VALUES(?, ?, ?, ?, 0, 'main', ?)`,
        )
        .bind(repoId, projectId, shortName, full, nowIso)
        .run();
      return jsonResponse(
        { id: repoId, name: shortName, fullName: full, repoNumId: 0, defaultBranch: "main" },
        201,
      );
    }

    const delRepoMatch = rawPath.match(/^projects\/([^/]+)\/repos\/([^/]+)$/);
    if (delRepoMatch && method === "DELETE") {
      const projectId = decodeURIComponent(delRepoMatch[1]);
      const repoId = decodeURIComponent(delRepoMatch[2]);
      const cnt = await db
        .prepare(`SELECT COUNT(*) AS c FROM repos WHERE project_id = ?`)
        .bind(projectId)
        .first<{ c: number }>();
      if (Number(cnt?.c || 0) <= 1) {
        return jsonResponse({ error: "project must retain at least one repository" }, 400);
      }
      await db.prepare(`DELETE FROM repos WHERE id = ? AND project_id = ?`).bind(repoId, projectId).run();
      return new Response(null, { status: 204 });
    }

    return jsonResponse({ error: `not found: /api/v1/${rawPath}` }, 404);
  }

  async function proxyToUpstream(request: Request, env: PagesEnv, subpath: string): Promise<Response> {
    const origin = (env.DEVLOOP_API_ORIGIN || "").trim().replace(/\/+$/, "");
    const url = new URL(request.url);
    const target = `${origin}/api/v1/${subpath}${url.search}`;

    const headers = new Headers();
    for (const name of ["Cf-Access-Jwt-Assertion", "Cookie", "Content-Type", "Accept"]) {
      const value = request.headers.get(name);
      if (value) headers.set(name, value);
    }

    const init: RequestInit = { method: request.method, headers };
    if (request.method !== "GET" && request.method !== "HEAD") {
      init.body = await request.arrayBuffer();
    }

    try {
      const upstreamRes = await fetchImpl(target, init);
      const outHeaders = new Headers(upstreamRes.headers);
      outHeaders.set("Cache-Control", "no-store");
      return new Response(upstreamRes.body, { status: upstreamRes.status, headers: outHeaders });
    } catch {
      return jsonResponse({ error: "无法连接上游 DEVLOOP_API_ORIGIN" }, 502);
    }
  }

  return async function handle(context: PagesContext): Promise<Response> {
    const { request, env } = context;
    const url = new URL(request.url);
    const rawPath = url.pathname.replace(/^\/api\/v1\/?/, "").replace(/\/+$/, "");
    const method = request.method.toUpperCase();

    if (rawPath === "health" && method === "GET") {
      return jsonResponse({
        ok: true,
        runtime: "cloudflare-pages",
        authMode: "cf-access",
        configured: Boolean(normalizeTeamUrl(env) && normalizeAud(env)),
        storage: env.DB ? "d1" : (env.DEVLOOP_API_ORIGIN || "").trim() ? "upstream" : "fixture",
        syncServerConfigured: Boolean((env.SYNC_SERVER_URL || "").trim()),
      });
    }

    if (rawPath === "auth/logout" && method === "POST") {
      return jsonResponse({ logoutUrl: "/cdn-cgi/access/logout" });
    }

    if ((rawPath === "auth/otp/request" || rawPath === "auth/otp/verify") && method === "POST") {
      return jsonResponse(
        {
          error:
            "当前站点使用 Cloudflare Zero Trust Access（One-Time PIN）认证，请在 Cloudflare Access 边缘页面完成邮箱验证，不支持本地 Dev OTP 表单提交。",
        },
        400,
      );
    }

    if (rawPath === "auth/session" && method === "GET") {
      const auth = await verifyCfAccess(request, env);
      if (!auth.ok) {
        return jsonResponse({
          authenticated: false,
          mode: "cf-access",
          org: clone(CURRENT_ORG),
          reason: auth.reason,
          message: auth.message,
        });
      }
      if (!env.DB && (env.DEVLOOP_API_ORIGIN || "").trim()) {
        return proxyToUpstream(request, env, rawPath);
      }
      return jsonResponse({
        authenticated: true,
        mode: "cf-access",
        email: auth.email,
        org: { ...clone(CURRENT_ORG), ownerEmail: auth.email },
        logoutUrl: "/cdn-cgi/access/logout",
      });
    }

    // All remaining /api/v1/* endpoints require verified Cloudflare Access JWT
    const auth = await verifyCfAccess(request, env);
    if (!auth.ok) {
      return jsonResponse({ error: auth.message, reason: auth.reason }, 401);
    }

    // Priority 1: Cloud D1 multi-device backend
    if (env.DB) {
      return handleD1Route(env.DB, rawPath, method, request, env, auth.email);
    }

    // Priority 2: Legacy optional upstream proxy
    if ((env.DEVLOOP_API_ORIGIN || "").trim()) {
      return proxyToUpstream(request, env, rawPath);
    }

    // Priority 3: Synthetic interactive workspace fallback
    if (rawPath === "workspace" && method === "GET") {
      const out = clone(snapshot);
      out.org.ownerEmail = auth.email;
      out.daemon.syncedAt = new Date().toISOString();
      return jsonResponse(out);
    }

    if (rawPath === "daemon/pause" && method === "POST") {
      const body = (await request.json().catch(() => ({}))) as { paused?: boolean };
      snapshot.daemon.paused = Boolean(body.paused);
      snapshot.daemon.running = !snapshot.daemon.paused;
      return jsonResponse({ paused: snapshot.daemon.paused });
    }

    const guiMatch = rawPath.match(/^tasks\/(\d+)\/gui-confirm$/);
    if (guiMatch && method === "POST") {
      const id = Number(guiMatch[1]);
      const task = snapshot.tasks.find((t) => t.id === id);
      if (!task) return jsonResponse({ error: "task not found" }, 404);
      task.guiConfirmed = !task.guiConfirmed;
      return jsonResponse({ guiConfirmed: task.guiConfirmed });
    }

    const resolveMatch = rawPath.match(/^tasks\/(\d+)\/resolve$/);
    if (resolveMatch && method === "POST") {
      const id = Number(resolveMatch[1]);
      const task = snapshot.tasks.find((t) => t.id === id);
      if (!task) return jsonResponse({ error: "task not found" }, 404);
      const body = (await request.json().catch(() => ({}))) as { action?: string };
      if (body.action === "rebind") {
        task.group = "running";
        task.session = `lody-sess-0${id}b`;
        task.subtitle = `已重新绑定 · ${task.session}`;
      } else if (body.action === "stop") {
        task.group = "completed";
        task.session = "—";
        task.subtitle = "已由人工标记停止";
      } else {
        return jsonResponse({ error: "invalid action" }, 400);
      }
      return jsonResponse({ ok: true });
    }

    if (rawPath === "tasks/dispatch" && method === "POST") {
      const body = (await request.json().catch(() => ({}))) as {
        projectId?: string;
        repoId?: string;
        title?: string;
        level?: TaskLevel;
      };
      const title = (body.title || "").trim();
      if (!title) return jsonResponse({ error: "任务标题不能为空" }, 400);
      const proj = snapshot.projects.find((p) => p.id === body.projectId) ?? snapshot.projects[0];
      const repo = proj.repos.find((r) => r.id === body.repoId) ?? proj.repos[0];
      const nextId = Math.max(40, ...snapshot.tasks.map((t) => t.id)) + 1;
      const level: TaskLevel = body.level === "L1" || body.level === "L3" ? body.level : "L2";
      const created: DevLoopTask = {
        id: nextId,
        projectId: proj.id,
        repoId: repo.id,
        level,
        group: "queued",
        title,
        subtitle: "排队中 · 等待槽位释放",
        session: "—",
        pr: "—",
        executionKey: `${repo.repoNumId}:${nextId}:intake`,
        deliveryGuid: `deliv-pages-00${nextId}`,
        revisions: 0,
        tokens: null,
        elapsed: "—",
        guiConfirmed: false,
        gate1Approved: false,
        revHistory: [],
      };
      snapshot.tasks.push(created);
      return jsonResponse(created, 201);
    }

    const addRepoMatch = rawPath.match(/^projects\/([^/]+)\/repos$/);
    if (addRepoMatch && method === "POST") {
      const proj = snapshot.projects.find((p) => p.id === addRepoMatch[1]);
      if (!proj) return jsonResponse({ error: "project not found" }, 404);
      const body = (await request.json().catch(() => ({}))) as { fullName?: string };
      const cleaned = (body.fullName || "").trim().replace(/^\/+|\/+$/g, "");
      if (!cleaned) return jsonResponse({ error: "仓库名不能为空" }, 400);
      const shortName = cleaned.includes("/") ? cleaned.split("/").pop()! : cleaned;
      const full = cleaned.includes("/") ? cleaned : `${snapshot.org.slug}/${cleaned}`;
      const repo: RepoItem = {
        id: `repo-${Date.now()}`,
        name: shortName,
        fullName: full,
        repoNumId: 400 + proj.repos.length,
        defaultBranch: "main",
      };
      proj.repos.push(repo);
      return jsonResponse(repo, 201);
    }

    const delRepoMatch = rawPath.match(/^projects\/([^/]+)\/repos\/([^/]+)$/);
    if (delRepoMatch && method === "DELETE") {
      const proj = snapshot.projects.find((p) => p.id === delRepoMatch[1]);
      if (!proj) return jsonResponse({ error: "project not found" }, 404);
      if (proj.repos.length <= 1) {
        return jsonResponse({ error: "project must retain at least one repository" }, 400);
      }
      proj.repos = proj.repos.filter((r) => r.id !== delRepoMatch[2]);
      return new Response(null, { status: 204 });
    }

    return jsonResponse({ error: `not found: /api/v1/${rawPath}` }, 404);
  };
}

const defaultHandler = createApiHandler();

export async function onRequest(context: PagesContext): Promise<Response> {
  return defaultHandler(context);
}
