# Integrating UniClipboard

This is the first target repository, not a required dependency for other users.
The Go CLI implements the state machine against the newer
[migration baseline](cli-migration.md). Keep the existing GitHub App
as the authority. This historical guide describes the original launcher.

## Reference baseline

These links pin the policy reviewed when this project began. Check the current
default branch before any live integration.

- [Repository command guide](https://github.com/UniClipboard/UniClipboard/blob/bf0c4bf56a1632a986ab5fc7d72c9b0014b55621/tools/issuebus/DEVLOOP.md)
- [Execution instructions](https://github.com/UniClipboard/UniClipboard/blob/bf0c4bf56a1632a986ab5fc7d72c9b0014b55621/.agents/skills/dev-loop/SKILL.md)
- [Serialized App workflow](https://github.com/UniClipboard/UniClipboard/blob/bf0c4bf56a1632a986ab5fc7d72c9b0014b55621/.github/workflows/devloop.yml)
- [Integration decision](https://github.com/UniClipboard/UniClipboard/blob/bf0c4bf56a1632a986ab5fc7d72c9b0014b55621/tools/issuebus/integration.py)

Here `./devloop` means the target repository's existing script. Use a trusted
checkout of its default branch. Never run policy code from an incoming PR.
The daemon devloopd uses the installed sibling CLI. See [dispatch](dispatch.md).

## Replace the trigger

The prior trigger was a Lody schedule every 15 minutes using GPT-6 Luna.
A scheduled session scanned for work, confirmed a claim and delegated execution.
The intended replacement is a webhook and a deterministic daemon. There is no
requirement to run a Luna session for each event. Keep the existing scheduler
unchanged during development.

1. Run `./devloop scan` on a relevant event. Treat an empty list as no work.
   Surface errors separately. Observe the existing priority and handle at most
   one eligible item. Never select an unrelated issue to satisfy a webhook.
2. Re-read `./devloop summary NUMBER`. Check generation, dependencies, holds,
   drift, capabilities and existing work. Preserve the historical cutover.
   A new report may need scope approval. Do not auto-enroll historical issues.
3. For an approved claim, persist the intended request and send it through
   `./devloop request NUMBER FILE --wait`. Confirm the resulting signed event,
   revision, generation and owner. On ambiguous delivery, query confirmed
   history before retrying. Reuse the original ID and payload.
4. Create one independent execution session with the confirmed scope. Tell it
   the claim already exists. It must not scan or claim again. For L1, do not
   repeat a confirmed fast-track start.
5. Observe the expected turn and verify evidence. Use repository commands for
   transitions. Never write control comments or edit status labels directly.
   Keep Lody automatic merge off. Assign CI repair to only one component.
   If Lody already owns repair, observe it without dispatching a second turn.

Before cutover, settle how the daemon authenticates a claim. The current writer
expects an authorized GitHub user for dispatch and uses the App for confirmed
writes. An installation credential is not automatically interchangeable with
that user. Test in a dedicated repository. Do not copy production credentials.

## Routing after the pilot

| Signal | Re-read | Intended effect |
|---|---|---|
| New issue or label change | Ownership, scope and current state | Consider intake or an eligible claim. Ignore automation feedback loops. |
| Human decision or dependency change | Outstanding blockers and evidence | Recover only the resolved condition. Preserve unrelated holds. |
| PR opened or synchronized | Link, head, base and generation | Bind or update the candidate. Invalidate stale observations. |
| Check or workflow completed | Exact PR, run, head, base and repair owner | Reuse the bound session for a confirmed failure, or advance the applicable gate. |
| Review submitted | Current review and required status | Respect blocking feedback. Avoid duplicate work for optional reviews. |
| PR closed | Actual merge commit or unmerged closure | Reconcile integration and remaining outcomes. Never infer merge from closure alone. |

The labels and events above are hints. Reconcile current state even when the
event was produced by the repository's own App. Ignore a transition that is
already confirmed. A missing PR link is a reason to stop, not to guess.

## Delivery rules to preserve

- L0 and L1 integrate automatically after confirmed technical approval and checks.
- L2 also needs a separate authorized GitHub verifier. Two sessions under the
  same GitHub identity do not establish independence.
- L3 needs human approval and manual integration. The target workflow records
  the approved head. A model cannot supply the human decision.
- Daily Alpha retains standing authorization in the trusted release workflow.
  A label, issue body or model prompt cannot select that path.
- Optional CodeRabbit feedback is advisory. The existing collector owns valid
  post-merge follow-up issues. Never create a second copy in the daemon.
- Completion may require multiple outcomes or release evidence. A successful
  agent turn or merged PR alone is insufficient.

## Cutover and rollback

Start in read-only shadow mode. Compare proposed decisions with authorized
repository snapshots. Test duplicate deliveries, missed events, claim contention
and session recovery. Confirm the daemon can operate outside a Lody parent.
Pause the old schedule before enabling live starts. Reconcile existing owners
and sessions first. Record the last delivery and the first live binding.

For rollback, pause dispatch, preserve the inbox, inventory running sessions
and reconcile claims. Restore the old trigger only after confirming that no
second dispatcher can start the same task. Never cancel or close unrelated work.
