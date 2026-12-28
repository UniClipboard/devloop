# DevLoop

A GitHub-bus workflow orchestrator for development tasks. Lody is the default executor. Direct local dispatch also supports [Orca](docs/orca.md).

**Core principle — GitHub is the workflow bus; Cloudflare is optional.** GitHub
holds the authoritative state (issues, pull requests, labels, checks, evidence
branches and serialized App transitions). DevLoop's CLI (`devloop`), GitHub
Actions workflows and local dispatcher (`devloopd dispatch`) run without
Cloudflare. Use `devloop start` with a local `worker.json` to run dispatch.
Set concurrency with `--max-parallel` or `dispatch.max_parallel` in
`runtime.json`. Regenerate service arguments that used legacy display or
sync flags before starting an upgraded binary.

**Status — maintainer-triggered dispatch.** The [deployment guide](docs/dispatch.md)
covers both **direct GitHub-bus polling** (no webhook relay, no Cloudflare) and
**optional webhook-accelerated delivery** using either the self-hosted Go relay
(`devloopd relay`) or the optional Cloudflare Worker inbox (`cloudflare/relay.js`).
The selected maintainer adds `devloop` to each selected issue.
The local dispatcher fills free slots concurrently, up to four active issues
by default. It rechecks each selected issue before creating an executor session.
Each eligible issue gets its own repository coordinator. Repository instructions and the App govern
ownership, human decisions, coding workers and delivery. A bound session
does not establish that an issue has shipped.

## One small change

With dispatch running, apply the configured label once. DevLoop selects the
issue and asks the assigned session to plan it. For an automatic, single
outcome the session runs one command from a clean default branch checkout.

```sh
devloop begin 42 --plan "Fix the example and run the documentation check" --paths README.md
```

The command confirms the lease and returns the owner, generation, revision,
level and outcome. A managed worker submits Gate 2 after publishing its PR.
The daemon checks CI and requests integration under the current policy.
Human decisions and independent reviews still apply when required.
See [dispatch](docs/dispatch.md#one-command-intake) for eligibility and recovery.

Customize [role prompts](docs/dispatch.md#repository-prompts) with optional
Markdown files in `.devloop/prompts/` on the target repository's default branch.

Run `python3 e2e/run.py` for local acceptance. The [smoke pilot](docs/v1.md)
remains available separately. Smoke mode never requests development work.

## Local directory

DevLoop uses `~/.config/devloop/` on all platforms for local configuration,
public keys, credentials, inventory, SQLite state and logs. Keep it private.
An explicit `--home` takes precedence over `DEVLOOP_HOME`. Either selects
one replacement directory. DevLoop never searches older locations.
Stop the service before moving existing files and updating service paths.
See [repository public keys](docs/artifacts.md#deploy-signed-state-readers)
for the optional `config.toml`. Run `python3 e2e/statelog.py` for offline
CLI and daemon verification.

## Execution resources

Use [devloop resource](docs/resources.md) to discover execution hosts, reserve
a Windows desktop or run isolated commands. Repository verification profiles
can run in parallel on different authorized machines. Standalone commands
do not require an issue, an agent or a running dispatcher.

## Independent verification

[Gate 3](docs/gate3.md) uses a fresh review session. Both sessions can
share one GitHub login, OS account, Orca installation and model. The local
daemon links its assignment to the App-confirmed Gate 2 candidate. It checks
the PR, CI and required resource receipts. The GitHub App authenticates
the lease owner through the workflow and records the result. No dedicated
Gate 3 keys are required. The operator trusts the daemon and local account
to keep the sessions separate. With Orca on both sides, the reviewer uses
a child of the implementation worktree. The daemon returns the result or
execution error to the original implementation chat and tracks delivery.

Run `python3 e2e/independent.py` and `python3 e2e/gates.py` offline.

See [Gate 4](docs/gate4.md) for automatic integration, human review and
external merge recovery. Replay these paths offline with `python3 e2e/gate4.py`.

## Repository policy (`.github/devloop.yml`)

Each repository can define its own `L0`–`L3` classification, gate policies,
evidence storage (`branch` or GitHub PR/Issue `artifact`), verification
capability requirements (including offline simulators), cross-file invariants
and CI rules in `.github/devloop.yml` on its trusted default branch. See
[Repository Policy](docs/policy.md),
[GitHub Artifacts Evidence Store](docs/artifacts.md) and
[devloop.schema.json](schemas/devloop.schema.json). Run `devloop policy init`,
`devloop policy validate`, `python3 e2e/policy.py` and
`python3 e2e/artifacts.py` for offline acceptance.

## Installation

Install the prebuilt matching `devloop` CLI and `devloopd` daemon together via npm (Node.js 18+, no `postinstall` scripts):

```sh
npm install -g @uniclipboard/devloop
```

Supported prebuilt npm platforms: macOS (`arm64`, `x64`), Linux static (`x64`, `arm64`, glibc and musl) and Windows (`x64`, `arm64`).
To build from source with Go instead, run `go install github.com/UniClipboard/devloop/cmd/devloop@latest` and `go install github.com/UniClipboard/devloop/cmd/devloopd@latest` (or `go install ./cmd/devloop ./cmd/devloopd` from a checkout).
See [Daemon and npm releases](docs/implementation.md#daemon-releases) for checksum verification and npm release automation.

## Repository CLI

After installing `devloop` and `devloopd`, run `devloop init`
at a project root to add a managed discovery block to AGENTS.md. This only
updates local instructions. It does not install a skill, enable dispatch or
replace a repository's existing launcher. Keep the original launcher in use
until the [hosted rehearsal](docs/actions.md) passes. Run
`python3 e2e/migration.py PATH --stage 6` with a local UniClipboard Git
repository to reproduce the [offline migration checks](docs/cli-migration.md).

Discover the available commands offline:

```sh
devloop --help
devloop issue --help
devloop issue create --help
devloop doctor
devloop issue create --template
```

Use `create` as an alias for `issue create`. Choose one submission mode:

```sh
devloop create issue.json                     # Create with intake labels
devloop create issue.json --dispatch --dry-run # Preview all labels offline
devloop create issue.json --dispatch          # Create and request dispatch
```

For [batch creation and dependency checks](docs/issue-batch.md), run
`devloop issue create examples/issue-batch.json --dry-run`. Declare each
task's prerequisites explicitly. A parent waits for all its children.

Only the configured operator should request dispatch. The CLI applies and confirms
`devloop`, `status:triage` and the issue type (`--dispatch` is kept as a
compatibility flag). The relay and missed-dispatch reconciler check that the
configured operator applied `devloop`. A confirmed label does not prove a
coordinator started.

Run `python3 e2e/cli.py` for isolated CLI acceptance. The optional
`--reference PATH` takes a local UniClipboard Git repository containing
the pinned baseline. It runs the upstream creation scenario with a recording
GitHub CLI against the new binary. Neither path needs GitHub access.

## What should happen

A maintainer makes an issue ready on GitHub (the workflow bus). The local Go
daemon detects the operator-applied `devloop` label directly through conditional
GitHub API polling (`ETag` / `If-None-Match`) — or immediately through an
optional webhook relay — checks whether repository policy permits work, and
confirms ownership. It then opens one Lody session on the selected machine.
The session appears in the Lody GUI. A redelivery or restart must not open
another session. An idle repository uses no model tokens.

The starting problem was a scheduled Lody conversation every 15 minutes, even
when no work existed. A small deterministic program can decide when an agent is
needed. Operators should be able to change executors without rewriting their
repository workflow, and run the full loop with only GitHub and their local machine.

```mermaid
flowchart LR
    GH[GitHub workflow bus] <-->|Conditional ETag polling & state reads| D[Local Go daemon]
    GH -. Optional signed webhook .-> GW["Optional relay (Go devloopd relay or CF Worker)"]
    GW -. Lease & ack .-> D
    D <-->|Read state and request transitions| P[Repository policy / devloop CLI]
    P <--> GH
    D <--> DB[(Local SQLite)]
    D --> E[Executor interface]
    E --> L[Lody CLI]
    L --> S[GUI session]
    E -. Future .-> C[Codex CLI or Claude Code]
```

## Start here

| If you want to… | Read |
|---|---|
| Build the first working version | [Implementation handoff and acceptance plan](docs/implementation.md) |
| Download and verify a daemon build | [Daemon releases](docs/implementation.md#daemon-releases) |
| Understand ownership, persistence and recovery | [Architecture](docs/architecture.md) |
| Implement ingestion and task routing | [Event and execution contracts](docs/contracts.md) |
| Create and observe a real session | [Lody adapter](docs/lody.md) |
| Connect the original repository safely | [UniClipboard integration](docs/uniclipboard.md) |

**First milestone.** In a dedicated test repository, one approved ready issue
creates one visible Lody session that returns a fixed receipt. Cover redelivery,
restart and loss of the create response. No code changes, production claims,
PRs, merges or releases are needed to prove this milestone.

The local daemon initiates outbound connections only. No public workstation port
and no Cloudflare account are required. The optional Cloudflare Worker
in `cloudflare/relay.js` accelerates webhook delivery.

## Project boundaries

GitHub holds collaboration records. Each repository defines eligibility, approval
and delivery rules. DevLoop schedules and tracks execution. Lody provides a
session, a selected agent and a visible conversation. Future adapters may use
Codex CLI or Claude Code directly. Neither is implemented.

This standalone project shares a name with UniClipboard's existing repository
workflow. Their [integration boundary](docs/uniclipboard.md) matters. Cloning this
project does not enable any GitHub automation or disable an existing schedule.

## Contributing

Start from [AGENTS.md](AGENTS.md). Use synthetic examples and small, reproducible
end-to-end changes. Never post private session transcripts, webhook bodies or
credentials. Contributions are welcome under the [MIT License](LICENSE).
