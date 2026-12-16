# Web UI Contract & Testability Guide

The DevLoop Web UI (`web/`) is built with MIT-licensed **affectUI** components and served by the local `devloopd ui` subcommand. It models a **1 Account = 1 Org -> Projects -> Multi-Repo -> Tasks** hierarchy, focusing on:

1. Which tasks are currently running (`1/1` single-slot cap and `0` idle model tokens).
2. Task level (`L1` / `L2` / `L3`), revision count, and per-task / scoped token usage (`unknown` remains `unknown`).
3. Hands-on operator controls (pause/resume, manual GUI confirmation, resolving `create_uncertain` holds, multi-repo binding per project, and synthetic task dispatch).

## Running Locally

Build the frontend and start `devloopd ui` backed by a real SQLite state database:

```sh
cd web && npm install && npm run build && cd ..
go build -o devloopd ./cmd/devloopd
./devloopd -listen 127.0.0.1:8787 -state intake.sqlite -report status.json -static web/dist -auth dev-otp ui
```

For Vite hot-reload during frontend development (`vite.config.ts` proxies `/api` to `127.0.0.1:8787`):

```sh
cd web && npm run dev
```

## Authentication (`-auth`)

| Mode | Behavior |
|---|---|
| `cf-access` | Verifies RS256 `Cf-Access-Jwt-Assertion` (or `CF_Authorization` cookie) against `${DEVLOOP_CF_TEAM_URL}/cdn-cgi/access/certs`, checking `aud` (`DEVLOOP_CF_AUD`), `iss`, `exp`, and `DEVLOOP_UI_ALLOWLIST`. Logout redirects to `/cdn-cgi/access/logout`. |
| `dev-otp` | Loopback-only 6-digit email OTP (`482910` or `DEVLOOP_UI_DEV_PIN`) issuing an HttpOnly `devloop_session` cookie. Rejects emails outside `DEVLOOP_UI_ALLOWLIST` with `403`. |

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
- **Actions & Drawer**: `btn-theme`, `btn-dispatch`, `btn-manage-repos`, `btn-sync`, `btn-pause`, `btn-lock`, `btn-confirm-gui`, `task-drawer`, `drawer-task-title`, `drawer-level`, `drawer-revisions`, `drawer-tokens`, `drawer-gui-status`, `decision-inbox`, `revision-card-<n>`, `dispatch-title-input`, `dispatch-submit-btn`, `bind-repo-input`, `bind-repo-submit`

## Failure Cases Covered

| Failure case | Expected observation |
|---|---|
| Missing, expired, wrong-AUD, or non-allowlisted CF Access JWT | `401` on all protected `/api/v1/*` routes |
| Non-allowlisted email or wrong OTP in `dev-otp` mode | `403` on request / `401` on verify |
| Empty or fresh SQLite database without `intake` table | Returns empty `tasks: []`, UI renders `empty-task-list` without crashing |
| Unknown token count or unverified GUI in SQLite receipt | `tokens: null` (`unknown`) and `guiConfirmed: false` (`unknown`) preserved faithfully |
| Attempt to remove the last repository in a project | Rejected with `400` (`project must retain at least one repository`) |
| Calling `/api/v1/__test__/datasource` when override flag is off | Returns `404` |

## Acceptance Verification

```sh
go vet ./...
go test -v ./cmd/devloopd/...
cd web && npm run build && cd ..
python3 e2e/run.py
python3 e2e/test_ui.py
```
