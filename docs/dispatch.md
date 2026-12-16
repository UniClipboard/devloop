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

Use this mode only for UniClipboard/UniClipboard. The repository owns claim,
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
   name. In SCOPE omit Issue, use Label `devloop-dispatch`, and add Operator
   with the authorized numeric GitHub user ID. Use a dedicated random webhook
   secret and consumer secret. Activate only after validating the ping.
3. In the worker profile replace Installation and Issue with HookID and
   Operator. Match the relay scope and origin. Pin the workspace, machine,
   agent config and absolute CLI argv. Supply DEVLOOP_CONSUMER in a private
   environment. The public API reads need no GitHub writer token.
4. Install the binary outside the checkout. On macOS use a user LaunchAgent
   with a private working directory, RunAtLoad, KeepAlive and a restart
   throttle. Supply the standalone CLI endpoints from the signed-in account.
   Provide Git, Python 3 and an authenticated gh CLI on the service PATH.
   The private policy checkout tracks trusted main. The daemon verifies its
   origin and clean branch, fast-forwards it and runs the read-only scanner
   without relay or Lody environment variables. A failed scan prevents starts.
   Never pass a parent session. Keep the service files and environment private.

   ```sh
   go build -o devloopd ./cmd/devloopd
   git clone --depth=1 --filter=blob:none --sparse --branch main https://github.com/UniClipboard/UniClipboard.git policy
   git -C policy sparse-checkout set tools/issuebus
   ./devloopd -max-parallel 4 -config worker.json -state intake.sqlite -report status.json -poll 60s dispatch
   ```

5. Apply the label to each selected issue as the configured operator.
   Match the delivery GUID, Acknowledged flag, issue key and session ID.
   Open the coordinator to check its actual worktree, scan, enrollment,
   confirmed lease and child receipt. The coordinator runs the repository
   skill and obtains any required human approval. The daemon never supplies
   approval or starts a coding worker directly.
6. Audit the App history, exact PR head, checks and merge independently.
   Inspect `status-<number>.json` for each issue. The shared report shows
   the latest change. SQLite remains authoritative.

## Admission

Stop the old daemon and back up SQLite before upgrading. Startup removes the
single-slot index and retains existing sessions. Run one service per profile.
Persist and acknowledge each delivery before scheduling. The oldest offered
issues start first. Only a revision-zero create offer qualifies. A historical
issue awaiting repository policy stays pending and is checked again after
five minutes when capacity exists. No relabeling is required.

The positive `-max-parallel` limit defaults to four. Count starting and bound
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

Run `go vet ./...` and `python3 e2e/run.py`. The dispatch fixture exercises
migration, duplicate leases, a local scan, limits of two and four, waiting,
resumption and closure. The JSON receipt records seven distinct starts across
restarts and the state of each issue after each step. The fixture does not
exercise a hosted sender, repository policy, Lody GUI or implementation.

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
same issue must never call create again. Missing policy evidence, a stale
checkout, failed reads and unconfirmed starts must not authorize new work.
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
