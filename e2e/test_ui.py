"""End-to-end acceptance test for DevLoop Web UI + real SQLite + swappable datasource."""

import http.cookiejar
import http.server
import json
import os
import platform
import secrets
import shutil
import socket
import sqlite3
import subprocess
import sys
import tempfile
import threading
import time
import urllib.error
import urllib.request
from pathlib import Path

if not __debug__:
    raise RuntimeError("Assertions required")

root = Path(__file__).resolve().parents[1]
os.chdir(root)
start = time.monotonic()

out = (
    root
    / "artifacts/e2e"
    / ("ui-" + time.strftime("%Y%m%d-%H%M%S") + "-" + secrets.token_hex(3))
)
out.mkdir(parents=True)

binary = out / "devloopd"
subprocess.run(["go", "build", "-o", binary, "./cmd/devloopd"], check=True)
assert (root / "web/dist/index.html").exists(), "Run `cd web && npm run build` first"

with socket.socket() as sock:
    sock.bind(("127.0.0.1", 0))
    port = sock.getsockname()[1]

addr = f"127.0.0.1:{port}"
base = f"http://{addr}"

jar = http.cookiejar.CookieJar()
opener = urllib.request.build_opener(
    urllib.request.ProxyHandler({}),
    urllib.request.HTTPCookieProcessor(jar),
)


def call(method, path, body=None):
    raw = json.dumps(body).encode() if body is not None else None
    headers = {"Content-Type": "application/json"} if raw is not None else {}
    req = urllib.request.Request(base + path, data=raw, headers=headers, method=method)
    try:
        with opener.open(req, timeout=5) as res:
            data = res.read()
            return res.status, json.loads(data) if data and res.headers.get("Content-Type", "").startswith("application/json") else data.decode("utf-8", "ignore")
    except urllib.error.HTTPError as err:
        data = err.read()
        return err.code, data.decode("utf-8", "ignore")


checks = []

with tempfile.TemporaryDirectory() as tmp:
    db_path = Path(tmp) / "intake.sqlite"
    with sqlite3.connect(db_path) as db:
        db.execute("CREATE TABLE intake(issue INTEGER PRIMARY KEY, phase TEXT NOT NULL, receipt TEXT NOT NULL)")
        db.execute(
            "INSERT INTO intake VALUES(?, ?, ?)",
            (
                42,
                "bound",
                json.dumps(
                    dict(
                        Mode="dispatch",
                        Key="202:42:intake",
                        Delivery="deliv-e2e-42",
                        Phase="bound",
                        Reason="awaiting_repository_closure",
                        Result="unknown",
                        Received=int(time.time()) - 180,
                        Acknowledged=True,
                        SessionID="lody-e2e-042",
                        UserTurnID="turn-e2e-1",
                        Tokens=91200,
                    )
                ),
            ),
        )
        db.execute(
            "INSERT INTO intake VALUES(?, ?, ?)",
            (
                43,
                "starting",
                json.dumps(
                    dict(
                        Mode="dispatch",
                        Key="202:43:intake",
                        Delivery="deliv-e2e-43",
                        Phase="starting",
                        Reason="create_uncertain",
                        Result="unknown",
                        Received=int(time.time()) - 60,
                        Acknowledged=True,
                    )
                ),
            ),
        )

    config = Path(tmp) / "profile.json"
    cli = Path(tmp) / "lody.py"
    cli.write_text("""import json, sys
assert sys.argv[1:] == ["workspace", "list", "--json"]
print(json.dumps({"ok": True, "workspaces": [
    {"id": "other", "slug": "wrong", "isDefault": True},
    {"id": "ws-test", "slug": "demo-team"},
]}))
""")
    config.write_text(json.dumps(dict(Name="example-org/demo", Repository=202,
                                      Workspace="ws-test", CLI=[sys.executable, str(cli)])))
    proc = subprocess.Popen(
        [
            str(binary),
            "-config", str(config),
            "-listen",
            addr,
            "-state",
            str(db_path),
            "-source",
            "sqlite",
            "-static",
            str(root / "web/dist"),
            "-auth",
            "dev-otp",
            "-allow-test-override",
            "ui",
        ],
        env={**os.environ, "DEVLOOP_UI_ALLOWLIST": "operator@example.org"},
    )

    try:
        # Wait for health endpoint
        for _ in range(100):
            try:
                code, payload = call("GET", "/api/v1/health")
                if code == 200 and payload.get("ok"):
                    break
            except urllib.error.URLError:
                time.sleep(0.05)
        else:
            raise RuntimeError("devloopd ui did not become healthy")

        # 1. Static SPA serves index.html
        code, html = call("GET", "/")
        assert code == 200 and "<div id=\"root\">" in html
        checks.append({"check": "spa_served", "passed": True})

        # 2. Protected workspace rejects unauthenticated calls
        code, _ = call("GET", "/api/v1/workspace")
        assert code == 401
        checks.append({"check": "unauth_rejected_401", "passed": True})

        # 3. Dev OTP auth flow (reject non-allowlisted, accept allowlisted + PIN)
        assert call("POST", "/api/v1/auth/otp/request", {"email": "stranger@example.org"})[0] == 403
        assert call("POST", "/api/v1/auth/otp/request", {"email": "operator@example.org"})[0] == 200
        assert call("POST", "/api/v1/auth/otp/verify", {"email": "operator@example.org", "code": "000000"})[0] == 401
        code, auth_res = call("POST", "/api/v1/auth/otp/verify", {"email": "operator@example.org", "code": "482910"})
        assert code == 200 and auth_res["authenticated"] is True
        checks.append({"check": "otp_auth_flow", "passed": True})

        # 4. Real SQLite datasource hydrated accurately
        code, snap = call("GET", "/api/v1/workspace")
        assert code == 200 and snap["source"] == "sqlite"
        by_id = {t["id"]: t for t in snap["tasks"]}
        assert by_id[42]["group"] == "running" and by_id[42]["tokens"] == 91200
        assert by_id[42]["lodyWorkspaceId"] == "ws-test"
        assert by_id[42]["lodyWorkspaceSlug"] == "demo-team"
        assert by_id[43]["group"] == "attention" and by_id[43]["tokens"] is None
        checks.append({"check": "real_sqlite_read", "tasks": len(snap["tasks"]), "passed": True})

        # 5. Mutations: Pause + Multi-repo bind + Resolve uncertain + Dispatch
        code, pause_res = call("POST", "/api/v1/daemon/pause", {"paused": True})
        assert code == 200 and pause_res["paused"] is True

        proj_id = snap["projects"][0]["id"]
        code, added_repo = call("POST", f"/api/v1/projects/{proj_id}/repos", {"fullName": "example-org/mobile"})
        assert code == 201 and added_repo["name"] == "mobile"

        # A lost create response supplies no session or turn. Neither action can
        # prove the execution identity, so the task must remain in attention.
        code, _ = call("POST", "/api/v1/tasks/43/resolve", {"action": "rebind"})
        assert code == 409
        code, _ = call("POST", "/api/v1/tasks/43/resolve", {"action": "stop"})
        assert code == 409

        code, created = call(
            "POST",
            "/api/v1/tasks/dispatch",
            {"projectId": proj_id, "repoId": added_repo["id"], "title": "E2E dispatched task", "level": "L3"},
        )
        assert code == 201 and created["level"] == "L3"

        code, snap2 = call("GET", "/api/v1/workspace")
        by_id2 = {t["id"]: t for t in snap2["tasks"]}
        assert snap2["daemon"]["paused"] is True
        assert by_id2[43]["group"] == "attention"
        assert len(snap2["projects"][0]["repos"]) == 2
        checks.append({"check": "sqlite_mutations_and_multirepo", "passed": True})

        # 6. Runtime backend datasource swap: sqlite -> fixture -> primary sqlite
        code, swap = call("POST", "/api/v1/__test__/datasource", {"mode": "fixture"})
        assert code == 200 and swap["activeMode"] == "fixture"
        code, fsnap = call("GET", "/api/v1/workspace")
        assert code == 200 and fsnap["source"] == "fixture" and fsnap["org"]["name"] == "Acme Org"

        code, swap_back = call("POST", "/api/v1/__test__/datasource", {"mode": "primary"})
        assert code == 200 and swap_back["activeMode"] == "primary"
        code, ssnap = call("GET", "/api/v1/workspace")
        assert code == 200 and ssnap["source"] == "sqlite"
        checks.append({"check": "runtime_backend_datasource_swap", "passed": True})

        # 7. Headless Chrome smoke verification of rendered frontend in fixture mode
        chrome = (
            shutil.which("google-chrome")
            or shutil.which("chromium")
            or shutil.which("chromium-browser")
            or "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome"
        )
        if chrome and Path(chrome).exists():
            dom = subprocess.run(
                [
                    chrome,
                    "--headless=new",
                    "--disable-gpu",
                    "--virtual-time-budget=3000",
                    "--dump-dom",
                    f"{base}/?source=fixture&scenario=default",
                ],
                capture_output=True,
                text=True,
                check=True,
            ).stdout
            assert 'data-testid="workspace-shell"' in dom
            assert 'data-testid="task-row-42"' in dom
            assert 'data-testid="sidebar-org"' in dom
            assert 'data-testid="task-drawer"' not in dom
            detail_42 = subprocess.run(
                [chrome, "--headless=new", "--disable-gpu", "--virtual-time-budget=3000",
                 "--dump-dom", f"{base}/?source=fixture&scenario=default&task=42"],
                capture_output=True, text=True, check=True,
            ).stdout
            assert 'data-testid="task-drawer"' in detail_42
            assert 'data-testid="btn-back-to-list"' in detail_42
            assert 'data-testid="task-loop"' in detail_42
            assert 'data-testid="task-live-monitor"' in detail_42
            assert 'data-testid="task-trail"' in detail_42
            assert 'data-testid="task-activity-log"' in detail_42
            assert 'href="lody://session/lody-sess-042a?workspace=ws-demo"' in detail_42
            assert 'href="https://lody.ai/demo-team/sessions/lody-sess-042a"' in detail_42
            assert 'href="https://github.com/acme-org/core-daemon/issues/42"' in detail_42
            detail_44 = subprocess.run(
                [chrome, "--headless=new", "--disable-gpu", "--virtual-time-budget=3000",
                 "--dump-dom", f"{base}/?source=fixture&scenario=default&task=44"],
                capture_output=True, text=True, check=True,
            ).stdout
            assert 'data-testid="task-blocker-card"' in detail_44
            assert 'data-testid="task-loop"' in detail_44
            uncertain = subprocess.run(
                [chrome, "--headless=new", "--disable-gpu", "--virtual-time-budget=3000",
                 "--dump-dom", f"{base}/?source=fixture&scenario=uncertain&task=43"],
                capture_output=True, text=True, check=True,
            ).stdout
            assert 'href="lody:' not in uncertain
            assert 'href="https://lody.ai/' not in uncertain
            assert 'href="https://github.com/acme-org/macos-client/issues/43"' in uncertain
            legacy = subprocess.run(
                [chrome, "--headless=new", "--disable-gpu", "--virtual-time-budget=3000",
                 "--dump-dom", f"{base}/?source=fixture&scenario=default&task=41"],
                capture_output=True, text=True, check=True,
            ).stdout
            assert 'href="lody://session/lody-sess-041c"' in legacy
            assert 'href="https://lody.ai/' not in legacy
            checks.append({"check": "drawer_external_links", "passed": True})
            checks.append({"check": "headless_browser_dom_testids", "passed": True})

            empty_dom = subprocess.run(
                [
                    chrome,
                    "--headless=new",
                    "--disable-gpu",
                    "--virtual-time-budget=3000",
                    "--dump-dom",
                    f"{base}/?source=fixture&scenario=empty",
                ],
                capture_output=True,
                text=True,
                check=True,
            ).stdout
            assert 'data-testid="empty-task-list"' in empty_dom
            checks.append({"check": "headless_browser_empty_scenario", "passed": True})

            # 8. Static SPA fallback (200 text/html on /api/v1/auth/session) must NOT show dev-otp form (prevents 405)
            dist_dir = root / "web/dist"

            class StaticSpaHandler(http.server.SimpleHTTPRequestHandler):
                def __init__(self, *args, **kwargs):
                    super().__init__(*args, directory=str(dist_dir), **kwargs)

                def log_message(self, format, *args):
                    pass

                def do_GET(self):
                    rel = self.path.split("?", 1)[0].lstrip("/")
                    if rel == "links.html":
                        # Exercise the built app without invoking a protocol handler or leaving localhost.
                        self.send_response(200)
                        self.send_header("Content-Type", "text/html")
                        self.end_headers()
                        self.wfile.write((dist_dir / "index.html").read_bytes())
                        self.wfile.write(b"""<script>
                        const clicked = [];
                        document.addEventListener("click", event => {
                          event.preventDefault();
                          clicked.push(event.target.href);
                        }, true);
                        const ready = setInterval(() => {
                          const link = document.querySelector('a[href^="lody:"]');
                          if (!link) return;
                          clearInterval(ready);
                          link.click();
                          window.dispatchEvent(new Event("blur"));
                          setTimeout(() => {
                            if (clicked.length !== 1) return;
                            link.click();
                            setTimeout(() => {
                              if (clicked.length === 3 && clicked[1] === link.href &&
                                  clicked[2] === "https://lody.ai/demo-team/sessions/lody-sess-042a")
                                document.body.dataset.fallback = "passed";
                            }, 2200);
                          }, 2200);
                        }, 50);
                        </script>""")
                        return
                    if not rel or not (dist_dir / rel).is_file():
                        self.path = "/index.html"
                    return super().do_GET()

                def do_POST(self):
                    self.send_response(405)
                    self.end_headers()

            spa_server = http.server.ThreadingHTTPServer(("127.0.0.1", 0), StaticSpaHandler)
            spa_port = spa_server.server_address[1]
            spa_thread = threading.Thread(target=spa_server.serve_forever, daemon=True)
            spa_thread.start()
            try:
                link_dom = subprocess.run(
                    [chrome, "--headless=new", "--disable-gpu", "--virtual-time-budget=6000",
                     "--dump-dom", f"http://127.0.0.1:{spa_port}/links.html?source=fixture&scenario=default&task=42"],
                    capture_output=True, text=True, check=True,
                ).stdout
                assert 'data-fallback="passed"' in link_dom
                checks.append({"check": "lody_blur_cancels_and_timeout_opens_web", "passed": True})
                spa_dom = subprocess.run(
                    [
                        chrome,
                        "--headless=new",
                        "--disable-gpu",
                        "--virtual-time-budget=3000",
                        "--dump-dom",
                        f"http://127.0.0.1:{spa_port}/",
                    ],
                    capture_output=True,
                    text=True,
                    check=True,
                ).stdout
                assert 'data-testid="datasource-error"' in spa_dom
                assert 'data-testid="auth-email-form"' not in spa_dom
                assert 'data-testid="fallback-fixture-btn"' in spa_dom
                checks.append({"check": "static_spa_fallback_no_405_form", "passed": True})
            finally:
                spa_server.shutdown()
                spa_server.server_close()

    finally:
        proc.terminate()
        proc.wait(timeout=5)

receipt = dict(
    passed=all(c["passed"] for c in checks),
    checks=checks,
    elapsed_seconds=round(time.monotonic() - start, 3),
    os=platform.platform(),
    live="not_run",
)
receipt_path = out / "receipt.json"
receipt_path.write_text(json.dumps(receipt, indent=2) + "\n")
print("UI E2E PASSED:", len(checks), "checks ->", receipt_path)
