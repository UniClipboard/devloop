import assert from "node:assert/strict";
import { webcrypto } from "node:crypto";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { DatabaseSync } from "node:sqlite";
import { pathToFileURL } from "node:url";
import { build } from "esbuild";

const cryptoObj = globalThis.crypto ?? webcrypto;
const rootDir = path.resolve(import.meta.dirname, "..");
const entryFile = path.join(rootDir, "functions/api/v1/[[path]].ts");
const tmpDir = fs.mkdtempSync(path.join(os.tmpdir(), "devloop-fn-test-"));
const outFile = path.join(tmpDir, "handler.mjs");

function toBase64Url(input) {
  const buf = typeof input === "string" ? Buffer.from(input, "utf8") : Buffer.from(input);
  return buf.toString("base64").replace(/\+/g, "-").replace(/\//g, "_").replace(/=+$/g, "");
}

async function signJwt(privateKey, header, claims) {
  const encodedHeader = toBase64Url(JSON.stringify(header));
  const encodedClaims = toBase64Url(JSON.stringify(claims));
  const signingInput = new TextEncoder().encode(`${encodedHeader}.${encodedClaims}`);
  const sig = await cryptoObj.subtle.sign(
    { name: "RSASSA-PKCS1-v1_5" },
    privateKey,
    signingInput,
  );
  return `${encodedHeader}.${encodedClaims}.${toBase64Url(new Uint8Array(sig))}`;
}

try {
  await build({
    entryPoints: [entryFile],
    outfile: outFile,
    bundle: true,
    format: "esm",
    platform: "neutral",
    target: "es2022",
  });

  const { createApiHandler } = await import(pathToFileURL(outFile).href);

  const keyPair = await cryptoObj.subtle.generateKey(
    {
      name: "RSASSA-PKCS1-v1_5",
      modulusLength: 2048,
      publicExponent: new Uint8Array([1, 0, 1]),
      hash: "SHA-256",
    },
    true,
    ["sign", "verify"],
  );
  const publicJwk = await cryptoObj.subtle.exportKey("jwk", keyPair.publicKey);
  const teamUrl = "https://example-team.cloudflareaccess.com";
  const aud = "synthetic-aud-tag-12345";
  const now = 1_800_000_000;

  let upstreamCalls = [];
  const mockFetch = async (url, init) => {
    const target = String(url);
    if (target === `${teamUrl}/cdn-cgi/access/certs`) {
      return new Response(
        JSON.stringify({
          keys: [{ ...publicJwk, kid: "test-kid-1", alg: "RS256", use: "sig" }],
        }),
        { status: 200, headers: { "Content-Type": "application/json" } },
      );
    }
    if (target.startsWith("https://daemon.example.org/api/v1/")) {
      upstreamCalls.push({ url: target, method: init?.method, headers: init?.headers });
      return new Response(JSON.stringify({ proxied: true, source: "sqlite" }), {
        status: 200,
        headers: { "Content-Type": "application/json" },
      });
    }
    return new Response("not found", { status: 404 });
  };

  const handler = createApiHandler({ fetchImpl: mockFetch, nowSec: () => now });

  // 1. Health endpoint
  {
    const res = await handler({
      request: new Request("https://ui.example.org/api/v1/health"),
      env: {},
    });
    assert.equal(res.status, 200);
    const body = await res.json();
    assert.equal(body.ok, true);
    assert.equal(body.authMode, "cf-access");
    assert.equal(body.configured, false);
  }

  // 2. POST /api/v1/auth/otp/request returns 400 JSON, never 405
  {
    const res = await handler({
      request: new Request("https://ui.example.org/api/v1/auth/otp/request", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ email: "operator@example.org" }),
      }),
      env: {},
    });
    assert.equal(res.status, 400);
    const body = await res.json();
    assert.match(body.error, /Cloudflare Zero Trust Access/);
  }

  // 3. Fail-closed when CF_ACCESS_TEAM_URL / CF_ACCESS_AUD are unset even if header is sent
  const validToken = await signJwt(
    keyPair.privateKey,
    { alg: "RS256", kid: "test-kid-1", typ: "JWT" },
    { iss: teamUrl, aud: [aud], email: "operator@example.org", exp: now + 600, nbf: now - 10 },
  );
  {
    const sessRes = await handler({
      request: new Request("https://ui.example.org/api/v1/auth/session", {
        headers: { "Cf-Access-Jwt-Assertion": validToken },
      }),
      env: {},
    });
    assert.equal(sessRes.status, 200);
    const sess = await sessRes.json();
    assert.equal(sess.authenticated, false);
    assert.equal(sess.mode, "cf-access");
    assert.equal(sess.reason, "cf_access_unconfigured");

    const wsRes = await handler({
      request: new Request("https://ui.example.org/api/v1/workspace", {
        headers: { "Cf-Access-Jwt-Assertion": validToken },
      }),
      env: {},
    });
    assert.equal(wsRes.status, 401);
  }

  const configuredEnv = {
    CF_ACCESS_TEAM_URL: teamUrl,
    CF_ACCESS_AUD: aud,
    DEVLOOP_UI_ALLOWLIST: "operator@example.org",
  };

  // 4. Missing JWT -> missing_cf_access_jwt & 401 on protected routes
  {
    const sessRes = await handler({
      request: new Request("https://ui.example.org/api/v1/auth/session"),
      env: configuredEnv,
    });
    const sess = await sessRes.json();
    assert.equal(sess.authenticated, false);
    assert.equal(sess.reason, "missing_cf_access_jwt");

    const wsRes = await handler({
      request: new Request("https://ui.example.org/api/v1/workspace"),
      env: configuredEnv,
    });
    assert.equal(wsRes.status, 401);
  }

  // 5. Valid RS256 JWT -> authenticated session + workspace + mutations
  {
    const sessRes = await handler({
      request: new Request("https://ui.example.org/api/v1/auth/session", {
        headers: { "Cf-Access-Jwt-Assertion": validToken },
      }),
      env: configuredEnv,
    });
    assert.equal(sessRes.status, 200);
    const sess = await sessRes.json();
    assert.equal(sess.authenticated, true);
    assert.equal(sess.mode, "cf-access");
    assert.equal(sess.email, "operator@example.org");
    assert.equal(sess.logoutUrl, "/cdn-cgi/access/logout");

    const wsRes = await handler({
      request: new Request("https://ui.example.org/api/v1/workspace", {
        headers: { Cookie: `CF_Authorization=${encodeURIComponent(validToken)}` },
      }),
      env: configuredEnv,
    });
    assert.equal(wsRes.status, 200);
    const ws = await wsRes.json();
    assert.equal(ws.source, "pages:fixture");
    assert.ok(ws.tasks.length > 0);

    const pauseRes = await handler({
      request: new Request("https://ui.example.org/api/v1/daemon/pause", {
        method: "POST",
        headers: {
          "Content-Type": "application/json",
          "Cf-Access-Jwt-Assertion": validToken,
        },
        body: JSON.stringify({ paused: true }),
      }),
      env: configuredEnv,
    });
    assert.equal(pauseRes.status, 200);
    assert.equal((await pauseRes.json()).paused, true);
  }

  // 6. Expired JWT, wrong AUD, non-allowlisted email all rejected
  {
    const expiredToken = await signJwt(
      keyPair.privateKey,
      { alg: "RS256", kid: "test-kid-1" },
      { iss: teamUrl, aud: [aud], email: "operator@example.org", exp: now - 1 },
    );
    const res1 = await handler({
      request: new Request("https://ui.example.org/api/v1/workspace", {
        headers: { "Cf-Access-Jwt-Assertion": expiredToken },
      }),
      env: configuredEnv,
    });
    assert.equal(res1.status, 401);

    const wrongAudToken = await signJwt(
      keyPair.privateKey,
      { alg: "RS256", kid: "test-kid-1" },
      { iss: teamUrl, aud: ["wrong-aud"], email: "operator@example.org", exp: now + 600 },
    );
    const res2 = await handler({
      request: new Request("https://ui.example.org/api/v1/workspace", {
        headers: { "Cf-Access-Jwt-Assertion": wrongAudToken },
      }),
      env: configuredEnv,
    });
    assert.equal(res2.status, 401);

    const strangerToken = await signJwt(
      keyPair.privateKey,
      { alg: "RS256", kid: "test-kid-1" },
      { iss: teamUrl, aud: [aud], email: "stranger@example.org", exp: now + 600 },
    );
    const res3 = await handler({
      request: new Request("https://ui.example.org/api/v1/workspace", {
        headers: { "Cf-Access-Jwt-Assertion": strangerToken },
      }),
      env: configuredEnv,
    });
    assert.equal(res3.status, 401);
  }

  // 7. Upstream proxy when DEVLOOP_API_ORIGIN is configured
  {
    upstreamCalls = [];
    const res = await handler({
      request: new Request("https://ui.example.org/api/v1/workspace", {
        headers: { "Cf-Access-Jwt-Assertion": validToken },
      }),
      env: { ...configuredEnv, DEVLOOP_API_ORIGIN: "https://daemon.example.org" },
    });
    assert.equal(res.status, 200);
    const body = await res.json();
    assert.equal(body.proxied, true);
    assert.equal(upstreamCalls.length, 1);
    assert.equal(upstreamCalls[0].url, "https://daemon.example.org/api/v1/workspace");
  }

  // 8. Full D1 multi-device flow: mint enroll token -> sync worker enroll & push -> Pages Function reads D1 workspace -> revoke
  {
    const schemaPath = path.resolve(rootDir, "../cloudflare/sync/migrations/0001_init.sql");
    const syncWorkerPath = path.resolve(rootDir, "../cloudflare/sync/src/worker.js");
    const { createSyncHandler } = await import(pathToFileURL(syncWorkerPath).href);

    const sqlite = new DatabaseSync(":memory:");
    sqlite.exec(fs.readFileSync(schemaPath, "utf8"));
    sqlite.exec(fs.readFileSync(path.join(path.dirname(schemaPath), "0002_lody_workspace.sql"), "utf8"));
    sqlite.exec(fs.readFileSync(path.join(path.dirname(schemaPath), "0003_device_limit.sql"), "utf8"));
    sqlite.exec(fs.readFileSync(path.join(path.dirname(schemaPath), "0004_lody_workspace_slug.sql"), "utf8"));
    sqlite.exec(fs.readFileSync(path.join(path.dirname(schemaPath), "0005_task_progress.sql"), "utf8"));
    const d1 = {
      prepare(sql) {
        return {
          _params: [],
          bind(...p) {
            this._params = p;
            return this;
          },
          async first() {
            return sqlite.prepare(sql).get(...this._params) ?? null;
          },
          async all() {
            return { results: sqlite.prepare(sql).all(...this._params) };
          },
          async run() {
            const info = sqlite.prepare(sql).run(...this._params);
            return { meta: { changes: Number(info.changes ?? 0) } };
          },
        };
      },
    };

    const d1Env = {
      ...configuredEnv,
      DB: d1,
      SYNC_SERVER_URL: "https://devloop-sync.example.workers.dev",
    };

    // 8a. Mint one-time enrollment command from Pages Function
    const mintRes = await handler({
      request: new Request("https://ui.example.org/api/v1/devices/enroll-token", {
        method: "POST",
        headers: { "Content-Type": "application/json", "Cf-Access-Jwt-Assertion": validToken },
        body: JSON.stringify({ label: "Studio Mac" }),
      }),
      env: d1Env,
    });
    assert.equal(mintRes.status, 201);
    const minted = await mintRes.json();
    assert.ok(minted.command.includes("devloop enroll --server https://devloop-sync.example.workers.dev --token "));

    // 8b. Machine enrolls & pushes real tasks via Sync Worker sharing the same D1
    const syncHandler = createSyncHandler({ nowFn: () => now * 1000 });
    const enrRes = await syncHandler(
      new Request("https://devloop-sync.example.workers.dev/v1/devices/enroll", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ token: minted.token, hostname: "studio.local", os: "darwin", arch: "arm64" }),
      }),
      { DB: d1 },
    );
    assert.equal(enrRes.status, 201);
    const enrolled = await enrRes.json();

    // 8c. Poll enrollment status from Pages Function -> shows used & device online
    const stRes = await handler({
      request: new Request(`https://ui.example.org/api/v1/devices/enroll-token/${minted.id}`, {
        headers: { "Cf-Access-Jwt-Assertion": validToken },
      }),
      env: d1Env,
    });
    const st = await stRes.json();
    assert.equal(st.used, true);
    assert.equal(st.deviceId, enrolled.device_id);

    const pushRes = await syncHandler(
      new Request("https://devloop-sync.example.workers.dev/v1/sync/push", {
        method: "POST",
        headers: { "Content-Type": "application/json", Authorization: `Bearer ${enrolled.device_token}` },
        body: JSON.stringify({
          device: { hostname: "studio.local", os: "darwin", arch: "arm64", org_name: "ExampleOrg", repo_full_name: "example-org/demo", repo_num_id: 202 },
          events: [
            {
              event_id: "evt-d1-1",
              seq: 1,
              kind: "task_snapshot",
              tasks: [{ id: 88, session: "sess-88", lodyWorkspaceId: "ws-test", lodyWorkspaceSlug: "demo-team", level: "L2", group: "running", phase: "in-progress", title: "Issue #88 · Cloud D1 sync", revisions: 1, tokens: 12000, progress: { phase: "in-progress", blockers: ["external"], actions: ["unblock"] } }],
            },
          ],
        }),
      }),
      { DB: d1 },
    );
    assert.equal(pushRes.status, 200);

    // 8d. Web UI workspace reads aggregated D1 data with device online + task #88
    const wsRes = await handler({
      request: new Request("https://ui.example.org/api/v1/workspace", {
        headers: { "Cf-Access-Jwt-Assertion": validToken },
      }),
      env: d1Env,
    });
    assert.equal(wsRes.status, 200);
    const ws = await wsRes.json();
    assert.equal(ws.source, "d1");
    assert.equal(ws.devices.length, 1);
    assert.equal(ws.devices[0].status, "online");
    assert.equal(ws.tasks[0].id, 88);
    assert.equal(ws.tasks[0].session, "sess-88");
    assert.equal(ws.tasks[0].lodyWorkspaceSlug, "demo-team");
    assert.equal(ws.tasks[0].lodyWorkspaceId, "ws-test");
    assert.equal(ws.tasks[0].phase, "in-progress");
    assert.deepEqual(ws.tasks[0].progress.blockers, ["external"]);
    assert.deepEqual(ws.tasks[0].progress.actions, ["unblock"]);
    assert.equal(ws.tasks[0].deviceId, enrolled.device_id);

    // An offline edit survives stale heartbeats and leaves the other device untouched.
    sqlite.exec(`INSERT INTO devices(id, name, token_hash, last_seen_at, created_at)
      VALUES ('dev_other', 'Second', 'synthetic', '2020-01-01', '2020-01-01')`);
    const setLimit = (id, maxParallel) => handler({
      request: new Request(`https://ui.example.org/api/v1/devices/${id}/max-parallel`, {
        method: "POST",
        headers: { "Content-Type": "application/json", "Cf-Access-Jwt-Assertion": validToken },
        body: JSON.stringify({ maxParallel }),
      }),
      env: d1Env,
    });
    const workspace = async () => (await handler({
      request: new Request("https://ui.example.org/api/v1/workspace", {
        headers: { "Cf-Access-Jwt-Assertion": validToken },
      }),
      env: d1Env,
    })).json();
    const heartbeat = async (max_parallel) => (await syncHandler(
      new Request("https://devloop-sync.example.workers.dev/v1/sync/push", {
        method: "POST",
        headers: { Authorization: `Bearer ${enrolled.device_token}` },
        body: JSON.stringify({ device: { max_parallel }, events: [] }),
      }),
      { DB: d1 },
    )).json();
    assert.equal((await setLimit("dev_other", 2)).status, 204);
    assert.equal((await setLimit(enrolled.device_id, 7)).status, 204);
    for (const invalid of [0, -1, 2.5, "3", null, Number.MAX_SAFE_INTEGER + 1]) {
      assert.equal((await setLimit(enrolled.device_id, invalid)).status, 400);
    }
    assert.equal((await setLimit("missing", 1)).status, 404);
    assert.equal((await setLimit("%E0%A4%A", 2)).status, 400);
    assert.equal((await heartbeat(4)).desired_max_parallel, 7);
    const pending = await workspace();
    assert.equal(pending.daemon.maxSlot, 4);
    assert.equal(pending.devices.find(d => d.id === "dev_other").desiredMaxParallel, 2);
    assert.equal(pending.devices.find(d => d.id === enrolled.device_id).desiredMaxParallel, 7);
    assert.equal((await heartbeat(7)).desired_max_parallel, 7);
    assert.equal((await workspace()).daemon.maxSlot, 7);

    // Pages may roll out while a database is still on the initial schema.
    sqlite.exec("SAVEPOINT legacy_schema");
    sqlite.exec("ALTER TABLE devices DROP COLUMN desired_max_parallel");
    sqlite.exec("ALTER TABLE tasks DROP COLUMN lody_workspace_slug");
    sqlite.exec("ALTER TABLE tasks DROP COLUMN lody_workspace_id");
    sqlite.exec("ALTER TABLE tasks DROP COLUMN progress_json");
    const legacyRes = await handler({
      request: new Request("https://ui.example.org/api/v1/workspace", {
        headers: { "Cf-Access-Jwt-Assertion": validToken },
      }),
      env: d1Env,
    });
    assert.equal(legacyRes.status, 200);
    const legacy = await legacyRes.json();
    assert.equal(legacy.tasks[0].session, "sess-88");
    assert.equal(legacy.tasks[0].lodyWorkspaceSlug, undefined);
    assert.equal(legacy.tasks[0].lodyWorkspaceId, undefined);
    assert.equal(legacy.tasks[0].progress, undefined);
    const legacyDevice = legacy.devices.find(d => d.id === enrolled.device_id);
    assert.equal(legacyDevice.maxParallel, 7);
    assert.equal(legacyDevice.desiredMaxParallel, undefined);
    assert.equal("token_hash" in legacyDevice, false);
    assert.equal((await setLimit(enrolled.device_id, 0)).status, 400);
    const legacyLimitRes = await setLimit(enrolled.device_id, 5);
    assert.equal(legacyLimitRes.status, 503);
    const legacyLimitBody = await legacyLimitRes.json();
    assert.equal(legacyLimitBody.code, "migration_required");
    assert.match(legacyLimitBody.error, /0003_device_limit\.sql/);
    sqlite.exec("ROLLBACK TO legacy_schema; RELEASE legacy_schema");

    // Wrapped Cloudflare D1 missing-column errors also return 503; other D1 errors return structured JSON 500.
    const makeFailingDb = (err) => ({
      prepare() {
        return {
          bind() { return this; },
          async run() { throw err; },
        };
      },
    });
    for (const d1Err of [
      new Error("D1_ERROR: no such column: desired_max_parallel: SQLITE_ERROR"),
      new Error("D1_ERROR", { cause: new Error("no such column: desired_max_parallel") }),
    ]) {
      const wrappedRes = await handler({
        request: new Request(`https://ui.example.org/api/v1/devices/${enrolled.device_id}/max-parallel`, {
          method: "POST",
          headers: { "Content-Type": "application/json", "Cf-Access-Jwt-Assertion": validToken },
          body: JSON.stringify({ maxParallel: 5 }),
        }),
        env: { ...d1Env, DB: makeFailingDb(d1Err) },
      });
      assert.equal(wrappedRes.status, 503);
      assert.equal((await wrappedRes.json()).code, "migration_required");
    }
    const lockedRes = await handler({
      request: new Request(`https://ui.example.org/api/v1/devices/${enrolled.device_id}/max-parallel`, {
        method: "POST",
        headers: { "Content-Type": "application/json", "Cf-Access-Jwt-Assertion": validToken },
        body: JSON.stringify({ maxParallel: 5 }),
      }),
      env: { ...d1Env, DB: makeFailingDb(new Error("D1_ERROR: database is locked")) },
    });
    assert.equal(lockedRes.status, 500);
    const lockedBody = await lockedRes.json();
    assert.equal(typeof lockedBody.error, "string");
    assert.equal(lockedBody.error.includes("database is locked"), false);

    // 8e. Revoking device from Web UI removes it and blocks sync worker with 401
    const revRes = await handler({
      request: new Request(`https://ui.example.org/api/v1/devices/${enrolled.device_id}`, {
        method: "DELETE",
        headers: { "Cf-Access-Jwt-Assertion": validToken },
      }),
      env: d1Env,
    });
    assert.equal(revRes.status, 204);
    assert.equal((await setLimit(enrolled.device_id, 1)).status, 404);

    const blockedPush = await syncHandler(
      new Request("https://devloop-sync.example.workers.dev/v1/sync/commands", {
        headers: { Authorization: `Bearer ${enrolled.device_token}` },
      }),
      { DB: d1 },
    );
    assert.equal(blockedPush.status, 401);
  }

  console.log("CLOUDFLARE PAGES FUNCTIONS TESTS PASSED (8/8)");
} finally {
  fs.rmSync(tmpDir, { recursive: true, force: true });
}
