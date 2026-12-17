# Architecture

GitHub is the workflow bus and collaboration source of truth. DevLoop runs
completely without Cloudflare: the local Go daemon can poll GitHub directly
using conditional `ETag` requests, or optionally pair with a webhook gateway
(the built-in Go relay with SQLite or an optional Cloudflare Worker) for
immediate delivery. The [V1 pilot](v1.md) uses a Go relay with SQLite and a
single smoke slot; [dispatch mode](dispatch.md) supports both direct GitHub-bus
polling and optional webhook relays.

**Core invariant.** The system should always answer one operational question
after a crash: which confirmed piece of work, if any, owns this agent session?

## Ownership

| Component | Owns | Does not decide |
|---|---|---|
| GitHub (workflow bus) | Issues, PRs, reviews, checks, App transitions and repository history | Local execution capacity |
| Repository policy (`devloop` CLI) | Fixed lifecycle kernel, policy-driven ordered risk tiers, orthogonal `pr_guards`, claim generation, blockers, gates, merge and release authority | Agent process management |
| Gateway (optional: Go `devloopd relay` or Cloudflare Worker) | Authenticating webhook deliveries, minimizing data and durable receipt | Whether an issue is executable |
| Local daemon (`devloopd`) | Direct GitHub polling / relay leasing, reconciliation, capacity, dispatch, recovery and receipts | Whether a repository gate can be waived |
| Executor | Starting and observing a session or turn | Which other issues to work on |

Keep the scheduler deterministic. Model choice belongs in an operator-controlled
execution profile. Never spend model tokens to check an empty queue.

## Delivery path

```mermaid
sequenceDiagram
    participant G as GitHub
    participant R as Relay
    participant D as Daemon
    participant P as Policy
    participant L as Lody
    G->>R: Signed delivery
    R->>R: Verify and persist minimal event
    R-->>G: 2xx
    D->>R: Lease event
    D->>D: Commit local inbox transaction
    D->>R: Acknowledge lease
    D->>P: Read current facts and eligibility
    alt Ineligible or stale
        D->>D: Persist reason and stop
    else Eligible and capacity available
        D->>P: Request claim for observed revision
        P-->>D: Confirm owner and generation
        D->>D: Reserve execution key and record starting
        D->>L: Create session with issue number and title
        L-->>D: Session and turn references
        D->>D: Persist binding before further work
        D->>L: Observe this turn
        D->>P: Report verified result if permitted
    end
```

GitHub receives success only after durable storage. Keep this request short.
A local acknowledgement transfers responsibility to the daemon's durable inbox.
If it is lost, the relay can send the event again. Commit local processing state
before acknowledging. An expired relay lease does not revoke a repository claim.

## Deployment choices

1. **Direct GitHub-bus polling (zero relay, zero Cloudflare).** Run `devloopd dispatch`
   against GitHub directly with conditional `If-None-Match` (`ETag`) polling and
   local SQLite. No public endpoint, webhook secret, tunnel or cloud account is
   required.
2. **Self-hosted Go webhook relay (zero Cloudflare).** Run `devloopd relay` with
   SQLite behind any HTTPS reverse proxy for immediate webhook delivery in either
   smoke or dispatch mode, while keeping GitHub reconciliation as a fallback.
3. **Optional Cloudflare extensions.** Use `cloudflare/relay.js` (Worker + Durable
   Object) as a hosted webhook inbox, or `cloudflare/sync/` + Pages + Access/Tunnel
   for remote multi-device observability. None of these are required to run DevLoop.
4. **Development.** Exercise the same handlers over loopback using synthetic
   deliveries, a temporary SQLite database and a fake executor process.
5. **Later.** Add machines only after demonstrating exclusive repository claims,
   per-machine capacity and recovery when a machine disappears. SQLite alone
   cannot coordinate different machines.

Keep GitHub webhook authentication at the gateway. Authenticate the daemon
separately and scope each consumer to its installation and repository set.
A relay must never hold Lody credentials or receive a machine command.
Use the operator's configured local CLI identity. Keep the gateway, GitHub
writer and executor permissions separate.

## Local durable state

Start with one writer and transactionally enforced uniqueness. These are logical
records, not a required SQL schema.

| Record | Key | Important values |
|---|---|---|
| Inbox | source and delivery ID | normalized event, state, next attempt, reason |
| Task | repository ID and issue number | last observed revision, claim owner, generation, PR link |
| Execution | task, generation, action and candidate | stable key, profile, phase, timestamps, attempt, result |
| Binding | execution key | executor name, workspace, machine, session and turn IDs |
| Receipt | execution key and observation | source revisions, result, evidence digest, measured usage |

Persist the binding and the transition out of `starting` together. A new
delivery is never a reason to overwrite a confirmed binding. Store a unique
active reservation per task. Reconcile it before opening another turn. Keep raw
prompts and webhook payloads out of ordinary logs. Restrict database access to
the service account. Define retention before accepting production data.

## Recovery rules

| Failure | Safe action |
|---|---|
| Host offline | Retain relay events. Re-read GitHub when the host returns. |
| Delivery missed | Reconcile approved repositories at startup and periodically without an LLM. Support explicit redelivery. |
| Delivery duplicated or reordered | Deduplicate delivery IDs, then evaluate current state and the execution key. |
| Claim response lost | Read authoritative history for the original request ID. Never issue a second claim blindly. |
| Crash after recording start intent | Look for the existing session. An uncertain start blocks further dispatch. |
| Existing session unreachable | Keep its binding, retry observation with bounded backoff and surface an operator action. |
| New commit, hold or owner | Stop issuing work under the old revision. Reject stale results. Preserve evidence. |
| Agent reports success | Verify the required external evidence before requesting any transition. |

There is no atomic transaction across SQLite and a CLI process. Do not promise
exactly-once creation. Prefer a visible, recoverable pause over duplicate work.
See [Lody recovery](lody.md#recover-an-uncertain-start).

## Operations

Record event age, claim latency, dispatch latency, queue depth, active sessions,
recovery count and end-to-end duration. Measure token use across all associated
turns when available. Unknown usage remains unknown. Report idle model calls
separately from network polling. A pause switch stops new claims and starts
while preserving pending deliveries and observation of running sessions.
