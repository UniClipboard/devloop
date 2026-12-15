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
   Never pass a parent session. Keep the service files and environment private.

   ```sh
   go build -o devloopd ./cmd/devloopd
   ./devloopd -config worker.json -state intake.sqlite -report status.json -poll 15s dispatch
   ```

5. Apply the label to one eligible new issue as the configured operator.
   Match the delivery GUID, Acknowledged flag, issue key and session ID.
   Open the coordinator to check its actual worktree, scan, enrollment,
   confirmed lease and child receipt. The coordinator runs the repository
   skill and obtains any required human approval. The daemon never supplies
   approval or starts a coding worker directly.
6. Audit the App history, exact PR head, checks and merge independently.
   The daemon keeps one active coordinator until GitHub reports closure.
   It checks closure every five minutes. A closed issue frees capacity
   without asserting delivery. An idle service polls the relay without a
   model. The process budget defaults to eight hours per supervised start.

## Recovery and acceptance

Run `go vet ./...` and `python3 e2e/run.py`. The dispatch fixture exercises
a local lease, repository read, CLI argument vector and restart. Its expected
outcome is one bound coordinator and unknown delivery. The fixture does not
exercise a hosted sender, repository policy, Lody GUI or implementation.

For a pause, unload the LaunchAgent. Preserve SQLite and the remote queue.
A starting record without a confirmed binding requires operator inspection.
A bound session waiting on approval, a blocked coordinator or a skipped intake
requires manual follow-up. Reuse the existing session. Do not delete the
database or rotate the hook to retry. Stop the webhook before retiring a
deployment. Reconcile active owners before restoring another scheduler.
The service depends on a signed-in user and available Lody machine. It does
not provide unattended pre-login startup or automatic repair of stuck tasks.
