# GitHub Artifacts Evidence Store

DevLoop can store gate, verification, delivery and publication receipts in
GitHub **Pull Request Artifacts** and **Issue Artifacts** instead of pushing
per-issue `evidence/<N>` Git branches.

## Scope and boundaries

- **Replaced:** `Gate 1`–`Gate 4`, non-passing `evidence`, `publish` and
  `release` receipts. Publishers no longer require `contents: write`, Git push
  access or a dedicated evidence clone.
- **Unchanged:** `handoff` / `resume` code checkpoints still require a
  reachable Git commit and tree blob because they transfer work-in-progress
  source code.
- **Backward-compatible replay:** Existing `<!-- unic-devloop: ... -->` control
  events referencing Git `blob` SHAs continue to replay unmodified. `gate-status`
  and `release` re-verify already confirmed legacy `blob` observations even
  after a repository switches to `store: artifact`.
- **Gate 3 receipts** use the same review scope in both stores.
  `internal/attestation.Scope` includes the SHA-256 digests of the Gate 2
  and Gate 3 receipts. The writer validates the [report](gate3.md) and the
  stored receipt before it records the event.

## Policy configuration (`.github/devloop.yml`)

Enable the artifact store on the trusted default branch:

```yaml
repository:
  evidence:
    store: artifact        # "branch" (legacy default) | "artifact"
    issue_fallback: none   # "none" (fail-closed default) | "branch"
```

Set `issue_fallback: branch` only if a repository has Pull Request Artifacts
enabled while Issue Artifacts are not yet available.

## Target routing

| Lifecycle action / gate | Target | GitHub REST endpoint | `type` | `commit_oid` |
|---|---|---|---|---|
| Gate 1 (`ready` from `planning`) | Issue Artifact | `POST /repos/{o}/{r}/issues/{N}/artifacts` | `plan` | N/A |
| Gate 2 pre-PR failure (`evidence`, `pr=0`) | Issue Artifact | `POST /repos/{o}/{r}/issues/{N}/artifacts` | `generic` | N/A |
| Gate 2 (`check` / `evidence` with `pr>0`) | PR Artifact | `PUT /repos/{o}/{r}/pulls/{P}/artifacts/{name}` | `generic` | `receipt.head` |
| Companion attachment (`--attach`) | Same as receipt | `PUT` (PR) / `POST` (Issue) | `embedded_html` or `generic` | `receipt.head` (PR) |
| Gate 3 (`verify` / `repair` w/ proof / `evidence`) | PR Artifact | `PUT /repos/{o}/{r}/pulls/{P}/artifacts/{name}` | `generic` | `receipt.head` |
| Gate 4 (`approve` / `post_merge` / `evidence`) | PR Artifact | `PUT /repos/{o}/{r}/pulls/{P}/artifacts/{name}` | `generic` | `receipt.head` |
| `publish` / `release` | Issue Artifact | `POST /repos/{o}/{r}/issues/{N}/artifacts` | `generic` | N/A |

## Tamper-evident envelope and naming

1. **Content-addressed names:** Authoritative receipts use immutable names:
   `devloop-g<gate>-<sha256[:12]>`, `devloop-<action>-<sha256[:12]>` and
   `devloop-att-<slug>-<sha256[:12]>`. Because GitHub filters PR Artifacts by
   `commit_oid=current`, earlier rounds stay preserved for `first_failure` and
   audit without cluttering the active commit view.
2. **Whole-body SHA-256:** `devloop receipts` renders a deterministic UTF-8
   LF-only Markdown summary ending with a single machine-readable marker
   (`<!-- devloop-receipt-v1: {...} -->`, with `-` escaped as `\u002d` in the
   JSON payload and `<!--` escaped in summary fields). `sha256` hashes the
   entire Markdown body so editing either the visible summary or the JSON
   invalidates verification.
3. **Read-after-write check:** After `PUT` or `POST`, `devloop receipts`
   re-hashes the returned artifact body and fails closed (`changed receipt`) if
   the server altered any byte.
4. **Writer verification:** The serialized App writer fetches each artifact by
   `number` (`GET .../artifacts/{number}`), verifies `name`, `type`,
   `commit_oid == head` (PR), `created_at == updated_at`, single version (when
   `versions` is returned), `sha256(body)`, embedded receipt fields and every
   declared attachment in `receipt.attachments[]`.

## CLI usage

```sh
# Publish a Gate 2 PR artifact with a tamper-evident HTML visual diff attachment
devloop --repo example/project receipts 17 --pr 42 \
  --attach visual-diff:embedded_html:out/visual-diff.html \
  gate2.json

# Publish a Gate 1 plan receipt to Issue Artifacts
devloop --repo example/project receipts 17 gate1.json
```

When a receipt JSON includes `"pr": 42`, `devloop receipts` targets PR `#42`
automatically without requiring `--pr`.

## Permissions

- **App writer** ([devloop.yml](../examples/workflows/devloop.yml)): unchanged
  (`issues: write`, `pull-requests: read`, `contents: read`).
- **Publisher (`devloop` / `devloopd`)**: `pull-requests: write` and
  `issues: write` via `gh` API. No `contents: write` or Git push is required
  when `issue_fallback: none`.

## Failure matrix

| Scenario | Expected observation |
|---|---|
| Missing or deleted artifact (`404`) | Rejected (`GitHub request failed` / `artifact unavailable`) |
| Artifact body edited after publish | Rejected (`receipt mismatch`) |
| Artifact mutated (`updated_at != created_at` or `len(versions) > 1`) | Rejected (`edited artifact`) |
| Content-addressed name exists with different bytes | `devloop receipts` aborts (`receipt conflict`) |
| Server alters bytes on `PUT`/`POST` | `devloop receipts` fails read-after-write check (`changed receipt`) |
| Wrong PR number or `commit_oid != head` | Writer rejects (`PR artifact required` / `stale or wrong artifact scope`) |
| Issue artifact submitted for Gate 3/4 | Writer rejects (`PR artifact required`) |
| Duplicate or missing `<!-- devloop-receipt-v1:` marker | Rejected (`ambiguous receipt envelope`) |
| Companion `embedded_html` attachment edited or missing | Writer rejects (`attachment mismatch`) |
| Preview API disabled or missing token scope (`403`/`404`) | `devloop receipts` exits nonzero with JSON error |
| Legacy `blob` submitted under `store: artifact` + `issue_fallback: none` | Writer rejects (`unsupported evidence store`) |
| Pre-cutover `blob` Gate 2 + post-cutover Gate 3 artifact | `gate-status` verifies legacy Gate 2 blob and advances Gate 3 via PR Artifact |
| Retry after partial failure with identical receipt | `devloop receipts` reuses existing artifact number idempotently |

## Acceptance and live probe

Run the offline end-to-end acceptance suite:

```sh
python3 e2e/artifacts.py
```

Inspect the printed `artifacts/e2e/artifacts-<id>/receipt.json`. No live GitHub
or Lody calls are made.

Before switching a production repository to `repository.evidence.store: artifact`,
rehearse once against an explicitly selected test repository to confirm:

1. Both `PUT /pulls/{P}/artifacts/{name}` and `POST /issues/{N}/artifacts` are
   enabled (otherwise configure `issue_fallback: branch`).
2. `PUT`/`POST` preserves UTF-8 LF-only Markdown bytes identically and sets
   `created_at == updated_at` on creation.
3. The repository's DevLoop GitHub App installation token (`pull-requests: read`,
   `issues: write`) can `GET` artifacts without user-level feature preview opt-in.
4. Artifacts remain readable after PR merge for `post_merge` and `release` checks.

## Compact state log (`single_comment` and `issue_artifact`)

To eliminate per-revision bot comment spam (such as repeated `renew` heartbeats
and multi-step `batch` transitions), repositories can opt into a signed,
hash-chained compact state log in `.github/devloop.yml`:

```yaml
repository:
  state_log:
    store: single_comment     # "comment_log" (legacy default) | "single_comment" | "issue_artifact"
    notifications: human_only # "human_only" (default) | "silent"
```

- **`single_comment`:** Maintains one rolling DevLoop status comment per issue
  updated in place via `PATCH /repos/{o}/{r}/issues/comments/{id}`. Zero preview
  API dependency; works on every GitHub repository (capped at 64,000 bytes).
- **`issue_artifact`:** Maintains one rolling Issue Artifact named
  `devloop-state` (`POST` on first transition, `PATCH` thereafter), keeping the
  issue conversation thread completely free of machine state comments.
- **`notifications: human_only`:** Posts a brief plain-Markdown comment (without
  control markers) only when human intervention is required (`L3` Gate 1
  `planning`, [human Gate 4](gate4.md) including PR guards, `blocked:decision`, or `blocked:visual`).
  Routine transitions (`create`, `ready`, `claim`, `renew`, `check`, automatic
  `verify`/`approve`/`merge`) stay silent. Set `notifications: silent` for zero
  extra comments.

### Hash-chain and signature contract

Because `PATCH` updates modify `updated_at`, compact state logs replace the
legacy `created_at == updated_at` check with per-entry cryptographic
authentication:

- Each entry signs `devloop/state-log/v1\x00<repo>\x00<issue>\x00<prev>\x00<canonical-event-json>`
  using `DEVLOOP_STATE_PRIVATE_KEY` (supports both RSA PKCS#1/PKCS#8 — allowing
  direct reuse of `DEVLOOP_APP_PRIVATE_KEY` — and Ed25519 PKCS#8).
- Readers verify every link in the chain and every signature using
  `DEVLOOP_STATE_PUBLIC_KEY`, the repository key in `config.toml` (or the public key derived from
  `DEVLOOP_STATE_PRIVATE_KEY` inside the writer). Missing keys, tampered entries,
  broken `prev` chains, wrong repo/issue scopes or duplicate state logs fail
  closed.
- Mid-issue cutover from legacy `comment_log` comments is supported: entry 0's
  `prev` hashes the last legacy control event, and `events()` replays
  `[legacy..., compact...]` continuously.

### Deploy signed state readers

1. Keep dispatch paused during cutover. Install matching builds of `devloopd`
   and its sibling `devloop` in a trusted directory. Upgrade standalone CLI
   readers and any standalone gate daemons too.
2. Use a dedicated state key pair. Pin the matching public key independently
   of the target checkout. Put its public PEM in the private DevLoop directory.
   Add a case-insensitive repository entry to `~/.config/devloop/config.toml`.

   ```toml
   [repositories."example/project"]
   state_public_key = "state.pem"
   ```

   The path must be relative to the DevLoop directory. Keep
   `DEVLOOP_STATE_PRIVATE_KEY` in trusted Actions writer steps only.
3. Run the service and CLI with the same home. An explicit
   `DEVLOOP_STATE_PUBLIC_KEY` (PEM text or absolute file path) takes precedence.
   Remove old overrides from the service environment when switching to TOML.
   A macOS LaunchAgent refresh preserves existing public key overrides.
   Reload the service after editing its environment.
4. Run the offline check below before enabling compact writes. Confirm the
   signed revision and phase with `devloop --repo OWNER/REPO status NUMBER`
   under the intended reader identity at authorized cutover. Inspect scan
   diagnostics even if the result is empty. Stop on verification errors.
   Preserve legacy comments and the rolling comment. Restore the matching
   reader and key before resuming. A replacement key cannot verify old entries.

The daemon passes the public key only to the installed CLI for `scan`,
`enrollment`, `gate-status` and `request --wait` confirmation. Receipt
publication, probes, executors and GitHub subprocesses receive no state keys.
Legacy histories without compact entries require no key.

The offline run builds both binaries and uses temporary keys and a fake GitHub
CLI. Inspect `artifacts/e2e/statelog-*/receipt.json`. Expect `ready` before and
after restart and `inspection_required` with a missing, wrong or private-only
key. On macOS the test replaces launchctl and checks the generated plist.
Real service startup and hosted writes require separate deployment validation.

```sh
python3 e2e/statelog.py
```

## Protected state branch

Use this opt-in store for new issues without DevLoop state signing keys.
Keep the writer App as the only identity allowed to update the branch.
An administrator who changes rules or grants another bypass can change
the authoritative history.

1. Create a dedicated orphan branch named `devloop-state` with an empty
   initial tree. Apply active rulesets for `update`, `deletion` and
   `non_fast_forward`. Allow only the writer App to bypass the update rule.
   Keep deletion and force pushes disabled for everyone. Audit bypass
   lists independently. Readers check rule types only.
2. Grant the writer App Contents write permission. Set the Actions variable
   `DEVLOOP_STATE_STORE` to `protected_branch` for the example workflow.
   Protect the default branch and restrict the App's other write access.
   Use GitHub identities with Contents read and issue artifact read access
   for readers. Exclude the state branch from unrelated push workflows.
3. Set `repository.state_log.store: protected_branch` in the default
   branch policy. Upgrade the writer, daemon and CLI together before
   accepting work. Keep the service clone's default branch current.
4. Each issue uses one root file named `NUMBER.json`. Readers pin the
   commit and reject truncated trees, changed legacy prefixes and
   incomplete event counts. A conflicting file update fails. Re-read the
   issue and reconcile the original request ID before retrying.
5. Keep legacy comments, artifacts and verification keys available.
   The first new event copies the verified prefix into the branch.
   Readers reverify that prefix on every read. Never switch back to a
   stale store after a branch write. Back up and restore the entire ref.

Run `python3 e2e/statelog.py` and `python3 e2e/independent.py` offline.
Rehearse permissions, token rotation and recovery in an explicitly
selected test repository before rollout.
