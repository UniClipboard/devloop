"""Exercise withdrawn dispatch recovery and targeted stop against isolated services."""

import http.server
import http.cookiejar
import socket
import urllib.request
import json
import os
from pathlib import Path
import sqlite3
import subprocess
import tempfile
import threading
import time

root = Path(__file__).resolve().parents[1]
out = root / "artifacts/e2e"
out.mkdir(exist_ok=True, parents=True)
work = Path(tempfile.mkdtemp(prefix="cancel-", dir=out))
print(work, flush=True)
for name in ("devloop", "devloopd"):
    subprocess.run(
        ["go", "build", "-o", work / name, "./cmd/" + name], cwd=root, check=True
    )
os.chdir(work)
for key in list(os.environ):
    if key.startswith(("DEVLOOP_", "LODY_")):
        del os.environ[key]
case = "idle"


class API(http.server.BaseHTTPRequestHandler):
    def log_message(self, *args):
        pass

    def do_GET(self):
        labels = [{"name": "devloop"}] if case == "labelled" else []
        issue = dict(
            repository_url=url + "/repos/example-org/demo",
            number=42,
            state="open",
            labels=labels,
            history=[],
            prs=[],
        )
        if self.path.endswith("/issues/42"):
            data = issue
        elif self.path.endswith("/demo"):
            data = dict(id=202, full_name="example-org/demo")
        elif self.path == "/scan":
            if case == "broken":
                self.send_error(503)
                return
            if case == "lease":
                issue["history"] = [
                    dict(
                        user=dict(
                            login="uniclipboard-devloop[bot]", type="Bot", id=369410763
                        ),
                        performed_via_github_app=dict(id=6231015),
                        created_at="2026-01-01",
                        updated_at="2026-01-01",
                        body='<!-- unic-devloop: {"issue":42,"action":"claim"} -->',
                    )
                ]
            data = [issue]
        else:
            data = []
        self.send_response(200)
        self.end_headers()
        self.wfile.write(json.dumps(data).encode())


server = http.server.ThreadingHTTPServer(("127.0.0.1", 0), API)
url = f"http://127.0.0.1:{server.server_port}"
threading.Thread(target=server.serve_forever, daemon=True).start()
Path("profile").write_text(
    json.dumps(
        dict(
            Name="example-org/demo",
            Repository=202,
            Operator=123,
            Label="devloop",
            Workspace="workspace",
            Machine="machine",
            Agent="agent",
            CLI=[str(root / "e2e/fake-lody")],
            FixtureAPI=url,
        )
    )
)
cmd = [
    "./devloopd",
    "-state",
    "db",
    "-report",
    "report.json",
    "-config",
    "profile",
    "-budget",
    "900ms",
    "-poll",
    "100ms",
]
run = cmd + ["dispatch-fixture"]
stop = cmd + ["-stop-issue", "42", "dispatch-fixture"]
assert subprocess.call(run) == 4
db = sqlite3.connect("db")
r = dict(
    Mode="dispatch-fixture",
    Key="202:42:intake",
    Delivery="github-event-7",
    Received=42,
    Result="unknown",
    Phase="bound",
    SessionID="session",
    UserTurnID="turn",
    Reason="awaiting_repository_closure",
)


def seed():
    db.execute("insert or replace into intake values(42,'bound',?)", (json.dumps(r),))
    db.commit()


def read():
    phase, raw = db.execute(
        "select phase,receipt from intake where issue=42"
    ).fetchone()
    row = json.loads(raw)
    assert phase == row["Phase"]
    return row


results = {}


def record(name):
    results[name] = read()
    Path("receipt.json").write_text(json.dumps(results, indent=2))


seed()
Path("case").write_text(case)
assert subprocess.call(run) == 4
record("recovery")
assert read()["Phase"] == "stopped", read()
assert subprocess.call(stop) == 0 and read() == results["recovery"]
assert subprocess.call(run) == 4 and read() == results["recovery"]
for case in (
    "waiting",
    "active",
    "extra",
    "wrong_machine",
    "failed",
    "offline",
    "child",
    "broken",
    "lease",
    "labelled",
):
    seed()
    Path("case").write_text(case)
    assert subprocess.call(stop) == 2 and read() == r, case
    record(case)
case = "race"
Path("case").write_text(case)
p = subprocess.Popen(stop)
for _ in range(200):
    if Path("reading").exists():
        break
    time.sleep(0.01)
assert Path("reading").exists()
r["UserTurnID"] = "replacement"
seed()
assert p.wait() == 2 and read() == r
record(case)
r["UserTurnID"] = "turn"
seed()
Path("case").write_text("idle")
ps = [subprocess.Popen(stop) for _ in range(2)]
assert [p.wait() for p in ps] == [0, 0]
record("concurrent")
assert read()["Phase"] == "stopped" and read()["Result"] == "cancelled"
# Exercise the same guard over the authenticated SQLite UI.
seed()
case = "idle"
with socket.socket() as sock:
    sock.bind(("127.0.0.1", 0))
    addr = f"127.0.0.1:{sock.getsockname()[1]}"
ui = subprocess.Popen(cmd + ["-listen", addr, "ui"])
client = urllib.request.build_opener(
    urllib.request.ProxyHandler({}),
    urllib.request.HTTPCookieProcessor(http.cookiejar.CookieJar()),
)


def request(route, payload=None):
    body = json.dumps(payload).encode() if payload else None
    req = urllib.request.Request(
        "http://" + addr + "/api/v1/" + route,
        body,
        {"Content-Type": "application/json"},
    )
    with client.open(req, timeout=5) as response:
        return json.load(response)


try:
    for _ in range(100):
        try:
            request("health")
            break
        except urllib.error.URLError:
            time.sleep(0.05)
    login = {"email": "operator@example.org"}
    request("auth/otp/request", login)
    request("auth/otp/verify", dict(login, code="482910"))
    assert request("workspace")["tasks"][0]["group"] == "running"
    for _ in range(2):
        assert request("tasks/42/resolve", {"action": "stop"})["ok"]
    assert request("workspace")["tasks"][0]["group"] == "completed"
    assert read()["Phase"] == "stopped" and read()["Result"] == "cancelled"
    record("ui")
finally:
    ui.terminate()
    ui.wait()
assert not Path("starts").exists()
print("PASS", work / "receipt.json")
