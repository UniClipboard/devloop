# Human Gate 4 decisions

Use matching CLI, dispatcher and App builds. Configure the repository
[state verification key](artifacts.md) and a signed compact log. Use one
dispatcher for the repository. Sign in to GitHub CLI as the lease owner on
that machine. The dispatcher needs read access to the policy, PR, checks and
receipts, plus issue comment access for human notifications.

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
records the attempted decision. Do not remove it to force a retry. If the
outcome remains unknown, have an administrator inspect the original run and
signed state. After a confirmed rejection, correct the cause and obtain a
fresh revision. The CLI reports a confirmed merge only when the App record
matches the GitHub commit, candidate head and target.

## External merge

Stop integration. Inspect the linked commit. Manual levels retain the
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
Git repositories, a synthetic GitHub transport, signed transitions and two
daemon starts. Allow at least one minute for lease expiry. Inspect
`receipt.json` and `pending.json` in the printed directory.
No live agent or production issue participates.
