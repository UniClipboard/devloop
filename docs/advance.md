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

New direct Orca dispatches follow the workflow by default. The pinned
operator's enrollment event selects the issue. App-confirmed state and
policy determine eligibility for each step. Enrollment alone grants no
lease or approval. Set `"AutoAdvance": false` for explicit single-turn
dispatch. Pin `Issue` to restrict the profile to one issue.
The dispatcher persists the continuation marker on first insertion.
Existing single-turn rows stay single-turn across upgrades and redelivery.
Previously explicit `true` profiles keep their behavior. Preserve the same
database and profile. A fresh database has no local history.
Stop the process to pause dispatch and preserve its database for restart.

The sibling CLI exposes `devloop advance-status NUMBER`. It replays verified
App events and derives one step or a wait reason using repository policy,
holds, projection, lease and candidate checks. The service checks the original
enrollment event, worktree, chat, request completion and ordered prompt
digests before sending. It records a revision-specific request ID for
acquisition. A different acquisition, expired lease or unconfirmed
identity cannot authorize implementation. Keep the chat exclusive.

Orca 1.4.314 supports the newest 100 entries without a paging cursor.
For a limited read, require a successful owned request, the same exclusive
chat and worktree, and a visible current user prompt followed by a final
assistant message. Compare all visible user prompts with the journal in
reverse order. Each new continuation has a turn number even when the
workflow request ID stays the same. A missing current prompt stops dispatch
with `history_truncated`. An unexpected prompt stops it with `different_turn`.
The hidden prefix cannot be audited. Smoke, cancellation and managed gate
checks still require complete history.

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
original chat for the exact request. Resolve the decision through the App.
A confirmed transition to the next step or a later confirmed decision
unblock resumes observation without a wake file. A local grant alone does
not establish App approval. Recheck clone permissions before transfer.
The daemon records human reasons in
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

## Upgrade and history failure scenarios

- A fresh operator dispatch follows the workflow without a second switch.
  A prior pending row, old binding, explicit single step or changed actor
  must never acquire that behavior during recovery.
- A truncated prefix may hide previous turns. Require the exact owned request,
  exclusive session and an intact current prompt and reply before continuing.
  Refuse missing anchors, shared or fenced requests and foreign input.
- Only a matching confirmed decision can resolve a human wait. A file, an
  unrelated revision or an assistant claim cannot supply consent.

## Live marker acceptance

This opt-in test starts three real marker chats in the current DevLoop
worktree and can incur charges. Run only with operator approval.

```sh
python3 e2e/advance.py --live-current uniclipboard/devloop
```

The adapter maps a synthetic worktree to the selected current checkout and
filters the catalog to its test chat. It requests two history entries to
force real prefix truncation. Launch, send, wait and history use local Orca.
The harness supplies simulated App transitions after marker replies. It
checks original-session continuation, an unavailable App across restart,
human plan approval and explicit single step. It leaves marker chats for
inspection. Share only the printed receipt. This test excludes actual
worktree creation, hosted App writes, implementation and merge.
