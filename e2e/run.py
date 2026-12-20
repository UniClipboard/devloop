"""Exercise the compiled relay and worker using loopback services only."""

import base64
import hashlib
import hmac
import http.server
import json
import os
import platform
import secrets
import socket
import sqlite3
import subprocess
import tempfile
import threading
import time
import urllib.error
import urllib.request
from pathlib import Path

from statelog import gen_ed25519, make_policy, write_fake_gh

if not __debug__:
    raise RuntimeError("Assertions required")
root = Path(__file__).resolve().parents[1]
os.chdir(root)
start = time.monotonic()
out = (
    root
    / "artifacts/e2e"
    / (time.strftime("%Y%m%d-%H%M%S") + "-" + secrets.token_hex(3))
)
out.mkdir(parents=True)
binary = out / "devloopd"
subprocess.run(["go", "build", "-o", binary, "./cmd/devloopd"], check=True)
scanner = out / "devloop"
subprocess.run(["go", "build", "-o", scanner, "./cmd/devloop"], check=True)
scope = dict(
    Installation=101, Repository=202, Name="example-org/demo", Issue=42, Label="ready"
)
env = dict(PATH=os.environ["PATH"], DEVLOOP_CONSUMER=secrets.token_hex(24))
secret = secrets.token_hex(24)
results = []
opener = urllib.request.build_opener(urllib.request.ProxyHandler({}))


class GitHub(http.server.BaseHTTPRequestHandler):
    def log_message(self, *args):
        pass

    def do_POST(self):
        assert (
            case == "dispatch"
            and self.headers["Authorization"] == "Bearer " + env["DEVLOOP_CONSUMER"]
        )
        if self.path == "/v1/sync/push":
            data = json.loads(self.rfile.read(int(self.headers["Content-Length"])))
            reported_limits.append(data["device"]["max_parallel"])
            self.send_response(200)
            self.end_headers()
            self.wfile.write(
                json.dumps(
                    dict(
                        ok=True,
                        device_id="dev_test",
                        desired_max_parallel=requested_limit,
                    )
                ).encode()
            )
            return
        if self.path == "/v1/leases":
            if relay_status != 200:
                self.send_response(relay_status)
                self.end_headers()
                return
            if not deliveries:
                self.send_response(204)
                self.end_headers()
                return
            self.send_response(200)
            self.end_headers()
            self.wfile.write(
                json.dumps(
                    dict(
                        ID="lease",
                        Event=dict(
                            dispatch_scope,
                            Issue=deliveries[0],
                            Version=1,
                            Delivery="one",
                            Received=1,
                        ),
                    )
                ).encode()
            )
        elif self.path == "/v1/leases/lease/ack":
            deliveries.pop(0)
            self.send_response(204)
            self.end_headers()
        else:
            self.send_error(404)

    def do_GET(self):
        if self.path == "/repos/example-org/demo":
            obj = dict(id=202, full_name="example-org/demo")
        elif (
            self.path
            == "/repos/example-org/demo/contents/.devloop/prompts/coordinator.md"
        ):
            if case != "dispatch_direct":
                return self.send_error(404)
            content = b"Coordinate {{repo}}#{{issue}}.\n"
            obj = dict(
                type="file",
                encoding="base64",
                content=base64.b64encode(content).decode(),
            )
        elif self.path == "/scan":
            obj = [
                dict(
                    number=n,
                    title="Export [CSV] $HOME",
                    state="open",
                    labels=[dict(name="devloop")],
                    history=[],
                    prs=[],
                    created_at="2026-12-16T01:00:00Z",
                )
                for n in offered
            ]
            if case == "dispatch_direct":
                obj.append(json.loads(Path("signed.json").read_text()))
            if case == "dispatch_direct" and 64 in offered:
                for row in obj:
                    if row["number"] == 64 and Path("scanned").exists():
                        row["prs"] = [dict(title="Fixes #64")]
                    if row["number"] == 65:
                        row["history"] = [dict(body="<!-- unic-bus: old owner -->")]
                Path("scanned").touch()
            if case == "dispatch":
                obj.append(
                    dict(
                        number=40,
                        state="open",
                        labels=[dict(name="devloop")],
                        body="<!-- devloop-dependencies: [42] -->",
                        history=[],
                        prs=[],
                        created_at="2026-12-16T01:00:00Z",
                    )
                )
        elif self.path.startswith("/repos/example-org/demo/issues?"):
            if not missed_issues:
                self.send_error(404)
                return
            if missed_etag and self.headers.get("If-None-Match") == missed_etag:
                missed_not_modified[0] += 1
                self.send_response(304)
                self.end_headers()
                return
            repo_url = f"http://127.0.0.1:{api.server_port}/repos/example-org/demo"
            obj = []
            for item in missed_issues:
                row = dict(
                    number=item["number"],
                    repository_url=repo_url,
                    state=item.get("state", "open"),
                    labels=[{"name": "devloop"}],
                )
                if item.get("pr"):
                    row["pull_request"] = {}
                obj.append(row)
            self.send_response(200)
            if missed_etag:
                self.send_header("ETag", missed_etag)
            self.end_headers()
            self.wfile.write(json.dumps(obj).encode())
            return
        elif (
            self.path.startswith("/repos/example-org/demo/issues/")
            and "/events" in self.path
        ):
            n = int(self.path.split("/")[5])
            events = missed_events.get(n, [])
            if case in ("dispatch", "dispatch_go_relay") and not events:
                events = [
                    dict(
                        id=90000 + n,
                        event="labeled",
                        created_at="2026-12-16T08:00:00Z",
                        label=dict(name="devloop"),
                        actor=dict(id=123, type="User"),
                    )
                ]
            if n == 66 and Path("scanned").exists():
                events = [dict(events[0], actor=dict(id=999, type="User"))]
            self.send_response(200)
            self.end_headers()
            self.wfile.write(json.dumps(events).encode())
            return
        elif self.path.startswith("/repos/example-org/demo/issues/"):
            n = int(self.path.split("/")[-1])
            if case == "offline_api":
                self.send_error(503)
                return
            obj = dict(
                number=n,
                repository_url=f"http://127.0.0.1:{api.server_port}/repos/example-org/demo",
                state="closed" if case == "closed" or n in closed else "open",
                labels=(
                    []
                    if case == "removed"
                    else [
                        {
                            "name": "devloop"
                            if case.startswith("dispatch")
                            else "ready"
                        }
                    ]
                ),
            )
            if n in holds:
                obj["labels"].append(dict(name=holds[n]))
        else:
            self.send_error(404)
            return
        self.send_response(200)
        self.end_headers()
        self.wfile.write(json.dumps(obj).encode())


api = http.server.HTTPServer(("127.0.0.1", 0), GitHub)
threading.Thread(target=api.serve_forever, daemon=True).start()


def post(path, body=b"", headers=None):
    req = urllib.request.Request(base + path, body, headers or {})
    try:
        with opener.open(req, timeout=3) as res:
            return res.status, res.read()
    except urllib.error.HTTPError as err:
        return err.code, b""


def launch():
    proc = subprocess.Popen(
        [
            binary,
            "-config",
            "relay.json",
            "-state",
            "relay.db",
            "-listen",
            addr,
            "relay",
        ],
        env=dict(env, DEVLOOP_WEBHOOK=secret),
    )
    for _ in range(100):
        try:
            assert post("/v1/leases")[0] == 401
            return proc
        except urllib.error.URLError:
            time.sleep(0.02)
    proc.kill()
    raise RuntimeError("relay unavailable")


def deliver(delivery="one", valid=True, hook="303", **fields):
    event = dict(
        installation=dict(id=101),
        repository=dict(id=202, full_name=scope["Name"]),
        issue=dict(number=42),
        action="labeled",
        label=dict(name="ready"),
    )
    if case == "repository_hook":
        del event["installation"]
    event.update(fields)
    raw = json.dumps(event).encode()
    sig = hmac.new(secret.encode(), raw, "sha256").hexdigest() if valid else "invalid"
    return post(
        "/github/webhook",
        raw,
        {
            "X-GitHub-Event": "issues",
            "X-GitHub-Hook-ID": hook,
            "X-GitHub-Delivery": delivery,
            "X-Hub-Signature-256": "sha256=" + sig,
        },
    )[0]


def worker(budget="3s", report="report.json", flags=(), worker_env=None):
    return subprocess.Popen(
        [
            binary,
            "-config",
            "worker.json",
            "-state",
            "worker.db",
            "-report",
            report,
            "-budget",
            budget,
            "-poll",
            "40ms",
            *flags,
            "dispatch-fixture" if case.startswith("dispatch") else "fixture",
        ],
        env=env if worker_env is None else worker_env,
    )


def check(name, exit_code, starts, phase, reason):
    global case, base, addr
    case = name
    with tempfile.TemporaryDirectory() as tmp:
        os.chdir(tmp)
        with socket.socket() as sock:
            sock.bind(("127.0.0.1", 0))
            addr = "127.0.0.1:" + str(sock.getsockname()[1])
        base = "http://" + addr
        Path("case").write_text(case)
        target = scope.copy()
        if case == "repository_hook":
            del target["Installation"]
            target["HookID"] = 303
        Path("relay.json").write_text(json.dumps(target))
        profile = dict(
            target,
            Relay=base,
            Workspace="workspace",
            Machine="machine",
            Agent="agent",
            CLI=[str(root / "e2e/fake-lody")],
            FixtureAPI="http://127.0.0.1:" + str(api.server_port),
        )
        Path("worker.json").write_text(json.dumps(profile))
        relay = launch()
        try:
            if case == "ignored":
                assert deliver(valid=False) == 401
                assert deliver(installation={"id": 102}) == 403
                assert (
                    deliver(repository={"id": 203, "full_name": scope["Name"]}) == 403
                )
                assert deliver(issue={"number": 43}) == 204
                assert deliver(issue={"number": 42, "pull_request": {}}) == 204
                assert deliver(action="closed") == 204
                assert deliver(label={"name": "other"}) == 204
            else:
                if case == "repository_hook":
                    assert deliver(hook="304") == 403
                    assert deliver(installation={"id": 101}) == 403
                assert deliver() == 202
                assert deliver() == 202
                with sqlite3.connect("relay.db") as db:
                    assert db.execute("select count(*) from inbox").fetchone() == (1,)
                relay.terminate()
                relay.wait()
                relay = launch()
            if case == "killed":
                Path("case").write_text("waiting")
                proc = worker("10s")
                for _ in range(200):
                    report = Path("report.json")
                    if (
                        report.exists()
                        and json.loads(report.read_text())["Phase"] == "bound"
                    ):
                        break
                    time.sleep(0.02)
                proc.kill()
                proc.wait()
                assert json.loads(report.read_text())["Phase"] == "bound"
                Path("case").write_text("normal")
            if case == "race":
                assert deliver("two") == 202
                procs = [worker(report=f"race{i}.json") for i in range(2)]
                codes = [p.wait(timeout=8) for p in procs]
                assert 0 in codes, codes
            budget = "900ms" if exit_code == 4 else "4s"
            for i in range(2):
                code = worker(budget).wait(timeout=8)
                receipt = json.loads(Path("report.json").read_text())
                actual = (
                    len(Path("starts").read_text().splitlines())
                    if Path("starts").exists()
                    else 0
                )
                assert (code, actual, receipt["Phase"]) == (exit_code, starts, phase), (
                    name,
                    code,
                    actual,
                    receipt,
                )
                assert (
                    receipt["Reason"].startswith(reason) and receipt["GUI"] is None
                ), receipt
                if exit_code == 0:
                    assert (
                        receipt["Reply"]
                        and receipt["Matches"] == 1
                        and receipt["Result"] == "passed"
                    )
                else:
                    assert receipt["Result"] != "passed"
                if i == 0 and case != "ignored":
                    assert deliver("two") == 202
            results.append(
                dict(case=name, exit=code, starts=actual, after_restart=receipt)
            )
            print(name, phase, actual)
        finally:
            relay.terminate()
            relay.wait()
            os.chdir(root)


dispatch_scope = dict(
    Repository=202,
    Name="example-org/demo",
    Operator=123,
    HookID=303,
    Label="devloop",
)


deliveries = [42]
offered = set(range(42, 49))
holds = {}
closed = set()
relay_status = 200
missed_issues = []
missed_events = {}
missed_etag = ""
missed_not_modified = [0]


requested_limit = None
reported_limits = []


def check_dispatch():
    global case
    case = "dispatch"
    with tempfile.TemporaryDirectory() as tmp:
        os.chdir(tmp)
        try:
            Path("case").write_text(case)
            url = "http://127.0.0.1:" + str(api.server_port)
            profile = dict(
                dispatch_scope,
                Relay=url,
                FixtureAPI=url,
                Workspace="workspace",
                Machine="machine",
                Agent="agent",
                CLI=[str(root / "e2e/fake-lody")],
            )
            Path("worker.json").write_text(json.dumps(profile))
            for i in range(2):
                assert worker("1s").wait(timeout=6) == 4
                r = json.loads(Path("report.json").read_text())
                assert (
                    r["Mode"] == "dispatch-fixture"
                    and r["Phase"] == "bound"
                    and r["Acknowledged"]
                )
                assert r["Result"] == "unknown" and Path(
                    "starts"
                ).read_text().splitlines() == ["#42 [Export [CSV] $HOME]"]
            with sqlite3.connect("worker.db") as db:
                db.execute(
                    "CREATE UNIQUE INDEX active ON intake((1)) WHERE phase IN ('pending','starting','bound')"
                )
                # Exercise one-way profile migration from legacy devloop-dispatch label.
                saved = db.execute("SELECT identity FROM profile WHERE id=1").fetchone()[0]
                assert '"Label":"devloop"' in saved
                db.execute(
                    "UPDATE profile SET identity=? WHERE id=1",
                    (saved.replace('"Label":"devloop"', '"Label":"devloop-dispatch"'),),
                )
            snapshots = []

            def verify(expected, flags=(), process=None):
                if process is None:
                    process = worker("2s", flags=flags)
                assert process.wait(timeout=8) == 4
                with sqlite3.connect("worker.db") as db:
                    rows = {
                        n: json.loads(raw)
                        for n, raw in db.execute("SELECT issue, receipt FROM intake")
                    }
                assert {n: t["Phase"] for n, t in rows.items()} == expected, rows
                sessions = [r["SessionID"] for r in rows.values() if r.get("SessionID")]
                assert (
                    len(set(sessions))
                    == len(sessions)
                    == len(Path("starts").read_text().splitlines())
                )
                assert rows[42]["SessionID"] == "session-42"
                for n, t in rows.items():
                    assert json.loads(Path(f"report-{n}.json").read_text()) == t
                snapshots.append(rows)

            deliveries.extend([42, 40, 41, 43, 44, 45, 46, 47])
            phases = {n: "pending" for n in range(40, 48)}
            phases.update({42: "bound", 43: "bound"})
            verify(phases, ["-max-parallel", "2"])
            Path("device.json").write_text(
                json.dumps(
                    dict(
                        server=url,
                        device_id="dev_test",
                        device_token=env["DEVLOOP_CONSUMER"],
                    )
                )
            )

            def sync_limit(limit):
                global requested_limit
                requested_limit = limit
                subprocess.run(
                    [
                        binary,
                        "-device",
                        "device.json",
                        "-state",
                        "worker.db",
                        "-once",
                        "sync",
                    ],
                    check=True,
                    timeout=6,
                    env=env,
                )

            sync_limit(1)
            verify(phases)  # Keep two active sessions and admit nothing.
            # Raise the limit while this dispatcher is running with a lower CLI fallback.
            sync_limit(2)
            live = worker("3s", flags=["-max-parallel", "1"])
            deadline = time.monotonic() + 2
            while time.monotonic() < deadline:
                with sqlite3.connect("worker.db") as db:
                    if db.execute("SELECT applied FROM dispatch_limit").fetchone() == (
                        2,
                    ):
                        break
                time.sleep(0.04)
            else:
                raise AssertionError("dispatcher did not observe limit 2")
            sync_limit(3)
            phases[44] = "bound"
            verify(phases, process=live)
            sync_limit(4)
            assert reported_limits == [2, 1, 2, 3], reported_limits
            phases.update({44: "bound", 45: "bound"})
            verify(phases)
            holds.update({42: "blocked:decision", 43: "status:planning"})
            phases.update({42: "waiting", 43: "waiting", 46: "bound", 47: "bound"})
            verify(phases)
            holds.clear()
            offered.add(41)
            phases.update({42: "bound", 43: "bound"})
            verify(phases)
            closed.update([44, 45, 46])
            phases.update({44: "closed", 45: "closed", 46: "closed", 41: "bound"})
            verify(phases)
            closed.clear()
            # Reconcile missed devloop issues even while relay returns 302.
            global relay_status, missed_etag
            relay_status = 302
            missed_etag = '"dispatch-etag-1"'
            missed_not_modified[0] = 0
            closed.add(47)
            offered.update([48, 49, 50])
            missed_issues.extend(
                [
                    dict(number=48),
                    dict(number=49),
                    dict(number=50, pr=True),
                ]
            )
            missed_events.update(
                {
                    48: [
                        dict(
                            id=88048,
                            event="labeled",
                            created_at="2026-12-16T07:30:00Z",
                            label=dict(name="devloop"),
                            actor=dict(id=123, type="User"),
                        )
                    ],
                    49: [
                        dict(
                            id=88049,
                            event="labeled",
                            created_at="2026-12-16T07:31:00Z",
                            label=dict(name="devloop"),
                            actor=dict(id=999, type="User"),
                        )
                    ],
                }
            )
            phases.update({47: "closed", 48: "bound"})
            verify(phases)
            closed.clear()
            assert snapshots[-1][48]["Delivery"] == "github-event-88048"
            assert not snapshots[-1][48]["Acknowledged"]
            assert missed_not_modified[0] >= 1
            # Late webhook redelivery for #48 after relay recovery must deduplicate cleanly.
            relay_status = 200
            deliveries.append(48)
            verify(phases)
            assert not deliveries
            assert all(s[40]["Reason"] == "not_offered" for s in snapshots)
            missed_issues.clear()
            missed_events.clear()
            missed_etag = ""
            results.append(
                dict(
                    case=case,
                    exit=4,
                    starts=8,
                    snapshots=snapshots,
                    reported_limits=reported_limits,
                )
            )
            print(case, "parallel admission passed")
        finally:
            os.chdir(root)


def signed_scan_issue(home):
    """Add a signed neighbor to the shared scan using the real transition writer."""
    private, public = gen_ed25519(home, "state")
    write_fake_gh(home / "gh")
    db = home / "github.json"
    issue = dict(
        number=81,
        state="open",
        created_at="2026-12-16T08:00:00Z",
        user=dict(login="admin", id=100),
        labels=[dict(name="devloop")],
        history=[],
    )
    db.write_text(
        json.dumps(
            dict(
                policy_yaml=make_policy("single_comment"),
                issues={"81": issue},
                issue_artifacts={},
            )
        )
    )
    request = dict(
        v=1,
        id="create-81",
        revision=0,
        action="create",
        data=dict(level="L1", required=["l1"], channels=[], capabilities=[]),
    )
    subprocess.run(
        [scanner, "action", "transition"],
        check=True,
        timeout=20,
        stdout=subprocess.DEVNULL,
        env=dict(
            HOME=str(home),
            PATH=str(home) + os.pathsep + os.environ["PATH"],
            SL_STATE_FILE=str(db),
            REPO_NAME=scope["Name"],
            GITHUB_REPOSITORY=scope["Name"],
            DEFAULT_BRANCH="main",
            GITHUB_ACTOR="worker",
            ISSUE="81",
            REQUEST=json.dumps(request),
            DEVLOOP_STATE_PRIVATE_KEY=private,
            DEVLOOP_BOT_LOGIN="example-devloop[bot]",
            DEVLOOP_BOT_ID="9001",
            DEVLOOP_APP_ID="8001",
        ),
    )
    issue = json.loads(db.read_text())["issues"]["81"]
    # Offline snapshots use the built-in fixture identity.
    (comment,) = issue["history"]
    comment["user"].update(login="uniclipboard-devloop[bot]", id=369410763)
    comment["performed_via_github_app"]["id"] = 6231015
    (home / "signed.json").write_text(json.dumps(dict(issue, prs=[])))
    return private, public


def check_dispatch_direct():
    """Exercise zero-relay, zero-Cloudflare GitHub-bus polling dispatch mode."""
    global case, missed_etag
    case = "dispatch_direct"
    with tempfile.TemporaryDirectory() as tmp:
        os.chdir(tmp)
        try:
            Path("case").write_text("dispatch")
            url = "http://127.0.0.1:" + str(api.server_port)
            # No Relay, no HookID, and no DEVLOOP_CONSUMER in environment.
            Path("custom-coordinator").touch()
            direct_env = dict(PATH=os.environ["PATH"])
            direct_profile = dict(
                Repository=202,
                Name="example-org/demo",
                Operator=123,
                Label="devloop",
                FixtureAPI=url,
                Workspace="workspace",
                Machine="machine",
                Agent="agent",
                CLI=[str(root / "e2e/fake-lody")],
            )
            # Partial relay configs must fail closed with exit code 2.
            for bad_patch in (dict(Relay=url), dict(HookID=303)):
                Path("worker.json").write_text(
                    json.dumps(dict(direct_profile, **bad_patch))
                )
                assert (
                    worker("1s", worker_env=direct_env).wait(timeout=6) == 2
                ), bad_patch

            Path("worker.json").write_text(json.dumps(direct_profile))
            missed_etag = '"direct-etag-1"'
            missed_not_modified[0] = 0
            offered.update([61, 62, 63])
            missed_issues.extend(
                [
                    dict(number=61),
                    dict(number=62),
                    dict(number=63, pr=True),
                ]
            )
            missed_events.update(
                {
                    61: [
                        dict(
                            id=99061,
                            event="labeled",
                            created_at="2026-12-16T08:00:00Z",
                            label=dict(name="devloop"),
                            actor=dict(id=123, type="User"),
                        )
                    ],
                    62: [
                        dict(
                            id=99062,
                            event="labeled",
                            created_at="2026-12-16T08:01:00Z",
                            label=dict(name="devloop"),
                            actor=dict(id=999, type="User"),
                        )
                    ],
                }
            )
            private, public = signed_scan_issue(Path(tmp))
            _, wrong = gen_ed25519(Path(tmp), "wrong")
            # A leaked private key would let the scanner derive a missing public key.
            for invalid in (dict(DEVLOOP_STATE_PRIVATE_KEY=private),
                            dict(DEVLOOP_STATE_PUBLIC_KEY=wrong)):
                assert worker("1s", worker_env=dict(direct_env, **invalid)).wait(timeout=6) == 4
                assert not Path("starts").exists()
            # Run twice (simulating restart) and verify single start, ETag 304, no relay calls.
            for key in (public, str(Path(tmp) / "state.pub.pem")):
                direct_env["DEVLOOP_STATE_PUBLIC_KEY"] = key
                assert worker("1s", worker_env=direct_env).wait(timeout=6) == 4
                with sqlite3.connect("worker.db") as db:
                    rows = {
                        n: json.loads(raw)
                        for n, raw in db.execute("SELECT issue, receipt FROM intake")
                    }
                assert list(rows.keys()) == [61], rows
                assert (
                    rows[61]["Phase"] == "bound"
                    and rows[61]["Delivery"] == "github-event-99061"
                    and not rows[61]["Acknowledged"]
                    and rows[61]["SessionID"] == "session-61"
                ), rows[61]
                assert Path("starts").read_text().splitlines() == [
                    "#61 [Export [CSV] $HOME]"
                ]
            assert missed_not_modified[0] >= 1
            # One existing session, two free slots. A changed PR, legacy
            # ownership and a changed operator must not consume those slots.
            for n in range(64, 70):
                offered.add(n)
                missed_issues.append(dict(number=n))
                missed_events[n] = [dict(missed_events[61][0], id=99000 + n)]
            missed_etag = '"direct-etag-2"'
            assert (
                worker("3s", flags=["-max-parallel", "3"], worker_env=direct_env).wait(
                    timeout=8
                )
                == 4
            )
            with sqlite3.connect("worker.db") as db:
                batch = {
                    n: json.loads(raw)
                    for n, raw in db.execute("SELECT issue,receipt FROM intake")
                }
            assert {n for n, r in batch.items() if r["Phase"] == "bound"} == {
                61,
                67,
                68,
            }, batch
            assert all(batch[n]["Phase"] == "pending" for n in (64, 65, 66, 69))
            assert batch[64]["Reason"] == "offer_changed"
            assert batch[65]["Reason"] == "preflight_unavailable"
            assert batch[66]["Reason"] == "operator_unconfirmed"
            assert sorted(Path("starts").read_text().splitlines()) == [
                f"#{n} [Export [CSV] $HOME]" for n in (61, 67, 68)
            ]
            results.append(
                dict(
                    case=case,
                    exit=4,
                    starts=3,
                    signed_scan="verified; wrong key and private-only rejected",
                    simultaneous_creates=[67, 68],
                    titles=sorted(Path("starts").read_text().splitlines()),
                    batch=batch,
                    after_restart=rows[61],
                )
            )
            print(case, "direct GitHub-bus polling passed")
        finally:
            missed_issues.clear()
            missed_events.clear()
            missed_etag = ""
            os.chdir(root)


def check_dispatch_go_relay():
    """Exercise self-hosted Go devloopd relay in dispatch mode without Cloudflare."""
    global case, base, addr
    case = "dispatch_go_relay"
    with tempfile.TemporaryDirectory() as tmp:
        os.chdir(tmp)
        relay = None
        try:
            with socket.socket() as sock:
                sock.bind(("127.0.0.1", 0))
                addr = "127.0.0.1:" + str(sock.getsockname()[1])
            base = "http://" + addr
            Path("case").write_text("dispatch")
            Path("relay.json").write_text(json.dumps(dispatch_scope))
            url = "http://127.0.0.1:" + str(api.server_port)
            profile = dict(
                dispatch_scope,
                Relay=base,
                FixtureAPI=url,
                Workspace="workspace",
                Machine="machine",
                Agent="agent",
                CLI=[str(root / "e2e/fake-lody")],
            )
            Path("worker.json").write_text(json.dumps(profile))
            relay = launch()

            def deliver_dispatch(
                delivery,
                issue=71,
                state="open",
                sender=123,
                hook="303",
                valid=True,
                label="devloop",
            ):
                event = dict(
                    repository=dict(id=202, full_name="example-org/demo"),
                    issue=dict(number=issue, state=state),
                    sender=dict(id=sender),
                    action="labeled",
                    label=dict(name=label),
                )
                raw = json.dumps(event).encode()
                sig = (
                    hmac.new(secret.encode(), raw, "sha256").hexdigest()
                    if valid
                    else "invalid"
                )
                return post(
                    "/github/webhook",
                    raw,
                    {
                        "X-GitHub-Event": "issues",
                        "X-GitHub-Hook-ID": hook,
                        "X-GitHub-Delivery": delivery,
                        "X-Hub-Signature-256": "sha256=" + sig,
                    },
                )[0]

            assert deliver_dispatch("bad-sig", valid=False) == 401
            assert deliver_dispatch("bad-hook", hook="304") == 403
            assert deliver_dispatch("non-op", sender=999) == 204
            assert deliver_dispatch("closed-issue", state="closed") == 204
            assert deliver_dispatch("d-71a", issue=71) == 202
            assert deliver_dispatch("d-71b", issue=71) == 204
            with sqlite3.connect("relay.db") as db:
                assert db.execute("select count(*) from slot").fetchone() == (1,)

            # Restart Go relay to verify durable slot persistence across restart.
            relay.terminate()
            relay.wait()
            relay = launch()

            offered.add(71)
            for _ in range(2):
                assert worker("1s").wait(timeout=6) == 4
                with sqlite3.connect("worker.db") as db:
                    rows = {
                        n: json.loads(raw)
                        for n, raw in db.execute("SELECT issue, receipt FROM intake")
                    }
                assert list(rows.keys()) == [71], rows
                assert (
                    rows[71]["Phase"] == "bound"
                    and rows[71]["Delivery"] == "d-71a"
                    and rows[71]["Acknowledged"]
                    and rows[71]["SessionID"] == "session-71"
                ), rows[71]
                assert Path("starts").read_text().splitlines() == [
                    "#71 [Export [CSV] $HOME]"
                ]
                assert deliver_dispatch("d-71c", issue=71) == 204

            results.append(
                dict(
                    case=case,
                    exit=4,
                    starts=1,
                    after_restart=rows[71],
                )
            )
            print(case, "Go dispatch relay passed")
        finally:
            if relay is not None:
                relay.terminate()
                relay.wait()
            os.chdir(root)


try:
    check_dispatch()
    check_dispatch_direct()
    check_dispatch_go_relay()
    check("repository_hook", 0, 1, "passed", "")
    check("normal", 0, 1, "passed", "")
    check("killed", 0, 1, "passed", "")
    check("ignored", 4, 0, "idle", "deadline_")
    check("race", 0, 1, "passed", "")
    check("closed", 3, 0, "stopped", "issue_ineligible")
    check("removed", 3, 0, "stopped", "label_removed")
    check("offline_api", 4, 0, "pending", "deadline_")
    check("lost", 3, 1, "starting", "create_uncertain")
    check("wrong_machine", 3, 1, "starting", "create_uncertain")
    check("extra", 3, 1, "stopped", "different_turn")
    check("wrong", 3, 1, "stopped", "wrong_reply")
    check("waiting", 4, 1, "bound", "deadline_")
    check("unfinished", 4, 1, "bound", "deadline_")
finally:
    api.shutdown()
    record = dict(
        passed=len(results) == 17,
        scenarios=results,
        elapsed_seconds=round(time.monotonic() - start, 3),
        os=platform.platform(),
        live="not_run",
        gui="not_run",
        head=subprocess.check_output(["git", "rev-parse", "HEAD"], text=True).strip(),
        sha256={
            p.name: hashlib.sha256(p.read_bytes()).hexdigest()
            for p in [
                binary,
                scanner,
                root / "e2e/fake-lody",
                root / "e2e/run.py",
                root / "e2e/statelog.py",
                *sorted(root.glob("cmd/devloopd/*.go")),
            ]
        },
    )
    (out / "receipt.json").write_text(json.dumps(record, indent=2) + "\n")
    print(out / "receipt.json")
