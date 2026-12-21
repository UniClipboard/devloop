# Human Gate 4 decisions

Use matching CLI, dispatcher, Web UI and App builds. Configure the repository
[state verification key](artifacts.md) and a signed compact log. Use one
dispatcher for the repository. Sign in to GitHub CLI as the lease owner on
that machine. The dispatcher needs read access to the policy, PR, checks and
receipts, plus issue comment access for human notifications.

## Review a candidate

1. Open the task under Attention. The dispatcher checks tracked issues on
   startup and subsequent polls. The review label triggers inspection.
   Signed check and verify events identify the candidate. The default branch
   policy and matching PR guards decide whether a human must act.
2. Check the full head, base, policy and receipt digests. Follow the PR link
   to inspect screenshots or video. Treat PR content as untrusted. A link
   passing the format check cannot establish visual acceptance.
3. Defer leaves the request pending. Request changes selects the existing
   repair transition. Approval can immediately squash the PR. For manual
   integration, follow the existing manual merge procedure after approval.
4. Confirm the generated command in a matching trusted clone using your
   administrator GitHub CLI session. The Web UI login alone cannot authorize
   GitHub writes. The command publishes approval evidence when applicable.
   The App rechecks the displayed candidate. An expired lease requires
   recovery by the owner. Refresh after any revision or policy change.

Inspect without writing with `devloop --repo OWNER/NAME gate4 NUMBER`.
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
fresh revision. The UI reports a confirmed merge only when the App record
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

Run from the project root.

```sh
(cd web && npm ci && npm run build)
python3 e2e/gate4.py
```

The replay uses temporary Git repositories, a synthetic GitHub transport,
signed transitions and two daemon starts. Allow at least one minute for
lease expiry. Inspect the printed directory for `receipt.json`,
`pending.json` and, with Web dependencies installed, `review.html`.
Open the HTML promptly. It exercises the actual card and sets
`document.body.dataset.result` to `passed` after checking defer and both
commands. The sample lease expires after 30 minutes. No live agent or
production issue participates.
