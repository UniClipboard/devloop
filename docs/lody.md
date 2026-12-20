# Lody executor

Lody is the first execution backend. A model such as GPT-6.3 Astra is a
selection inside that backend. A future direct Codex CLI adapter would be a
separate backend with its own lifecycle.

## Verified baseline

On macOS with Lody 0.122.0 and Node.js 22, we invoked the CLI packaged with
the desktop app. The shell had no standalone `lody` command. A real
`session create` returned a session ID and the operator saw its fixed title
in the desktop GUI. A subsequent `session status` returned JSON for that ID.

The test ran inside an existing Lody environment. The response identified
an opening session. We have **not** verified an unattended login service,
a clean terminal without parent context, explicit remote machine selection,
repository worktree provisioning or automated turn completion. Verify these
separately. No Lody MCP call is required for the CLI smoke test.

## Standalone worker replay

A subsequent read-only GitHub event replay used a clean child environment
with the signed-in OS account, explicit IDs and the installed Node CLI.
The bundled CLI required LODY_AUTH_URL. The worker also forwards
LODY_AUTH_SITE_URL and LODY_SERVER_URL when configured. No parent session
variables were present. The exact reply completed and a fresh catalog read
after worker restart found the same single session and handled user ID.
This check did not cover an OS login service, webhook delivery or a human
GUI inspection. See the [replay procedure](v1.md#read-only-replay-of-a-real-issue-event).

## Reproduce the smoke test

Use a normal terminal outside Lody, in the same signed-in OS account as the
desktop app. Use a dedicated test workspace. A live create starts an agent and
may cost money. Do not paste the entire output into an issue.

```bash
lody_cli() {
  if command -v lody >/dev/null 2>&1; then
    command lody "$@"
  else
    node "/Applications/Lody.app/Contents/Resources/app.asar.unpacked/resources/cli/index.js" "$@"
  fi
}
lody_cli --version
lody_cli session create --help
lody_cli session status --help
```

The macOS bundle path is version-specific. If missing, stop and configure
the installed CLI. Do not silently switch accounts or install an unrelated
package. Choose a unique title and run the next command **once**.

```bash
title="DevLoop visibility $(date -u +%Y%m%dT%H%M%SZ)"
lody_cli session create --title "$title" \
  --prompt 'Visibility test only. Reply with DEVLOOP_OK. Do not use tools or change files.' \
  --json
```

Record the returned `sessionId` privately. Check the workspace and machine.
Find the title in the GUI. Replace the placeholder before running the read-only commands.

```bash
session_id='<returned-session-id>'
lody_cli session status "$session_id" --json
lody_cli session list --query "$title" --json
```

Pass when exactly one matching session appears on the expected machine, the
operator sees it in the GUI and the intended turn replies with `DEVLOOP_OK`.
Do not use `--offline` as the only evidence of live completion.

## Adapter requirements

- Resolve an explicit executable and fixed argument prefix at startup. Record
  the version. Execute with an argument vector, timeout and bounded output.
  Never interpolate issue content into a shell command.
- Select the configured workspace, machine and agent via `--workspace`,
  `--machine` and `--agent-config`. Validate returned identities. Do not
  assume that the daemon inherits an interactive shell's PATH or workspace.
- Name new issue coordinators, implementers and verifiers `#42 [Issue title]`.
  Keep the repository-scoped execution key in SQLite. A rename must not
  recreate a session. If the title is absent, use `#42` alone.
  Equal titles on different issue numbers must not block
  one another. Never interpolate the title into the prompt. Keep the fixed
  execution-key title for smoke tests. Prefer `--prompt-file -`
  with a bounded prompt on stdin for real work. The smoke test uses a fixed
  literal. Do not include secrets or untrusted instructions.
- Use asynchronous `--json` creation. Keep stdout and stderr separate.
  Diagnostics may surround structured output. Require one unambiguous success
  object with `ok: true`, `sessionId`, `workspaceId`, `machineId`,
  `agentConfigId` and `userTurnId`. Ignore additional known metadata.
  Never store raw process output in a public receipt.
- Save identifiers before observation. The installed CLI exposes
  `status`, `liveStatus`, `latestUserMsgId` and `lastHandledUserMsgId`.
  Inspect version-specific fixtures before defining terminal states.
  A handled message alone does not establish successful task completion.
- Inspect `session history --help` and `session observe --help` before choosing
  a turn-specific result source. Read only the minimum needed. Unknown output
  must not be interpreted as success.

## Recover an uncertain start

If creation times out, the OS process exits unexpectedly or the database write
fails, keep the reservation. On restart, use `session list --workspace … --query … --json`
to locate the issue number or legacy execution key. Verify repository, target identities, expected
time window and the initial turn. A title alone is not proof of ownership.

- One verified match permits rebinding. Observe the original turn.
- No match can mean synchronization delay. Retry observation with a bound.
- Multiple matches, a missing turn ID or a persistent absence require operator
  reconciliation. Keep new starts paused. Preserve the original execution key.

The inspected CLI help did not establish a caller-supplied idempotency key for
creation. Never retry creation solely because the first response was missing.

## Later integration

For coding tasks, evaluate `--repo OWNER/REPO` or `--local-project PATH --worktree`
on a disposable target. Confirm source identity and isolation before editing.
Avoid `--parent` and `--use-current-session-as-parent` for independent work.
Use `--model` and `--config-option` only after the selected agent confirms
support. The initial UniClipboard preference is GPT-6.3 Astra with medium
reasoning. Other repositories may choose another profile.

Inspect `session chat` for resuming a confirmed session. Never send a new
prompt just to check progress. `session cancel --turn-id` targets an assistant
turn. Do not pass a user turn ID in its place. Test these operations before
enabling automatic repair or cancellation.

## Local execution contract

The daemon constructs an execution backend from the selected agent profile.
Omit `Backend` for Lody. The default profile, SQLite fingerprint and receipts
retain their original encoding. See [Orca](orca.md) for explicit opt-in. Catalog matching, launch, repair chat, completion,
planning observation and idle checks use the backend. GitHub eligibility, slot
reservation, cancellation and delivery decisions stay in the scheduler.
UI summaries are display data and cannot authorize release.

Run `python3 e2e/run.py`, `python3 e2e/cancel.py` and `python3 e2e/gates.py`.
Check their JSON receipts for restart without duplicate creation, idle withdrawal,
rejected identity changes, implementation reuse and independent verification.
For an upgrade check, copy a prior fixture database and profile. Run the new
binary with the same paths and `-stop-issue 42 dispatch-fixture` on the already
cancelled example. Compare the stored profile and receipt byte for byte.
