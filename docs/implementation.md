# Implementation handoff

## Current state

The repository started as a documentation-only design. No daemon, gateway,
database, agent integration, tests or deployment have been implemented. We
confirmed that a CLI-created Lody session appears in the desktop GUI and that
its status can be queried. The [operator guide](lody.md) records that boundary.

The next contributor can start here without access to the original conversation.
First inspect the current tree and recent commits. Update this status as actual
milestones land.

## First change to make

**Prove one local delivery produces one durable execution.** Work in this
repository. Use the [event](../examples/ready.json), [expected launch](../examples/launch.json)
and [receipt shape](../examples/receipt.json). No live account is needed.

1. List failure cases from the matrix below. Define a temporary directory,
   isolated database and a fake CLI executable that counts starts and returns
   synthetic session metadata. Prevent accidental use of real credentials.
2. Initialize a Go module at `github.com/UniClipboard/devloop`. Choose and
   document a maintained SQLite driver for the intended platforms. Keep the
   first program small. A suggested entry is `cmd/devloopd`.
3. Add a local replay command. Read a normalized event from a file. Resolve
   only repository 202 and issue 42 through a fixture policy. Simulate a
   confirmed claim at revision 7, generation 3. Refuse every other target.
4. Persist the event and unique execution reservation. Invoke the fixture CLI
   as a subprocess. Persist the returned binding, observe its turn, and emit
   a redacted machine-readable receipt. Leave GUI verification unknown in CI.
5. Repeat the delivery and restart the process with the same database. Assert
   one start across runs. Inject a lost create response after the fake CLI
   records a session. Recover by observation or pause without another start.
6. Commit a repeatable end-to-end runner and document the actual command,
   artifact path and expected exit codes. Keep generated state out of Git.

Suggested interface for that first change, **not available yet**:

```bash
go run ./cmd/devloopd replay --event examples/ready.json \
  --state ./tmp/replay.sqlite --profile fixture
```

No plugin framework, cloud account, web dashboard, remote execution protocol,
parallel worker pool or second executor is needed for this change.

## Milestone sequence

| Step | Deliverable | Exit evidence |
|---|---|---|
| M0 | Replay with SQLite and fake CLI | Repeatable receipt and one launch across duplicate deliveries and a restart |
| M1 | Real Lody smoke profile | A clean terminal outside Lody starts one visible session. The operator verifies the selected workspace and exact reply. |
| M2 | Signed webhook handler and durable relay | A dedicated test issue triggers a Lody smoke turn. The machine can be offline at delivery. An invalid signature never reaches execution. |
| M3 | Repository policy adapter in shadow mode | Decisions compared with current repository state, including rejection reasons. No real claims or agent starts. |
| M4 | Authorized pilot and schedule replacement | One confirmed claim, one isolated session, verified evidence, documented rollback and no competing dispatcher |
| Later | CI continuation, other executors and additional machines | Each addition passes the same end-to-end contract with its own failure scenarios |

For M2, configure a dedicated GitHub App installation or webhook in an authorized
test repository. Select only issue events initially. Bind one numeric repository
ID and one issue in operator configuration. Deliver a real label event, then
redeliver it. Save the delivery IDs and sanitized result. Do not enable repository
write access for this smoke exercise. [Transport contract](contracts.md).

## Failure matrix

| Scenario | Expected observation |
|---|---|
| No work or unsupported action | Zero model calls and zero starts |
| Invalid signature, unknown repository or unsupported version | Rejected before dispatch |
| Two deliveries of the same event | One durable event and one execution |
| Different events for the same task | One active reservation and one start |
| Issue becomes blocked or closed before launch | Fresh read prevents launch |
| Claim race or lost confirmation | Only the confirmed owner can launch |
| Crash after local receipt but before relay acknowledgement | Redelivery recovers without duplicate work |
| Crash or timeout after CLI acceptance | Recovery binds the existing session or pauses for inspection |
| Wrong machine, ambiguous title or malformed JSON | No second start and no success receipt |
| Agent finishes but evidence is missing | Delivery remains unconfirmed |
| Old turn returns after a new generation | Discard stale result and retain the audit reason |
| Operator pauses the service | Pending work survives. No new session starts. |

## Evidence and open decisions

For each run, record the source commit, OS, CLI version, fixture digest,
scenario, elapsed time, start count, state after restart and result. A suggested
artifact is `artifacts/e2e/<run>/receipt.json`. Use synthetic identifiers in
public artifacts. Keep raw logs private. Report failures before rerunning.

Before production, resolve these questions with measured evidence:

- Can the intended service account start and observe a Lody session without an
  interactive shell or inherited session environment?
- Which CLI fields reliably identify the exact completed turn across versions?
- What retention, lease expiry, retry budget and polling interval meet the
  pilot's observed latency and outage requirements?
- How will an operator approve a repository, execution profile and working
  directory? Which identity can claim tasks and which can independently verify?
- How will the system recover if local durable state is lost after relay
  acknowledgement? Reconcile remote ownership before resuming dispatch.

The first production target has an [integration and rollback guide](uniclipboard.md).
The pilot must not alter that repository's existing schedule.
