# Working on DevLoop

Read [README.md](README.md) and [the handoff](docs/implementation.md) first.
This is an independent repository. Work here unless the operator authorizes a
separate integration change. Do not run a target repository's task scanner just
because you opened this project.

## Current priority

Prioritize local use of `devloop` and `devloopd`. Keep GitHub as the workflow
bus. Use direct GitHub API polling for issue discovery. The default workflow
must work with outbound connections only, without a webhook receiver, relay
or public endpoint. Use [direct dispatch](examples/dispatch-direct.json) for
examples and acceptance.

Keep cloud services, hosted relays, remote sync and cloud deployment out of
scope unless the operator explicitly requests them. Leave existing optional
integrations in place.

## Working rules

- Write documentation, identifiers and public examples in English.
- Start with the smallest complete path. List failure cases before changing behavior.
  Prefer command-line end-to-end runs with a machine-readable receipt.
- Use Go for the local daemon. Keep GitHub policy, scheduling and executor
  process control separate. Introduce a second adapter only for a real use case.
- Use the installed Lody CLI through an argument vector. No dependency on a
  parent Lody conversation, internal databases, GUI scripting or undocumented APIs.
- Keep example IDs synthetic. Never commit credentials, raw deliveries, transcripts,
  local databases, user-specific paths or configuration.
- No live agent calls in default CI. Require explicit operator selection of a
  test workspace and repository before live runs. A live call may incur cost.
- Keep the evidence boundary clear. An accepted CLI call, visible session,
  completed turn, passed checks and merged PR are distinct observations.
- Update the relevant contract and acceptance scenario with each change.
  Include commands, results, untested paths and the next runnable step at handoff.
