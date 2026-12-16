# Policy v2: Ordered Risk Tiers and Orthogonal PR Visual Media Guards

## Problem

DevLoop v1 hardcoded four risk tiers (`L0`, `L1`, `L2`, `L3`) across `internal/policy`, `internal/workflow`, `cmd/devloop`, `cmd/devloopd`, and the web UI. As repositories evolve, two structural limitations emerge:

1. **Fixed tier cardinality.** Repositories that need to split high-risk work into distinct policies — for example, separating an autonomous-to-PR tier (`L3`: daemon intake, independent Gate 3, human Gate 4 approval, `auto_squash` merge) from an architecture/security tier (`L4`: coordinator intake, required human Gate 1 plan approval, independent Gate 3, human Gate 4 approval, manual merge), or conversely simplifying to 2 tiers (`low`, `high`) — cannot do so without modifying DevLoop binaries.
2. **Combinatorial tier explosion for cross-cutting PR constraints.** Requiring uploaded UI screenshots/videos and human visual sign-off at Gate 4 applies across multiple risk tiers (`L2` UI fixes, `L3` cross-subsystem UI work, `L4` navigation/security UI changes) without altering Gate 1 planning or Gate 4 merge automation. Encoding this as extra tiers duplicates every tier.

## Architectural Boundary: Fixed Lifecycle Kernel vs. Policy-Driven Tiers

DevLoop keeps a **fixed, deterministic lifecycle state machine** in Go:

```text
triage -> planning -> ready -> in-progress -> verifying -> in-review -> verified -> merged -> released
```

All transitions, lease semantics, generation monotonicity, receipt verification, and App serialization remain repository-independent.

Everything that varies by repository risk tolerance is **policy-driven** via `.github/devloop.yml` on the trusted default branch:

- **Ordered risk tiers (`levels.tiers`):** A non-empty ordered array `tiers[0..N-1]` from lowest rank (`0`) to highest rank (`N-1`). Each tier declares its unique `id`, `kind` (`allowlist` or `escalate`), file/branch/size match rules, and gate/intake/batch policy.
- **Orthogonal PR guards (`pr_guards`):** Path-matched rules composed monotonically on top of the resolved tier's policy. Guards can require uploaded visual media (`require_pr_media: true`) and/or upgrade Gate 4 approval to human (`require_human_gate4: true`) without downgrading any gate or altering `gate1` or `gate4.merge`.

```mermaid
flowchart LR
    Files["Changed files + branch + flags"] --> Tiers["Ordered tiers[0..N-1]"]
    Files --> Guards["Orthogonal pr_guards"]
    Tiers --> Resolved["Resolved Tier + Base Policy"]
    Guards --> Compose["Monotonic Policy Composition"]
    Resolved --> Compose
    Compose --> Effective["Effective EvalResult (Level, Policy, PRGuards)"]
    Effective --> Kernel["Fixed Lifecycle & App Writer Enforcement"]
```

## Schema Contract (`version: 2`) and Lossless `version: 1` Compatibility

### `version: 2` Structure

- Top-level `version: 2` (parser and JSON Schema accept both `version: 1` and `version: 2`).
- `levels`:
  - `default`: must reference a declared tier `id`.
  - `escalations`: `{ multi_outcome, release_channels, independent_flag }`, each referencing a declared tier `id`.
  - `tiers`: non-empty ordered array of `TierSpec` (rank `0` = lowest -> rank `N-1` = highest):
    - `id`: unique identifier matching `^[A-Za-z][A-Za-z0-9._-]{0,31}$`.
    - `kind`: `"allowlist"` or `"escalate"`.
    - `description`: optional text.
    - `match`: `all_paths_match`, `paths`, `path_regexes`, `exclude_paths`, `branches`, `min_files`, `max_files`, `min_dirs`, `max_dirs`, `ignore_lower_allowlists` (generalizes `ignore_l0_dirs`), and `allow_lower_allowlist` (valid on `escalate` tiers only: skip this tier when all files satisfy a lower `allowlist` tier with `all_paths_match: true`, including its `max_files` limit).
    - `policy`: `intake`, `agent_tier`, `batch`, and `gates.{gate1, gate2, gate3, gate4}`, where `gate4` adds optional `require_pr_media: bool`.
- `pr_guards`: optional array of `PRGuard`:
  - `id`: unique `capName` (`^[a-z0-9][a-z0-9._-]{0,63}$`).
  - `description`: optional text.
  - `match_paths`: non-empty array of globs.
  - `exclude_paths`: optional array of globs.
  - `require_pr_media`: bool.
  - `require_human_gate4`: bool.

### Lossless `version: 1` Backward Compatibility

Existing repositories (including `UniClipboard/UniClipboard@main` prior to cutover) continue running `version: 1` `.github/devloop.yml` with zero downtime:

1. `version: 1` decodes legacy `levels.L0`, `levels.L1`, `levels.L2`, `levels.L3` keys and normalizes them into the unified ordered `[]TierSpec` slice:
   - `L0` -> `kind: "allowlist"`
   - `L1` -> `kind: "allowlist"` (`ignore_l0_dirs` mapped to `ignore_lower_allowlists`)
   - `L2` -> `kind: "escalate"`, `allow_lower_allowlist: true` (`ignore_l0_dirs` mapped to `ignore_lower_allowlists`)
   - `L3` -> `kind: "escalate"`, `allow_lower_allowlist: false`
2. Version separation is fail-closed: `version: 1` rejects `levels.tiers`; `version: 2` rejects legacy `levels.L0`–`levels.L3` map keys and requires non-empty `levels.tiers`.
3. Evaluation operates solely on `[]TierSpec` index rank (`0..N-1`), never on hardcoded level names.

### Deterministic Evaluation Order

1. Compute monotonic floor from `in.Floor` (defaulting to lowest tier `tiers[0].ID`), escalation flags (`multi_outcome`, `release_channels`, `independent_flag`), policy self-modification (`.github/devloop.yml` unconditionally forces `TopLevel()` = `tiers[N-1].ID` with reason `policy_self_modification:<top>`), and cross-file invariants (`on_violation: "block"` forces `TopLevel()`; `on_violation: "escalate"` raises floor to `escalate_to`).
2. Scan `escalate` tiers from highest rank (`N-1`) down to `0`. The first matching tier wins (respecting `allow_lower_allowlist: true` so strict lower allowlists such as docs/i18n are not prematurely escalated).
3. If no `escalate` tier matched, scan `allowlist` tiers from lowest rank (`0`) up to `N-1`. The first matching tier wins.
4. If no tier matched: empty file lists resolve to `max(floor, default)`; non-empty file lists fail closed to `max(floor, lowestEscalateTier)` when both allowlist and escalate tiers exist, else `max(floor, default)`.
5. `Escalate` is `true` when `rank(resolved) >= rank(lowestEscalateTier)` (or `rank(resolved) > rank(default)` if no `escalate` tier exists).
6. Match `pr_guards` against the normalized changed files. For each matching guard, record its `id` in `EvalResult.PRGuards`, add reason `pr_guard:<id>`, and monotonically compose:
   - `require_pr_media: true` -> `Policy.Gates.Gate4.RequirePRMedia = true`
   - `require_human_gate4: true` -> `Policy.Gates.Gate4.Approve = "human"` (never downgrades `gate1` or changes `gate4.merge`).

## Security Invariants and Workflow Enforcement

1. **Top-tier invariants.** The highest-ranked tier (`tiers[N-1]`) MUST have `batch: false`, `gates.gate4.approve == "human"`, and `gates.gate4.merge == "manual"`.
2. **Self-modification protection.** Modifying `.github/devloop.yml` always forces `TopLevel()` regardless of YAML match rules.
3. **Gate 4 human approval enforcement (`approve` transition).** Whenever the effective policy for the PR's actual changed files (tier + composed `pr_guards`) has `gates.gate4.approve == "human"`, the `approve` transition in `internal/workflow/writer.go` requires `admin && data.human_approval == candidate.head`. This guarantees that tiers such as `L3` (`approve: human`, `merge: auto_squash`) or `L2 + ui-visual` guard cannot auto-approve without explicit maintainer confirmation before `integrate` executes squash merge.
4. **PR visual media verification (`require_pr_media`).** Whenever the effective policy for the PR's changed files has `gates.gate4.require_pr_media == true`, `validatePR` / `check` / `approve` / `integrate` (and fast-lane delivery) fail closed unless the PR `body` contains at least one real uploaded HTTPS visual attachment:
   - Accepted (outside HTML comments and code blocks): GitHub uploaded attachment URLs (`https://github.com/user-attachments/assets/...`, `https://user-images.githubusercontent.com/...`, `https://private-user-images.githubusercontent.com/...`, `https://github.com/<owner>/<repo>/assets/...`), markdown image embeds `![...](https://...)`, and HTML `<img src="https://...">` / `<video src="https://...">` / `<source src="https://...">` with valid non-placeholder HTTPS URLs.
   - Rejected: missing media, local/relative paths (`./ui.png`, `/tmp/a.png`, `file://...`), `http://` or `data:` URIs, empty/placeholder URLs (`https://...`), plain non-media links, and media hidden inside HTML comments (`<!-- ... -->`) or code blocks.
   - Error message guides the author/agent to upload media with `gh pr create --attach` or `gh pr edit --attach`.
5. **Post-merge approval.** Post-merge approval remains restricted to levels where `gates.gate4.merge == "manual"` (with policy-driven error `"post-merge approval requires a manual-merge level"`).

## Failure Matrix

| Scenario | Expected observation |
|---|---|
| `version: 1` policy with `levels.L0`–`L3` | Parses losslessly into ordered `[]TierSpec` with identical v1 classification |
| `version: 2` policy with legacy `levels.L3` key or empty `tiers` | Rejected fail-closed during parsing/validation |
| `version: 1` policy using `levels.tiers` | Rejected fail-closed (`levels.tiers requires policy version 2`) |
| Top tier with `batch: true`, `gate4.approve: auto`, or `gate4.merge: auto_squash` | Rejected fail-closed by validator |
| `pr_guards` rule with empty `match_paths`, invalid glob, or duplicate `id` | Rejected fail-closed by validator |
| PR modifies `.github/devloop.yml` on a 5-tier policy (`L0`–`L4`) | Forced to `L4` (`self_modified: true`, `policy_self_modification:L4`) |
| Non-admin or missing `human_approval` submits `approve` on `gate4.approve: human` (`L3` or `L2+UI`) | Rejected fail-closed; `integrate` never runs |
| Admin submits `approve` with matching `human_approval == candidate.head` on `L3` (`merge: auto_squash`) | Approved; `integrate` squash-merges after re-verifying checks and PR media |
| PR matching `require_pr_media: true` has no media or only `./screenshot.png` | Rejected fail-closed on `check`, `approve`, and `integrate` with `--attach` guidance |
| PR matching `require_pr_media: true` includes uploaded `user-attachments/assets/...` URL | Accepted on `check`, `approve`, and `integrate` |
