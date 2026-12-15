# DevLoop

An event-driven orchestrator for development tasks on GitHub. Its first executor is Lody.

**Status — V1 smoke pilot.** A Go relay and one-shot worker run locally.
Start with the [overnight runbook](docs/v1.md). Run `python3 e2e/run.py`
to exercise the signed delivery path without a live agent. A [read-only replay](docs/v1.md#read-only-replay-of-a-real-issue-event)
of a real GitHub label event completed one real Lody turn. A separate [repository webhook pilot](docs/v1.md#repository-webhook-pilot)
passed with a temporary Cloudflare relay and an initially stopped consumer.
The test resources were retired. GUI confirmation remains open.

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
| Understand ownership, persistence and recovery | [Architecture](docs/architecture.md) |
| Implement ingestion and task routing | [Event and execution contracts](docs/contracts.md) |
| Create and observe a real session | [Lody adapter](docs/lody.md) |
| Connect the original repository safely | [UniClipboard integration](docs/uniclipboard.md) |

**First milestone.** In a dedicated test repository, one approved ready issue
creates one visible Lody session that returns a fixed receipt. Cover redelivery,
restart and loss of the create response. No code changes, production claims,
PRs, merges or releases are needed to prove this milestone.

The pilot uses one machine, one active execution and SQLite on each host.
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
