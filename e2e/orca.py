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

if not __debug__:
    raise RuntimeError("Assertions required")
parser = argparse.ArgumentParser(description=__doc__)
for key in ("cli", "workspace", "repo", "agent"):
    parser.add_argument("--" + key, required=True)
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


def run(name, budget="120s"):
    return subprocess.run(
        [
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
        ],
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


record("isolated")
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
