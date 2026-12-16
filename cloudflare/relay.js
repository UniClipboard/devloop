import { DurableObject } from "cloudflare:workers";

const empty = status => new Response(null, {status});
const bytes = value => new TextEncoder().encode(value);

export class Inbox extends DurableObject {
  // One slot per issue in dispatch mode. Smoke uses the original single slot.
  constructor(ctx, env) {
    super(ctx, env);
    this.sql = ctx.storage.sql;
    this.sql.exec("CREATE TABLE IF NOT EXISTS slot (id INTEGER PRIMARY KEY, delivery TEXT, received INTEGER, lease TEXT, expires INTEGER DEFAULT 0, ack INTEGER DEFAULT 0)");
    this.sql.exec("CREATE INDEX IF NOT EXISTS slot_pending ON slot(received, id, expires) WHERE ack=0");
  }

  accept(delivery, issue) {
    this.sql.exec("INSERT OR IGNORE INTO slot(id,delivery,received) VALUES(?,?,unixepoch())",issue,delivery);
    return this.sql.exec("SELECT changes() AS n").one().n;
  }

  lease() {
    return this.sql.exec("UPDATE slot SET lease=?, expires=unixepoch()+60 WHERE id=(SELECT id FROM slot WHERE ack=0 AND expires<=unixepoch() ORDER BY received,id LIMIT 1) RETURNING id, delivery, received, lease",crypto.randomUUID()).toArray()[0] ?? null;
  }

  acknowledge(id) {
    return this.sql.exec("UPDATE slot SET ack=1 WHERE lease=? AND (ack=1 OR expires>unixepoch()) RETURNING id",id).toArray().length;
  }
}

async function readBody(request, limit) {
  if (!request.body) return new Uint8Array(0);
  const reader = request.body.getReader();
  const chunks = [];
  let size = 0;
  try {
    while (true) {
      const {done, value} = await reader.read();
      if (done) break;
      size += value.byteLength;
      if (size > limit) {
        await reader.cancel();
        return null;
      }
      chunks.push(value);
    }
  } finally {
    reader.releaseLock();
  }
  if (chunks.length === 1) return chunks[0];
  const body = new Uint8Array(size);
  let offset = 0;
  for (const chunk of chunks) {
    body.set(chunk, offset);
    offset += chunk.byteLength;
  }
  return body;
}

async function receive(request, env, scope, inbox) {
  const h = request.headers;
  const sig = h.get("X-Hub-Signature-256") ?? "";
  if (!/^sha256=[0-9a-f]{64}$/.test(sig)) return empty(401);
  if (Number(h.get("Content-Length")) > 1048576) return empty(413);
  const body = await readBody(request, 1048576);
  if (!body) return empty(413);
  const key = await crypto.subtle.importKey("raw",bytes(env.WEBHOOK),{name:"HMAC",hash:"SHA-256"},false,["verify"]);
  const digest = Uint8Array.from(sig.slice(7).match(/../g), x => parseInt(x,16));
  if (!await crypto.subtle.verify("HMAC",key,digest,body)) return empty(401);
  if (h.get("X-GitHub-Hook-ID") !== String(scope.HookID)) return empty(403);
  if (h.get("X-GitHub-Event") !== "issues") return empty(204);
  let p;
  try { p = JSON.parse(new TextDecoder().decode(body)); } catch { return empty(400); }
  if (p?.repository?.id !== scope.Repository || p.repository.full_name !== scope.Name || p.installation) return empty(403);
  if (p.action !== "labeled" || !Number.isSafeInteger(p.issue?.number) || p.issue.number < 1 || p.issue.pull_request || p.label?.name !== scope.Label) return empty(204);
  if (scope.Operator) {
    if (p.sender?.id !== scope.Operator || p.issue.state !== "open") return empty(204);
  } else if (p.issue.number !== scope.Issue) return empty(204);
  const id = h.get("X-GitHub-Delivery") ?? "";
  if (!/^[a-zA-Z0-9-]{1,80}$/.test(id)) return empty(400);
  return empty(await inbox.accept(id,scope.Operator ? p.issue.number : 1) ? 202 : 204);
}

export default {
  async fetch(request, env) {
    if (request.method !== "POST") return empty(405);
    const scope = env.SCOPE;
    if (!scope?.HookID || !env.WEBHOOK || !env.CONSUMER) return empty(503);
    const path = new URL(request.url).pathname;
    const inbox = env.INBOX.getByName(JSON.stringify(scope));
    if (path === "/github/webhook") return receive(request,env,scope,inbox);
    const auth = bytes(request.headers.get("Authorization") ?? "");
    const expected = bytes("Bearer "+env.CONSUMER);
    if (auth.length !== expected.length || !crypto.subtle.timingSafeEqual(auth,expected)) return empty(401);
    if (path === "/v1/leases") {
      const row = await inbox.lease();
      if (!row) return empty(204);
      return Response.json({ID:row.lease,Event:{...scope,Issue:scope.Operator ? row.id : scope.Issue,Version:1,Delivery:row.delivery,Received:row.received}});
    }
    const match = path.match(/^\/v1\/leases\/([a-f0-9-]+)\/ack$/);
    if (!match) return empty(404);
    return empty(await inbox.acknowledge(match[1]) ? 204 : 409);
  }
};
