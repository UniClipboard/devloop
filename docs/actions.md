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
   variable DEVLOOP_GATE_PUBLIC_KEY to the signer public PEM.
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
