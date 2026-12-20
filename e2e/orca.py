"""Opt-in live smoke. Sends one paid marker turn and removes its clean worktree."""

import argparse
import hashlib
import json
import os
from pathlib import Path
import shutil
import sqlite3
import subprocess
import tempfile
import time
import signal

if not __debug__:
    raise RuntimeError("Assertions required")
parser = argparse.ArgumentParser(description=__doc__)
for key in ("cli", "workspace", "repo", "agent"):
    parser.add_argument("--" + key, required=True)
parser.add_argument(
    "--interrupt",
    action="store_true",
    help="Kill and restart only the isolated test daemon",
)
args = parser.parse_args()
root = Path(__file__).resolve().parents[1]
out = root / "artifacts/e2e"
out.mkdir(parents=True, exist_ok=True)
work = Path(tempfile.mkdtemp(prefix="orca-", dir=out))
print(work, flush=True)
binary = work / "devloopd"
subprocess.run(["go", "build", "-o", binary, "./cmd/devloopd"], cwd=root, check=True)
env = {key: os.environ[key] for key in ("HOME", "PATH")}
profile = dict(
    Backend="orca",
    CLI=[args.cli],
    Workspace=args.workspace,
    Agent=args.agent,
    Machine="local",
    Repository=202,
    Name=args.repo,
    Label="devloop",
    Issue=42,
)
if args.interrupt:
    profile["CLI"] = [str(root / "e2e/orca-interrupt")]
    (work / "cli").write_text(args.cli)
    (work / "fault").write_text("")
(work / "config").write_text(json.dumps(profile))


def cli(*cmd):
    data = json.loads(
        subprocess.check_output(
            [args.cli, *cmd, "--environment", "local", "--json"], env=env
        )
    )
    assert data["ok"]
    return data["result"]


def catalog():
    data = cli("worktree", "list", "--repo", "id:" + args.workspace, "--limit", "100")
    assert not data["truncated"]
    return {t["identity"]["key"]: t for t in data["worktrees"]}


def command(name, budget):
    return [
        binary,
        "-state",
        name + ".db",
        "-report",
        name + ".json",
        "-config",
        "config",
        "-poll",
        "1s",
        "-budget",
        budget,
        "orca-smoke",
    ]


def run(name, budget="120s"):
    return subprocess.run(
        command(name, budget),
        cwd=work,
        env=env,
        timeout=150,
    ).returncode


def read(name):
    with sqlite3.connect(work / (name + ".db")) as db:
        phase, raw = db.execute("select phase,receipt from execution").fetchone()
    r = json.loads(raw)
    assert phase == r["Phase"]
    return r


def digest(value):
    return hashlib.sha256(value).hexdigest()


before = catalog()
proof = dict(binary=digest(binary.read_bytes()), checks=[], passed=False)


def record(check):
    proof["checks"].append(check)
    (work / "receipt.json").write_text(json.dumps(proof, indent=2) + "\n")


def interrupt(stage):
    (work / "fault").write_text(stage)
    paused = work / "paused"
    paused.unlink(missing_ok=True)
    with subprocess.Popen(command("live", "120s"), cwd=work, env=env) as daemon:
        try:
            deadline = time.monotonic() + 90
            while not paused.exists():
                assert daemon.poll() is None and time.monotonic() < deadline, stage
                time.sleep(0.02)
            row = read("live")
            assert stage in (row["Reason"], row["Phase"])
        finally:
            daemon.kill()
            daemon.wait()
        assert daemon.returncode == -signal.SIGKILL
    (work / "fault").write_text("")
    record("killed-" + stage)
    return row


record("isolated")
if args.interrupt:
    created = interrupt("worktree_ready")
    blank = interrupt("chat_ready")
    assert created["WorktreeIdentity"] == blank["WorktreeIdentity"]
    bound = interrupt("bound")
    assert bound["SessionID"] == blank["SessionID"]
    assert bound["UserTurnID"]
    for _ in range(30):
        state = cli("agent", "read", "orca_session_id:" + bound["SessionID"]).get(
            "state"
        )
        if state in ("working", "done"):
            break
        time.sleep(0.15)
    assert state in ("working", "done")
    proof["state_at_interrupt"] = state
    assert interrupt("bound")["UserTurnID"] == bound["UserTurnID"]
    (work / "fault").write_text("offline")
    assert run("live", "600ms") == 4
    assert read("live")["Reason"] == "wait_unconfirmed"
    (work / "fault").write_text("")
    record("offline")
assert run("live") == 0
r = read("live")
assert r["Phase"] == r["Result"] == "passed" and r["Reply"]
identity = r["WorktreeIdentity"]
tree = catalog()[identity]
assert (
    identity not in before
    and tree["id"] == r["WorktreeID"]
    and not tree["isMainWorktree"]
)
assert tree["hostId"] == "local" and tree["repoId"] == args.workspace
assert tree["displayName"] == "devloop-" + digest(r["Key"].encode())[:20]
assert not tree.get("parentWorktreeId")
proof["ids"] = {
    key: digest(r[key].encode())
    for key in ("WorktreeID", "WorktreeIdentity", "SessionID", "UserTurnID")
}
record("independent-worktree")
wait = cli("agent", "wait", r["UserTurnID"], "--timeout", "3")
assert (
    wait["status"] == "done" and wait["turn"] == "own" and wait["outcome"] == "success"
)
assert wait["requestId"] == r["UserTurnID"] and wait["orcaSessionId"] == r["SessionID"]
record("request-completed")
assert run("live") == 0 and read("live") == r
record("restart")
for name, change, code, budget in [
    ("uncertain", dict(Phase="starting", UserTurnID=""), 3, "10s"),
    ("wrong-session", dict(SessionID="invalid"), 3, "10s"),
    ("wrong-prompt", dict(PromptDigest="invalid"), 3, "20s"),
    ("timeout", {}, 4, "10ms"),
]:
    shutil.copyfile(work / "live.db", work / (name + ".db"))
    row = dict(r, Phase="bound", Reply=False, Result="unknown")
    row.update(change)
    with sqlite3.connect(work / (name + ".db")) as db:
        db.execute(
            "update execution set phase=?,receipt=?", (row["Phase"], json.dumps(row))
        )
    assert run(name, budget) == code, name
    assert not read(name)["Reply"] and read(name)["Phase"] != "passed"
    record(name)
assert run("timeout") == 0 and read("timeout")["UserTurnID"] == r["UserTurnID"]
record("resume-same-request")
if args.interrupt:
    assert (
        bound["UserTurnID"] == r["UserTurnID"] and bound["SessionID"] == r["SessionID"]
    )
    for reason in (
        "create_uncertain",
        "chat_uncertain",
        "send_uncertain",
        "request_accepted",
        "agent-exit",
        "wrong-binding",
    ):
        shutil.copyfile(work / "live.db", work / (reason + ".db"))
        row = dict(bound, Phase="starting", Reason=reason)
        if reason == "agent-exit":
            row = bound
            (work / "fault").write_text(reason)
        elif reason == "wrong-binding":
            row = dict(blank, SessionID="other")
        elif reason != "request_accepted":
            row["UserTurnID"] = ""
            if reason != "send_uncertain":
                row["SessionID"] = ""
            if reason == "create_uncertain":
                row.pop("WorktreeIdentity")
                row.pop("WorktreeID")
        with sqlite3.connect(work / (reason + ".db")) as db:
            db.execute(
                "update execution set phase=?,receipt=?",
                (row["Phase"], json.dumps(row)),
            )
        assert run(reason) == (0 if reason == "request_accepted" else 3)
        (work / "fault").write_text("")
        result = read(reason)
        if reason == "agent-exit":
            assert result["Reason"] == "turn_failed" and not result["Reply"]
        elif reason == "request_accepted":
            assert result["Reply"] and result["UserTurnID"] == r["UserTurnID"]
        else:
            assert result["Phase"] == "starting" and not result["Reply"]
        record(reason)
    calls = (work / "calls").read_text().splitlines()
    proof["mutations"] = {
        op: calls.count(op) for op in ("worktree create", "agent launch", "agent send")
    }
    assert set(proof["mutations"].values()) == {1}
    record("one-of-each-mutation")
agents = cli("agent", "list", "--worktree", "identity:" + identity)
assert not agents["truncated"] and len(agents["agents"]) == 1
a = agents["agents"][0]
assert (
    a["orcaSessionId"] == r["SessionID"]
    and a["worktreeId"] == tree["id"]
    and a["state"] == "done"
)
history = cli("agent", "read", "orca_session_id:" + r["SessionID"])
assert history["state"] == "done" and not history["limited"]
user, answer = history["entries"]
assert user["role"] == "user" and digest(user["text"].encode()) == r["PromptDigest"]
assert answer["role"] == "assistant" and answer["text"].strip() == r["Marker"]
proof["marker"] = r["Marker"]
record("single-marker-reply")
removed = cli("worktree", "rm", "--worktree", "identity:" + identity, "--delete-branch")
assert removed["removed"] and removed["branchDeleted"] and identity not in catalog()
proof["passed"] = True
record("cleaned")
print(work / "receipt.json")
