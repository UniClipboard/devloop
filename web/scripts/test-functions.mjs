import assert from "node:assert/strict";
import { webcrypto } from "node:crypto";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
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

  console.log("CLOUDFLARE PAGES FUNCTIONS TESTS PASSED (7/7)");
} finally {
  fs.rmSync(tmpDir, { recursive: true, force: true });
}
