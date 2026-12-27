# Event and execution contracts

**Dispatch.** The [production contract](dispatch.md) requires a pinned `Operator`
and `Label: "devloop"`. GitHub is the workflow bus: a webhook relay is optional.
When `Relay` and `HookID` are omitted (direct GitHub-bus mode, no
`DEVLOOP_CONSUMER` required), the dispatcher discovers open `devloop` issues
directly via conditional `If-None-Match` (`ETag`) GitHub API polling after
verifying the repository ID and confirming from the issue event timeline that
the pinned `Operator` applied the latest `devloop` label event. When both
`Relay` and `HookID` are configured (using either the self-hosted Go
`devloopd relay` or the optional Cloudflare Worker), the relay verifies the
signature, hook, repository, open issue, exact `devloop` label and numeric
`Operator`, holds one durable slot per issue, supplies the matching `Issue` on
each lease, and still uses GitHub reconciliation to recover missed deliveries.
Partial relay configuration (`Relay` without `HookID`, `HookID` without `Relay`,
or `Relay` without `DEVLOOP_CONSUMER`) is rejected at startup. Discovered
entries from GitHub reconciliation use `github-event-<id>` with
`Acknowledged: false` and deduplicate against restarts and late leases. The
intake key is repository ID, issue number and intake. Coding generations and
gates remain inside the target repository. Only the smoke variants use a fixed
reply.

Each available slot runs a separate `scan --intake NUMBER` before reservation.
Only one exact revision-zero `create` offer with no diagnostics allows a start.
A failed read blocks that candidate, including any issue that depends on it.
Unrelated candidates can proceed in the same round. The App still authorizes
ownership and every transition.

**Integration.** [Gate 4](gate4.md) distinguishes a human decision, automatic
policy, a submitted request, a confirmed merge and an external merge. The
automatic request has a separate `automatic_token` and no human confirmation.
The serialized App writer recomputes the decision against the current signed
revision and checks the actor, policy and candidate. GitHub merge observations
alone cannot change signed history.

**Implemented relay and smoke subset.** See the [runbook](v1.md) for smoke
acceptance and [dispatch](dispatch.md) for dispatch relay acceptance.
The Go relay (`devloopd relay`) accepts signed `issues.labeled` payloads up to
1 MiB in either smoke mode (`Issue > 0`, App installation or repository hook)
or dispatch mode (`Operator > 0`, `Issue == 0`, `HookID > 0`, `Label == "devloop"`,
one durable slot per issue returning `202` on first acceptance and `204` on
duplicates).
A lease returns ID and Event. Event contains Version=1, Installation or HookID,
Operator (in dispatch mode), Repository (numeric ID), Name, Issue, Label,
Delivery and Received (Unix seconds).
The relay fixes the action and scope before enqueueing. The worker compares
the scope with its own profile. A repository hook requires the configured X-GitHub-Hook-ID, its own HMAC
secret and no App installation. It uses candidate hook-<id>. Never rotate
hooks to retry an uncertain start. The smoke key uses generation 1 and
action smoke without a claim. The worker receipt uses the fields documented
in the runbook. The production claim and coding examples below are future work.

**Draft production contract.** All examples are synthetic. The three files show successive
boundaries. They are neither raw GitHub payloads nor Lody configuration files.

## 1. Ingest a delivery

Proposed relay API for the pilot:

| Operation | Result |
|---|---|
| `POST /github/webhook` | Accept a signed GitHub delivery and persist the normalized event. |
| `POST /v1/leases` | Atomically lease one available record to an authorized consumer. Return a lease ID, expiry and event, or 204 when empty. |
| `POST /v1/leases/{id}/ack` | Confirm durable local receipt. A repeated acknowledgement by the same consumer is harmless. Reject expired or foreign leases. |

Use TLS. Bound the request size. Validate `X-Hub-Signature-256` against the
original bytes using the configured webhook secret and a constant-time comparison.
Reject unauthorized sources before creating work. Check installation and numeric
repository IDs against operator configuration. Read `X-GitHub-Event`,
`X-GitHub-Delivery` and the payload action. Store only the required routing
fields. Never forward arbitrary request text as instructions.

Return a successful response within GitHub's delivery window after durable
acceptance. Return success for a known duplicate or an intentionally ignored,
authenticated event. Reject malformed input. Surface storage failures. Operators
must be able to identify missed events and request redelivery.

See GitHub's [webhook best practices](https://docs.github.com/en/webhooks/using-webhooks/best-practices-for-using-webhooks),
[signature verification](https://docs.github.com/en/webhooks/using-webhooks/validating-webhook-deliveries)
and [failed delivery guidance](https://docs.github.com/en/webhooks/testing-and-troubleshooting-webhooks/handling-failed-webhook-deliveries).

The initial [normalized event](../examples/ready.json) covers only
`issues.labeled`. It identifies a resource to refresh. The label itself is
insufficient authorization. For the first pilot, accept only an explicitly
selected test issue. Ignore pull requests presented as issues. Treat an unknown
schema version as unsupported. Do not guess missing IDs.

## 2. Reconcile and reserve work

1. Load the repository by stable ID. Resolve its current name and trusted
   default branch. Reject an unexpected installation or repository transfer.
2. Read authoritative facts through the repository adapter. Check scope, holds,
   existing ownership, active PRs, dependencies and local capacity. Do nothing
   when facts cannot be confirmed.
3. Persist a stable request ID and expected revision before requesting ownership.
   Confirm the resulting owner and generation. For the smoke fixture, simulate
   this protocol locally. Never invent production ownership.
4. Reserve the execution key and active task slot transactionally. Revalidate
   the claim and holds immediately before launch. A race lost to another owner
   produces no session.
5. Generate the [launch request](../examples/launch.json) from trusted policy
   and a local profile. The example fixture returns revision 7 and generation 3.
   Neither comes from the webhook.

Two identifiers solve different problems. A delivery ID deduplicates transport.
An execution key identifies work across many different deliveries.

```text
<repository-id>:<issue-number>:<generation>:<action>:<candidate>
202:42:3:implement:initial
```

For a later repair, bind the candidate to the PR number, exact head SHA and
confirmed repair round. The same failed run observed twice must reuse the
same key. Treat an approved new repair round separately. An ordinary comment,
a new label or a retry counter must not generate a new execution.

## 3. Execute and observe

The minimal executor must support start and observe. Design later operations
around real executor capabilities.

| Operation | Required behavior |
|---|---|
| Start | Accept a validated launch request. Return a durable binding or classify the outcome as rejected or uncertain. |
| Observe | Read the bound turn without adding a prompt. Distinguish running, waiting, finished and unknown. |
| Resume | Later, send one authorized follow-up to an existing session and record the new turn. |
| Cancel | Later, target the confirmed active turn. Recheck the outcome before releasing capacity. |

The coordinator owns retries. An executor must not silently start a replacement.
A bound session may span multiple turns. Match each result to the expected turn,
generation and candidate before using it.

```mermaid
stateDiagram-v2
    [*] --> Reserved
    Reserved --> Starting: persist intent
    Starting --> Bound: persist session and turn
    Starting --> Uncertain: missing or ambiguous response
    Uncertain --> Bound: confirmed match
    Uncertain --> Stopped: operator resolves
    Bound --> Waiting: needs input
    Waiting --> Bound: authorized continuation
    Bound --> Checking: terminal observation
    Checking --> Finished: evidence accepted
    Checking --> Stopped: failed or stale
    Finished --> [*]
    Stopped --> [*]
```

These are local execution phases. Never project them directly onto GitHub labels.

## 4. Record the outcome

The [example receipt](../examples/receipt.json) shows the manual GUI smoke
test. A human supplies the GUI observation. An unattended run must leave that
field unknown until someone checks it. Count matching sessions independently.
A CLI exit code of zero proves neither completion nor GUI visibility.

Use `passed`, `failed`, `blocked`, `cancelled` or `unknown` for the observed
outcome. Preserve the first failure. Production evidence needs the exact source
revisions, command identity, environment, start and finish times, artifact
location and digest. Redact user content. A completed turn can still fail
acceptance. The repository policy makes the final transition decision, including policy-driven ordered risk tiers (`levels.tiers`), orthogonal `pr_guards` (`require_pr_media`, `require_human_gate4`), and Gate 4 human approval confirmation. See [Policy v2](policy-v2.md).
