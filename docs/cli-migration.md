# CLI migration ledger

Baseline [UniClipboard b88fbbad0](https://github.com/UniClipboard/UniClipboard/tree/b88fbbad0c1233f2ecf07f98252745630ab0c85b)
on 2026-12-16. The shell launcher delegates to tools/issuebus/devloop.py.
This inventory describes observable contracts. The independent Go implementation
does not distribute the upstream Python source or skill. Keep the existing
App as the only transition writer during migration.

## Acceptance before cutover

- Reject wrong repositories, malformed drafts, missing labels and ambiguous writes.
  Never retry a POST automatically. Preview, help and invalid input must stay offline.
- Preserve unrelated AGENTS.md bytes and file permissions. A second init is a
  no-op. Reject ambiguous markers and symlinks without touching their targets.
- Never interpret incomplete history, a partial scan or unknown PR activity as
  idle, eligible or approved. Isolate repositories even for equal issue numbers.
- Reject stale revisions, changed request payloads, stale generations, missing
  evidence, manual holds and candidate changes. Recover interrupted writes
  without duplicating claims, uploads, merges or follow-ups.
- Compare both clients on identical synthetic histories, clocks, PR snapshots,
  permissions and transport failures. Compare parsed JSON, stderr, exit status
  and side effects. Require an operator-selected hosted rehearsal before replacing
  the writer. Recheck the baseline at cutover. Roll back readers independently.
  Stop writes and reconcile confirmed requests before changing writer versions.

## Command coverage

Global options are `--repo OWNER/NAME` (otherwise gh repository discovery)
and `--fixture FILE` (offline issue array, read-only). N means issue number.
All upstream tests below live in tools/issuebus and end in _e2e.py.
Local means synthetic CLI acceptance only. See the end of this ledger for the limits of local evidence.

| Original command | Behavior to preserve | Upstream scenarios | Go |
|---|---|---|---|
| doctor | Platform and presence of gh, git, go, bun. Replace Python runtime field with Go version. No device or identity assertion. | devloop | Local, runtime field changed |
| create --template / create FILE [--dry-run] | Draft, validated Markdown, single labeled POST. No enrollment. Also exposed as issue create. | create | Local |
| scan | One open issue listing, lazy histories, shared open PR snapshot, stable priority, stderr per bad issue | intake, devloop, recovery | Local |
| status N | Replay confirmed events, show holds, dependencies, capabilities, missing channels, actions and drift | devloop, authority | Local |
| summary N | Compact state, lease, candidate, holds and diagnostics for handoff | handoff, devloop | Local |
| next N | Return actions only. Revalidate at write time. | devloop | Local |
| reconcile N | Read label additions, removals and closure drift. Repair requires a separate request. | authority | Local |
| recover N | One revision-bound automatic unblock for a proven condition | recovery | Local |
| request N FILE [--wait] | Dispatch to default branch, watch only returned run ID, confirm exact events and projection, include metrics | workflow, authority | Local |
| receipts N FILE... | Ordered observations, one commit/push to evidence/N, reuse identical blobs | receipts | Local |
| l1 start N --plan TEXT --paths FILE... | Validate fresh base, short plan and path scope. Resume identical partial batch. | workflow, escalation | Local |
| l1 finish N --pr PR [--test ARGV...] | Trusted local command, exact candidate CI, three receipts, sequential gates, resume by phase | workflow, integration | Local |
| metrics N [--usage-log FILE]... | Per-attempt timing and cumulative token deltas. Missing samples remain null. | metrics | Local |
| budget N [--usage-log FILE]... | Creation to closure or now. Advisory at 30 calls, 1M tokens or 50k uncached input. Keep logs local. | metrics | Local |
| shared.py check-escalation [--base REF] [--level LEVEL] [--files ...] | Include untracked paths and both rename paths. Return 3 for L2/L3. | escalation | Local |

## Scan and recovery

Preserve priority warn, takeover, resume, unblock, claim, triage, create.
The daemon currently admits only a sole create offer at revision zero.
Retry a changing comment count once. Reject dependency cycles, unmanaged
dependencies, cancelled outcomes and incomplete transitive work. Require
known PR inactivity for lease intervention. Filter assigned, locked, held,
bot-only, PR-linked and conflicting intake. UniClipboard's cutoff is
2026-12-15T16:49:25Z. Older unconfirmed reports need the current dispatch
label and latest matching event by a verified human maintainer or admin.
Recheck at enrollment. Keep the cutoff and App identity repository-specific.

Automatic recovery requires completed dependencies, restored declared
capabilities for an environment block, or a later successful managed proof
for environment, device or external blocks. Preserve all other blockers,
including decision, visual and overlapping manual holds.

## Writer and lifecycle (local)

devloop.yml serializes workflow_dispatch by issue on the default branch.
authority.py validates actor, App identity, history, request version, ID,
revision and data. Only unedited trusted events count. Repair projection
separately with reconcile. A missing run URL means pending even with --wait.
Never infer ownership from a label, dispatch or successful workflow alone.
Use identical IDs and data on recovery. Batch accepts only three distinct
consecutive requests in the two sequences shown below.

| Requests | Confirmed effect and checks |
|---|---|
| create, ready, claim | First batch. Enroll in triage with level, outcomes, channels, dependencies, independence and capabilities. Direct readiness only when eligible. |
| plan, ready | Enter planning from triage, implementation, verification or review. Exit with accepted plan and Gate 1. Require human approval for L3. |
| claim, renew, warn, takeover | Confirm owner and generation. Lease 30 minutes, warning grace 15 minutes. Acquisition increments generation. |
| handoff, resume | Return to ready with reachable commit and evidence blob. Resume the exact checkpoint in a new generation. |
| block, unblock, cancel | Change one reason, preserve manual holds, require admin cancellation. |
| evidence | Retain non-passing observations and first failure. Validate receipt content, blob digest, issue, gate, UTC time, execution, environment, harness and revision. |
| check, verify, approve | Second batch. Bind outcome, PR, head and base at Gate 2. Advance through verifying, in-review and verified. Check independence at Gate 3 and delivery evidence at Gate 4. |
| repair, requeue | Repair the candidate or return to planning after two failed rounds or architectural conflict. Requeue only after unmerged closure. |
| merge | Record actual commit. Return to ready for remaining outcomes. Close after final merge only without release channels. |
| publish, release | Admin records channel evidence then verifies exact versions for closure. No implicit publication. |

## Integration surfaces (local)

Use delivery_e2e.py, integration_e2e.py and workflow_e2e.py for PR and
writer acceptance. Exercise the independent review collector separately.

- delivery.py and integration.py validate the full diff, current checks, reviews,
  branch, head and base. Take the highest declared or detected level. L0 covers
  allowlisted docs/translations, L1 small local changes, L2 cross-module/UI,
  independent work or 8+ paths, L3 contracts, controls or 25+ paths.
  L2 needs a separate authorized verifier. Only approved L0–L2 can trigger
  same-workflow squash by the repository bot. L3 needs manual integration
  and administrator confirmation of the approved head. Preserve optional
  skip reasons. Never waive required or unknown checks.
- prepare-release.yml calls integration.py daily-alpha with repo, pr, branch,
  head and base. Keep this standing approval separate from issue requests.
  Cover e2e/release/daily_alpha.py and tools/ci/pr_changes.py language selection.
- devloop-review.yml runs followup.py on status, six-hour reconciliation or
  explicit PR dispatch. Deduplicate unresolved actionable late CodeRabbit
  roots after merge. Exclude obsolete comments, replies and dismissed reviews.
  Repair partial creation and respect closure. See followup_e2e.py.
- Move generic guidance from the upstream skill and guide into command help
  and state-dependent results. Keep repository preflight, performance checks,
  documentation trailers, visual approval, device authorization, production
  release policy and public response rules with the project. Keep model choice,
  session linking and CI repair ownership with the executor. No new skill.
- Install devloopd and devloop from the same build. Use separate services
  per repository. Confirm the lease before delegating once. Prohibit a
  second scan or claim by the worker. Verify agent behavior during hosted
  rehearsal. Keep the current production path until parity passes.

## Reproducible acceptance

Run `python3 e2e/migration.py PATH --stage 2` with a local reference Git
repository. The runner exports only the pinned tree to a temporary directory.
It compares every prefix of the merge and multi-channel release histories,
compact views and rejected edits. Inspect the printed JSON receipt.
For live reads outside UniClipboard configure DEVLOOP_BOT_LOGIN,
DEVLOOP_BOT_ID and DEVLOOP_APP_ID from the trusted installation.

Stage 3 adds intake, recovery and an intercepted automatic unblock.
Run the same command with `--stage 3`. A dispatch without an identified
run remains pending. The CLI never clears a second blocker in that call.

Stage 4 adds request confirmation, ordered evidence publication, budget and
metrics. Run with `--stage 4`. The harness redirects upstream Python calls
for receipts and metrics to CLI invocations. Workflow uses a fake gh and
the pinned writer. Check both hook rejection and concurrent push recovery.
A receipt is public once pushed. Approval remains a separate App transition.

Stage 5 adds L1, scope classification, serialized transitions, review
follow-ups, daily Alpha and integration. Run with `--stage 5`. The Go
workflow and integration scenarios replace only the executable under test
and supply synthetic App identity. The authority batch scenario uses the
same CLI boundary. Python-only monkeypatch tests are not evidence for Go.
The local delivery rehearsal runs real Git hooks and pushes only to a
temporary bare repository. All GitHub operations use a recording stand-in.
See [repository Actions](actions.md) before hosted acceptance.

Stage 6 uses `python3 e2e/migration.py PATH --stage 6`. The delivery
adapter feeds upstream PR facts through the Go App transition command.
It covers changed refs, merge readiness, required checks, optional skips,
CodeRabbit, replacement links and publication. The two-daemon scenario
uses real sibling CLI binaries with local snapshots and fake Lody.
Both repositories offer issue 42. Check two distinct keys, two total
coordinator starts, duplicate suppression after restart, rejection of a
shared database and no admission from partial results. Run
`python3 e2e/run.py` separately for relay and parallel admission cases.

These checks do not execute every upstream Python-internal mock, a hosted
workflow, an actual worker delegation, a production merge or a release.
Before enabling dispatch, verify the linked child count and lack of a
second scan using an explicitly selected workspace and repository.
