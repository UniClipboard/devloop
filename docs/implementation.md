# Implementation handoff

## Current state

[Dispatch mode](dispatch.md) adds a maintainer-gated, parallel
coordinator service centered on the GitHub workflow bus. It runs completely
without Cloudflare via direct conditional GitHub polling (`Relay` and `HookID`
omitted, no `DEVLOOP_CONSUMER`), and also supports optional webhook relays
through either the built-in Go `devloopd relay` or the optional Cloudflare
Worker. The local acceptance run (`python3 e2e/run.py`) covers 17 synthetic
scenarios including relay-free GitHub-bus dispatch, Go dispatch relay,
migration from the single-slot index, bounded admission, human waits,
duplicate deliveries and restart. Follow the dispatch runbook to install matching CLI and daemon binaries before upgrading. The hosted pilot reached a live repository coordinator
with the expected delivery ID. Technical acceptance, actual merge and issue
completion require separate evidence. No existing schedule was modified.

## Independent session handoff

Read [Gate 3](gate3.md) for the local trust model and upgrade steps.
Direct Orca dispatch binds a confirmed candidate to the saved intake.
A fresh chat on a clean child worktree reviews the whole change. The daemon
returns the outcome to the original Orca chat. Inspect the private
[`Gate3` delivery records](gate3.md#returning-an-orca-review) before
recovering a missing reply. The App checks
the GitHub actor, lease, PR, CI and report scope. Managed review needs no
dedicated keys. State signing and human decision rules still apply.
Retired role profiles and session imports stop at startup.

Run `python3 e2e/independent.py` for same-workspace Orca dispatch and
single-issue gates. Check the receipt for child identity, all four outcomes,
delivery after restart, lost responses, CI changes and human review.
Run `python3 e2e/gates.py` for Lody, repair, blocked retry and Check Runs.
Run `python3 e2e/orca_ci.py` and `python3 e2e/gate4.py` for CI repair,
human decisions, external merge detection and automatic integration after
CI-only verification. Inspect the JSON receipts under `artifacts/e2e`.
These scenarios use simulated transports. The next live step requires an
[explicit test repository and workspace](orca.md#single-issue-verification-rehearsal).
Upgrade the trusted writer and both local binaries together. Confirm the
existing state history before resuming the dispatcher.

## GitHub Artifacts evidence store and compact state log handoff

Read [GitHub Artifacts Evidence Store](artifacts.md) for:

- `repository.evidence.store: artifact` replacing per-issue `evidence/<N>` Git
  branches with GitHub Pull Request Artifacts and Issue Artifacts (tamper-evident
  Markdown/JSON envelopes, `embedded_html` attachments, `issue_fallback: branch`
  and legacy `blob` cutover coexistence).
- `repository.state_log.store: single_comment | issue_artifact` replacing
  per-revision bot comment spam with one RSA/Ed25519 hash-chained rolling status
  dashboard plus `human_only` or `silent` notifications.

Run `python3 e2e/artifacts.py` and `python3 e2e/statelog.py` and inspect the
printed `artifacts/e2e/artifacts-*/receipt.json` and
`artifacts/e2e/statelog-*/receipt.json`.

Hosted sandbox rehearsal (2026-12-17, operator-selected private sandbox, zero
live Lody agent runs) confirmed:

- Live GitHub REST API parity for both PR Artifacts (`PUT`/`GET`/`LIST` with
  `commit_oid`, `generic` and `embedded_html`, exact byte-for-byte SHA-256
  fidelity, `created_at == updated_at`, single version on creation, and
  post-close readability) and Issue Artifacts (`POST`/`GET`/`PATCH` for `plan`
  and `generic`).
- Real GitHub App installation token (`pull-requests: read`, `issues: write`)
  verified Gate 1 Issue Artifact, Gate 2 PR Artifact + `embedded_html` visual
  diff attachment, and Gate 3 PR Artifact + the former Ed25519 `session_proof` across 8
  hosted transitions with zero `evidence/*` Git branches and zero machine state
  comments (`issue_artifact` + `human_only`).
- `single_comment` + `human_only` confirmed 5 hosted transitions (`batch` +
  `renew` + `block:decision`) updated into 1 rolling RSA-signed Bot status
  comment plus 1 human notice.
- Caught and fixed `fetchRemotePolicy()` in `internal/workflow/policy.go`
  mixing `gh` stderr into stdout when using `CombinedOutput()`.

## Repository policy handoff

Read [Repository Policy](policy.md), [Policy v2](policy-v2.md) and [devloop.schema.json](../schemas/devloop.schema.json)
for `.github/devloop.yml` schema (`version: 2` arbitrary-count ordered `levels.tiers` + orthogonal `pr_guards`, with lossless `version: 1` backward compatibility), fail-closed trust boundaries (default-branch
loading, forced top-tier self-modification, Gate 4 human approval confirmation and PR visual media validation), `ci_only` fast-track tiers and two-layer verification capability probes. Run `python3 e2e/policy.py`
and inspect the printed `artifacts/e2e/policy-*/receipt.json`.

## Repository CLI handoff

See the [migration ledger](cli-migration.md) for source contracts, failure
cases and remaining work. Run `go vet ./...`, `python3 e2e/cli.py` and
`python3 e2e/run.py`. Each end-to-end run prints its receipt path. Inspect
the CLI receipt for the binary and source hashes. A null reference means
the upstream creation scenario was not run.

The CLI writes JSON to stdout, except for plain-text help. Errors return
a nonzero exit code and a JSON error field. The issue create alias retains
the original template, preview and success shapes. Init reports changed,
path and next. Doctor reports the Go runtime instead of Python. The daemon now
uses its sibling CLI for intake. The target repository remains unchanged.

Run `python3 e2e/migration.py PATH --stage 6` to exercise the full CLI,
including the Go writer against a stand-in GitHub transport. PATH is the
reference Git repository. The harness compares 37 outputs and exercises
batches, interrupted projection, evidence races, PR integration and
concurrent dispatch in isolated repositories. Local acceptance uses fake
Lody sessions. Next, repeat this run at the proposed cutover revision and
follow the operator-selected hosted rehearsal in the Actions guide.
The initial Alpha rehearsal reused a merged fixture. Independent PR state
now separates the Alpha case from the L1 retry. See [Actions](actions.md)
for installation and remaining hosted checks.

## Smoke baseline

The [V1 runbook](v1.md) defines the implemented pilot. The local rehearsal
combines M0 persistence with the signed relay path from M2. It uses a fixed
smoke task without a claim or coding action. A public issue event replay passed on a real local Lody agent.
A separate signed repository webhook passed through a temporary Cloudflare
Worker with SQLite-backed Durable Object storage. The local consumer was
stopped at delivery. The first automatic ping returned 503 before hook binding.
A second ping returned 204. The label delivery returned 202. Redeliveries
before and after acknowledgement returned 204. One real session completed
with the fixed reply. Restart and catalog refresh confirmed the original IDs.
The test hook, label and Worker were removed. M1 still needs human GUI
confirmation. Full host shutdown, login service startup, the GitHub App
delivery path and production integration remain outside the smoke test.

Run `go vet ./...` and `python3 e2e/run.py`. Both passed locally with 15
synthetic scenarios. Read the generated receipt before attempting the
[operator-selected live run](v1.md#arm-one-live-github-app-run). Preserve the first
failure. Do not start a live session in default CI.

## Milestone sequence

| Step | Deliverable | Exit evidence |
|---|---|---|
| M0 | Replay with SQLite and fake CLI | Repeatable receipt and one launch across duplicate deliveries and a restart |
| M1 | Real Lody smoke profile | A clean terminal outside Lody starts one visible session. The operator verifies the selected workspace and exact reply. |
| M2 | Signed webhook handler and durable relay | A dedicated test issue triggers a Lody smoke turn. The machine can be offline at delivery. An invalid signature never reaches execution. |
| M3 | Repository policy adapter in shadow mode | Decisions compared with current repository state, including rejection reasons. No real claims or agent starts. |
| M4 | Authorized pilot and schedule replacement | One confirmed claim, one isolated session, verified evidence, documented rollback and no competing dispatcher |
| Later | CI continuation, other executors and additional machines | Each addition passes the same end-to-end contract with its own failure scenarios |

For the App variant of M2, configure a dedicated GitHub App installation in an authorized
test repository. Select only issue events initially. Bind one numeric repository
ID and one issue in operator configuration. Deliver a real label event, then
redeliver it. Save the delivery IDs and sanitized result. Do not enable repository
write access for this smoke exercise. [Transport contract](contracts.md).

## Failure matrix

| Scenario | Expected observation |
|---|---|
| No work or unsupported action | Zero model calls and zero starts |
| Invalid signature, unknown repository or unsupported version | Rejected before dispatch |
| Two deliveries of the same event | One durable event and one execution |
| Different events for the same task | One active reservation and one start |
| Issue becomes blocked or closed before launch | Fresh read prevents launch |
| Claim race or lost confirmation | Only the confirmed owner can launch |
| Crash after local receipt but before relay acknowledgement | Redelivery recovers without duplicate work |
| Crash or timeout after CLI acceptance | Recovery binds the existing session or pauses for inspection |
| Wrong machine, ambiguous title or malformed JSON | No second start and no success receipt |
| Agent finishes but evidence is missing | Delivery remains unconfirmed |
| Old turn returns after a new generation | Discard stale result and retain the audit reason |
| Operator pauses the service | Pending work survives. No new session starts. |

## Evidence and open decisions

For each run, record the source commit, OS, CLI version, fixture digest,
scenario, elapsed time, start count, state after restart and result. A suggested
artifact is `artifacts/e2e/<run>/receipt.json`. Use synthetic identifiers in
public artifacts. Keep raw logs private. Report failures before rerunning.

Before production, resolve these questions with measured evidence:

- Can the intended service account start and observe a Lody session without an
  interactive shell or inherited session environment?
- Which CLI fields reliably identify the exact completed turn across versions?
- What retention, lease expiry, retry budget and polling interval meet the
  pilot's observed latency and outage requirements?
- How will an operator approve a repository, execution profile and working
  directory? Which identity can claim tasks and which can independently verify?
- How will the system recover if local durable state is lost after relay
  acknowledgement? Reconcile remote ownership before resuming dispatch.

The first production target has an [integration and rollback guide](uniclipboard.md).
The pilot must not alter that repository's existing schedule.

## Migration acceptance on 2026-12-16

Against b88fbbad0, stage 6 passed 37 output comparisons and 19 scenarios
covering all 13 issuebus suites. The run checked 37 writer cases and
matched all 11 lifecycle rejections in order. Stage 5 also passed.
Inspect the coverage, lifecycle, authority, followup and external fields
of the receipt. The first exact comparison caught three premature stale
generation errors in triage. Check the phase before the generation.
Reject legacy status separately from an existing PR. See the
[full baseline audit](cli-migration.md#full-baseline-audit) for the mapping.
CLI acceptance with --reference passed nine scenarios plus the upstream
creation check. Dispatch passed 15 scenarios. An additional L1 rehearsal
with trunk as the default branch passed through closure and retry. Daily
Alpha remains restricted to main. Go vet and Ruff passed. See the scoped
actionlint exception in [Actions](actions.md). No target was switched.

## Daemon releases

[Release devloopd](../.github/workflows/release.yml) runs on pushes to
`main` that change Go files under `cmd/devloopd/`, `cmd/devloop/` or
`internal/workflow/`, or change `go.mod`, `go.sum` or the workflow itself.
Documentation, fixtures and Cloudflare changes alone do not publish a
daemon. Matching pull requests build the binaries without publishing them.

The read-only build job runs `go vet ./...` and `python3 e2e/run.py` on
Linux before cross-compiling for Linux, macOS and Windows on amd64 and
arm64. Only the publish job has permission to create a GitHub Release.
It verifies the downloaded files and tags the push commit as
`devloopd-<full commit SHA>`. An existing release blocks another creation.
Inspect any draft left by a failed upload before retrying.

Acceptance after a matching push:

1. Confirm that both jobs passed. Check that the release tag resolves to
   the push commit. A failed check or build must skip publication.
2. In an empty directory, download the 13 assets and verify all 12
   binaries. Set `SHA` to the full push commit first.

   ```sh
   gh release download "devloopd-$SHA" --repo UniClipboard/devloop
   shasum -a 256 -c SHA256SUMS
   ```

3. Install the matching pair in one directory as `devloop` and `devloopd`
   (keep the .exe extension on Windows). On Unix run `chmod +x` on both.
   Verify `devloop --help` and `devloopd -h` before starting dispatch.
   A missing or mismatched CLI can prevent admission.
4. Confirm that a documentation-only push does not start the workflow.

## npm package releases

`@uniclipboard/devloop` distributes matching `devloop` and `devloopd` binaries
on public `npmjs.org` without `postinstall` scripts. Six platform packages
(`@uniclipboard/devloop-{darwin,linux,win32}-{arm64,x64}`) are declared in
`optionalDependencies` and pinned to the exact main package version. Each
platform package ships both native binaries in one `bin/` directory so sibling
lookup (`devloop` to `devloopd` and `devloopd` to `devloop`) and macOS
LaunchAgent paths resolve the same native release without depending on Node at
daemon runtime. Linux packages omit `libc` because Go builds static binaries
(`CGO_ENABLED=0`) compatible with glibc and musl.

[Publish npm package](../.github/workflows/npm-release.yml) runs read-only
verification on pull requests touching `npm/`, `e2e/npm_pack.py` or the
workflow itself. Pushing a semver tag (`v0.1.0`, `v0.1.0-rc.1`) or dispatching
the workflow manually builds all 12 static binaries, verifies `SHA256SUMS`,
stages all 7 packages via `npm/scripts/stage.mjs`, and publishes the 6 platform
packages before `@uniclipboard/devloop` via `npm/scripts/publish.mjs`. Existing
`main` branch `devloopd-<full commit SHA>` GitHub Releases remain unchanged.

### npm packaging failure cases

| Scenario | Expected observation |
|---|---|
| Invalid semver or leading `v` passed to `stage.mjs` | Rejected before staging |
| Missing binary or corrupted `SHA256SUMS` | Staging fails before packaging |
| Non-executable Unix binary or incomplete target set | `publish.mjs` refuses to publish |
| Install with `--ignore-scripts` | Succeeds cleanly because no lifecycle scripts exist |
| Install with `--omit=optional` or unsupported OS/arch | Wrapper exits nonzero with an actionable reinstall or Go install message |
| Retry after partial publish failure | Already-published exact versions are skipped; remaining packages publish in order |

### npm acceptance and Trusted Publishing (OIDC) setup

1. Run `python3 e2e/npm_pack.py` locally for offline end-to-end verification
   (unit tests, staging failure modes, tarball executable bits, offline
   `--ignore-scripts` install, CLI/daemon execution, sibling discovery and
   `SIGTERM` shutdown). Inspect the printed `artifacts/e2e/npm-*/receipt.json`.
2. `.github/workflows/npm-release.yml` publishes via npm Trusted Publishing
   (GitHub Actions OIDC with `id-token: write`, Node 24 / `npm >= 11.5.1`, and
   `--provenance`, with no `NPM_TOKEN` secret). Because `npmjs.org` only
   exposes per-package Trusted Publisher settings after a package exists on the
   registry, bootstrap the 7 packages once from a local authenticated session
   (for example `npm login`, cross-compile into `dist/`, stage with
   `node npm/scripts/stage.mjs --version 0.0.1 --dist dist --out npm-stage --verify-checksums`,
   and publish with `node npm/scripts/publish.mjs --stage npm-stage`), then link
   GitHub Actions (`UniClipboard`, `devloop`, `npm-release.yml`) under
   **Trusted Publisher** on all 7 package access pages (`@uniclipboard/devloop`
   and the 6 `@uniclipboard/devloop-{darwin,linux,win32}-{arm64,x64}` packages).
3. Rehearse via `workflow_dispatch` with `dry_run=true` before pushing the first
   OIDC-published semver tag (for example `git tag v0.1.0 && git push origin v0.1.0`).
4. After publication, confirm installation in a clean environment:

   ```sh
   npm install -g @uniclipboard/devloop
   devloop --help
   devloop doctor
   devloopd -h
   ```
