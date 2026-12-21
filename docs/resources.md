# Developer resource pool

Keep the session in the current worktree. Run a foreground command in a private
source copy on one idle machine. The controller requires macOS or Linux,
Git and Python 3.12+ (or 3.11 with the tar extraction filter backport).
SSH workers support macOS, Linux and Windows with Python 3.9 or newer.
The controller tries `python3` and then `python` during discovery. It uses
the successful command for dispatch. The short bootstrap supports POSIX
shells and Windows OpenSSH with `cmd.exe`. Worker code and job arguments
travel on standard input before the archive. No worker installation is needed.

## Declare machines

Run the installed CLI. Discovery and reservations need no checkout.

```sh
devloop resource init
devloop resource list
devloop resource list --json
```

Edit the private `resources.toml` printed by `init` in the DevLoop home.
All repositories using that home share discovery. Use the same private directory
for the CLI (`DEVLOOP_HOME`) and the daemon profile. Never commit inventories.
Initialization preserves existing files. The [template](../internal/resource/example.toml) enables
only the local machine. Remove that entry to keep all tasks remote.
Use a short unique name for each node. Configure accounts, jump
hosts and keys in OpenSSH. Verify each SSH alias and host key before use.
The pool requires noninteractive authentication and strict host key checks.
Declare only trusted execution accounts approved to receive the source.

Each SSH target requires an explicit source grant per clone. Add the canonical
absolute Git common directory from `git rev-parse --path-format=absolute --git-common-dir`
to its `repositories` array. Linked worktrees share this grant. A different clone
needs a separate entry. An omitted list permits discovery only. Local execution
keeps the source on this machine. Commands run as the execution account and
are not sandboxed. Review source and commands before running them.

```toml
[nodes.here]
transport = "local"

[nodes.studio]
transport = "ssh"
host = "mac-studio"
repositories = ["/work/example/.git"]
```

## Before acquiring a lease

From the intended clone, check the actual planned files against the trusted
base. Include both names of a rename. Repeat after a scope change.

```sh
devloop resource preflight --base "$BASE_SHA" -- src/main.go
devloop resource preflight --base "$BASE_SHA" --node studio --mode run -- src/main.go
```

When no profile matches valid planned paths, both modes exit 0 and return
`{"status":"not_applicable","mode":"verify","profiles":[]}` with the requested
mode. Skip node selection, transfer consent and resource receipts. Keep
`data.paths` and all local capability, approval, independent verification
and visual evidence requirements. Reuse App-confirmed Gate 1 approval for
the unchanged plan. Recheck the full candidate diff before delivery.
A new path can require evidence. Explicit `resource verify` fails when
no profile applies to the requested gate.

For matched profiles, require exit 0, a nonempty profile list and
`ready: true`. Stop before acquisition on errors or unknown results.
Report the affected gates privately. Never infer success from error text.

The JSON groups Gate 2 and Gate 3 requirements by profile. Paths select checks.
They never filter the source archive. Probes send the embedded discovery code
without an archive or task command. Each profile needs one eligible node.
Exit 75 means at least one profile lacks placement. Inspect each node's
`state`, `authorization` and `reason`. A ready machine can lack the required
capability or source permission. Wait for `busy` or `loaded`, check connectivity
for `unavailable`, and check tools or devices for `capability_missing`.
Computer Use only permits the separate visual reservation.

With a private inventory and verification profiles, `devloop request` checks
committed-source placement before dispatching claim, resume or takeover.
Supply concrete repo-relative filenames in `data.paths`. A ready step in the
same batch can also supply them. Use the matching origin and the trusted
default branch. Requests without inventory keep the existing local checks.
The extra `run` check is for planned working-tree commands. A run grant alone
cannot satisfy committed verification. Preflight reserves no capacity.

Keep the full registered capability list in each ownership request. A missing
platform or environment can be supplied by a ready SSH node with a valid
verify grant only when a matching default-branch profile requires it. Each
profile that needs such a capability must have an eligible remote node.
Tools still require local availability. Policy file overrides cannot authorize
remote substitution. An isolated `DEVLOOP_HOME` reads only its own
`resources.toml`. Use the same home and clone for preflight and acquisition.

```sh
devloop status 42 --paths src/native_windows.go
devloop next 42 --paths src/native_windows.go
```

With paths, both commands check placement when an ownership action is
possible. Without paths they retain the local capability check. The request
repeats preflight. Only a confirmed App event grants ownership. Check owner,
revision and generation after dispatch. Run `python3 e2e/remote_claim.py`
to exercise claim, resume, takeover and rejection cases with simulated
GitHub and SSH transports. The run prints its JSON receipt path.

Ask once for all missing transfers. Identify the clone, target nodes and
accounts, duration and modes. State the full scope from the report. For example,
“May these nodes receive the entire tracked candidate tree for both gates,
including unchanged files and any tracked secrets, until the agreed deadline?
The archive excludes local edits, untracked and ignored untracked files,
Git metadata and history.” A working-tree request must also disclose current
edits, including staged and unstaged changes. Deleted files are absent.
Neither mode supports symlinks or submodules. Ignore rules never remove
tracked files from the archive.

An operator can restrict a grant inside an SSH node table. Use an offset-aware
TOML timestamp. Replace the example deadline and alias before use.

```toml
[nodes.studio]
transport = "ssh"
host = "mac-studio"
repositories = [
  { path = "/work/example/.git", host = "mac-studio", mode = "verify", expires = 2027-01-01T00:00:00Z }
]
```

A scoped entry binds the clone and SSH alias to one mode. It excludes
`--include`. Remove the entry to revoke it. Grants are additive. The original
string form remains a standing grant for both commands, including explicit
`--include` paths. Remove any broader grant when limiting access.

Keep the report private. The coordinator and executor can compare `scope_id`
for the same clone, node, SSH alias, mode and archive rules. Recheck the live
inventory in each checkout. Reuse a current authorized scope without asking
again. A digest or chat message alone confers no permission. The controller
rechecks inventory before each upload. Revocation cannot recall data already
sent. Orca and operating-system approval prompts remain independent. Grants
do not authorize network access, devices, signing or repository actions.

## Discovery and admission

Each list request queries the execution account. No device registry or daemon
is required. The OS and architecture come from Python. The GUI flag checks
console ownership on macOS, display variables on Linux and membership
in the active non-service console session on Windows. A Windows SSH session
can manage VirtualBox even when it cannot display interactive windows. A desktop logged in elsewhere may be inaccessible from SSH.
Tool tags reflect executable lookup for Go, Docker, Bun, Node, Java, ADB,
Xcode (xcodebuild), Cargo and Flutter. Use the exact tag printed by the list.

| Kind | Inventory | Ready condition |
|---|---|---|
| `utm` | `utmctl list` | Started or running |
| `parallels` | `prlctl list -a` | Running |
| `virtualbox` | `VBoxManage list vms` and `showvminfo` | Running |
| `android-device` | `adb devices -l` and system properties | Authorized, connected and boot complete |
| `android-emulator` | ADB plus `emulator -list-avds` | Connected and boot complete |
| `ios-device` | `xcrun xcdevice list` | Available physical iOS device without an error |
| `ios-simulator` | `xcrun simctl list devices -j` | Available iOS runtime and booted device |

Install native tools on each execution host. The worker also searches common
SDK, Go and macOS application directories. Windows workers look for
VirtualBox under `VBOX_MSI_INSTALL_PATH` or `ProgramFiles/Oracle/VirtualBox`
and for the Android SDK under `LOCALAPPDATA/Android/Sdk` by default. ADB can start its local server.
The pool never starts a guest, emulator or simulator. UTM must already be
open on macOS. A closed UTM application, missing tools, timeouts and failed
queries appear in the checks. A disconnected physical device may disappear
from the native list. An unreachable host has no current inventory.

Each row gives a generated alias, display label, native state and scheduling
availability. Aliases hide the native ID and can change when a device
reconnects. The worker resolves the ID locally. An online device is unavailable
while its host is busy or loaded. A running VM may still require guest access.
A device may require unlocking or additional permissions for a specific task.

Use the same account and home for all callers on a machine. Use one controlling
host per device. The pool cannot coordinate separate views of a shared device.

The controller probes up to eight machines concurrently. A failed probe,
including missing worker prerequisites, shows as `unavailable`. A lock holder
makes the host `busy`. A ratio at or above the optional `max_load` makes
the host `loaded`. Unix workers divide one-minute load by logical CPU count
(default threshold 1). Windows workers sample system CPU utilization over
300 ms (default threshold 0.9). The lowest eligible ratio wins. These metrics
approximate relative pressure across operating systems. Neither measures
available memory.
Host ties follow declaration order. The first ready matching target wins.
Plain commands skip device discovery. Targeted commands query only the
relevant provider. The worker rechecks the selected alias under the host lock
after the source upload and declines a stale selection before execution.

## Windows visual validation

To authorize Codex Computer Use for visual checks and clicks on a specific
Windows node, add `computer_use = true` inside its private node table.
The default is off. This permission covers only the requested validation.
It grants no OS permissions. The `computer_use_authorized` field records
local consent independently of the SSH GUI flag and live tool availability.

1. Verify that Codex Computer Use is available in the matching Windows desktop
   session. Identify the intended application and task.
2. Run `devloop resource reserve --node NAME` in a terminal with open standard input.
   Wait for the reservation message. The command holds the same host lock as
   a build and sends no checkout. It does not launch a desktop session.
3. Keep the terminal open while performing the authorized interactions in
   the Windows session. Stop immediately if the reservation ends.
4. Press Enter to release the host. Closing standard input also releases it.

## Run tasks

```sh
devloop resource run --os linux --headless --tag go --out .build/linux-result -- \
  sh -ec 'go build -o "$DEVLOOP_RESOURCE_OUT/devloop" ./cmd/devloop'

devloop resource run --os windows --tag go -- go version
devloop resource run --gui --kind android-device -- adb get-state
devloop resource run --node studio --kind ios-simulator -- \
  sh -ec 'xcrun simctl getenv "$DEVLOOP_RESOURCE_ID" HOME'
devloop resource run --kind parallels -- sh -ec 'prlctl status "$DEVLOOP_RESOURCE_ID"'
```

Use `--resource ALIAS` to pin a listed target. Combine filters as needed. Repeat `--tag` to require multiple capabilities.
Use `--arch` with the exact value from the list. A command receives
`DEVLOOP_RESOURCE_NODE`, and a target selection adds `DEVLOOP_RESOURCE_ALIAS`,
`DEVLOOP_RESOURCE_KIND` and `DEVLOOP_RESOURCE_ID`. Android targets also set `ANDROID_SERIAL`.
Commands execute on the host. Use the selected native tool to address a guest
or device. Check task-specific prerequisites
in the command and keep all work in the foreground. Follow device permission
rules. The lock coordinates pool callers sharing `~/.unic-pool/host.lock`.
It cannot block unrelated processes, other accounts or manual device use.
No task is evicted. Exit 75 with node rejection reasons means no work started.
Check the list before retrying. A launched command retains its own exit code.

The source archive includes current tracked file contents, including unstaged
edits. Deleted files are absent. Add specific non-ignored untracked files with
`--include PATH` relative to the repository root. Links and submodules are
unsupported. Finish edits before dispatch. The worker checks the archive
SHA-256 before extraction. It creates regular files exclusively inside a
fresh directory. Older workers use the same restricted extraction path. The copy excludes Git metadata and untracked dependencies. Prepare dependencies inside the command as
needed. Never put secrets in command arguments or output.

Standard input is closed. Output normally streams back to the session.
With `--out NEW_DIRECTORY`, both command streams go to standard error and
the worker returns the contents of `$DEVLOOP_RESOURCE_OUT` even for a failed command.
Check the exit status before using results. An interrupted transfer may leave
partial output. Other temporary files are removed on normal worker exit.
A disconnect can leave the task running. Check host state before resubmission.

## Verify a candidate

Choose a trusted default-branch base and the full candidate commit. Provide
one approved argument vector for every matched profile of the chosen gate.
Keep command files outside the checkout. The worker never infers authorization
from a profile or executes commands from PR metadata.

```sh
devloop resource verify --base "$BASE" --head "$HEAD_SHA" --gate gate3 \
  --commands "$PRIVATE/commands.json" --out "$PRIVATE/new-result"
```

Example command file for two Go targets with prepared toolchains:

```json
{"desktop-macos":["go","version"],"desktop-windows":["go","version"]}
```

The example checks tool availability only. Use the actual approved acceptance
commands for delivery. Match both rename paths against base policy using the
merge-base diff. Archive the candidate tree directly from Git objects. All jobs
share one source digest. Uncommitted files never enter this archive.

Only the requested device and VM providers run during verification. Emulator-only Android checks query boot state only for emulator-prefixed serials. Full discovery remains available via `devloop resource list`.

Each profile needs one machine with all required capabilities. The controller
maps `win32` to Windows. It supports platform constraints, discovered tool tags
and up to one ready VM or device per profile. Unrecognized capabilities fail
placement. Allocate at most one profile per host per round. Independent hosts
can run concurrently. A busy or unavailable target cannot pass. No command
starts twice after uncertain delivery. The network field records a requirement.
Use an approved offline environment for offline checks. The CLI does not create
a network sandbox or authorize device interaction.

Inspect `receipt.json` and each profile's output directory. A complete batch
returns 0, a failed command or transfer returns 1, and missing capacity alone
returns 75. Other profiles may already have run. Preserve partial evidence.
Never retry a whole batch without checking the first results.

For independent Gate 3, the dispatcher reads the inventory next to its private
worker profile. It checks placement before launching a verifier. Source grants
are checked again in the verifier checkout. A passing verifier must return the
summary as a JSON string in `resource_receipt`. DevLoop validates base, head,
gate, digest format, exact profile set and successful exits before signing the
observation. This is verifier-reported evidence. Without an inventory, local
capability checks apply. The CLI also supports explicit Gate 2 runs by the
implementer. Keep CI checks and manual approvals in their normal workflows.

## Replay

Run `sh e2e/resources.sh`. It creates two disposable Git worktrees, uses
stand-ins for SSH and native tools, checks all seven kinds, disconnects,
placement, contention and source isolation,
and prints a directory containing a log, inventory, result and checksums.
Run `shasum -a 256 -c SHA256SUMS` there. Real SSH and device acceptance require
a separately authorized inventory.


For real SSH acceptance, run
`sh e2e/resources-ssh.sh MAC_NODE WINDOWS_NODE` with two authorized idle
machines that have Go on PATH. This sends a tiny isolated Go fixture to both
nodes. It verifies native compilation and execution, source hashes, output
recovery, competing task refusal and lock release. It does not start guests.
Omit WINDOWS_NODE for macOS-only acceptance. The evidence directory includes the private discovery inventory and checksums.
Keep the directory local.


### Offline preflight acceptance

Run `sh e2e/resources-preflight.sh` and inspect the printed directory's
`receipt.json`. The synthetic SSH and GitHub commands exercise a ready
Computer Use node without source consent, denied and accepted dispatch,
busy and missing capabilities, both gates, linked worktrees, another clone,
expiry, revocation during discovery, mode changes and extra files. The receipt
includes only synthetic observations and digests. Run `sh e2e/resources.sh`
for existing inventory, scheduling and receipt compatibility. Live SSH and
Orca approval behavior require separate operator-selected acceptance.
