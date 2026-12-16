# Repository Policy (`.github/devloop.yml`)

Each repository owns its ordered risk tiers (e.g. `L0`–`L3`, `L0`–`L4`, or custom names), orthogonal PR visual media guards (`pr_guards`), gate rules, cross-file invariants, verification capability requirements, CI policy and lifecycle thresholds in `.github/devloop.yml` on its trusted default branch.

The machine-readable schema lives at [schemas/devloop.schema.json](../schemas/devloop.schema.json). See [Policy v2 Design](policy-v2.md) for the full `version: 2` ordered-tier and `pr_guards` specification and `version: 1` compatibility contract.

## Trust and separation boundaries

1. **Trusted default branch only.** `devloop` and the App writer read `.github/devloop.yml` only from the repository's default branch (`git show <default_branch>:.github/devloop.yml` locally or the GitHub Contents API at `ref=<default_branch>` remotely). Policy edits inside an incoming PR branch are never loaded.
2. **Self-modification protection.** Any change touching `.github/devloop.yml` is unconditionally forced to the repository's highest-ranked tier (`policy_self_modification:<top>`), regardless of the match rules declared in YAML.
3. **Fail-closed parsing.** Unknown YAML keys, unsupported `version` values (only `1` and `2` are supported), invalid glob patterns, undeclared capabilities, or top-tier settings with `batch: true`, `gate4.approve: auto`, or `gate4.merge: auto_squash` fail validation immediately.
4. **No secrets or host topology in the repository.** Never put tokens, Ed25519 keys, SSH hosts, IP addresses, machine IDs or Lody workspace IDs into `.github/devloop.yml`. Repository YAML declares abstract *requirements* (`agent_tier`, `requires`); each host's private `devloopd` profile declares local *supply* (`Agents`, `Provides`, `Probes`).

## Quick start

```sh
devloop policy init
devloop policy validate
devloop policy show
devloop check-escalation --files docs/guide.md
```

When a repository does not yet have `.github/devloop.yml` on its default branch, DevLoop falls back to its built-in default policy for backward compatibility.

## Ordered risk tiers (`levels.tiers`) and orthogonal `pr_guards`

In `version: 2`, repositories declare an ordered `levels.tiers` array from lowest rank (`0`) to highest rank (`N-1`), each with `kind: allowlist | escalate`. `version: 1` (`L0`–`L3` map keys) remains fully supported and normalizes losslessly into the same ordered tier model.

Classification is monotonic (`effective = max(declared_floor, escalations, matched_rule)`): `escalate` tiers are evaluated from highest to lowest (respecting `allow_lower_allowlist: true`), then `allowlist` tiers from lowest to highest, failing closed to the lowest `escalate` tier when files fall outside allowlists.

Starter example (`L0`–`L3`; repositories may define any count/names such as `L0`–`L4` or `low`/`high`):

| Tier | Kind | Gate 1 | Gate 2 | Gate 3 | Gate 4 / Merge |
|---|---|---|---|---|---|
| `L0` | `allowlist` | `on_plan` | `ci_only` | `ci_only` (0 Verifier sessions) | `auto` / `auto_squash` |
| `L1` | `allowlist` | `on_plan` | `local_cmd` | `ci_only` (0 Verifier sessions) | `auto` / `auto_squash` |
| `L2` | `escalate` | `on_plan` | `local_cmd` | `independent` | `auto` / `auto_squash` |
| `L3` (top) | `escalate` | `required_human` | `local_cmd` | `independent` | `human` / `manual` |

### Orthogonal `pr_guards`

`pr_guards` overlay path-matched Gate 4 constraints onto any resolved tier without duplicating tiers:

- `require_pr_media: true`: fails closed in `check`, `approve`, and `integrate` unless the PR description contains uploaded HTTPS image or video attachments (e.g., via `gh pr create --attach` or `gh pr edit --attach`). Local relative paths and empty placeholders are rejected.
- `require_human_gate4: true`: upgrades effective `gates.gate4.approve` to `"human"`, requiring administrator confirmation with `human_approval == candidate.head` on `approve` without altering `gate1` or `gate4.merge`.

## Two-layer verification capabilities & offline simulators

[Resource execution](resources.md) keeps each matched profile together and
schedules profiles independently when a private inventory is configured.
`required_capabilities` is the aggregate for display. Use `verification_profiles`
for placement. Only include requirements for the gate being executed.

### 1. Repository YAML (requirements)

Declare abstract capability names under `repository.capabilities` and bind path-matched verification requirements under `verification.profiles`:

```yaml
repository:
  capabilities:
    platforms: [darwin, linux, win32]
    tools: [git, gh, go, bun]
    environments: [ios-simulator, android-emulator, physical-ios]

verification:
  profiles:
    - id: ios-sim-e2e
      match_paths: ["app/expo/**", "ios/**"]
      applies_to: [gate2, gate3]
      requires: [darwin, ios-simulator]
      network: offline
      command: "bun run test:ios:sim"
      on_unavailable: queue
```

### 2. Private `devloopd` host profile (supply & probes)

Map logical agent tiers (`fast`, `standard`, `reasoning`, `verifier`) and declare local capabilities and health-check probes in the private `devloopd` JSON config (never committed):

```json
{
  "Repository": 42,
  "Name": "example/project",
  "Label": "devloop",
  "Workspace": "test-workspace",
  "Machine": "mac-studio",
  "Agent": "pro-implementer",
  "Verifier": "readonly-verifier",
  "Agents": {
    "fast": "flash-implementer",
    "standard": "pro-implementer",
    "reasoning": "high-implementer",
    "verifier": "readonly-verifier"
  },
  "Provides": ["darwin", "desktop-gui"],
  "Probes": {
    "ios-simulator": {
      "check": "xcrun simctl list devices available | grep -q iPhone",
      "offline_ready": true,
      "timeout_sec": 5
    }
  },
  "CLI": ["/opt/bin/lody"]
}
```

- `devloopd` runs probes with DevLoop/GitHub/Lody secrets stripped and exports passing capabilities via `DEVLOOP_CAPABILITIES` when invoking `devloop`.
- Without an inventory, missing local capabilities block a verification turn.
- With an inventory, the dispatcher checks each Gate 3 profile against the available hosts. It reports `capability_unavailable` if a profile has no eligible target. Resource-backed Gate 3 profiles require independent verification. Keep CI-only levels free of Gate 3 resource requirements.
- For `L0` and `L1` candidates with `gate3.mode: ci_only` (and not `independent`), `devloopd` skips launching a separate Verifier LLM session and submits a deterministic `ci_only` Gate 3 verification directly.

## Failure matrix

| Scenario | Expected observation |
|---|---|
| Unknown YAML key or unsupported `version` | Rejected fail-closed by `devloop policy validate` and runtime loaders |
| Invalid glob pattern (backslash, `foo**bar`, unclosed `{`) | Rejected before evaluation |
| Top tier configured with `merge: auto_squash`, `approve: auto`, or `batch: true` | Rejected by schema validator |
| PR edits `.github/devloop.yml` | Forced to the highest tier (`self_modified: true`), even if YAML attempts to match `.github/**` in an allowlist tier |
| Non-admin or missing `human_approval` approves a `gate4.approve: human` candidate | Rejected fail-closed before integration |
| PR matching `require_pr_media: true` lacks uploaded HTTPS image/video | Rejected fail-closed on `check`, `approve`, and `integrate` |
| Tampered `.github/devloop.yml` in local worktree | Ignored when reading from trusted `default_branch` Git ref |
| Verification profile references undeclared capability | Rejected by schema validator |
| Machine lacks passing probe for required offline simulator | `devloopd` reports `capability_unavailable` with zero verifier launches |
| Candidate with `gate3.mode: ci_only` | `devloopd` routes to configured `agent_tier` and completes Gate 3 with zero Verifier LLM sessions |

## Acceptance

Run the offline end-to-end acceptance suite:

```sh
python3 e2e/policy.py
```

Inspect the printed `artifacts/e2e/policy-<id>/receipt.json`. No live GitHub or Lody calls are made.
