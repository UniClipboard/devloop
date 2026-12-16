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

## Deployment contract

Run one daemon per repository. Give each its own relay scope, secrets,
service directory, database, reports and configured Lody target. The capacity
limit applies per process. Size the combined limits for the host.
For [managed Gate 3](gate3.md), the service takes over worker launches
after claim and uses a dedicated evidence clone. The coordinator-only
instructions below apply when Verifier is unset.
The repository owns claim,
planning, implementation, verification, merge and release policy. A dedicated
repository webhook sends Issues events to the Cloudflare Worker. The relay
verifies the raw signature, hook, repository, open issue, exact label and
numeric sender. Only the configured operator can request intake. Each issue
has one durable slot. Repeated labels and redeliveries do not create new work.
The relay stores issue numbers, delivery IDs, timestamps and lease state.
Keep its profile stable. A change to SCOPE selects a different Durable Object.

1. Check the default branch and repository guide. Run the authorized read-only
   scan. Check for competing dispatchers and existing owners. Do not enable
   overlapping schedules. An already managed item requires the repository
   recovery procedure.
2. Copy the Worker and Wrangler profile to a private directory. Follow the
   [repository hook setup](v1.md#repository-webhook-pilot) with a new service
   name. In SCOPE omit Issue, use Label `devloop`, and add Operator
   with the authorized numeric GitHub user ID. Use a dedicated random webhook
   secret and consumer secret. Activate only after validating the ping.
3. In the worker profile replace Installation and Issue with HookID and
   Operator. Match the relay scope and origin. Pin the workspace, machine,
   agent config and absolute CLI argv. Supply DEVLOOP_CONSUMER in a private
   environment. The public API reads need no GitHub writer token.
4. Build both binaries from the same reviewed revision. Install them together
   outside the target checkout. Make devloop available on the coordinator
   and worker PATH too. Install Git and authenticated gh. Set DEVLOOP_BOT_LOGIN,
   DEVLOOP_BOT_ID, DEVLOOP_APP_ID and the optional DEVLOOP_CUTOVER in each
   environment as described in [Actions](actions.md). The daemon strips
   DevLoop variables from its Lody invocation. Configure agents separately.
   The scanner receives public policy settings and needs read access only.
   Keep App keys and merge credentials out of the service.

   On macOS use a user LaunchAgent with a private working directory,
   RunAtLoad, KeepAlive and a restart throttle. Supply the standalone CLI
   endpoints from the signed-in account. Never pass a parent session.
   The daemon runs its sibling devloop with --repo OWNER/NAME scan. No
   target checkout is executed. Any scan diagnostics prevent admission.

   ```sh
   go build -o devloop ./cmd/devloop
   go build -o devloopd ./cmd/devloopd
   ./devloopd -max-parallel 4 -config worker.json -state intake.sqlite -report status.json -poll 60s dispatch
   ```

5. Apply the label to each selected issue as the configured operator.
   Match the delivery GUID, Acknowledged flag, issue key and session ID.
   Open the coordinator to check its actual worktree, scan, enrollment,
   confirmed lease and child receipt. The coordinator reads AGENTS.md, follows
   devloop --help and obtains any required human approval. The daemon never supplies
   approval or starts a coding worker directly.
6. Audit the App history, exact PR head, checks and merge independently.
   Inspect `status-<number>.json` for each issue. The shared report shows
   the latest change. SQLite remains authoritative.

## Admission

Stop the old daemon and back up SQLite before upgrading. Startup removes the
single-slot index and retains existing sessions. Run one service per profile.
Persist and acknowledge each delivery before scheduling. On startup, after
relay recovery, and every two minutes using conditional `If-None-Match`
requests (falling back to five minutes without an ETag), the dispatcher also
reconciles open repository issues carrying `devloop` (excluding issues with
`blocked:*` or active non-triage `status:*` labels) that are absent
from local `intake`. Before queueing any reconciled issue, it verifies the
pinned numeric repository ID and inspects the issue's full `/events` timeline
to confirm that the latest `labeled`/`unlabeled` event for `devloop`
was `labeled` by the configured numeric `Operator`. Reconciled entries record
`github-event-<id>` with `Acknowledged: false`, deduplicate against late
webhook deliveries, and never require manual webhook redelivery or relabeling.
Existing SQLite state pinned to the legacy `devloop-dispatch` label migrates
automatically in place to `devloop` when all other profile fields match.
The oldest offered
issues start first. Only a revision-zero create offer qualifies. A historical
issue awaiting repository policy stays pending and is checked again after
five minutes when capacity exists. No relabeling is required.

The positive `-max-parallel` limit defaults to four. A saved
[device limit](web-ui.md#per-device-admission-limits) overrides this fallback
and persists across offline restarts. Lowering the limit leaves existing
sessions intact. Admission resumes when the active count falls below the
limit. Raising it allows queued work to be reconsidered on the next poll.

Count starting and bound
issues, including uncertain starts. Reserve capacity atomically before calling
Lody. Each coordinator uses its own repository session and worktree. Child
sessions do not consume an extra issue slot. Closure releases capacity without
proving delivery. Decision, visual and manual test holds also release capacity.
Planning requires a finished coordinator turn before releasing capacity.
An externally resumed issue keeps its session and counts again on observation.
This can temporarily exceed the admission limit. Never terminate existing work.
Recheck every five minutes or 90 seconds per tracked issue, whichever is longer.
The process budget defaults to eight hours per supervised start.

## Recovery and acceptance

Run `go vet ./...`, `go test ./cmd/devloopd/...` and `python3 e2e/run.py`. The
dispatch fixture exercises migration, duplicate leases, a local scan, limits of
two and four, waiting, resumption, closure, missed-webhook reconciliation while
the relay returns 302 (including non-operator rejection, PR filtering, ETag 304
and late redelivery deduplication). The JSON receipt records eight distinct
starts across restarts and the state of each issue after each step. The fixture
does not exercise a hosted sender, repository policy, Lody GUI or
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

## Automatic relay updates

[Deploy relay Worker](../.github/workflows/worker.yml) updates an existing
deployment. Complete the initial setup above first. Set the GitHub Actions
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
