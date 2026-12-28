# Gate 4 decisions and recovery

Use matching CLI, dispatcher and App builds. Configure the repository
[state verification key](artifacts.md) and a signed compact log. Use one
dispatcher for the repository. Sign in to GitHub CLI as the lease owner on
that machine. The dispatcher needs read access to the policy, PR, checks and
receipts, plus issue comment access for human notifications. Automatic
integration requires permission to publish receipts and dispatch the App
workflow. Only the integration job receives the merge credential.

## Automatic integration

After Gate 3, a bound dispatcher requests integration when the effective
default-branch policy specifies `approve: auto` and `merge: auto_squash`.
This includes candidates verified through `ci_only`. Automatic dispatch applies
to the original assignment. A takeover changes the generation and requires
a new assignment. Before calling `advance`, the dispatcher checks the local
session binding and waits for outstanding verifier deliveries. These are
local scheduling checks. The App cannot attest to a local process or its
delivery queue. The lease owner can also submit an eligible approval directly
under the same repository policy.

The CLI checks local implementation capabilities, the current owner, active
lease, holds, dependencies, PR head and base, evidence, checks and media.
The App replays the signed lease to verify the worker's declared capabilities.
Its Actions runner can use a different operating system and toolchain.
The App repeats the candidate checks before recording approval. The integration job
checks the current policy again on each attempt. If a guard now requires a
human decision, the job requires administrator confirmation of the exact head
even when automatic squash remains enabled. The daemon sends a review
notification only when the decision is ready for a human.

Use `devloop --repo OWNER/NAME gate4 NUMBER` for a read-only observation.
`automatic` indicates the policy path. Inspect `Blocker` and `Checks` for
pending prerequisites. A status read or notification never submits an
approval. `integrating` still needs confirmation. The dispatcher
marks completion after observing the signed merge, matching commit and
issue closure. Waiting for a decision or integration releases the worker slot.

After squash, GitHub may enqueue conditional jobs. When policy allows
conditional skips, integration rechecks pending optional GitHub Actions jobs
after 1, 2, 4 and 8 seconds as needed. It excludes configured advisory checks
from polling. Those checks can remain pending or fail without blocking the
record. The final snapshot supplies both the skip reasons and the validation
checks. Required checks must pass. These reads never repeat the squash or
the signed write.

## Review a candidate

1. Run `devloop --repo OWNER/NAME gate4 NUMBER` to inspect the signed
   candidate without writing. Check `Status`, `Blocker` and `Until`.
   The dispatcher inspects tracked issues on startup and subsequent polls.
   The default branch policy and matching PR guards decide whether a human
   must act.
2. Review the PR identified by `Repo` and `PR`. Check the full head, base,
   Gate 2 and Gate 3 digests, checks and required media. Treat PR content as
   untrusted. A valid media link cannot establish visual acceptance.
3. To defer, leave the request pending. To act, sign in to GitHub CLI as
   a repository administrator. Use a trusted matching clone. Substitute the
   current `Head` and `Token` from step 1 in exactly one command.

   - Request changes with `devloop --repo OWNER/NAME gate4 NUMBER repair HEAD TOKEN`.
   - Approve with `devloop --repo OWNER/NAME gate4 NUMBER approve HEAD TOKEN`.
     This publishes approval evidence and can squash immediately. For manual
     integration, follow the existing manual procedure after approval.

The review token binds the revision, owner, candidate, verification digest,
policy evaluation and PR description. It conveys no permissions.
The private dispatcher receipt retains delivery status. The owner checks
existing comments before retrying. Silent mode suppresses the comment.
A missing or edited comment can cause a replacement on the next poll.

## Uncertain outcomes

A pending dispatch proves only submission. On a lost response the CLI searches
the signed history for the exact request ID, actor, revision and data.
A confirmed approval still requires integration. Check the original Actions
run and refresh the review. The file under `$DEVLOOP_HOME/gate4/TOKEN`
records the attempted decision. Automatic submissions use an `auto-` key
bound to the candidate and revision in the same directory. A restart reads
the existing outcome without resubmitting an uncertain request. Do not
remove the file to force a retry. If the
outcome remains unknown, have an administrator inspect the original run and
signed state. After a confirmed rejection, correct the cause and obtain a
fresh revision. The CLI reports a confirmed merge only when the App record
matches the GitHub commit, candidate head and target.

## External merge

If a PR merges before approval, live `status`, `summary` and `gate-status`
return `external_merge`. The object includes the actual PR number, merge
commit, head, base and `Matches` flag. The flag compares the candidate's
head, base and target branch. The signed phase remains visible, even when
it is still `verifying`. No action is offered. The dispatcher releases
capacity and stops verification, repair and integration for that candidate.

Inspect the linked commit. Manual levels retain the
existing administrator-only post-merge contract. Automatic levels require
administrator reconciliation even when all checks passed. Leave the
discrepancy visible. Do not synthesize an approval or submit a second merge.

**Proposal for separate review.** Introduce a policy-gated, administrator-only
retrospective acceptance event. Require the current signed revision, a unique
key covering the repository, issue, generation, PR, head, base, Gate 3 digest
and actual merge commit, plus explicit attestation of that exact candidate.
Verify the target and merged head, original gates, checks, media and evidence.
Record GitHub's merger and merge time separately from the authenticated
reviewer and current acceptance time. Return the original event on replay.
Reject conflicts, missing proof or disabled policy without changing the issue.
This proposal grants no recovery authority.

## Offline acceptance

Run `python3 e2e/gate4.py` from the project root. The replay uses temporary
Git repositories, a synthetic GitHub transport and signed transitions.
It covers external merges before verification, human review, blocked checks,
automatic CI-only verification, a lost approval response and daemon restarts.
Allow at least one minute for lease expiry. Inspect
`receipt.json` and `pending.json` in the printed directory.
No live agent or production issue participates.
