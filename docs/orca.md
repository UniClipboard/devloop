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
verification to DevLoop even after local review.

Run `go test -count=1 -v ./cmd/devloopd -run '^TestOrcaDispatchPrompt$'`
to check these instructions with a local GitHub CLI substitute and a
coordinator template containing `{{default}}`. This checks the rendered
message offline. Live agent decisions require separate observation.

New issue worktrees display `#<number> <title>` in Orca. The display name is optional metadata. The directory, branch and recovery identity remain unchanged.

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

### Restricted local role services

Use this optional transport for managed Orca gates only. The signer runs
`gates` and connects out to two Unix sockets. It exposes no signing socket.
Each `orca-role` service admits only the configured signer UID. The signer
checks the server UID before sending data. Darwin uses LOCAL_PEERCRED and
Linux uses SO_PEERCRED. Other platforms reject the connection.

A request contains exactly `open` or `read`, a space, the hexadecimal SHA-256
of the job key, NUL and expected prompt, then LF and EOF. Each role checks
the numeric repository and name through gh, reads App state independently
and derives the operation locally. The caller cannot select a command,
path, prompt, session, environment or signed payload. Each role keeps its
own SQLite reservation. A read cannot create a missing session. Preserve
all three databases across restarts. Stop and investigate a lost database
or uncertain send before allowing another start.

#### Administrator staging and rollback

1. Authenticate locally through the OS. Provision three distinct standard
   accounts and separate private homes for signer, implementation broker
   and review broker. Restrict each socket directory to its broker and a
   group containing the signer. Give the broker write access and the signer
   search access. Use that group for the socket (0660). Keep databases and
   credentials outside those directories in private storage.
2. Install a reviewed, versioned devloop/devloopd pair, approved launchers
   and profiles under a new root-owned directory. Use absolute canonical
   paths. The service checks root ownership and rejects symlinks and group
   or world writes throughout these paths. Also audit ACLs, dependencies,
   Git configuration, resource plans, PATH and launchd definitions. Use
   separate trusted control clones and a fixed working directory for each
   service. Never execute candidate code on the signer.
3. Give each broker independent repository read access and its own Orca
   runtime and model login. Disable pairing. Restrict the verifier to a
   read-only checkout. Isolate agent processes from broker state, sockets
   and credentials with OS enforcement. A UID identifies every process
   running under it. A shell with broker privileges can impersonate that
   broker. Block deployment if agents can acquire those privileges.
4. Add the following synthetic field to all three managed Orca profiles.
   Pin the repository ID, name, issue, agents and distinct catalog IDs in
   the existing profile. Set the exact attempt from gate-status.

```json
{"Roles":{"Owner":"worker","Generation":1,"Attempt":4,
 "Implementation":{"Socket":"/var/run/example-impl/job","UID":1201},
 "Review":{"Socket":"/var/run/example-review/job","UID":1202}}}
```

5. Add top-level `SignerUID` (for example 1200) and `Role` (`implement`
   or `review`) only to the respective broker profiles. Omit signing
   secrets and resource commands from broker profiles. Start each broker
   under its own service account with the fixed argument vector
   `devloopd -config /absolute/role.json -state /private/state.db orca-role`.
   After Gate 2, stop the brokers and pin `PR`, `CheckRevision`, `Head`,
   `Base` and `Gate2` (receipt SHA-256) inside Roles in all three profiles.
   Restart with the same databases. Inspect stale sockets before removal.
6. Rehearse with synthetic trust first. Verify cross-account key and state
   denial, denied checkout writes, wrong UID rejection and exact evidence.
   Only after isolation passes, generate a fresh key on the protected
   signer. Give only that service the key and independent repository
   credentials for variable reads, evidence publication and dispatch.
   Verify the public fingerprint and App wiring before enabling trust.
   Run the existing one-issue gates command under that service account.
7. To roll back, stop the signer first, then both brokers. Confirm agent
   status separately. Revoke job grants and temporary credentials. Restore
   the prior service definitions and binaries. Preserve databases and
   audit receipts. Remove only sockets and empty directories owned by
   this deployment. Do not switch a live job to a different transport.

#### Reproduction

Add `--roles` to the two-repository exercise above. It uses an explicit Go
build overlay replacing the installation check for a same-UID rehearsal.
Never install this binary. The receipt records `same_uid_overlay`. The
real chats and Unix requests use synthetic GitHub, SSH and trust. The
exercise rejects mismatched Gate 2 pins and checks restart without replay.

Run the separate Linux peer check with a stock build. Match GOARCH to
the local image. Use only the disposable container shown below.

```sh
out=$(mktemp -d)
GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go build -o "$out/devloopd" ./cmd/devloopd
docker run --rm --network none -v "$out:/input:ro" -i golang:1.27.4-bookworm sh -s <e2e/role_peer.sh
```

This check uses real UIDs with equal socket group access. Only the signer
reaches the stub App lookup, which deliberately fails. It tests neither
macOS account isolation nor a production signature.

### Run providers under separate local identities

The optional `cmd/devloop-provider` executable separates the Orca provider
process from its broker. Use five different non-administrator accounts with
private homes under `/Users`. These names are fixed.

| Account | Purpose |
| --- | --- |
| devloopsigner | Gate service, protected key, evidence and dispatch |
| devloopimpl | Implementation broker and its private Orca runtime |
| devloopreview | Review broker and its private Orca runtime |
| devloopcode | Codex provider and its own model login |
| devloopcheck | OpenCode provider and its own model login |

Install the same compiled binary as `runner`, `bin/codex` and `bin/opencode`
beneath `/Library/DevLoopProviders`. Install reviewed native provider binaries
under `providers/codex` and `providers/opencode` in that directory. Use
root ownership and mode 0755 throughout. Check signatures, hashes, ACLs,
parent directories and group memberships. Keep the homes private. Confirm
that neither provider can use any broker group, SSH agent, Docker daemon,
privileged helper or shared credential store.

Run `visudo -cf examples/devloop-providers.sudoers`. Install the reviewed
fragment as root, mode 0440, under the system sudoers include directory as
`devloop-providers`. Refuse an existing file. Validate the combined policy
with `visudo -c` and inspect effective grants for all five accounts. The
only transitions are from each broker to its corresponding provider, for
a version probe or the fixed protocol. No rule targets root.

Restrict each Orca runtime to the protected bin directory and system PATH.
Disable pairing, custom commands, terminal fallback, automatic setup,
project hooks and any alternative provider installation. Inspect actual
process identities after a synthetic launch. Block trust if Orca bypasses
the launcher or starts tools under the broker UID. Keep the runtime and
control clone private. Give the provider only the task checkout and its
own model credentials. Require OS-enforced read-only review access.
Keep untrusted Git configuration out of broker processes. Use isolated
job-scoped credentials for any required implementation publication.

The launcher recognizes Codex app-server and OpenCode ACP. It discards
the host hook configuration emitted by Orca 1.4.314. It rebuilds argv and
environment, changes to the target home and relays only stdin and stdout.
Provider output remains untrusted. This boundary does not inspect protocol
messages or enforce isolation of commands launched by Orca itself. Check
for forwarded secrets, tools, MCP servers and control access separately
before enabling any real job. No other provider mode has been verified.

Stop both runtimes and the signer before rollback. Remove the exact
hash-matched sudoers fragment first and validate the remaining policy.
Check for live provider processes. Remove only the five verified files
and empty directories. Preserve unrelated policies and service state.

#### Reproduce the identity test

Build the image in an empty directory before the offline run.

```sh
d=$(mktemp -d)
printf '%s\n' 'FROM golang:1.27.4-bookworm' \
 'RUN apt-get update && apt-get install -y --no-install-recommends sudo' >"$d/Dockerfile"
docker build -t devloop-runner-fixture:local "$d"
GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go build -o "$d/runner" ./cmd/devloop-provider
cp examples/devloop-providers.sudoers "$d/policy"
docker run --rm --network none -v "$d:/input:ro" -i devloop-runner-fixture:local sh -s <e2e/provider.sh
```

Match GOARCH to the image. The test runs real sudo with five Linux UIDs.
Fixture providers check state access, socket denial, environment, inherited
descriptors and checkout permissions. The last JSON line records the
result. This does not prove macOS service isolation or provider login.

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
events in a compact comment or issue artifact.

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

The default coordinator prompt asks the implementing chat to end its reply
with the following line after App confirmation. Custom coordinator prompts
that replace the default must retain this instruction to enable repair.

```text
DEVLOOP_IMPLEMENTED OWNER GENERATION PR HEAD SHA256
```

Use the lease login, generation, PR number, full candidate SHA and Gate 2
digest. The line alone grants no authority. The daemon checks the original
launch binding, exclusive prompt history, successful request, unique idle
chat and worktree instance. Legacy chats without this evidence, additional
user turns and truncated histories require operator inspection.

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
