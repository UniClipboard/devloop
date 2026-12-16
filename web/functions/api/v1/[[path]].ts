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

export interface PagesEnv {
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

interface WorkspaceSnapshot {
  source: string;
  org: OrgProfile;
  projects: ProjectItem[];
  tasks: DevLoopTask[];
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

function initialSnapshot(): WorkspaceSnapshot {
  return {
    source: "pages:fixture",
    org: clone(CURRENT_ORG),
    projects: clone(PROJECTS),
    tasks: clone(INITIAL_TASKS),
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

  async function proxyToUpstream(request: Request, env: PagesEnv, subpath: string): Promise<Response> {
    const origin = (env.DEVLOOP_API_ORIGIN || "").trim().replace(/\/+$/, "");
    const url = new URL(request.url);
    const target = `${origin}/api/v1/${subpath}${url.search}`;

    const headers = new Headers();
    const forwardNames = [
      "Cf-Access-Jwt-Assertion",
      "Cookie",
      "Content-Type",
      "Accept",
    ];
    for (const name of forwardNames) {
      const value = request.headers.get(name);
      if (value) headers.set(name, value);
    }

    const init: RequestInit = {
      method: request.method,
      headers,
    };
    if (request.method !== "GET" && request.method !== "HEAD") {
      init.body = await request.arrayBuffer();
    }

    try {
      const upstreamRes = await fetchImpl(target, init);
      const outHeaders = new Headers(upstreamRes.headers);
      outHeaders.set("Cache-Control", "no-store");
      return new Response(upstreamRes.body, {
        status: upstreamRes.status,
        headers: outHeaders,
      });
    } catch {
      return jsonResponse({ error: "无法连接上游 DEVLOOP_API_ORIGIN，请检查 Cloudflare Tunnel 或本地 devloopd ui 状态。" }, 502);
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
        upstream: Boolean((env.DEVLOOP_API_ORIGIN || "").trim()),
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
      if ((env.DEVLOOP_API_ORIGIN || "").trim()) {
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

    if ((env.DEVLOOP_API_ORIGIN || "").trim()) {
      return proxyToUpstream(request, env, rawPath);
    }

    // Synthetic interactive workspace served when DEVLOOP_API_ORIGIN is not bound yet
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
        task.revHistory = task.revHistory.map((r) => ({
          ...r,
          status: "running",
          summary: `已人工绑定 ${task.session}，继续执行中`,
          error: undefined,
        }));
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
        subtitle: "排队中 · 等待 1/1 槽位释放",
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
