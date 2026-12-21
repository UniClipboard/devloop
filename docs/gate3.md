# Independent Gate 3 sessions

## Failure cases

- A second login may be unavailable. A claimed session ID, PR approval or
  successful CLI launch cannot establish an independent verification.
- A reply may belong to another machine, profile, turn, task or commit.
  Lost launch responses and restarts must not duplicate a worker.
- A stale PR, edited receipt, missing key, wrong signature, replayed revision
  or failed check must never advance the candidate.
- An existing verification may have an expired lease and no local worker
  record. Do not impersonate the original worker or silently accept its work.

## GitHub Check Runs

Use a dedicated GitHub App with Checks write access to the selected
repository. Reserve it for the daemon. Keep the transition App and its
credentials separate. A user token, the default Actions token and a
shared CI App are unsuitable. Never expose the installation token, its
file or the service database to either agent or to candidate commands.

1. Set the repository variable `DEVLOOP_CHECK_APP_ID` to the verifier
   App's numeric ID. Pass the variable to the writer as shown in
   `examples/workflows/devloop.yml`. Give the writer Checks read access.
2. Set the same ID in the daemon environment. Set
   `DEVLOOP_CHECK_TOKEN_FILE` to an absolute private file containing a
   short-lived installation token. Use the installation's credential
   manager to rotate the token before expiry. The daemon reopens the
   file for each publication. Leave `DEVLOOP_GATE_KEY` unset.
3. Configure the isolated profiles below. Run from a trusted service
   clone. Give the daemon's normal GitHub CLI identity access to repository
   metadata, Actions variables, evidence and workflow dispatch. For new
   issues without state signing keys, select the
   [protected state branch](artifacts.md#protected-state-branch).
4. On managed admission, expect a neutral availability check on the
   default branch. A missing verifier catalog, resource configuration
   or publication authority stops admission. Recheck clone grants and
   resource placement against the planned paths before acquisition.
5. The service publishes a neutral evidence check on the candidate head.
   Its external ID binds the versioned scope from the evidence section.
   The writer fetches the check independently. Only a confirmed App
   transition advances the issue. A neutral check never grants approval.

Declare the neutral report as an advisory check in the repository policy.
Replace the synthetic slug with the verifier App slug. Keep all required
build and test checks in the branch rules.

```yaml
ci:
  advisory_checks:
    - name: DevLoop Gate 3 evidence
      app_slug: example-verifier
    - name: DevLoop verifier availability
      app_slug: example-verifier
```

Run `python3 e2e/independent.py` for offline acceptance. Inspect the
receipt for preflight blockers, byte coverage and the human decision.
The fixture uses real Git worktrees and synthetic GitHub and Orca CLIs.

## Legacy signing deployment

This is opt-in. Keep the account-based path for repositories without a
signer. Use the reviewed Go writer, CLI and daemon together. The original
repository launcher and its workflow require a separate integration and
hosted rehearsal. Never run two dispatchers on the same issue.

1. Use a trusted service account and a dedicated clean Git clone of the
   selected repository as the service working directory. Configure Git
   identity, origin, the actual DEFAULT_BRANCH and the App identity from
   [Actions](actions.md). The service needs read access, evidence branch
   push and workflow dispatch as a repository writer. It needs no App key
   or merge credential. Keep the clone, SQLite file and key inaccessible
   to the execution agents. Never run PR code on the signer.
2. Generate one Ed25519 key per repository outside the checkout. Keep the
   private PKCS8 file on the service host. Set the repository Actions
   variable DEVLOOP_GATE_PUBLIC_KEY to the entire public PEM including
   line breaks, and pass `DEVLOOP_GATE_PUBLIC_KEY: ${{ vars.DEVLOOP_GATE_PUBLIC_KEY }}`
   in the transition workflow `env` (GitHub composite actions cannot evaluate
   the `vars` context directly). Pin the reviewed action on the trusted
   default branch.

   ```sh
   umask 077
   openssl genpkey -algorithm ED25519 -out "$PRIVATE_DIR/gate.pem"
   openssl pkey -in "$PRIVATE_DIR/gate.pem" -pubout -out "$PRIVATE_DIR/public.pem"
   export DEVLOOP_GATE_KEY="$PRIVATE_DIR/gate.pem"
   ```

3. Select a dedicated Lody workspace, machine and agent configurations.
   Set Agent to the implementation profile. Set Verifier to a different
   profile with enforced read-only access to source, isolated scratch space
   for builds and no repository write credentials. The verifier receives
   no parent and no MCP servers. Provision access to the exact PR head in
   an isolated checkout. Check this isolation in a live rehearsal before
   enabling automation. A profile ID cannot prove filesystem permissions.
4. For new dispatches add Verifier to a fresh [dispatch](dispatch.md)
   profile. Drain existing admissions before changing profiles. The
   coordinator handles planning, required approval and claim. It stops
   after the confirmed lease. The service launches the implementation,
   checks its completed turn against the confirmed Gate 2 digest and
   launches a fresh verifier for each new check. A repair reuses the
   managed implementation session within the same generation.
5. For one existing issue, select a separate service profile as below.
   Omit relay, operator, installation and hook fields. Set CLI to the
   absolute executable and any fixed arguments. Run outside Lody.
   This command can start billable agents and write evidence and requests.

   ```json
   {"Repository":42,"Name":"example/project","Issue":17,"Label":"devloop",
    "Workspace":"test-workspace","Machine":"test-machine","Agent":"implementer",
    "Verifier":"read-only","CLI":["/opt/bin/lody"]}
   ```

   ```sh
   devloop --repo example/project gate-status 17
   devloopd -config "$PRIVATE_DIR/issue.json" -state "$PRIVATE_DIR/issue.sqlite" \
     -report "$PRIVATE_DIR/issue-report.json" gates
   ```

## Existing verifying tasks

Read the confirmed history and current PR first. When the candidate still
matches, the daemon checks the stored Gate 2 blob and digest. An expired
lease alone does not require a takeover for verify. An implementation
launch requires a current lease and the owner's GitHub identity.

For a missing local record, the operator may pin DEVLOOP_LEGACY_SESSION
and DEVLOOP_LEGACY_TURN to a known implementation session and its latest
handled user turn in single-issue mode. The service checks Lody identity,
completion and the historical assistant reply. The reply must predate or
coincide with the App check and contain the repository, issue reference,
full head and Gate 2 SHA-256. A newly requested reply is ineligible.
Keep these pins private. Never import IDs from a PR or issue comment.

If the source is missing, ambiguous or mismatched, or the PR head or base
has moved, inspect the repair_required report. No pass is recorded.
Use the existing repair action at the latest revision and generation.
For example, after confirming those values and the reason, save this
request and run `devloop --repo example/project request 17 repair.json --wait`.

```json
{"v":1,"id":"restore-source-12","revision":12,"action":"repair",
 "data":{"generation":2,"problem":"Unconfirmed implementation provenance"}}
```

Clear legacy pins and run gates again after confirming ownership. Renew
an expired lease through the existing owner procedure. Repair retains
Gate 1 and marks later observations stale. Repeated repairs can escalate
to planning under the existing policy. Never edit App history.

## Evidence and recovery

The legacy service signs the versioned repository, issue, revision, generation,
PR, base, head, Gate 2 and Gate 3 digests, verdict and hashed session and
verifier turn IDs. Only the writer validates new signatures. Confirmed
App history replays without the current public key. Key rotation affects
new admissions. Protect the writer, agent profiles and signer separately.

- Passed verification submits verify and waits for App confirmation.
  Gate 4 remains separate. L3 still requires manual integration.
- Failed verification submits repair with the failed receipt in one
  transition. Inspect first_failure and the evidence branch.
- Blocked verification records non-passing evidence and stays verifying.
  Resolve the cause, then set DEVLOOP_RETRY_REVISION to ISSUE:REVISION
  for one fresh attempt. Clear it afterwards.
- Inspect uncertain starts in the private SQLite gate_sessions table and
  Lody before recovery. Preserve the database across restarts. Inspect
  workflow history before retrying an unconfirmed submission.
- Single-issue mode exits 0 at in-review, 3 on other stops, 4 at the
  polling deadline and 2 on configuration or report errors.

## Acceptance

Run `python3 e2e/gates.py` with Go, Python, Git and OpenSSL supporting
Ed25519. Inspect the printed receipt and binary hashes. The scenario
uses real Git, the compiled service, CLI, writer and integration commands
with simulated GitHub and Lody transports. It exercises a same-account
L2 merge, rejection paths, blocked retry, repair, restart and a historical
L3 candidate with an expired lease. No live session or hosted workflow
is exercised. Next, rehearse in an explicitly selected test repository
and workspace. Verify actual source isolation, session completion, the
App event and manual L3 integration separately.

## Managed Orca verification

Use direct Orca dispatch or a single issue in `gates` mode. Keep the service
profile, reporting credential, resource policy and state outside agent
checkouts. Use the Check Run configuration above or the legacy signer.
Read the repository ID and the corresponding Actions variable through
`gh api`. A mismatch stops verification.

Add these fields to the dispatch or single-issue profile. The command is an example
for a synthetic text fixture. Supply trusted commands for each required Gate 3
profile and a service-owned `resources.toml` beside the profile.

```json
{
  "Verifier": "codex",
  "OrcaVerifier": {
    "CLI": "/opt/bin/orca",
    "Workspace": "isolated-verifier-repository-id",
    "Commands": {"sample": ["/usr/bin/grep", "-q", "^hello$", "sample.txt"]}
  }
}
```

Use a dedicated local Orca installation with an isolated read-only verifier
profile. Provision the exact candidate object in its repository and both
commits in the service clone. The service creates a fresh worktree at the
candidate, skips setup and checks the catalog, Git status, role, session,
request and complete two-message history. The agent reviews the plan and
text diff without tools. Each range contains at most 48,000 bytes. Each
range has a fresh session, a digest and a durable reservation. A custom
verifier prompt must include `{{default}}`. All ranges must pass. Binary or
invalid UTF-8 diffs and missing plans for matched resource profiles stop verification. For UI
changes requiring media, configure human Gate 4 approval. The repository
checks the uploaded media and the human evaluates visual quality.
Keep the standard implementation settings for Lody. For Orca implementation
use a separate local repository ID and agent with the Orca backend.

The operator must enforce OS isolation. A local CLI and different chat IDs
cannot prove credential or filesystem separation. Do not enable this profile
if either agent can read the key, alter service state or control the other
agent. Run candidate code only on isolated authorized resources. Keep the
signer free of candidate code execution. Protect the resource controller,
command dependencies and repository grants from candidate writes.

The Orca path requires an active lease, matching owner and candidate author,
a completed implementation turn for the current generation and a matching
Gate 2 digest. Direct dispatch uses the bound intake record in the same
SQLite database after required CI checks pass. The final line must match
`DEVLOOP_IMPLEMENTED OWNER GENERATION PR HEAD SHA256`. The daemon checks
the worktree, session, request and full prompt history again before
publication. It rejects legacy pins, duplicate IDs and unrelated turns. Follow the authorized repair path if provenance is missing. A pass
requires a fresh controller run for every matched Gate 3 profile. With no matching Gate 3 profile, the service requires completed required CI on the same candidate and independent review of every range. It omits the resource receipt. The service checks
both turns again and rechecks the App snapshot before publication. A failed
resource run leaves the candidate unverified. Restart with the same state
to reuse the managed turn and run fresh checks. Inspect ambiguous launches
manually. Never change the database to manufacture a binding.
