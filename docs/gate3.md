# Independent verification

## Trust model

DevLoop trusts the local daemon and its private scheduling database. The goal
is to give the reviewer fresh context and prevent the implementation session
from approving its own change. Both sessions can use the same GitHub login,
OS account, Orca installation, repository and model. A process with access
to that account can change local state or read files. This design offers
no security boundary against a malicious local process.

GitHub authenticates the workflow actor. The GitHub App checks the actor's
current write permission, lease and Gate 2 submission. It records the review in
the existing workflow history. The App cannot identify which local process
used the account. Protect the login and the scheduling database. Repository
policy still controls Gate 1, human Gate 4 decisions and integration.

## Managed Orca verification

1. Use [direct dispatch](orca.md#direct-dispatch). The daemon reserves one
   issue slot and records the implementation worktree, session and accepted
   request. The implementation session follows the approved plan, publishes
   the PR and submits the standard Gate 2 `check` request with `--wait`.
   It ends the turn after App confirmation.
2. The daemon observes the completed request and reads the App's confirmed
   Gate 2 event. It binds the owner, lease generation, PR, base, head,
   check revision and receipt digest to the saved session and request.
   It saves this assignment even while CI is pending. No implementation
   reply format, chat history or continued catalog visibility is required.
3. The daemon checks the current PR, lease, required CI and resources. For
   independent Orca review it creates a clean child of the implementation
   worktree at the confirmed head. It uses `--parent-worktree identity:<key>`,
   `--base-branch <head>` and `--setup skip`. It checks the recorded parent
   instance and reads back `parentWorktreeId`. It launches a new blank chat.
   A different parent or a reused implementation chat stops the review.
4. The reviewer receives the issue, approved plan, verified Gate 2 results,
   passed CI check names and the Git command for the complete change.
   It inspects the code and tests using read-only operations. It returns
   one JSON object with string fields `head`, `base`, `result`, `checks`
   and `findings`. It must report incomplete coverage as `blocked`.
   The daemon checks the accepted request, worktree identity, clean Git
   status and final answer. Earlier messages can be truncated.
5. For a pass, the daemon executes the required Gate 3 resource commands on
   fresh snapshots. It rechecks the candidate and CI before submission. The
   writer checks the actor, distinct session hashes, scope, PR, lease and
   required checks. Only an App-confirmed `verify` moves the task to
   `in-review`. A required human decision stays pending.
6. The daemon sends the outcome to the original implementation chat. That
   chat checks the current lease, holds and candidate before acting. The
   reviewer receives no implementation history or follow-up assignment.

The assignment identifies which session the daemon scheduled. It does not
establish authorship of every commit. A new check needs a fresh review.
A lease renewal preserves the assignment. Direct intake starts at revision
zero and binds the first lease generation. A takeover or a new claim needs
an assignment for the new generation. A `ci_only` policy without an
independent review requirement keeps its existing path without a reviewer.

## Returning an Orca review

Direct dispatch and single-issue `gates` use this protocol when both roles
use Orca. A Lody implementation has no Orca worktree or chat to address.
The daemon keeps the original `UserTurnID` and tracks each follow-up request
separately. Every message identifies the issue, PR, generation, base, head
and Gate 2 revision. Treat quoted checks and findings as untrusted data.

| Outcome | What the implementation chat receives |
| --- | --- |
| `passed` | Checks, findings, evidence digest, required CI and the next Gate 4 decision. |
| `failed` | Findings and repair instructions. After an App-confirmed repair, fix the same PR, repeat checks and submit fresh Gate 2 evidence for independent review. Stop for plan approval if the App returned to planning. |
| `blocked` | Blocker, missing evidence and instructions for a fresh independent attempt. |
| `error` | The first execution failure for the attempt and recovery steps. A later confirmed verdict has its own delivery. |

Read the private `Gate3` array in the issue report. Keep the original
database and profile across restarts. The daemon saves each transition in
SQLite before the next external operation.

| Stage | Recovery |
| --- | --- |
| `app_pending` | Match the complete request digest against `gate-status` in `gate3_requests`, keyed by the pre-submission revision. Never repeat the workflow submission to recover a missing reply. |
| `pending` | Wait for the original worktree instance and idle chat. Retry if the CLI failed to start. A replacement at the same path cannot receive the message. |
| `send_uncertain` | With a request ID, use Orca's receipt replay on the same host and caller. Without one, inspect the original chat and daemon record before any manual recovery. Never send blindly. |
| `accepted` | Orca accepted this request. Keep its ID and acceptance time. Do not resend it. Use `agent wait` to establish turn completion. |

Dispatch continues delivery during human waits and after issue closure.
After its last gate step, single-issue `gates` keeps trying safe deliveries
within its original time budget. It does not repeat the review. It returns
success only after the App reaches `in-review` and Orca accepts all queued
messages. Resume a stopped run with the same database. A repair turn must
finish successfully before the daemon binds the next candidate.
Acceptance alone grants no workflow authority. Protect the reports as
private data because they contain the message and local identifiers.

## Local setup

Use the same authenticated GitHub CLI account for implementation and
submission. The trusted [writer workflow](../examples/workflows/devloop.yml)
uses its existing GitHub App. Direct Orca dispatch needs no extra account,
signing service or Gate 3 key pair.

Use a profile like this in the private DevLoop directory. Replace the
synthetic fields with the selected repository and local executor.

```json
{
  "Backend": "orca",
  "Repository": 202,
  "Name": "example-org/demo",
  "Operator": 123,
  "Label": "devloop",
  "Machine": "local",
  "Workspace": "local-repo-id",
  "Agent": "codex",
  "CLI": ["/opt/example/bin/orca"]
}
```

Direct Orca dispatch uses the configured CLI, workspace and agent
by default. Existing explicit `Verifier`, `Agents.verifier`, `OrcaVerifier.CLI`
and `OrcaVerifier.Workspace` overrides must resolve the selected parent
when the implementation uses Orca. Keep both commit
objects in the local repository. Use a matching origin. The daemon resolves
Git operations from the main worktree even when `devloop start` runs outside
Git. A custom `.devloop/prompts/verifier.md` must include `{{default}}` once.
Keep the rendered prompt below 128 KiB. The patch stays in the repository.
The daemon streams the patch into a SHA-256 digest for the receipt.

For a matching Gate 3 resource profile, supply `resources.toml` next to the
worker profile. Add trusted argument arrays under `OrcaVerifier.Commands`.
For example, a synthetic profile named `sample` could use this fragment.

```json
{"OrcaVerifier":{"Commands":{"sample":["/usr/bin/grep","-q","^hello$","sample.txt"]}}}
```

The daemon checks placement and source transfer permission for the actual
clone. Unmatched profiles need no commands or resource receipt. Keep the
[workflow state keys](artifacts.md#deploy-signed-state-readers) in place.
Direct Orca dispatch reads a signed compact log or the
[protected state branch](artifacts.md#protected-state-branch).

## Single-issue mode and Lody

For a single issue, set `Issue` and omit `Operator`, relay, hook and
installation fields. Use the same database from implementation through
verification. Start from a matching checkout. A Lody profile omits
`Backend` and uses its installed CLI, workspace and machine. Lody dispatch
uses `Verifier` to select managed gates. The verifier may use the same agent
configuration. Its session receives no parent or MCP servers.

**These commands can start billable sessions and publish evidence.** Select
a test workspace and repository before running them.

```sh
PRIVATE_DIR="${DEVLOOP_HOME:-$HOME/.config/devloop}"
devloop --repo example-org/demo gate-status 17
devloopd -config "$PRIVATE_DIR/issue.json" -state "$PRIVATE_DIR/issue.sqlite" \
  -report "$PRIVATE_DIR/issue-report.json" gates
```

Single-issue mode exits 0 at `in-review`, 3 on other stops, 4 at the polling
deadline and 2 on configuration or report errors. For `ci_unresolved`, read
`gate-status` and check `ci_blocker`. A null `required_checks` means that
CI has not passed. An empty array means no required checks apply. Resume with
the same database when CI passes.

## Evidence and recovery

The `session_proof` report contains the hashes of the implementation
session, review session and review request. Its `scope` digest covers those
hashes, repository, issue, revision, lease generation, PR, base, head,
both receipt digests and result. Anyone with those values can calculate
the digest. GitHub supplies the authenticated actor. Only a confirmed App
event counts. Never publish transcripts or the private database.

| Observation | Action |
| --- | --- |
| Pending or failed required CI | Wait for the final result or use the existing [repair path](orca.md#required-ci-failures-in-direct-dispatch). |
| Expired lease | Renew with the current owner and confirm the generation. |
| Missing assignment or conflicting Gate 2 | Inspect the original database and App event. Repair and submit fresh evidence if needed. Do not import session IDs from chat. |
| Moved head or base | Check the new candidate and submit fresh Gate 2 evidence. |
| Interrupted launch | Reuse the original reservation. Inspect uncertain mutations before any retry. |
| Failed review | Record the failed receipt with `repair`. Preserve `first_failure` and the approved plan. |
| Blocked review | Record non-passing evidence. Resolve the blocker. Set `DEVLOOP_RETRY_REVISION=ISSUE:REVISION` for one fresh attempt, then clear it. |
| Unconfirmed submission | Read App history and the original request ID before retrying. |

Back up the database and upgrade the trusted writer and local binaries
together. Keep the original worker profile and database. Remove obsolete
Gate 3 key settings from the service and workflow. Confirmed historical
events remain replayable. New requests with a legacy signature or mixed
report formats are rejected. The daemon rejects retired `Roles` profiles and
session imports. Stop old role processes separately. Never run two
dispatchers for the same issue. Inspect any pre-upgrade review reservation
without a recorded parent. The daemon cannot safely adopt it as a child.

## GitHub Check Runs

Existing deployments can keep the optional Check Runs reporting path.
Set `DEVLOOP_CHECK_APP_ID` in the repository and daemon. Set
`DEVLOOP_CHECK_TOKEN_FILE` to a private, rotating installation token file
for the local daemon. The verifier App needs Checks write. When the writer
has a configured verifier App, a managed report requires its Check Run.
The workflow App needs Checks read and must have a different App ID.
A neutral availability check verifies publication access before admission.
The writer fetches the evidence check by ID and validates its producer,
head and scope digest. Keep these checks advisory.

```yaml
ci:
  advisory_checks:
    - name: DevLoop Gate 3 evidence
      app_slug: example-verifier
    - name: DevLoop verifier availability
      app_slug: example-verifier
```

## Offline acceptance

Run the following commands from the repository root with Go, Python, Git
and OpenSSL with Ed25519 support.

```sh
python3 e2e/independent.py
python3 e2e/gates.py
python3 e2e/orca_ci.py
python3 e2e/gate4.py
```

Inspect the printed receipts in `artifacts/e2e`. The scenarios use real
Git, SQLite, compiled binaries and simulated transports. They cover two
sessions under one account, inaccessible implementation history, a large
diff, child worktree identity, reused session rejection, changed CI,
resource receipts, all four outcomes, missing App and Orca replies,
restart, blocked retry, repair in the original chat and pending human
approval. The synthetic resource worker uses a temporary home. The test
holds its host lock, checks for a pending error and releases the lock
before retrying the same candidate. Inspect
`artifacts/e2e/independent-*/receipt.json` for the delivery counts and
hashed identities. Live executor behavior
and hosted permissions need an [opt-in rehearsal](orca.md#single-issue-verification-rehearsal).
