# Maintainer-triggered dispatch

## Failures to exclude

- A forged request, wrong actor, different repo, old label or untrusted issue
  text must not select a command, prompt, agent or repository.
- Redelivery, relabeling and process restart must not create another coordinator.
  A crash during create must hold the slot for inspection.
- A closed, assigned, locked or already active issue must not start new coding
  work. Only the repository App can confirm a claim.
- A bound coordinator, worker output, PR and actual integration are different
  evidence. Never mark an issue delivered on CLI acceptance.

- A stale offer, changed label actor, new hold, linked PR, existing ownership
  or incomplete preflight must never launch a coordinator. Continue with the
  next eligible issue when a candidate fails.
- Multiple simultaneous creates must fit the remaining slots. An uncertain
  response must not lose a successful sibling or trigger a second create.
- Missing implementation capabilities must block a managed worker even after claim.
- Give each coordinator its exact issue and numeric prerequisites. Never
  delegate queue selection to the model.

## Deployment contract

Run one daemon per repository. Give each its own scope, secrets, directory,
database and reports. The capacity limit applies per process. Size the
combined limits for the host. See [managed Gate 3](gate3.md) for setup.
Orca dispatch keeps implementation in the assigned session and launches a
new reviewer when Gate 3 requires an independent review. The reviewer
inherits the local Orca profile. The writer authenticates the lease owner's
GitHub login. In managed Lody dispatch, the coordinator ends its turn
after claim. The daemon assigns implementation and any independent review. The repository owns
planning, implementation, verification, merge and release policy.

**GitHub is the workflow bus; a webhook relay (and Cloudflare) is optional.**
Choose one intake transport in `worker.json`:

- **Path A — Direct GitHub-bus polling (recommended default, zero Cloudflare / zero relay).**
  Omit `Relay`, `HookID` and `DEVLOOP_CONSUMER` (see
  [dispatch-direct.json](../examples/dispatch-direct.json)). Pin `Repository`,
  `Name`, `Operator`, `Label: "devloop"` and the local Lody target. The daemon
  discovers open `devloop` issues directly from GitHub using conditional
  `If-None-Match` (`ETag`) requests (`max(poll, 60s)` with an ETag, `max(poll, 2m)`
  without) and verifies each candidate's full `/issues/{n}/events` timeline to
  confirm the pinned numeric `Operator` applied the latest `devloop` label.
  Public discovery can use anonymous requests. Set `DEVLOOP_GITHUB` for
  private discovery or higher limits. Without that override, active issue
  reads use the signed-in GitHub CLI account.
- **Path B — Optional webhook relay (for immediate delivery).**
  Set both `HookID` and `Relay` (`https://...`) in `worker.json` and supply a
  shared `DEVLOOP_CONSUMER` (>= 32 characters). You can self-host the built-in
  Go relay (`devloopd -config relay-dispatch.json -state relay.sqlite -listen 127.0.0.1:8765 relay`
  behind any HTTPS reverse proxy; see [relay-dispatch.json](../examples/relay-dispatch.json))
  **or** deploy the optional Cloudflare Worker (`cloudflare/relay.js`). Both
  implement the same contract: verify the raw HMAC signature, hook ID,
  repository, open issue, exact `devloop` label and numeric `Operator`, store
  one durable slot per issue, and ignore repeated labels or redeliveries. When a
  relay is configured, the daemon still runs missed-delivery reconciliation
  against GitHub as a fallback.

Partial relay configuration (`Relay` without `HookID`, `HookID` without `Relay`,
or `Relay` without `DEVLOOP_CONSUMER`) is rejected at startup.

1. Check the default branch and repository guide. Run the authorized read-only
   scan. Check for competing dispatchers and existing owners. Do not enable
   overlapping schedules. An already managed item requires the repository
   recovery procedure.
2. **Optional webhook relay (skip for Path A direct GitHub polling).**
   - *Self-hosted Go relay (no Cloudflare):* Copy
     [relay-dispatch.json](../examples/relay-dispatch.json) to a private
     directory, replace synthetic IDs, set `DEVLOOP_WEBHOOK` and
     `DEVLOOP_CONSUMER` (>= 32 chars), run `devloopd ... relay` behind an HTTPS
     reverse proxy forwarding `/github/webhook`, `/v1/leases` and
     `/v1/leases/{id}/ack`, and configure a GitHub repository webhook for
     `Issues` events.
   - *Optional Cloudflare Worker:* Copy `cloudflare/relay.js` and
     `cloudflare/wrangler.json` to a private directory. Follow the
     [repository hook setup](v1.md#repository-webhook-pilot) with a new service
     name. In `SCOPE` omit `Issue`, use `Label: "devloop"`, and add `Operator`
     with the authorized numeric GitHub user ID. Use a dedicated random webhook
     secret and consumer secret. Keep `SCOPE` stable (a change selects a
     different Durable Object). Activate only after validating the ping.
3. Prepare `worker.json` outside the repository checkout. For Path A start from
   [dispatch-direct.json](../examples/dispatch-direct.json) (no `Relay`, no
   `HookID`, no `DEVLOOP_CONSUMER`). For Path B add `HookID` and `Relay`
   matching the relay scope and origin, and supply `DEVLOOP_CONSUMER` in a
   private environment. Pin the workspace, machine, agent config and absolute
   CLI argv. Public API reads need no GitHub writer token; private repositories
   can set read-only `DEVLOOP_GITHUB`.
4. Build both binaries from the same reviewed revision. Install them together
   outside the target checkout. Make devloop available on the coordinator
   and worker PATH too. Install Git and authenticated gh. Set DEVLOOP_BOT_LOGIN,
   DEVLOOP_BOT_ID, DEVLOOP_APP_ID and the optional DEVLOOP_CUTOVER in each
   environment as described in [Actions](actions.md). The daemon strips
   DevLoop variables from its Lody invocation. Configure agents separately.
   The scanner receives public policy settings and needs read access only.
   For signed issue histories, configure the repository in `~/.config/devloop/config.toml`
   or set `DEVLOOP_STATE_PUBLIC_KEY` to the trusted
   public PEM or an absolute path readable by the service. The dispatcher
   forwards it to the sibling CLI for scans and gate checks. Single-comment
   intake requires a public key. Each signed history read must verify with it.
   Keep state signing keys, App keys and merge credentials out of the service.
   [Deploy signed state readers](artifacts.md#deploy-signed-state-readers)
   before enabling compact writes.

   On macOS use a user LaunchAgent with a private working directory,
   RunAtLoad, KeepAlive and a restart throttle. Supply the standalone CLI
   endpoints from the signed-in account. Never pass a parent session.
   The daemon runs its sibling CLI with `--repo OWNER/NAME scan --intake NUMBER`.
   Each attempt reads the selected issue and its prerequisites. A diagnostic
   defers that issue and releases the slot for the next candidate. The daemon
   never executes a target checkout for admission.

   ```sh
   go build -o devloop ./cmd/devloop
   go build -o devloopd ./cmd/devloopd
   ./devloopd -max-parallel 4 -config worker.json -state intake.sqlite -report status.json -poll 60s dispatch
   ```

5. Apply the label to each selected issue as the configured operator.
   Match the delivery GUID, Acknowledged flag, issue key and session ID.
   Inspect the issue receipt and the coordinator's worktree, enrollment,
   confirmed lease and implementation receipt. The coordinator reads AGENTS.md, follows
   devloop --help and obtains any required human approval. See
   [Gate 4](gate4.md) for automatic integration and human decisions.
6. Audit the App history, exact PR head, checks and merge independently.
   Inspect `status-<number>.json` for each issue. The shared report shows
   the latest change. SQLite remains authoritative.

### Dispatch one issue

For direct GitHub polling with Lody or Orca, set `"Issue": 42` in the
worker profile to admit only issue 42. Use a fresh database for that
profile. Once its intake is saved, discovery stops scanning the queue.
Restarting it keeps the same scope even when the issue closes
or waits for a decision. All label, ownership and approval checks apply.
Omit `Issue` or set it to zero for repository-wide intake. Relay dispatch
requires repository-wide intake. The parallel limit controls concurrency
and does not restrict which issues may start.

### One-command intake

After a revision-zero offer, use `devloop begin NUMBER [--level MINIMUM]
--plan TEXT --paths FILE...` on the clean default branch commit. Include a
short acceptance check in the plan. Pass a higher minimum level when the
issue requires one. The effective level comes from repository policy and
the planned files. Check the actual diff again before delivery.

Use this path for one outcome without dependencies or releases. It requires
daemon intake, `on_plan`, CI-only Gate 3 and automatic approval and squash.
If the scope needs human approval, independent review, media or additional
capabilities outside the plan, use standard requests from the outset.

The App records `create → ready → claim`. The ready event carries the plan.
Batching uses one workflow run when policy allows it. Otherwise each step
waits for its own confirmation. A confirmed result includes the owner,
generation, revision and outcome (`fix`). If interrupted, inspect the original
run and signed history. Identical arguments reuse matching confirmed steps.
Resolve holds or changed scope before continuing. Never claim twice.

For the first managed Lody implementation with the same agent profile,
the daemon waits for the intake turn to finish, confirms the lease and
continues in the same session and worktree. A separate agent profile still
gets a separate assignment. The worker submits `check` with Gate 2 evidence
and stops. The dispatcher owns verification and integration.

## Repository prompts

Commit any of these optional files to the target repository's default branch.
Review them as agent instructions. Keep credentials out of the files.

| File | When the daemon reads it |
| --- | --- |
| `.devloop/prompts/coordinator.md` | Before dispatch starts the coordinator |
| `.devloop/prompts/implementer.md` | Before a managed implementation or repair turn |
| `.devloop/prompts/verifier.md` | Before an independent managed verification |

For example, put this text in `.devloop/prompts/implementer.md`.

```markdown
Work on {{repo}}#{{issue}}.

Run the repository's end-to-end scenario and attach its receipt to the PR.
```

A nonblank template replaces the role prompt. Include `{{default}}` once to
preserve the built-in instructions. An Orca verifier template must include
it so the reviewer receives the complete scope and output format. Only
`{{repo}}`, `{{issue}}` and `{{default}}` expand. The daemon uses one literal
substitution pass. A worker outside daemon control receives instructions
from its coordinator.

The daemon uses `gh api` with the GitHub Contents API and no ref override.
Enable Contents read access. A 404 or blank file preserves the original prompt
for that role. GitHub can also return 404 for inaccessible private content.
Other read errors, invalid UTF-8, NUL bytes, repeated `{{default}}` markers and
files over 16 KiB stop launch before reservation. Check `prompt_unavailable`
for dispatch or `inspection_required` for standalone gates. Correct the file
or access and retry. An existing implementation assignment survives template
changes. Orca checks the rendered review prompt against its reservation
during recovery. Keep review templates stable until the attempt completes.

Run `python3 e2e/run.py` to check full replacement and default fallback.
Run `python3 e2e/gates.py` to check invalid input, role selection, restart,
template changes and repair. Both commands print a local JSON receipt path.

## Admission

Stop the old daemon and back up SQLite before upgrading. Startup removes the
single-slot index and retains existing sessions. Run one service per profile.
When a webhook relay is configured, persist and acknowledge each delivery before
scheduling; on startup, after relay recovery, and every two minutes using
conditional `If-None-Match` requests (falling back to five minutes without an
ETag), the dispatcher also reconciles open repository issues carrying `devloop`.
When running in direct GitHub-bus mode (no `Relay`, no `HookID`), the dispatcher
makes zero relay calls and runs the same conditional GitHub reconciliation as
its primary intake loop (`max(poll, 60s)` with an ETag, `max(poll, 2m)` without).
In both modes, reconciliation skips issues with `blocked:*` or active non-triage
`status:*` labels or issues already in local `intake`. Before queueing any
discovered issue, it verifies the pinned numeric repository ID and inspects the
issue's full `/events` timeline to confirm that the latest `labeled`/`unlabeled`
event for `devloop` was `labeled` by the configured numeric `Operator`.
Discovered entries record `github-event-<id>` with `Acknowledged: false`,
deduplicate against restarts and late webhook deliveries, and never require
manual webhook redelivery or relabeling.
Existing SQLite state pinned to the legacy `devloop-dispatch` label migrates
automatically in place to `devloop` when all other profile fields match.

### Selecting work before session creation

The GitHub discovery queue supplies candidates. Only a revision-zero `create`
offer for the selected issue qualifies for a new coordinator. Each free slot takes the oldest remaining
candidate by receipt time, then issue number. Slots run concurrently. If a
candidate fails preflight, its slot takes the next candidate in the same round
without waiting for other launches. Completion order may differ from queue order.

1. Reconfirm the latest dispatch label actor from GitHub.
2. Run `devloop --repo OWNER/NAME scan --intake NUMBER` in a fresh process.
   This checks the selected issue, App history, holds, dependencies, linked
   pull requests and legacy ownership. An empty array or any diagnostic
   prevents creation. Recheck the latest label actor after preflight.
   Check the Lody catalog for both the legacy execution-key
   title and the new `#42 [Issue title]` display name. An exact collision in
   the same workspace pauses creation for inspection, even across repositories.
   Recheck the repository identity, issue state, labels,
   lock and assignees before reserving capacity.
3. Reserve the slot in SQLite before invoking Lody. Pass the issue number,
   revision and numeric dependencies to the coordinator. It starts enrollment
   directly. It does not scan the queue or decide which issue to take.

Unconfirmed, changed or blocked offers stay pending. The daemon retries when
capacity exists, normally after five minutes. No relabeling is required.
For `preflight_unavailable`, replay the targeted command above with the same
trusted settings. For `offer_changed`, inspect the issue and linked PRs.
The ordinary `devloop scan` remains a repository-wide diagnostic. Check its
stderr before interpreting an empty result.
A successful preflight is a snapshot. It cannot lock GitHub. The App rechecks
the transition at write time. A coordinator starts with permission to prepare
enrollment only. Scope, required capabilities and approval rules may still
need to be established. Implementation requires a confirmed lease. Managed
implementation also checks current capabilities before starting a worker.

The positive `-max-parallel` limit defaults to four. Set it locally with
`devloop start --max-parallel N` or `dispatch.max_parallel` in `runtime.json`.
Restart the dispatcher to apply a change. Existing sessions keep their
slots. Admission resumes when the active count falls below the limit.

Count starting and bound
issues, including uncertain starts. Reserve capacity atomically before calling
Lody. Each coordinator uses its own repository session and worktree. Child
sessions do not consume an extra issue slot. Closure releases capacity without
proving delivery. Decision, visual and manual test holds also release capacity.
Planning requires a finished coordinator turn before releasing capacity.
An externally resumed issue keeps its session and counts again on observation.
This can temporarily exceed the admission limit. Never terminate existing work.
New admissions get a check on the next poll. Managed work and automatic
integration refresh at the poll interval with a 30-second minimum. A newly
confirmed Gate 3 triggers an immediate review check. With only idle or human
waits, refresh every five minutes or 90 seconds per tracked issue, whichever
is longer.
The process budget defaults to eight hours per supervised start.

## Recovery and acceptance

Run `go vet ./...`, `go test ./cmd/...` and `python3 e2e/run.py`. The
acceptance suite exercises:

- `dispatch`: migration, duplicate leases, a local scan, limits of two and four,
  waiting, resumption, closure, missed-webhook reconciliation while the relay
  returns 302 (including non-operator rejection, PR filtering, ETag 304 and
  late redelivery deduplication).
- `dispatch_direct`: zero-relay, zero-Cloudflare GitHub-bus polling without
  `Relay`, `HookID` or `DEVLOOP_CONSUMER`, verifying operator event filtering,
  PR rejection, ETag 304 conditional polling, admission and restart idempotency.
  With one active session and a limit of three, reject a newly linked PR,
  unresolved legacy ownership, a damaged signed history and a changed operator. Two fake create calls
  must overlap while a third eligible issue stays queued. Inspect
  `simultaneous_creates` and `batch` in the JSON receipt.
- `dispatch_go_relay`: self-hosted Go `devloopd relay` in dispatch mode
  verifying HMAC signature rejection, hook/repo/operator/state filtering,
  per-issue deduplication, restart persistence and end-to-end dispatch admission.

The fixtures do not exercise a hosted sender, repository policy, Lody GUI or
implementation.

For a pause, unload the LaunchAgent. Preserve SQLite and the remote queue.
A starting record without a confirmed binding requires operator inspection.
A bound session waiting on approval, a blocked coordinator or a skipped intake
requires manual follow-up. Reuse the existing session. Do not delete the
database or rotate the hook to retry. Stop the webhook before retiring a
deployment. Reconcile active owners before restoring another scheduler.
The service depends on a signed-in user and available Lody machine. It does
not provide unattended pre-login startup or automatic repair of stuck tasks.

## Parallel admission failure cases

A legacy one-slot database must retain its original binding. A fifth runnable
issue must wait with four active reservations. A decision hold or completed
planning turn must free one slot without losing the session. Resuming the
same issue must never call create again. Missing policy evidence, a missing
scanner, failed reads and unconfirmed starts must not authorize new work.
An unoffered historical issue must stay queued without blocking newer work.

## Optional automatic Cloudflare relay updates

Only applicable if you choose the optional Cloudflare Worker relay in Path B.
[Deploy relay Worker](../.github/workflows/worker.yml) updates an existing
deployment. Complete the optional Cloudflare setup above first. Set the GitHub Actions
repository variables `CLOUDFLARE_ACCOUNT_ID` and `CLOUDFLARE_WORKER_NAME`
to the account and existing Worker. Store a deployment token with Workers
Scripts edit access for that account in the Actions secret
`CLOUDFLARE_API_TOKEN`. Keep `WEBHOOK` and `CONSUMER` in Cloudflare.

A push to `main` that changes `cloudflare/relay.js`,
`cloudflare/wrangler.json` or the deployment workflow builds and deploys
the relay. Matching pull requests run a dry build without deployment credentials.
A Go-only push skips it. The workflow removes the sample
variables, uses the configured name and preserves remote variables with
`--keep-vars`. Missing credentials, a split deployment or missing required
bindings must stop the update. Manage scope changes separately because
the serialized scope determines the inbox identity.

To verify or retry after provisioning, run
`gh workflow run worker.yml --ref main`. Check the Actions result and
the active Cloudflare version. Require 100% traffic and the expected
commit SHA in the version message. Compare the serialized SCOPE with the
previous version privately. An unsigned POST to `/github/webhook` must
return 401. This check does not claim a delivery or start an agent.

### Withdraw an enrollment

Remove the dispatch label. On refresh the dispatcher checks the repository,
open issue, session, workspace, machine, agent and original handled turn.
Lody requires an online machine, idle status, no active turn, no linked sessions
and no confirmed App events. Any confirmed history, including a lease, requires
manual follow-up. Missing evidence, failed turns and uncertain starts retain
capacity. SQLite resolution rejects synthetic rebinding.

To check one task without running discovery or admission, use the same profile,
state and report paths as the dispatcher with matching sibling binaries.

```sh
devloopd -config worker.json -state intake.sqlite -report status.json -stop-issue 42 dispatch
```

A successful command records a local
`stopped` / `cancelled` receipt and retains the deduplication key. Lody sends
no interrupt. [Orca cancellation](orca.md#cancel-a-withdrawn-enrollment)
can steer a verified running chat and waits for completion evidence.
Neither backend writes to GitHub during withdrawal. Concurrent updates must match the
original receipt. Remote observations and the local commit are separate.
Repeat the command to regenerate the issue report after a report write failure.

Run `python3 e2e/cancel.py` and inspect `artifacts/e2e/cancel-*/receipt.json`
for restart, duplicate requests, profile changes, contention and rejected withdrawals.
