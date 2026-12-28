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
| create --template / create FILE [--dispatch] [--dry-run] | Preview all planned labels offline. Submit one issue POST. Only --dispatch adds a label POST after confirming creation and base labels. No enrollment. Also exposed as issue create. | create | Local |
| scan | One open issue listing, lazy histories, shared open PR snapshot, stable priority, stderr per bad issue | intake, devloop, recovery | Local |
| status N | Replay confirmed events, show holds, dependencies, capabilities, missing channels, actions and drift | devloop, authority | Local |
| summary N | Compact state, lease, candidate, holds and diagnostics for handoff | handoff, devloop | Local |
| next N | Return actions only. Revalidate at write time. | devloop | Local |
| reconcile N | Read label additions, removals and closure drift. Repair requires a separate request. | authority | Local |
| recover N | One revision-bound automatic unblock for a proven condition | recovery | Local |
| begin N [--level MINIMUM] --plan TEXT --paths FILE... | Confirm enrollment, plan and lease. Respect batch policy and resume matching work. | gates | Local |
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
separately with reconcile. Dispatch uses `gh api` with `return_run_details`.
The returned run ID must match the repository and run URL. Missing or
inconsistent details mean pending even with --wait.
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

## Full baseline audit

Run stage 6 for the complete check. Earlier stages reproduce intermediate
migration checkpoints. The runner compares the original CLI and the Go
binary on 37 inputs. It then deletes the Python implementation modules
from the temporary issuebus export. The remaining Python code supplies
fixtures, invokes executables and checks results. A missing or unexpected
upstream suite fails the run. The receipt maps every suite to the scenarios
that passed. It also records the pinned revision, binary digests and elapsed
time. Require passed=true before accepting the run.

| Upstream suite | Go commands and observations |
|---|---|
| authority | action transition and status. Check batch order, permissions, interrupted projections, legacy owners, holds, concurrent claims, renewals, warning and takeover. |
| create | create. Check template, preview, label validation, rejection and POST count. Verify dispatch order, no dispatch on creation errors and no recreation on label errors. |
| delivery | action transition. Replay PR snapshots, required and advisory checks, skips, replacement PRs and publication. |
| devloop | status and action transition. Compare both histories and every rejection in order. Retry each accepted ID without changing the issue. Preserve first failure through repair and replanning. |
| escalation | check-escalation and rejected check-automerge. Inspect Git changes and classification thresholds. |
| followup | action review, action transition and status. Ignore seven invalid roots across two pages. Delay visibility, interrupt comment and label writes, deny competing enrollment, recover after resolution and respect closure. |
| handoff | status. Transfer the exact Git checkpoint between clones, reject an empty blob, resume and detect dependency cycles. |
| intake | scan. Check eligibility, priority, historical issues and capabilities. |
| integration | action integrate, action transition and status. Check merge levels, verifier independence, candidate changes, manual approval and retry after closure. |
| metrics | metrics, budget and status. Check missing usage, attempts, cumulative counters, reassignment, repair, cancellation and closure. |
| receipts | receipts. Exercise local Git hooks, concurrent push recovery, ordered writes and reuse. |
| recovery | scan, status and next from two clean exports. Reject edited comments and missing PR evidence. A separate recover scenario checks dispatch. |
| workflow | request, action transition, scan, status and summary. Confirm exact requests, dependencies, Git evidence, handoff, PR links and incomplete reads. |

The authority fixture serializes competing requests as the upstream workflow
does. It shifts synthetic event times to cross lease boundaries. For both
unblock and cancel, interrupt label deletion and check retry and reconcile.
Inject manual replacement, unknown actor, missing event ID, removal, wrong
App and concurrent human or App changes. Verify restoration even after a
failed restore and require explicit human removal.

Two checks cross the repository boundary. The original daily Alpha harness
runs the repository release planner. Its merge gate invokes Go action
daily-alpha and checks the exact head, failure, changed head and auto-merge
arguments. The original pr_changes classifier runs its 13 DevLoop path
combinations through its own CLI. Both the planner and classifier remain
UniClipboard tools.

These checks use local Git and a recording gh process. They do not execute
a hosted workflow, actual worker delegation, production merge or release.
Before enabling dispatch, verify the linked child count and lack of a
second scan using an explicitly selected workspace and repository.
