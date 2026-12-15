import { DurableObject } from "cloudflare:workers";

const empty = status => new Response(null, {status});
const bytes = value => new TextEncoder().encode(value);

export class Inbox extends DurableObject {
  // All operations on this one-shot slot are synchronous SQLite operations.
  constructor(ctx, env) {
    super(ctx, env);
    this.sql = ctx.storage.sql;
    this.sql.exec("CREATE TABLE IF NOT EXISTS slot (id INTEGER PRIMARY KEY, delivery TEXT, received INTEGER, lease TEXT, expires INTEGER DEFAULT 0, ack INTEGER DEFAULT 0)");
  }

  accept(delivery) {
    this.sql.exec("INSERT OR IGNORE INTO slot(id,delivery,received) VALUES(1,?,unixepoch())",delivery);
    return this.sql.exec("SELECT changes() AS n").one().n;
  }

  lease() {
    return this.sql.exec("UPDATE slot SET lease=?, expires=unixepoch()+60 WHERE id=1 AND ack=0 AND expires<=unixepoch() RETURNING delivery, received, lease",crypto.randomUUID()).toArray()[0] ?? null;
  }

  acknowledge(id) {
    return this.sql.exec("UPDATE slot SET ack=1 WHERE lease=? AND (ack=1 OR expires>unixepoch()) RETURNING id",id).toArray().length;
  }
}

async function receive(request, env, scope, inbox) {
  const h = request.headers;
  const sig = h.get("X-Hub-Signature-256") ?? "";
  if (!/^sha256=[0-9a-f]{64}$/.test(sig)) return empty(401);
  if (Number(h.get("Content-Length")) > 1048576) return empty(413);
  const body = await request.arrayBuffer();
  if (body.byteLength > 1048576) return empty(413);
  const key = await crypto.subtle.importKey("raw",bytes(env.WEBHOOK),{name:"HMAC",hash:"SHA-256"},false,["verify"]);
  const digest = Uint8Array.from(sig.slice(7).match(/../g), x => parseInt(x,16));
  if (!await crypto.subtle.verify("HMAC",key,digest,body)) return empty(401);
  if (h.get("X-GitHub-Hook-ID") !== String(scope.HookID)) return empty(403);
  if (h.get("X-GitHub-Event") !== "issues") return empty(204);
  let p;
  try { p = JSON.parse(new TextDecoder().decode(body)); } catch { return empty(400); }
  if (p?.repository?.id !== scope.Repository || p.repository.full_name !== scope.Name || p.installation) return empty(403);
  if (p.action !== "labeled" || p.issue?.number !== scope.Issue || p.issue.pull_request || p.label?.name !== scope.Label) return empty(204);
  const id = h.get("X-GitHub-Delivery") ?? "";
  if (!/^[a-zA-Z0-9-]{1,80}$/.test(id)) return empty(400);
  return empty(await inbox.accept(id) ? 202 : 204);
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
      return Response.json({ID:row.lease,Event:{...scope,Version:1,Delivery:row.delivery,Received:row.received}});
    }
    const match = path.match(/^\/v1\/leases\/([a-f0-9-]+)\/ack$/);
    if (!match) return empty(404);
    return empty(await inbox.acknowledge(match[1]) ? 204 : 409);
  }
};
