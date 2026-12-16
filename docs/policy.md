# Repository Policy (`.github/devloop.yml`)

Each repository owns its task classification (`L0`–`L3`), gate rules, cross-file invariants, verification capability requirements, CI policy and lifecycle thresholds in `.github/devloop.yml` on its trusted default branch.

The machine-readable schema lives at [schemas/devloop.schema.json](../schemas/devloop.schema.json).

## Trust and separation boundaries

1. **Trusted default branch only.** `devloop` and the App writer read `.github/devloop.yml` only from the repository's default branch (`git show <default_branch>:.github/devloop.yml` locally or the GitHub Contents API at `ref=<default_branch>` remotely). Policy edits inside an incoming PR branch are never loaded.
2. **Self-modification protection.** Any change touching `.github/devloop.yml` is unconditionally forced to `L3` (`policy_self_modification:L3`), regardless of the match rules declared in YAML.
3. **Fail-closed parsing.** Unknown YAML keys, unsupported `version` values, invalid glob patterns, undeclared capabilities or `L3` auto-merge settings fail validation immediately.
4. **No secrets or host topology in the repository.** Never put tokens, Ed25519 keys, SSH hosts, IP addresses, machine IDs or Lody workspace IDs into `.github/devloop.yml`. Repository YAML declares abstract *requirements* (`agent_tier`, `requires`); each host's private `devloopd` profile declares local *supply* (`Agents`, `Provides`, `Probes`).

## Quick start

```sh
devloop policy init
devloop policy validate
devloop policy show
devloop check-escalation --files docs/guide.md
```

When a repository does not yet have `.github/devloop.yml` on its default branch, DevLoop falls back to its built-in default policy for backward compatibility.

## Levels (`L0`–`L3`) and Gate automation

Classification is monotonic (`effective = max(declared_floor, escalations, matched_rule)`), evaluated in order `L3 -> L0 (when all_paths_match) -> L2 -> L1 -> default`:

| Level | Typical scope | Gate 1 | Gate 2 | Gate 3 | Gate 4 / Merge |
|---|---|---|---|---|---|
| `L0` | Allowlisted docs / locales (`all_paths_match: true`) | `on_plan` | `ci_only` (no local E2E needed) | `ci_only` (0 Verifier sessions) | `auto` / `auto_squash` |
| `L1` | Small single-directory code changes | `on_plan` | `local_cmd` | `ci_only` (0 Verifier sessions) | `auto` / `auto_squash` |
| `L2` | Cross-module, UI, or larger changes | `on_plan` | `local_cmd` | `independent` (separate account or read-only Verifier + `session_proof`) | `auto` / `auto_squash` |
| `L3` | Contracts, CI/CD, security, manifests, ≥25 files, `.github/devloop.yml` | `required_human` | `local_cmd` | `independent` or `same_actor` | `human` / `manual` |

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
| `L3` configured with `merge: auto_squash` or `batch: true` | Rejected by schema validator |
| PR edits `.github/devloop.yml` | Forced to `L3` (`self_modified: true`), even if YAML attempts to match `.github/**` as `L0` |
| Tampered `.github/devloop.yml` in local worktree | Ignored when reading from trusted `default_branch` Git ref |
| Verification profile references undeclared capability | Rejected by schema validator |
| Machine lacks passing probe for required offline simulator | `devloopd` reports `capability_unavailable` with zero verifier launches |
| `L0`/`L1` candidate with `gate3.mode: ci_only` | `devloopd` routes to `Agents["fast"]` and completes Gate 3 with zero Verifier LLM sessions |

## Acceptance

Run the offline end-to-end acceptance suite:

```sh
python3 e2e/policy.py
```

Inspect the printed `artifacts/e2e/policy-<id>/receipt.json`. No live GitHub or Lody calls are made.
