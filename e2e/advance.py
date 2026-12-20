#!/usr/bin/env python3
"""Exercise direct dispatch with a loopback GitHub bus and recording Orca CLI."""

import hashlib
import http.server
import json
import os
from pathlib import Path
import sqlite3
import subprocess
import sys
import tempfile
import threading
import time


def read(name, default=None):
    p = Path(name)
    return json.loads(p.read_text()) if p.exists() else default


def write(name, obj):
    tmp = Path(name + ".tmp")
    tmp.write_text(json.dumps(obj, indent=2))
    tmp.replace(name)


def fake(args):
    op = args[1]
    tree = read("tree")
    if args[0] == "agent" and Path("live").exists():
        from advance_orca import chat

        print(json.dumps(dict(ok=True, result=chat(args, tree, read("live")))))
        return
    entries = read("entries", [])
    chat = dict(
        orcaSessionId="session",
        agent="agent",
        kind="chat",
        worktreeId="ws::tree",
        hostId="local",
        state="done" if entries else "",
    )
    if args[:2] == ["worktree", "list"]:
        result = dict(
            worktrees=[
                tree
                or dict(hostId="local", repoId="ws", projectId="github:example/demo")
            ],
            truncated=False,
            totalCount=1,
        )
    elif op == "create":
        assert not tree
        tree = dict(
            hostId="local",
            repoId="ws",
            projectId="github:example/demo",
            id="ws::tree",
            identity=dict(key="wt2:local:test"),
            displayName=args[args.index("--name") + 1],
        )
        write("tree", tree)
        result = dict(worktree=tree, lineage=None, workspaceLineage=None)
    elif op == "list":
        result = dict(agents=[chat] if entries else [], truncated=False)
    elif op == "launch":
        assert not Path("launched").exists()
        Path("launched").touch()
        result = dict(
            worktreeId="ws::tree", outcome=dict(kind="structured", sessionId="session")
        )
    elif op == "read":
        result = dict(
            **chat,
            source="chat",
            limited=Path("limited").exists(),
            entries=entries[-1:] if Path("limited").exists() else entries,
        )
    elif op == "wait":
        result = dict(
            requestId=args[2],
            orcaSessionId="session",
            turn="own",
            status="done",
            outcome="success",
        )
    else:
        assert op == "send" and args[2] == "orca_session_id:session"
        rid = str(len(entries) // 2 + 1)
        entries.extend(
            [
                dict(role="user", kind="message", text=args[3]),
                dict(role="assistant", kind="message", text=read("reply", "Done")),
            ]
        )
        with Path("sends").open("a") as log:
            print(rid, file=log)
        write("entries", entries)
        if Path("lose").exists():
            sys.exit(1)
        result = dict(
            status="accepted",
            receipt=dict(
                kind="chat",
                orcaSessionId="session",
                chat=dict(sessionId="session"),
                requestId=rid,
                delivery="admitted_submitted",
            ),
            mutation=dict(requestId=rid),
        )
    print(json.dumps(dict(ok=True, result=result)))


if len(sys.argv) > 1 and sys.argv[1] != "--live-current":
    fake(sys.argv[1:])
    sys.exit()

assert __debug__
script = Path(__file__).resolve()
root = script.parents[1]
out = root / "artifacts/e2e"
out.mkdir(parents=True, exist_ok=True)
work = Path(tempfile.mkdtemp(prefix="advance-", dir=out))
print(work, flush=True)
for name in ("devloop", "devloopd"):
    subprocess.run(
        ["go", "build", "-o", work / name, "./cmd/" + name], cwd=root, check=True
    )
live = len(sys.argv) > 1
if live:
    import shutil

    assert sys.argv[1:] == ["--live-current", "uniclipboard/devloop"]
    cli = shutil.which("orca")
    wt = json.loads(
        subprocess.check_output(
            [
                cli,
                "worktree",
                "show",
                "--worktree",
                "path:" + str(root),
                "--environment",
                "local",
                "--json",
            ]
        )
    )["result"]["worktree"]
    assert (
        wt["projectId"].lower() == "github:uniclipboard/devloop"
        and Path(wt["path"]).resolve() == root
        and wt["hostId"] == "local"
    )
    settings = dict(cli=cli, tree=wt["id"], identity=wt["identity"]["key"])
os.chdir(work)
if live:
    write("live", settings)
env = dict(PATH=os.environ["PATH"], HOME=str(work), DEVLOOP_ORCA_CANCEL_SMOKE="1")
proof = dict(
    base=subprocess.check_output(
        ["git", "rev-parse", "HEAD"], cwd=root, text=True
    ).strip(),
    fixture=hashlib.sha256(script.read_bytes()).hexdigest(),
    cli=hashlib.sha256(Path("devloop").read_bytes()).hexdigest(),
    binary=hashlib.sha256(Path("devloopd").read_bytes()).hexdigest(),
    checks=[],
    passed=False,
)
if live:
    env["HOME"] = os.environ["HOME"]
    proof.update(
        live=True,
        history_limit=2,
        transport=hashlib.sha256(
            (script.parent / "advance_orca.py").read_bytes()
        ).hexdigest(),
        orca=subprocess.check_output([cli, "--version"], text=True).strip(),
    )
history = []
now = time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime())
phase = "triage"
checks = []
closed = False
unavailable = False
blocked = False


def event(action, dest, actor="owner", request_id=None, **data):
    global phase, blocked
    blocked = action == "block"
    rev = len(history)
    e = dict(
        v=1,
        issue=41,
        id=request_id or str(rev),
        revision=rev,
        actor=actor,
        at=now,
        action=action,
        data=data,
    )
    history.append(
        dict(
            user=dict(login="uniclipboard-devloop[bot]", type="Bot", id=369410763),
            performed_via_github_app=dict(id=6231015),
            created_at=now,
            updated_at=now,
            body="<!-- unic-devloop: " + json.dumps(e) + " -->",
        )
    )
    phase = dest


class API(http.server.BaseHTTPRequestHandler):
    def log_message(self, *args):
        pass

    def do_GET(self):
        blockers = [dict(name="blocked:decision")] if blocked else []
        issue = dict(
            number=41,
            state="closed" if closed else "open",
            checks=checks,
            repository_url=url + "/repos/example/demo",
            labels=[dict(name="devloop"), dict(name="status:" + phase)] + blockers,
            blocker_events={"blocked:decision": 1},
            history=history,
            prs=[],
            created_at="2026-12-17T00:00:00Z",
            title="Synthetic",
        )
        if self.path == "/scan" and unavailable:
            self.send_error(503)
            return
        if self.path == "/scan" or "/issues?" in self.path:
            data = [issue]
        elif "/events?" in self.path:
            data = [
                dict(
                    event="labeled",
                    label=dict(name="devloop"),
                    actor=dict(id=123, type="User"),
                    created_at="2026-12-17T01:00:00Z",
                    id=141,
                )
            ]
        elif "/issues/" in self.path:
            data = issue
        else:
            data = dict(id=202, full_name="example/demo")
        self.send_response(200)
        self.end_headers()
        self.wfile.write(json.dumps(data).encode())


server = http.server.ThreadingHTTPServer(("127.0.0.1", 0), API)
url = f"http://127.0.0.1:{server.server_port}"
threading.Thread(target=server.serve_forever, daemon=True).start()
config = dict(
    Backend="orca",
    CLI=[str(script)],
    Workspace="ws",
    Agent="codex" if live else "agent",
    Machine="local",
    Repository=202,
    Name="example/demo",
    Label="devloop",
    Operator=123,
    FixtureAPI=url,
)
write("config", config)


def start():
    return subprocess.Popen(
        [
            "./devloopd",
            "-config",
            "config",
            "-report",
            "report.json",
            "-state",
            "db",
            "-budget",
            "300s",
            "-poll",
            "200ms",
            "dispatch-fixture",
        ],
        env=env,
        stderr=open("log", "a"),
    )


def count():
    if live:
        return int(Path("done").read_text()) if Path("done").exists() else 0
    return len(read("entries", [])) // 2


def check(name, condition):
    until = time.monotonic() + (60 if live else 6)
    while not condition():
        if proc.poll() is not None or time.monotonic() > until:
            proof.update(
                failure=name,
                phase=phase,
                revision=len(history),
                sends=count(),
                reason=read("report-41.json", {}).get("Reason"),
            )
            (work / "receipt.json").write_text(json.dumps(proof, indent=2))
            raise AssertionError(proof)
        time.sleep(0.05)
    proof["checks"].append(name)
    (work / "receipt.json").write_text(json.dumps(proof, indent=2))


def report():
    return read("report-41.json", {})


def reason(name):
    return report().get("Reason") == name


def sent(step, n):
    return (
        count() == n
        and read("entries")[-2]["text"].endswith(
            "-" + step + ". Do not use tools or change files."
        )
        and report().get("UserTurnID") == str(n)
    )


def stop():
    proc.terminate()
    proc.wait()


def reset(name, auto=None):
    global proc, history, phase, closed
    stop()
    os.chdir(work)
    Path(name).mkdir()
    os.chdir(name)
    for binary in ("devloop", "devloopd"):
        Path(binary).symlink_to(work / binary)
    if live:
        write("live", settings)
    history = []
    phase = "triage"
    closed = False
    write("config", config if auto is None else dict(config, AutoAdvance=auto))
    proc = start()
    check(
        name + " enrollment",
        lambda: count() == 1
        and bool(report().get("UserTurnID"))
        and report().get("Phase") in ("bound", "waiting"),
    )


head = "a" * 40
base = "b" * 40
evidence = dict(
    head=head,
    base=base,
    blob="c" * 40,
    sha256="d" * 64,
    result="passed",
    time=now,
    environment="fixture",
    execution="cli",
    harness="fixture",
)


def plan(level):
    event(
        "create", "triage", required=["app"], channels=[], level=level, independent=True
    )
    event("plan", "planning")


def ready():
    event("ready", "ready", plan="Synthetic plan", evidence=evidence)


if live:

    def live_step(action, n):
        if count() != n:
            return False
        prompts = Path("sends").read_text().splitlines()
        assert (
            len(prompts) == n and ("-" + action + ". Do not use tools") in prompts[-1]
        )
        return True

    proc = start()
    try:
        check("enrolled", lambda: count() == 1)
        session = Path("chat").read_text()
        proof["session_hash"] = hashlib.sha256(session.encode()).hexdigest()
        plan("L2")
        check("plan to ready", lambda: live_step("ready", 2))
        assert Path("truncated").exists()
        proof["truncated"] = True
        unavailable = True
        ready()
        check("temporary App outage", lambda: reason("app_state_unconfirmed"))
        stop()
        proc = start()
        before = report()["Updated"]
        check(
            "restart without resend",
            lambda: reason("app_state_unconfirmed") and report()["Updated"] != before,
        )
        assert len(Path("sends").read_text().splitlines()) == 2
        unavailable = False
        check("ready to claim", lambda: live_step("claim", 3))
        event("claim", "in-progress", request_id=report()["Advance"]["Acquisition"])
        check("claim to check", lambda: live_step("check", 4))
        assert Path("chat").read_text() == session
        proof["original_chat_sends"] = len(Path("sends").read_text().splitlines())
        reset("human")
        plan("L3")
        check("human gate", lambda: reason("gate1_human_plan"))
        assert count() == 1
        ready()
        check("approved gate to claim", lambda: live_step("claim", 2))
        reset("single", False)
        plan("L2")
        check("explicit single step", lambda: reason("planning_turn_finished"))
        assert len(Path("sends").read_text().splitlines()) == 1
        proof["passed"] = True
        (work / "receipt.json").write_text(json.dumps(proof, indent=2))
        print(work / "receipt.json")
    finally:
        stop()
    sys.exit()
proc = start()
try:
    check("enrolled", lambda: count() == 1)
    plan("L2")
    check("planning revision 2 resumes for ready", lambda: sent("ready", 2))
    ready()
    check("ready revision 3 resumes for claim", lambda: sent("claim", 3))
    request_id = report()["Advance"]["Acquisition"]
    assert request_id in read("entries")[-2]["text"]
    unavailable = True
    event("claim", "in-progress", request_id=request_id)
    check("temporary outage", lambda: reason("app_state_unconfirmed"))
    assert count() == 3
    unavailable = False
    check("lease confirmed", lambda: sent("check", 4))
    event(
        "check",
        "verifying",
        generation=1,
        outcome="app",
        pr=12,
        base=base,
        head=head,
        evidence=evidence,
    )
    check(
        "independent verification required",
        lambda: reason("gate3_independent_verifier"),
    )
    stop()
    proc = start()
    time.sleep(1.4)
    assert (
        count() == 4
        and Path("log").read_text().count("gate3_independent_verifier") == 1
    )
    checks = [dict(status="QUEUED")]
    event("verify", "in-review", actor="verifier", generation=1, evidence=evidence)
    check("CI queued", lambda: reason("ci_pending"))
    time.sleep(0.9)
    assert count() == 4
    checks = [dict(status="COMPLETED", conclusion="SUCCESS")]
    check("CI wake", lambda: sent("approve", 5))
    event("approve", "verified", generation=1, evidence=evidence)
    check("no second merge", lambda: reason("integration_pending"))
    event("merge", "merged", generation=1, commit="f" * 40)
    closed = True
    check(
        "App delivery",
        lambda: report().get("Phase") == "closed" and reason("app_closed"),
    )
    assert count() == 5
    reset("human")
    plan("L3")
    check("human plan required", lambda: reason("gate1_human_plan"))
    time.sleep(1)
    assert count() == 1 and Path("log").read_text().count("gate1_human_plan") == 1
    write("reply", "DEVLOOP_BUSY")
    ready()
    check("human release", lambda: sent("claim", 2))
    check("busy node backoff", lambda: reason("retry_scheduled"))
    stop()
    write("reply", "DEVLOOP_PENDING")
    proc = start()
    time.sleep(0.3)
    assert count() == 2
    check("wake after restart", lambda: sent("claim", 3))
    assert all(
        report()["Advance"]["Acquisition"] in e["text"] for e in read("entries")[-4::2]
    )
    check("pending request held", lambda: reason("request_pending"))
    event("claim", "in-progress", request_id="someone-else")
    check("foreign acquisition", lambda: reason("lease_unconfirmed"))
    event("cancel", "cancelled")
    check("cancelled", lambda: reason("cancelled"))
    assert count() == 3
    reset("lost")
    Path("lose").touch()
    plan("L2")
    check(
        "lost send response", lambda: reason("continuation_uncertain") and count() == 2
    )
    stop()
    proc = start()
    time.sleep(1.2)
    assert count() == 2 and reason("continuation_uncertain")
    reset("consent")
    write("reply", "DEVLOOP_HUMAN")
    plan("L2")
    check("session asks once", lambda: reason("session_decision"))
    time.sleep(1)
    assert count() == 2 and Path("log").read_text().count("session_decision") == 1
    write("reply", "DEVLOOP_PENDING")
    ready()
    check("confirmed decision wake", lambda: sent("claim", 3))
    reset("decision")
    write("reply", "DEVLOOP_HUMAN")
    plan("L2")
    check("decision requested", lambda: reason("session_decision"))
    event("block", "planning", reason="decision")
    check("decision recorded", lambda: report()["Advance"]["Revision"] == 3)
    write("reply", "DEVLOOP_PENDING")
    event("unblock", "planning", reason="decision")
    check("decision confirmed", lambda: sent("ready", 3))
    reset("race")
    Path("limited").touch()
    plan("L2")
    check("truncated history", lambda: reason("history_truncated"))
    assert count() == 1
    other = start()
    try:
        write("reply", "DEVLOOP_PENDING")
        Path("limited").unlink()
        check("two dispatchers", lambda: sent("ready", 2))
        check("pending after race", lambda: reason("request_pending"))
        assert other.poll() is None and Path("sends").read_text().splitlines() == [
            "1",
            "2",
        ]
    finally:
        other.terminate()
        other.wait()
    reset("legacy")
    stop()

    with sqlite3.connect("db") as db:
        db.execute(
            "UPDATE intake SET phase='bound',receipt=json_set(json_remove(receipt,'$.Advance'),'$.Phase','bound','$.Reply',json('false'))"
        )
    plan("L2")
    proc = start()
    check("legacy intake unchanged", lambda: reason("planning_turn_finished"))
    assert count() == 1
    reset("single", False)
    plan("L2")
    check("single step", lambda: reason("planning_turn_finished"))
    assert count() == 1
    proof["passed"] = True
    write_receipt = work / "receipt.json"
    write_receipt.write_text(json.dumps(proof, indent=2))
    print(write_receipt)
finally:
    stop()
