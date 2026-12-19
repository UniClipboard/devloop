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
approval rules remain in effect. In dispatch mode, managed verifier profiles, remote relays and
terminal fallback are unsupported. Omit `Backend` for existing Lody profiles.

The daemon reserves capacity before creating an independent worktree with
setup skipped. It records the worktree ID and instance identity, then starts
a blank chat. A blank chat may be absent from the agent catalog. The launch
receipt must bind the chat to the new worktree, the catalog must contain no
conflicting agents and the addressed chat must have empty history. The daemon
records the session and prompt digest before sending. It stores the accepted
request ID in `UserTurnID`. An interrupted start retains its reservation during recovery.

A successful observation requires the original request, an exclusive successful
turn, a unique matching local chat and complete history with the original prompt
and a final reply. Ambiguous, truncated or unavailable evidence cannot establish
completion. Resume a bound wait using the same profile and database. The
daemon never resends on a timeout. A reply alone grants no lease and cannot
prove delivery. The repository workflow still controls closure and release.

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

See [managed Orca verification](gate3.md#managed-orca-verification) for the
separate `gates` profile and deployment restrictions. The rehearsal below
incurs a real chat turn. Select a disposable local Orca Git repository.
It imports synthetic Git objects without updating the default branch, creates
a worktree, then removes the worktree and test branch. Unreferenced objects
remain until Git garbage collection.

```sh
python3 e2e/orca_gates.py --workspace "$TEST_REPO_ID" --repo example/project \
  --cli "$ORCA_CLI_COMMAND" --agent codex
```

The test uses temporary Ed25519 keys, simulated GitHub and Lody transports,
the Go transition writer, a real Orca chat and a local static resource check.
It rejects wrong keys, legacy IDs, wrong generations and stale candidates.
It forces a resource failure before retrying with the same turn. It checks
the published Git blob, App transition, restart and cleanup. Inspect
`artifacts/e2e/orca-gates-*/receipt.json` for the binary hash, session and
turn hashes, resource digest and outcome. This test does not establish
production account isolation, hosted App authorization or native UI coverage.

### Two real Orca roles on macOS

Use two new disposable Git repositories. Both agents need chat support.
The implementation agent needs local Git and the installed DevLoop CLI.
This exercise costs two real turns. Use a synthetic origin and disable pushes.

```sh
pair=$(mktemp -d /tmp/devloop-dual.XXXXXX)
repo="devloop-fixture/$(basename "$pair" | tr A-Z a-z)"
for role in impl review; do
  git init -qb main "$pair/$role"
  git -C "$pair/$role" -c user.name=Fixture -c user.email=test@example.invalid commit --allow-empty -qm seed
  git -C "$pair/$role" remote add origin "https://github.com/$repo.git"
  git -C "$pair/$role" config remote.origin.pushurl /dev/null
  orca repo add --path "$pair/$role" --json > "$pair/$role.json"
done
python3 e2e/orca_gates.py --repo "$repo" --cli "$ORCA_CLI_COMMAND" \
  --implementation-workspace "$(jq -r .result.repo.id "$pair/impl.json")" \
  --workspace "$(jq -r .result.repo.id "$pair/review.json")" \
  --implementer codex --agent opencode
```

The implementation commits a sample file. The fixture checks its bytes and
parent, publishes Gate 2 through the isolated writer and returns confirmation
to that turn. The service validates its exact response. The verifier runs in
the other clone at the same commit. A forwarding launcher applies macOS user
immutable flags before chat launch and tests that append and creation fail.
The file owner can clear these flags. Production requires separate protected
accounts and signing infrastructure. Neither rehearsal uses a hosted PR.

The script checks expired leases before both roles, refuses legacy pins and
an empty service database, then checks both session hashes, the verification
turn and the Gate 3 blob. After success, verify both repositories have only
their main worktree, hide both disposable registrations with
`orca repo hide --repo id:ID` and discard the temporary clones. On interruption
inspect the exact test identities before clearing any flags or branches.

The dual rehearsal uses a local SSH stand-in. Before claim it evaluates
both gates for the planned path. Gate 2 reuses the implementation clone
grant in a linked worktree. Managed Gate 3 exports from the service clone.
Without its own grant, the service reports `capability_unavailable` and
prints placement details before creating a verifier. The fixture grants
only that additional source and compares the two archive digests. The
read-only review checkout remains unauthorized for transfers.
