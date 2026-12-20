"""Opt-in cancellation with live local chats and loopback-only issue fixtures."""

import argparse
import hashlib
import http.server
import json
import os
from pathlib import Path
import sqlite3
import subprocess
import tempfile
import threading
import time

if not __debug__:
    raise RuntimeError("Assertions required")
parser = argparse.ArgumentParser(description=__doc__)
for key in ("cli", "workspace", "repo", "agent"):
    parser.add_argument("--" + key, required=True)
args = parser.parse_args()
root = Path(__file__).resolve().parents[1]
out = root / "artifacts/e2e"
out.mkdir(parents=True, exist_ok=True)
work = Path(tempfile.mkdtemp(prefix="orca-cancel-", dir=out))
print(work, flush=True)
for name in ("devloop", "devloopd"):
    subprocess.run(
        ["go", "build", "-o", work / name, "./cmd/" + name], cwd=root, check=True
    )
os.chdir(work)
env = {key: os.environ[key] for key in ("HOME", "PATH")}
env["DEVLOOP_ORCA_CANCEL_SMOKE"] = "1"
offered = {41, 42, 43}
claims = []


class API(http.server.BaseHTTPRequestHandler):
    def log_message(self, *args):
        pass

    def do_GET(self):
        def issue(n):
            return dict(
                number=n,
                state="open",
                repository_url=repo,
                labels=[{"name": "devloop"}] if n in offered else [],
                history=claims if n == 42 else [],
                prs=[],
                created_at="2026-12-17T00:00:00Z",
                title="Synthetic stop",
            )

        if self.path == "/scan":
            data = [issue(n) for n in (41, 42, 43)]
        elif "/issues?" in self.path:
            data = [issue(n) for n in sorted(offered)]
        elif "/events?" in self.path:
            n = int(self.path.split("/")[-2])
            data = [
                dict(
                    event="labeled",
                    label=dict(name="devloop"),
                    actor=dict(id=123, type="User"),
                    created_at="2026-12-17T01:00:00Z",
                    id=100 + n,
                )
            ]
        elif "/issues/" in self.path:
            data = issue(int(self.path.split("/")[-1]))
        else:
            data = dict(id=202, full_name=args.repo)
        self.send_response(200)
        self.end_headers()
        self.wfile.write(json.dumps(data).encode())


server = http.server.ThreadingHTTPServer(("127.0.0.1", 0), API)
url = f"http://127.0.0.1:{server.server_port}"
repo = url + "/repos/" + args.repo
threading.Thread(target=server.serve_forever, daemon=True).start()
Path("config").write_text(
    json.dumps(
        dict(
            Backend="orca",
            CLI=[args.cli],
            Workspace=args.workspace,
            Agent=args.agent,
            Machine="local",
            Repository=202,
            Name=args.repo,
            Label="devloop",
            Operator=123,
            FixtureAPI=url,
        )
    )
)
proof = dict(
    binary=hashlib.sha256(Path("devloopd").read_bytes()).hexdigest(),
    checks=[],
    passed=False,
)


def record(name):
    proof["checks"].append(name)
    Path("receipt.json").write_text(json.dumps(proof, indent=2))
    print(name, flush=True)


def cli(*cmd):
    return json.loads(
        subprocess.check_output(
            [args.cli, *cmd, "--environment", "local", "--json"], env=env
        )
    )["result"]


def catalog():
    d = cli("worktree", "list", "--repo", "id:" + args.workspace, "--limit", "100")
    assert not d["truncated"]
    return {t["identity"]["key"]: t["id"] for t in d["worktrees"]}


def row(n):
    p = Path(f"status-{n}.json")
    if not p.exists():
        return {}
    with sqlite3.connect("db") as db:
        phase, raw = db.execute(
            "select phase,receipt from intake where issue=?", (n,)
        ).fetchone()
    r = json.loads(raw)
    assert r["Phase"] == phase
    return r


def wait(condition, p):
    deadline = time.monotonic() + 90
    while not condition():
        assert p.poll() is None and time.monotonic() < deadline
        time.sleep(0.03)


def history(r):
    return cli("agent", "read", "orca_session_id:" + r["SessionID"], "--limit", "100")


def command(*extra):
    return [
        "./devloopd",
        "-state",
        "db",
        "-config",
        "config",
        "-report",
        "status.json",
        "-max-parallel",
        "2",
        "-budget",
        "100s",
        "-poll",
        "500ms",
        *extra,
        "dispatch-fixture",
    ]


def stop(n):
    return command("-stop-issue", str(n))


def replay(name, receipt, *, allowed=False, budget="15s"):
    # Alter only a private snapshot. Never dispatch from this copy.
    with sqlite3.connect("db") as src, sqlite3.connect(name) as dest:
        src.backup(dest)
        dest.execute(
            "UPDATE intake SET phase=?,receipt=? WHERE issue=42",
            (receipt["Phase"], json.dumps(receipt)),
        )
    cmd = stop(42)
    cmd[cmd.index("db")] = name
    cmd[cmd.index("status.json")] = name + ".json"
    cmd[cmd.index("100s")] = budget
    result = subprocess.run(cmd, env=env, capture_output=True)
    with sqlite3.connect(name) as dest:
        phase, raw = dest.execute(
            "SELECT phase,receipt FROM intake WHERE issue=42"
        ).fetchone()
    if allowed:
        assert (
            result.returncode == 0
            and phase == "stopped"
            and json.loads(raw)["Cancellation"]["Outcome"] == "not_sent"
        )
    else:
        assert (
            result.returncode != 0
            and phase == receipt["Phase"]
            and json.loads(raw) == receipt
        )
    record(name)


before = catalog()
record("isolated")
with subprocess.Popen(command(), env=env) as p:
    try:
        wait(
            lambda: row(41).get("Phase") == "bound" and row(42).get("Phase") == "bound",
            p,
        )
    finally:
        p.terminate()
a, b = row(41), row(42)
assert row(43)["Phase"] == "pending"
assert a["SessionID"] != b["SessionID"]
trees = cli("worktree", "list", "--repo", "id:" + args.workspace, "--limit", "100")
names = {t["identity"]["key"]: t["displayName"] for t in trees["worktrees"]}
for n, receipt in ((41, a), (42, b)):
    assert names[receipt["WorktreeIdentity"]] == f"#{n} Synthetic stop"
record("issue-display-names")
for _ in range(40):
    if history(b).get("state") == "working":
        break
    time.sleep(0.2)
assert history(b)["state"] == "working"
record("running-with-full-pool")
offered.remove(42)
with subprocess.Popen(stop(42), env=env) as p:
    try:
        wait(lambda: row(42)["Reason"] == "cancel_pending", p)
        assert row(42)["Phase"] == "bound" and row(43)["Phase"] == "pending"
    finally:
        p.kill()
pending = row(42)
record("killed-before-release")
proof["identities"] = {
    key: hashlib.sha256(value.encode()).hexdigest()
    for key, value in dict(
        session=b["SessionID"],
        task=b["UserTurnID"],
        stop=pending["Cancellation"]["RequestID"],
    ).items()
}
replay("timeout", pending, budget="1ns")
replay(
    "uncertain-stop",
    dict(
        pending,
        Reason="cancel_uncertain",
        Cancellation=dict(pending["Cancellation"], RequestID=""),
    ),
)
replay("wrong-request", dict(b, UserTurnID=a["UserTurnID"]))
replay("wrong-session", dict(b, SessionID=a["SessionID"]))
replay(
    "wrong-token",
    dict(pending, Cancellation=dict(pending["Cancellation"], Token="incorrect")),
)
claims.append(
    dict(
        user=dict(login="uniclipboard-devloop[bot]", type="Bot", id=369410763),
        performed_via_github_app=dict(id=6231015),
        created_at="2026-01-01",
        updated_at="2026-01-01",
        body='<!-- unic-devloop: {"issue":42,"action":"claim"} -->',
    )
)
replay("app-claim", pending)
claims.clear()
replay(
    "uncertain-send", dict(b, Phase="starting", Reason="send_uncertain", UserTurnID="")
)
replay(
    "before-create",
    dict(
        b,
        Phase="starting",
        Reason="worktree_pending",
        UserTurnID="",
        StartBinding="",
        WorktreeIdentity="",
        WorktreeID="",
        SessionID="",
    ),
    allowed=True,
)
assert subprocess.call(stop(42), env=env) == 0
done = row(42)
x = done["Cancellation"]
assert done["Phase"] == "stopped" and done["Result"] == "cancelled"
assert (
    x["RequestID"] == pending["Cancellation"]["RequestID"]
    and x["Outcome"] == "cooperative_stop"
)
assert x["Requested"] < x["Confirmed"] <= done["Updated"]
proof.update(
    requested=x["Requested"],
    confirmed=x["Confirmed"],
    released=done["Updated"],
    outcome=x["Outcome"],
)
for req in (b["UserTurnID"], x["RequestID"]):
    result = cli("agent", "wait", req, "--timeout", "2")
    assert (
        result["status"] == "done"
        and result["outcome"] == "success"
        and result["turn"] == "shared"
        and result["orcaSessionId"] == b["SessionID"]
    )
h = history(b)
assert h["state"] == "done" and h["entries"][-1]["text"].strip() == x["Token"]
assert len([e for e in h["entries"] if e.get("role") == "user"]) == 2
record("confirmed-before-release")
assert subprocess.call(stop(42), env=env) == 0 and row(42) == done
record("idempotent")
offered.add(42)
with subprocess.Popen(command(), env=env) as p:
    try:
        wait(lambda: row(43).get("Phase") == "bound", p)
    finally:
        p.terminate()
assert row(42) == done and history(b) == h
assert row(41)["SessionID"] == a["SessionID"]
for r in (a, row(43)):
    assert (
        cli("agent", "wait", r["UserTurnID"], "--timeout", "60")["outcome"] == "success"
    )
    messages = history(r)["entries"]
    assert len(messages) == 2 and messages[-1]["text"].strip() == "DEVLOOP_OK"
record("slot-reused-without-redispatch-or-cross-stop")
offered.remove(41)
assert (
    subprocess.call(stop(41), env=env) == 0
    and row(41)["Cancellation"]["Outcome"] == "already_done"
)
record("natural-completion")
trees = catalog()
for n in (41, 42, 43):
    r = row(n)
    key = r["WorktreeIdentity"]
    assert key not in before and trees[key] == r["WorktreeID"]
    result = cli("worktree", "rm", "--worktree", "identity:" + key, "--delete-branch")
    assert result["removed"] and result["branchDeleted"]
assert all(row(n)["WorktreeIdentity"] not in catalog() for n in (41, 42, 43))
proof["passed"] = True
record("cleaned")
