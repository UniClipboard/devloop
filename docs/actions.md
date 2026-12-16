# Repository Actions

The root composite action builds the pinned CLI from its own Go module.
The examples in examples/workflows are installation templates. They do
not enable any workflow here. Use an operator-selected test repository
first. Never run the writer from PR code.

1. Install a repository-scoped GitHub App with Issues write and read access
   to contents, actions, pull requests, checks and statuses. Grant the read
   access needed for collaborator and branch rule queries. Provision devloop,
   status labels for all phases and blocked labels for each reason.
2. Set repository variables DEVLOOP_CLIENT_ID, DEVLOOP_APP_ID,
   DEVLOOP_BOT_LOGIN and DEVLOOP_BOT_ID. The bot login includes [bot].
   Set DEVLOOP_CUTOVER to a UTC timestamp if historical intake must be
   restricted. Use the same identity and cutoff for local clients.
   The original repository retains its pinned identity and cutoff.
   To accept [session-signed verification](gate3.md), set the repository
   variable DEVLOOP_GATE_PUBLIC_KEY to the signer public PEM and pass it in
   the transition workflow `env` (`DEVLOOP_GATE_PUBLIC_KEY: ${{ vars.DEVLOOP_GATE_PUBLIC_KEY }}`).
   GitHub composite actions cannot evaluate the `vars` context directly; when
   the variable is unset, non-Gate-3 transitions continue to work while signed
   Gate 3 proofs are rejected.
3. Provide DEVLOOP_APP_PRIVATE_KEY for the writer. Configure REPO_BOT_TOKEN
   separately for the authorized merge executor. Only the integration step
   receives this token. No transition may fall back to the default token.
4. Replace every REPLACE_WITH_REVIEWED_COMMIT with the full reviewed,
   published DevLoop commit. Install the two templates on the trusted
   default branch under .github/workflows with the same filenames.
   Serialize by issue. The review collector has its own group and handles
   only its own fresh reports. Keep one writer and one merge executor.
5. Provide a PR checks workflow at .github/workflows/pr-checks.yml named
   PR checks. The initial classification and CI rules implement the
   UniClipboard policy. Verify their applicability before enabling automation
   elsewhere. The client uses DEFAULT_BRANCH for local L1 operations
   (default main). The Actions context supplies it to the writer.
6. Verify an isolated issue through request --wait, evidence, candidate
   checks and actual merge. Test stale approvals, interruption after comment
   creation, missing permissions and duplicate delivery before switching.

## Record L3 approval after a manual merge

Use this recovery only when a maintainer already merged the candidate
and a human explicitly approved that exact head. Never infer approval
from a merge, a review or a passing check. Keep the original Gate 4
acceptance evidence, including any required visual approval.

1. Inspect `devloop status 17` and the merged PR. Confirm in-review,
   passed Gates 2 and 3, no holds, the candidate head, target branch and
   actual merge commit. Use the latest revision and generation. A closed
   issue is eligible only for the last required outcome with no remaining
   release channels.
2. Publish the Gate 4 receipt with `devloop receipts 17 gate4.json`.
   An administrator must supply the returned evidence, the approved head
   in human_approval and the GitHub merge commit in commit. These identify
   different revisions for a squash merge. Example with synthetic values:

   ```json
   {
     "v": 1, "id": "late-approval-17", "revision": 8, "action": "approve",
     "data": {
       "post_merge": true, "generation": 1,
       "human_approval": "1111111111111111111111111111111111111111",
       "commit": "2222222222222222222222222222222222222222",
       "evidence": {
         "head": "1111111111111111111111111111111111111111",
         "base": "3333333333333333333333333333333333333333",
         "blob": "4444444444444444444444444444444444444444",
         "sha256": "5555555555555555555555555555555555555555555555555555555555555555",
         "result": "passed", "time": "2026-12-16T09:30:00Z",
         "execution": "manual", "environment": "test", "harness": "acceptance"
       }
     }
   }
   ```

3. Submit `devloop request 17 approval.json --wait`. The serialized App
   writer rechecks the effective L3 level, administrator, dependency
   state, PR, reviews, complete check results and required branch checks.
   Existing skip rules apply. It records approve and merge separately.
   No merge executor runs. Check both events and the recorded commit.
   Multi-outcome and release tasks retain their normal next phase.
4. If interrupted after approval, inspect App history and retry the
   identical file. The second event uses a deterministic ID. Never
   reopen the issue or run another merge as part of recovery.

Run `python3 e2e/gates.py` and inspect post_merge in its JSON receipt.
The offline replay covers open and closed issues, interruption, duplicate
requests, rejected evidence, checks, permissions and candidate mismatches.
It also checks that L0, L1 and L2 integrations still merge and that
an ordinary L3 approval still waits for manual integration.

## Daily Alpha

Call the action with operation daily-alpha only from the trusted release
workflow after preparing an authorized Desktop, Android or iOS Alpha PR.
Pass PR, RELEASE_HEAD and RELEASE_BRANCH as step environment variables.
Use the dedicated release executor as token. The base must be main. Both
PR checks and release checks must succeed for the exact head. A successful
call requests auto-merge. Confirm actual integration separately. An issue
request cannot select this operation.

## Acceptance

Run the stage 6 rehearsal in [the ledger](cli-migration.md). For local
actionlint 1.7.12, the two unchanged concurrency.queue keys require a
targeted exception. Keep GitHub's [queue setting](https://docs.github.com/en/actions/reference/workflows-and-actions/workflow-syntax#jobsjob_idconcurrency)
to avoid replacing earlier pending transitions.

```sh
actionlint -ignore 'unexpected key "queue" for "concurrency" section' examples/workflows/*.yml
```

No hosted installation, token issuance, native device test, real PR,
publication or workflow execution is implied by these offline checks.
