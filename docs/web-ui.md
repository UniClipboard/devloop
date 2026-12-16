# Web UI Contract & Testability Guide

The DevLoop Web UI (`web/`) is built with MIT-licensed **affectUI** components and served by the local `devloopd ui` subcommand. It models a **1 Account = 1 Org -> Projects -> Multi-Repo -> Tasks** hierarchy, focusing on:

1. Which tasks are currently running (`1/1` single-slot cap and `0` idle model tokens).
2. Task level (`L1` / `L2` / `L3`), revision count, and per-task / scoped token usage (`unknown` remains `unknown`).
3. Hands-on operator controls (pause/resume, resolving `create_uncertain` holds, multi-repo binding per project, and synthetic task dispatch).

## Running Locally (`devloop` CLI — No Cloudflare Required)

Use the unified `devloop` CLI for normal foreground and background operation.
Cloudflare Access, Cloudflare Tunnel, Cloudflare Pages and Cloud Sync are
strictly optional extensions — local dispatch and loopback UI work out of the
box without running `devloop login` or `devloop enroll`:

```sh
# 1. Run locally in the foreground (dispatcher + loopback UI/API, Ctrl+C to stop)
devloop start
devloop start --ui-only         # run only the local loopback UI/API server
devloop start --no-ui           # run only the GitHub-bus dispatcher

# 2. Or run as a background service (launchd on macOS, PID daemon elsewhere)
devloop daemon start
devloop daemon status
devloop daemon logs --lines 50
devloop daemon restart
devloop daemon stop

# 3. Optional: enable remote Cloudflare Access + Tunnel exposure
devloop login --team-url https://<team>.cloudflareaccess.com --aud <AUD> --allowlist you@example.org
devloop start --tunnel          # explicitly enable Cloudflare Tunnel for this run
devloop login --provider local  # reset back to loopback-only mode without Cloudflare
```

Runtime settings are saved to `$DEVLOOP_HOME/runtime.json` (`~/Library/Application Support/DevLoop/runtime.json` on macOS) and default to `auth.provider: "local"` with `tunnel.enabled: false`. Tunnel exposure is strictly opt-in (`--tunnel` or `devloop login --enable-tunnel`) and fails closed unless `cf-access` authentication is configured.

### Low-level `devloopd ui` (CI / Development)

To invoke the low-level daemon directly or run Vite hot-reload:

```sh
cd web && npm install && npm run build && cd ..
go build -o devloopd ./cmd/devloopd
./devloopd -listen 127.0.0.1:8787 -state intake.sqlite -report status.json -static web/dist -auth dev-otp ui
```

For Vite hot-reload during frontend development (`vite.config.ts` proxies `/api` to `127.0.0.1:8787`):

```sh
cd web && npm run dev
```

## Authentication (`-auth` and Cloudflare Pages Functions)

| Mode | Behavior |
|---|---|
| `cf-access` (local `devloopd ui` or Cloudflare Pages Functions) | Verifies RS256 `Cf-Access-Jwt-Assertion` (or `CF_Authorization` cookie) against `${CF_ACCESS_TEAM_URL}/cdn-cgi/access/certs`, checking `aud` (`CF_ACCESS_AUD`), `iss`, `exp`, and optional `DEVLOOP_UI_ALLOWLIST`. Email OTP is sent and verified by Cloudflare Access at the edge; logout redirects to `/cdn-cgi/access/logout`. |
| `dev-otp` (loopback only) | Loopback-only 6-digit email OTP (`482910` or `DEVLOOP_UI_DEV_PIN`) issuing an HttpOnly `devloop_session` cookie. Rejects emails outside `DEVLOOP_UI_ALLOWLIST` with `403`. |

### Cloud-First Multi-Device Sync (`cloudflare/sync/` + Cloudflare D1)

Machines act as lightweight local staging caches (`intake.sqlite` + `sync_outbox`) and push idempotent deltas outbound over HTTPS to `devloop-sync` Worker + Cloudflare D1 (`devloop-cloud`), requiring no `cloudflared` tunnel or custom domain:

```sh
# 1. Generate a 15-minute single-use command in Web UI ("设备" -> "+")
# 2. Run on any Mac / Linux machine:
devloop enroll --server https://devloop-sync.<subdomain>.workers.dev --token dlv_enr_... --name "MacBook Pro"
```

- **Offline-first**: Local changes accumulate in `sync_outbox` with monotonic `seq` + `event_id` deduplication and drain in order on reconnect with exponential backoff.
- **Real-time & Cloud->Device commands**: Online devices sync every few seconds and consume queued `device_commands` (`pause`, `resume`, `resolve`, `dispatch`) automatically.
- **Pages Functions D1 binding**: Bind D1 `DB` (`devloop-cloud`) and env var `SYNC_SERVER_URL` on the Cloudflare Pages project so `devloop-web` reads all enrolled devices and aggregated tasks directly from D1 (even when machines are asleep).

### Per-device admission limits

Apply `0002_lody_workspace.sql`, `0003_device_limit.sql`,
`0004_lody_workspace_slug.sql` and `0005_task_progress.sql` in order from
`cloudflare/sync/migrations/` to D1 (for example, `wrangler d1 migrations apply devloop-cloud --remote` followed by `wrangler deploy` in `cloudflare/sync/`) before deploying the sync Worker and Pages Functions. Upgrade
`devloopd` for both sync and dispatch. Run them against the same SQLite file.
The Pages deployment alone cannot change admission on an older daemon.

Open the device manager with the plus button beside Devices. Edit a device's
concurrent task limit and save. The authenticated endpoint
`POST /api/v1/devices/{id}/max-parallel` accepts a positive safe integer in
`{"maxParallel": 3}`. It returns 204 on save, 400 for invalid values or
malformed device IDs, 404 for missing or revoked devices, and 503
(`code: "migration_required"`) if D1 has not applied `0003_device_limit.sql`
yet.

D1 stores the latest request separately from the reported limit. Each sync
push returns the requesting device's `desired_max_parallel`, including after
an offline edit. Dispatch reads the cached setting on its next poll. The UI
shows a pending change until a heartbeat reports the same value. The workspace
total uses reported values. A matching report does not establish task completion.

Run `cd web && npm run test:functions` from the repository root to check
two devices, stale heartbeats, invalid requests and revocation. Run
`python3 e2e/run.py` from the root to check live admission and restart.
The dispatch receipt records reported limits of 2, 1, 2 and 3.

### Cloudflare Pages Deployment (`web/` + `web/functions/api/v1/[[path]].ts`)

When connecting Cloudflare Pages directly to GitHub (`Root directory: web`, `Build command: npm run build`, `Build output directory: dist`, `NODE_VERSION=22`), Cloudflare Pages automatically deploys `web/functions/api/v1/[[path]].ts`:

- `CF_ACCESS_TEAM_URL` (required, or `DEVLOOP_CF_TEAM_URL`): e.g. `https://<team>.cloudflareaccess.com`
- `CF_ACCESS_AUD` (required, or `DEVLOOP_CF_AUD`): Application Audience (AUD) Tag from Cloudflare Zero Trust Access
- `DEVLOOP_UI_ALLOWLIST` (optional): comma-separated allowed operator emails
- `DEVLOOP_API_ORIGIN` (optional): upstream `devloopd ui` URL (e.g. via Cloudflare Tunnel). When omitted, authenticated requests receive an interactive synthetic workspace (`source: "pages:fixture"`).

The Functions handler is strictly fail-closed: if `CF_ACCESS_TEAM_URL` or `CF_ACCESS_AUD` is unset, `GET /api/v1/auth/session` returns `authenticated: false` (`reason: "cf_access_unconfigured"`) and all protected `/api/v1/*` endpoints return `401`. If the frontend is hosted statically without `/api/v1/*` mounted (`200 text/html` SPA fallback), `HttpDataSource` throws `ApiNotMountedError` and the UI renders `datasource-error` (with a 1-click fixture preview fallback) instead of falling back to the `dev-otp` form (preventing `405 Method Not Allowed`).

## Swappable Data Sources (Real vs. E2E / UI AI Automation)

Both the Go backend and React frontend support swapping data sources without code edits:

### 1. Backend Startup Switch (`devloopd ui`)
- **Real SQLite**: `-source sqlite -state intake.sqlite [-report status.json]` reads `intake` (dispatch mode), `execution` (smoke mode), and `status.json`, storing UI annotations (`ui_annotations`, `ui_projects`, `ui_repos`, `ui_state`) in separate tables so worker lock invariants remain intact.
- **Fixture Mode**: `-source fixture [-fixture-file path/to/seed.json]` runs against an in-memory synthetic store.

### 2. Backend Runtime Override (Loopback E2E Only)
Pass `-allow-test-override` on loopback to enable:

```http
POST /api/v1/__test__/datasource
Content-Type: application/json

{"mode": "fixture", "snapshot": { ... }}
```

Set `{"mode": "primary"}` to switch back to the primary SQLite store. Without `-allow-test-override`, this endpoint returns `404`.

### 3. Frontend URL & Runtime Switch
- **Query string**:
  - `/?source=api` (default in production build)
  - `/?source=fixture&scenario=default|empty|uncertain|high-tokens`
  - `/?source=fixture&view=email` or `view=otp` (starts unauthenticated for login flow tests)
- **Browser Runtime Hook (`window.__DEVLOOP_TEST__`)**:
  - `window.__DEVLOOP_TEST__.getState()` — inspect active datasource, auth state, and counts.
  - `await window.__DEVLOOP_TEST__.useSource("api" | "fixture", "default")` — hot-swap datasource live.
  - `await window.__DEVLOOP_TEST__.loadScenario("empty" | "uncertain" | "high-tokens")` — switch preset.
  - `await window.__DEVLOOP_TEST__.loadSnapshot(customJson)` — inject arbitrary custom state.
  - `window.__DEVLOOP_DATASOURCE__` — pre-mount custom `DevLoopDataSource` injection.

## Stable `data-testid` Selectors (Playwright / AI UI Automation)

- **Auth**: `auth-screen`, `auth-email-input`, `auth-send-btn`, `auth-otp-wrap`, `auth-fill-demo-pin`, `auth-verify-btn`
- **Navigation & Scope**: `workspace-shell` (`data-source`), `sidebar-org`, `nav-all`, `nav-running`, `nav-attention`, `project-row-<id>`, `repo-row-<id>`, `source-badge`
- **Summary & List**: `summary-running`, `summary-tokens`, `summary-revisions`, `task-list`, `empty-task-list`, `task-row-<id>`, `task-level-<id>`, `task-revs-<id>`, `task-tokens-<id>`
- **Devices & Enrollment**: `btn-add-device`, `device-row-<id>`, `device-manager-dialog`, `enroll-label-input`, `enroll-generate-btn`, `enroll-command-box`, `enroll-copy-btn`, `enroll-online-badge`, `device-limit-<id>`, `revoke-device-<id>`
- **Actions & Detail Page**: `btn-theme`, `btn-dispatch`, `btn-manage-repos`, `btn-sync`, `btn-pause`, `btn-lock`, `btn-back-to-list`, `task-drawer`, `drawer-task-title`, `drawer-task-subtitle`, `task-progress-view`, `task-blocker-card`, `task-loop`, `task-live-monitor`, `task-trail`, `task-activity-log`, `drawer-level`, `drawer-revisions`, `drawer-tokens`, `decision-inbox`, `revision-card-<n>`, `dispatch-title-input`, `dispatch-submit-btn`, `bind-repo-input`, `bind-repo-submit`

## Failure Cases Covered

| Failure case | Expected observation |
|---|---|
| Missing, expired, wrong-AUD, or non-allowlisted CF Access JWT | `401` on all protected `/api/v1/*` routes |
| `CF_ACCESS_TEAM_URL` / `CF_ACCESS_AUD` unset on Cloudflare Pages | Fail-closed: `authenticated: false` (`cf_access_unconfigured`), `401` on protected routes, `AuthGate` displays exact missing env vars |
| Pure static host returning `200 text/html` SPA fallback on `/api/v1/*` | `HttpDataSource` throws `ApiNotMountedError`; UI renders `datasource-error` with `fallback-fixture-btn` (no `dev-otp` POST form, no `405`) |
| `POST /api/v1/auth/otp/request` on Cloudflare Pages (`cf-access` mode) | Returns `400` JSON explaining Cloudflare Access edge OTP flow (never `405`) |
| Non-allowlisted email or wrong OTP in `dev-otp` mode | `403` on request / `401` on verify |
| Empty or fresh SQLite database without `intake` table | Returns empty `tasks: []`, UI renders `empty-task-list` without crashing |
| Unknown token count in SQLite receipt | `tokens: null` (`unknown`) preserved faithfully |
| Attempt to remove the last repository in a project | Rejected with `400` (`project must retain at least one repository`) |
| Calling `/api/v1/__test__/datasource` when override flag is off | Returns `404` |
| `POST /api/v1/devices/{id}/max-parallel` before D1 applies `0003_device_limit.sql` | Returns `503` JSON (`code: "migration_required"`) with migration instructions instead of crashing with `500` |
| `POST /api/v1/devices/{id}/max-parallel` with malformed percent-encoded `{id}` | Returns `400` JSON instead of `500` |

## Task drawer links

GitHub opens the selected repository's issue in a new tab. A local dispatch
number, missing repository, placeholder repository or conflicting repository
number disables the link. Lody opens the bound session through the registered
`lody://session/<sessionId>?workspace=<workspaceId>` handler. Missing or
unconfirmed sessions have no link. Older snapshots without a workspace ID
use the session URI without a query string.

When the task has a valid `lodyWorkspaceSlug`, the web link opens
`https://lody.ai/<workspaceSlug>/sessions/<sessionId>` in the current tab.
A plain click on Lody tries the desktop URI first. After 1.8 seconds the
drawer follows the web link unless the window loses focus, the page hides,
the user interacts again or the selected session changes. Browsers do not
report protocol launch success. A confirmation prompt can cancel the timer.
Use the web link directly in that case.

Use a trusted worker profile with `devloopd -config profile.json ... ui`
and `sync`. At startup each process runs the configured CLI with
`workspace list --json` once and matches the exact workspace ID. A missing
CLI, a five-second timeout or a missing match leaves the desktop link
available without web fallback. Restart after restoring CLI access or
renaming the workspace. The GitHub owner and CLI default are unrelated.

For cloud sync, apply migrations `0002_lody_workspace.sql`,
`0003_device_limit.sql`, `0004_lody_workspace_slug.sql` and
`0005_task_progress.sql` in order before deploying the sync Worker.
Upgrade and restart the sync daemon to populate both fields and structured
task progress (`progress_json`: workflow phase, blockers, missing channels,
legal next actions, approved plan, Gate observations, control-comment timeline,
and bounded read-only Lody coordinator/child session status with brief sanitized
headlines — never raw transcripts) on the next snapshot. Pages also reads
pre-migration rows cleanly when `progress_json` is absent.

## Task Progress & Live Session Visibility

The workbench uses a 2-column layout (sidebar + main workspace). Clicking any
task row opens a dedicated full-width task detail page (`?task=<id>`, `Esc` or
`btn-back-to-list` returns to the task list) arranged into a full-width
blocker/approval banner (`ApprovalCard`), a full-width horizontal 5-stage
`AgentLoop` pipeline with return arcs and Gate artifacts, and a 2-column grid
pairing `AgentActivityLog` + approved plan on the left with `AgentMonitor`,
`AgentTrail`, and execution context on the right:

- Workflow `blocked:external` and `waiting` states surface in `attention` with
  structured blocker context, missing channels/capabilities, lease expiry, and
  suggested next actions instead of rendering as active running work.
- Gate observations preserve their real `passed` / `failed` / `blocked` status
  and full execution summary (up to 600 characters); `blocked` observations are
  never displayed as running timers.
- Lody session enrichment runs read-only argument-vector CLI probes (`status`,
  `list --opened-by`, and bounded `history`) only for active bound tasks when a
  trusted profile CLI and workspace are configured, with a 30-second cache TTL
  and per-call timeouts. Unavailable CLI responses leave live session status
  omitted rather than blocking sync or fabricating running state.

Run the UI acceptance below with Chrome installed. Check
`drawer_external_links` for bound issue 42, unbound issue 43 and legacy
issue 41. The `lody_blur_cancels_and_timeout_opens_web` scenario intercepts
both navigations and simulates focus loss. For live acceptance, compare
the GitHub issue, desktop session and web session with the selected task.
Repeat in a browser without a registered handler. Fixture IDs are synthetic.

## Acceptance Verification

```sh
go vet ./...
go test -v ./cmd/devloopd/...
cd web && npm run build && npm run test:functions && cd ..
python3 e2e/run.py
node cloudflare/sync/test/worker.test.mjs
python3 e2e/test_ui.py
```
