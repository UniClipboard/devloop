# Direct Orca continuation

## Failure scenarios

- A completed L2 plan at revision 2 must wake the original chat for ready.
  An unchanged ordinary state must back off across restarts.
- A human plan gate, independent verifier, manual approval, or resource
  consent must stop the coordinator. Resume after confirmed resolution.
- A queued check, busy node or temporary read failure must preserve the wait.
- A lost send response, simultaneous dispatchers, foreign turn, replaced
  enrollment or stale lease must never create a duplicate mutation.
- A single turn profile, withdrawal, pause or cancellation must stop further work.
- Closure without confirmed App delivery must never imply integration.

## Authorization and recovery

Set `"AutoAdvance": true` only in an explicitly authorized direct Orca
dispatch profile. Pin `Issue` for one selected issue. Without that pin the
authorization covers every eligible enrollment for this profile. Use a
dedicated SQLite file and report directory. Do not run a second enrollment
service for the same scope. A profile change cannot upgrade existing
single-turn sessions. Omit the flag to retain single-turn dispatch.
Stop the process to pause dispatch and preserve its database for restart.

The sibling CLI exposes `devloop advance-status NUMBER`. It replays verified
App events and derives one step or a wait reason using repository policy,
holds, projection, lease and candidate checks. The service checks the original
enrollment event, worktree, chat, request completion and ordered prompt
digests before sending. It records a revision-specific request ID for
acquisition. A different acquisition, expired lease, truncated history or
unconfirmed identity cannot authorize implementation. Keep the chat exclusive.

A conditional SQLite update reserves capacity and records
`continuation_uncertain` before sending. Inspect the original session if that
checkpoint persists. Never retry an uncertain mutation. Accepted requests
resume observation after restart. An unchanged step backs off for two,
four and then eight minutes. The coordinator must inspect previous workflow
runs before submitting the same ID and payload. Only the App can confirm it.
The daemon does not submit GitHub mutations or verify an agent's compliance
with instructions before the agent invokes external tools.

The receipt records the next observation in `Advance.Next`. Temporary read
failures, queued checks and pending integration need no model call. A
`DEVLOOP_PENDING` response waits for App confirmation. Use `DEVLOOP_BUSY`
only before submission. A local decision uses `DEVLOOP_HUMAN`. Read the
original chat for the exact request. After resolving it outside the chat,
create an empty regular file at the reported `Advance.WakeFile` to request
another preflight. The file grants no permission. App gates automatically
resume on confirmed transitions. The daemon records human reasons in
`Advance.Notice` and logs each change. It cannot act as an independent
verifier, grant consent, take over a lease, manually merge or publish.

## Offline acceptance

Run `python3 e2e/advance.py` and inspect the printed receipt. The harness
builds both Go binaries, uses loopback issue snapshots with synthetic App
events, and records Orca commands. The script supplies each confirmed
transition after observing its expected dispatch. It does not exercise a
live model, hosted writer, real resource grants or actual integration.
Run `python3 e2e/run.py` for the dispatch regression suite. For a separately
authorized live test, first verify the [Orca smoke profile](orca.md).
