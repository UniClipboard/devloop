# Local Orca execution

Use the installed Orca CLI and a signed-in local app. The adapter was exercised
with CLI 1.4.314 and a Codex chat. It passes only HOME and PATH to the CLI and
selects the local environment explicitly. No parent session or bot is required.

## Live acceptance

This command sends a real agent turn and can incur charges. Select a trusted
test repository, its local Orca repository ID and a chat-capable agent.
Check them with `orca repo list --json` and `orca agent installed --json`.

```sh
python3 e2e/orca.py --cli "$(command -v orca)" --workspace "$ORCA_REPO_ID" \
  --repo example-org/demo --agent codex
```

The script builds devloopd and uses a private database and a synthetic issue
number. The `orca-smoke` mode sends only a random marker prompt. It performs
no GitHub discovery, authorization or delivery. The script verifies one reply,
replays altered copies of the receipt and resumes a timed-out wait. It removes
the exact clean worktree by instance identity and checks branch deletion.
A failure leaves local state for inspection. Check the original session before
any further action. Never force removal or retry an uncertain launch.

Share only `artifacts/e2e/orca-*/receipt.json`. It contains hashed identities,
the binary digest, marker and check results. The adjacent files are private.

## Direct dispatch

Start from [the direct profile](../examples/dispatch-direct.json). Set
`Backend` to `orca`, `Machine` to `local`, `Workspace` to the local Orca
repository ID, `Agent` to the chat agent ID and `CLI` to an array containing
the absolute CLI executable path. Use a separate state file. The GitHub
repository name, numeric ID, operator, dispatch label, App lease and human
approval rules remain in effect. Managed verifier profiles, remote relays and
terminal fallback are unsupported. Omit `Backend` for existing Lody profiles.

The daemon reserves capacity before creating an independent worktree with
setup skipped. It records the worktree ID and instance identity, then starts
a blank chat. A blank chat may be absent from the agent catalog. The launch
receipt must bind the chat to the new worktree, the catalog must contain no
conflicting agents and the addressed chat must have empty history. The daemon
records the session and prompt digest before sending. It stores the accepted
request ID in `UserTurnID`. An interrupted start stays reserved for inspection.

A successful observation requires the original request, an exclusive successful
turn, a unique matching local chat and complete history with the original prompt
and a final reply. Ambiguous, truncated or unavailable evidence cannot establish
completion. Resume a bound wait using the same profile and database. The
daemon never resends on a timeout. A reply alone grants no lease and cannot
prove delivery. The repository workflow still controls closure and release.
