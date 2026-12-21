# Local Orca execution

Use the installed Orca CLI and a signed-in local app. The adapter was exercised
with CLI 1.4.314 and a Codex chat. It passes only HOME and PATH to the CLI and
selects the local environment explicitly. No parent session or bot is required.

## Live acceptance

This command sends a real agent turn and can incur charges. Select a trusted
test repository, its local Orca repository ID and a chat-capable agent.
Check them with `orca repo list --json` and `orca agent installed --json`.

```sh
python3 e2e/orca.py --cli "$(command -v orca)" --workspace "$ORCA_REPO_ID" \
  --repo example-org/demo --agent codex
```

The script builds devloopd and uses a private database and a synthetic issue
number. The `orca-smoke` mode sends only a random marker prompt. It performs
no GitHub discovery, authorization or delivery. The script verifies one reply,
replays altered copies of the receipt and resumes a timed-out wait. It removes
the exact clean worktree by instance identity and checks branch deletion.
A failure leaves local state for inspection. Check the original session before
any further action. Never force removal or retry an uncertain launch.

Share only `artifacts/e2e/orca-*/receipt.json`. It contains hashed identities,
the binary digest, marker and check results. The adjacent files are private.

## Direct dispatch

Start from [the direct profile](../examples/dispatch-direct.json). Set
`Backend` to `orca`, `Machine` to `local`, `Workspace` to the local Orca
repository ID, `Agent` to the chat agent ID and `CLI` to an array containing
the absolute CLI executable path. Use a separate state file. The GitHub
repository name, numeric ID, operator, dispatch label, App lease and human
approval rules remain in effect. For [managed Gate 3](gate3.md), the
reviewer inherits this execution profile by default. Keep the same GitHub
login for the lease owner, Gate 2 submission and workflow request.
Orca dispatch supports direct polling and structured chats. Omit `Backend`
for existing Lody profiles.

The built-in enrollment prompt keeps issue ownership and implementation in
the assigned Orca session and worktree. Within the approved scope, continue
validation, documentation, commits, pushes, PR creation and CI repairs.
Repository tools may create temporary worktrees or snapshots. Required
read-only reviewers may run. Renew the confirmed owner's lease only for the
same generation. These steps require no additional human confirmation.

Respect holds and missing human approvals, including required Gate 1 approval.
Stop on rejected or unconfirmed transitions or unverifiable ownership,
placement or consent. A successful resource preflight with `not_applicable`
and empty profiles allows normal checks without a resource receipt. Obtain
required transfer consent before sending source. Leave independent Gate 3
verification to DevLoop even after local review. For independent verification,
end the implementation turn when the App confirms Gate 2. The daemon
returns the review or execution error to this chat. Follow the
[delivery and recovery rules](gate3.md#returning-an-orca-review).

Run `go test -count=1 -v ./cmd/devloopd -run '^TestOrcaDispatchPrompt$'`
to check these instructions with a local GitHub CLI substitute and a
coordinator template containing `{{default}}`. This checks the rendered
message offline. Live agent decisions require separate observation.

New issue worktrees display `#<number> <title>` in Orca. The display name is optional metadata. The directory, branch and recovery identity remain unchanged.

The daemon reserves capacity before creating a top-level implementation
worktree. Each independent review gets a child worktree at the confirmed
head. Setup is skipped. The daemon records the worktree ID and instance identity, then starts
a blank chat. A blank chat may be absent from the agent catalog. The launch
receipt must bind the chat to the new worktree, the catalog must contain no
conflicting agents and the addressed chat must have empty history. The daemon
records the session and prompt digest before sending. It stores the accepted
request ID in `UserTurnID`. An interrupted start retains its reservation during recovery.

The daemon checks the saved launch binding and the accepted request through
`agent wait`. The implementation chat can leave the catalog after completion.
The daemon checks the live chat before sending a result or repair. A completed
turn alone grants no lease and cannot prove delivery. For review, the
daemon reads only the last assistant message with `agent read --limit 1`.
Resume a bound wait using the same profile and database. The daemon never
resends a request on timeout.

## Recover interrupted starts

Restart with the same profile and SQLite file. The daemon checks the saved
receipt before changing a checkpoint. Only one process can consume the same
ready checkpoint. For direct dispatch, recovery repeats admission and verifies
the original prompt digest before continuing an unsent request.

| Saved reason | Recovery |
| --- | --- |
| `worktree_pending` | Verify the catalog again before creation. |
| `worktree_ready` | Confirm the exact worktree instance and absence of agents before launching a chat. |
| `chat_ready` | Check the persisted launch binding, catalog and blank history before sending. |
| `request_accepted` | Resume observation using the saved request and session. |
| `create_uncertain`, `chat_uncertain`, `send_uncertain` | Preserve the reservation. Inspect the original operation manually. |

A lost mutation response can leave a worktree or a running task. The daemon
never repeats that mutation. Older uncertain receipts retain this behavior.
A failed check on a ready step sets `RecoveryIssue`. Retry with the original
state after restoring access. An unavailable wait leaves the original request
bound. A failed turn cannot establish a successful result.

Run the live command above with `--interrupt` on a POSIX host. The harness
pauses read-only CLI calls and kills only its own daemon process after worktree
creation, after chat launch and twice during request observation. It checks
that all restarts together created one worktree, launched one chat and sent
one marker. The harness injects an unavailable CLI and a failed turn response
separately. It replays uncertain checkpoints against isolated database copies.
Read `state_at_interrupt`, `mutations` and `checks` in the sanitized receipt.

## Cancel a withdrawn enrollment

Use the [single-issue stop command](dispatch.md#withdraw-an-enrollment) or
leave the label removed for dispatcher refresh. Keep the original profile.
The dispatcher checks the repository, open issue, missing label and absence
of App history before steering and again before releasing capacity. A claim
requires separate App handling. No cancellation changes GitHub state.

The local CLI supports cooperative steering of a standalone chat. DevLoop
checks the original request for a running turn and checks the worktree
instance, unique local chat, agent and complete single-user prompt history.
It records a random acknowledgment token and `cancel_uncertain` before
sending one stop instruction with `agent send --now`. The CLI addresses
a session. It cannot atomically target a request or kill a process. Keep
the chat exclusive to this enrollment. A queued instruction may take time.
Completion evidence covers the chat turn only. It cannot prove termination
of detached processes.

| Evidence | Action |
| --- | --- |
| Unconsumed ready checkpoint with no request | Record `not_sent` using a conditional update. |
| Uncertain creation, launch or send | Retain capacity for inspection. |
| Original successful exclusive turn with matching final history | Record `already_done` without sending anything. |
| `cancel_uncertain` with no confirmed request ID | Retain capacity. Never resend. |
| `cancel_pending` | Wait again on the saved pair of request IDs. Never start a new turn. |
| Both requests succeeded in the same chat and the final response matches the token | Record `cooperative_stop` for a shared turn or `completed_before_stop` for two separate turns. |

Timeouts, failed requests, additional user messages and incomplete evidence
keep the reservation. The private receipt retains the original identity,
`Cancellation.RequestID`, token, outcome and UTC request and confirmation
times. Only a conditional transition to `stopped` frees the slot. Repeating
the command on a cancelled task regenerates its report.

### Live cancellation acceptance

This exercise uses three real chats and may incur charges. Select a trusted
local test repository. The harness enables `DEVLOOP_ORCA_CANCEL_SMOKE=1`
only for isolated loopback fixtures with fixed harmless prompts.

```sh
python3 e2e/orca_cancel.py --cli "$(command -v orca)" --workspace "$ORCA_REPO_ID" \
  --repo example-org/demo --agent codex
```

Inspect `artifacts/e2e/orca-cancel-*/receipt.json` for hashed identities,
confirmation order, interruption, negative replays, slot reuse, control chat
and cleanup. Keep adjacent files private. On failure inspect the saved
worktree identities and chats before cleaning up. Never force removal.

## Dispatch one issue

Set a positive numeric `Issue` on the direct Orca dispatch profile and use
a dedicated database. Leave it zero for repository-wide polling. The issue
is part of the persisted profile. Discovery filters unrelated labels before
insertion and the scanner preflights only that issue. Operator provenance,
repository identity, App enrollment and approval checks still apply. Use
one intake owner per issue. Pause competing discovery before adding the label
and verify App enrollment before restoring it. An Orca session must report
any required separate role instead of starting another backend.

To check isolation, run dispatch against an unlabeled test issue while other
issues carry the label. Verify that the fresh intake table stays empty and
that changing the issue with the same database fails profile validation.

## Single-issue verification rehearsal

Use the [Gate 3 runbook](gate3.md) for deployment. Run
`python3 e2e/independent.py` for offline acceptance first.

**The following commands incur live agent calls.** Select a disposable
local Orca repository explicitly. The first command uses a simulated Lody
implementation and one real Orca reviewer. It imports synthetic Git objects
without changing the default branch.

```sh
python3 e2e/orca_gates.py --workspace "$TEST_REPO_ID" --repo example-org/demo \
  --cli "$ORCA_CLI_COMMAND" --agent codex
```

To run two real Orca sessions, select a disposable `devloop-fixture`
repository with one empty seed commit on `main`, a clean working tree and
no other worktrees. Use its registered project name and workspace ID.
The same agent can fill both roles.

```sh
python3 e2e/orca_gates.py --workspace "$TEST_REPO_ID" --repo devloop-fixture/demo \
  --cli "$ORCA_CLI_COMMAND" --agent codex --implementer codex
```

The controller publishes a synthetic PR and Gate 2 after checking the sample
commit. A simulated GitHub transport exercises the real writer. A failed resource command must leave the task unchanged. The
retry uses the same review session. The script checks the published blob,
App event and restart. The two-session rehearsal also checks the parent,
waits for the error and pass turns in the original chat and removes the
clean review child before the implementation worktree. After a failure, inspect the original worktrees before
trying again. Inspect `artifacts/e2e/orca-gates-*/receipt.json` for hashed
session IDs and results. Hosted permissions need separate verification.

## Required CI failures in direct dispatch

Failure cases to replay before deployment:

- L0, batch-capable L1, independent L2, human-approved L3 and custom
  tiers must all route a required failure to the implementer. An implementer
  cannot provide an independent verdict or replace a human decision.
- A stale head, base, generation, attempt or mismatched PR must not wake a chat.
- Advisory failures, duplicate names, absent checks and incomplete or cancelled
  required results cannot justify a repair.
- A hold, expired lease, changed owner, missing implementation evidence,
  busy chat or changed worktree must prevent a send.
- Duplicate polls, interrupted requests and lost send responses must not repeat
  mutations. A planning escalation ends automatic repair.
- Each replacement candidate needs fresh gate evidence on the same PR.

The watcher runs during normal local Orca `dispatch` refreshes. It does not
change the polling interval. It uses the sibling CLI and the configured
`DEVLOOP_STATE_PUBLIC_KEY`. Inspect the same read-only decision with
`devloop --repo example-org/demo ci-status 42`. Use a GitHub CLI login that
matches the implementation owner. The policy must be readable from the
current default branch. The Gate 2 check and any repair must be signed App
events in a compact comment, issue artifact or protected state branch.

All repository risk tiers are eligible, including custom tiers, batch-capable
levels and changes requiring independent or resource-backed verification.
The watcher starts after a signed Gate 2 check. It covers verifying, review
and approved candidates while the PR is open. For direct Orca dispatch,
submit the standard check before waiting for PR CI when Gate 2 permits it.
The standalone `l1 finish` command waits for CI before publishing its batch.
There is no signed candidate to resume during that wait.

Repair invalidates prior gate results from Gate 2 onward. Re-evaluate the
replacement candidate under repository policy. An independent verifier
must still verify it when required. Human decisions, resource permissions
and invariant blocks still apply.

The watcher handles GitHub Actions jobs marked required by GitHub.
It checks the PR association, base and head, run attempt and job identity.
Unsupported providers, incomplete branch rules and inconsistent data stop
automatic repair. A CI-only Gate 3 receipt cannot satisfy GitHub checks.
Approval and integration still require the applicable Gate 4 checks and
human decisions.

The daemon uses the original intake assignment and the App-confirmed
Gate 2 record. The implementation chat can contain extra user turns or
truncated history. It needs no closing token. Before sending a repair,
the daemon checks the same idle session and worktree instance. A repair
cannot switch owner, generation or PR.

The private intake receipt retains the first observed failure for each
reservation in `CIRepairs`. A conditional SQLite write precedes each external
mutation. The App counts the stable problem `required-pr-ci`. A pending
request waits for its exact signed event on subsequent refreshes. Inspect
`ci_request_uncertain` or `ci_repair_unconfirmed` against App history before
intervening. Restore the original session for identity failures. For
`ci_send_uncertain`, inspect the original chat manually. Never repeat the
send automatically. For `ci_accepted`, the saved request ID establishes
admission only. The next refresh checks that request. A fresh candidate
needs its own confirmed evidence. Planning escalation stops repair.

Run `python3 e2e/orca_ci.py` from the repository root. It starts with a
synthetic bound intake and runs the real dispatcher, CLI, signed App writer,
Git evidence and SQLite recovery. A build overlay replaces daemon HTTP
transport. Temporary gh and Orca executables simulate both services.
The redacted trace is in `artifacts/e2e/orca-ci-*/receipt.json`. No live
agent, repository mutation, merge or release is part of this replay.
