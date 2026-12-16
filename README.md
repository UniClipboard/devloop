# DevLoop

An event-driven orchestrator for development tasks on GitHub. Its first executor is Lody.

**Status — maintainer-triggered dispatch.** The [deployment guide](docs/dispatch.md)
covers signed repository events, a durable Cloudflare inbox and a supervised
local worker. The selected maintainer adds `devloop-dispatch` to each selected issue.
The worker admits up to four issues by default. Each eligible issue gets its own repository coordinator. Repository instructions and the App govern
ownership, human decisions, coding workers and delivery. A bound session
does not establish that an issue has shipped.

Run `python3 e2e/run.py` for local acceptance. The [smoke pilot](docs/v1.md)
remains available separately. Smoke mode never requests development work.

## Independent verification

[Gate 3](docs/gate3.md) supports separate Lody implementation and
verification sessions under one GitHub account. The opt-in signer also
supports existing candidates with confirmed implementation provenance.
Run `python3 e2e/gates.py` for offline acceptance.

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
devloop create issue.json                     # Create only
devloop create issue.json --dispatch --dry-run # Preview all labels offline
devloop create issue.json --dispatch          # Create and request dispatch
```

Only the configured operator should request dispatch. The CLI confirms
`devloop`, `status:triage` and the issue type before adding `devloop-dispatch`
in a separate request. The relay checks the sender of the resulting
`labeled` event. A confirmed label does not prove a coordinator started.
If the second request fails, inspect the reported issue and repair its
labels there. Do not run creation again.

Run `python3 e2e/cli.py` for isolated CLI acceptance. The optional
`--reference PATH` takes a local UniClipboard Git repository containing
the pinned baseline. It runs the upstream creation scenario with a recording
GitHub CLI against the new binary. Neither path needs GitHub access.

## What should happen

A maintainer makes an issue ready. GitHub sends a webhook. A local daemon wakes up,
checks whether the repository permits work and confirms ownership. It then opens
one Lody session on the selected machine. The session appears in the Lody GUI.
A redelivery must not open another session. An idle repository uses no model tokens.

The starting problem was a scheduled Lody conversation every 15 minutes, even
when no work existed. A small deterministic program can decide when an agent is
needed. Operators should be able to change executors without rewriting their
repository workflow.

```mermaid
flowchart LR
    GH[GitHub] -->|Signed event| GW[Webhook gateway]
    GW --> Q[(Durable inbox)]
    D[Local Go daemon] -->|Lease and acknowledge| Q
    D <-->|Read state and request transitions| P[Repository policy]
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

The smoke pilot uses one machine, one active execution and SQLite on each host.
Run the Go relay behind HTTPS. The relay must work while the machine is offline.
The local daemon initiates outbound connections. No public workstation port is required.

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
