"""Opt-in real Orca verifier against a synthetic GitHub transport and test key."""

import argparse
import hashlib
import json
import os
from pathlib import Path
import secrets
import sqlite3
import subprocess
import sys
import tempfile

import delivery
import gates

parser = argparse.ArgumentParser(description=__doc__)
for name in ("workspace", "repo", "agent", "cli"):
    parser.add_argument("--" + name, required=True)
args = parser.parse_args()
if not __debug__:
    raise RuntimeError("assertions required")
root = Path(__file__).resolve().parents[1]
out = root / "artifacts/e2e"
out.mkdir(exist_ok=True, parents=True)
run = Path(tempfile.mkdtemp(prefix="orca-gates-", dir=out))
print(run, flush=True)
for name in ("devloop", "devloopd"):
    subprocess.run(
        ["go", "build", "-o", run / name, "./cmd/" + name], cwd=root, check=True
    )
env0 = {k: os.environ[k] for k in ("HOME", "PATH")}


def orca(*cmd):
    return json.loads(
        subprocess.check_output(
            [args.cli, *cmd, "--json", "--environment", "local"], env=env0
        )
    )["result"]


catalog = orca("worktree", "list", "--repo", "id:" + args.workspace, "--limit", "100")
assert not catalog["truncated"]
main = next(w for w in catalog["worktrees"] if w["isMainWorktree"])
assert main["projectId"].lower() == "github:" + args.repo.lower()
old = {w["identity"]["key"] for w in catalog["worktrees"]}
proof = {
    "binary": hashlib.sha256((run / "devloopd").read_bytes()).hexdigest(),
    "checks": [],
}


def log(name):
    proof["checks"].append(name)
    (run / "receipt.json").write_text(json.dumps(proof, indent=2))
    print(name, flush=True)


def scenario(home, work, env, state, git, cli):
    for k in list(env):
        if k.startswith(("LODY_", "DEVLOOP_")) and k not in (
            "DEVLOOP_BOT_ID",
            "DEVLOOP_APP_ID",
            "DEVLOOP_BOT_LOGIN",
        ):
            del env[k]
    key = home / "test.pem"
    subprocess.run(
        ["openssl", "genpkey", "-algorithm", "ED25519", "-out", key], check=True
    )
    subprocess.run(
        ["openssl", "pkey", "-in", key, "-pubout", "-out", home / "public.pem"],
        check=True,
    )
    env.update(
        DEVLOOP_GATE_KEY=str(key),
        DEVLOOP_GATE_PUBLIC_KEY=(home / "public.pem").read_text(),
    )
    profile = dict(
        Name=args.repo,
        Repository=9,
        Issue=1,
        Label="devloop",
        Agent="agent",
        Machine="machine",
        Workspace="workspace",
        Verifier=args.agent,
        CLI=[sys.executable, str(Path(gates.__file__).resolve())],
        OrcaVerifier=dict(
            Workspace=args.workspace,
            CLI=args.cli,
            Commands={
                "sample": [
                    "/usr/bin/grep",
                    "-q",
                    "-f",
                    str(home / "pattern"),
                    "sample.txt",
                ]
            },
        ),
    )
    (work / "profile").write_text(json.dumps(profile))
    (work / "resources.toml").write_text(
        '[nodes.here]\ntransport = "local"\nmax_load = 8.0\n'
    )
    (work / ".github").mkdir()
    (work / ".github/devloop.yml").write_text("""version: 1
repository:
  capabilities:
    platforms: [darwin, linux, win32]
    tools: [git, gh, go]
levels:
  default: L2
  L3: {}
  L2:
    policy:
      intake: daemon
      agent_tier: standard
      gates:
        gate1: on_plan
        gate2:
          mode: local_cmd
        gate3:
          mode: independent
          verifier_tier: verifier
        gate4:
          approve: auto
          merge: auto_squash
verification:
  profiles:
    - id: sample
      match_paths: ["sample.txt"]
      applies_to: [gate3]
      requires: [git]
      on_unavailable: queue
""")
    git("add", ".github")
    git("commit", "-qm", "policy")
    git("push", "-q", "origin", "main")
    env["BASE"] = env["HEAD_SHA"] = git("rev-parse", "HEAD")

    def send(action, revision, **data):
        env.update(
            ISSUE="1",
            REQUEST=json.dumps(
                dict(v=1, id=str(revision), revision=revision, action=action, data=data)
            ),
        )
        cli("action", "transition")

    def evidence(gate):
        (work / "receipt").write_text(
            json.dumps(
                dict(
                    issue=1,
                    gate=gate,
                    base=env["BASE"],
                    head=env["HEAD_SHA"],
                    environment="fixture",
                    execution="cli",
                    harness="git",
                    result="passed",
                    time="2026-12-16T01:00:00Z",
                )
            )
        )
        return cli("receipts", "1", "receipt")[0]

    def daemon(code, **override):
        (work / "report.json").unlink(missing_ok=True)
        p = subprocess.run(
            [
                run / "devloopd",
                "-config",
                "profile",
                "-state",
                "gate.sqlite",
                "-report",
                "report.json",
                "-poll",
                "2s",
                "-budget",
                "90s" if code in (0, 3) else "5s",
                "gates",
            ],
            env=dict(env, **override),
            cwd=work,
            capture_output=True,
            text=True,
            timeout=110,
        )
        print(p.stderr[:350], flush=True)
        assert p.returncode == code, (
            p.returncode,
            p.stdout[:300],
            (work / "report.json").read_text()
            if (work / "report.json").exists()
            else "",
        )

    send("create", 0, required=["app"], channels=[], level="L2", independent=True)
    send("plan", 1)
    send(
        "ready",
        2,
        plan="Add sample.txt containing only the word hello followed by one newline.",
        evidence=evidence(1),
    )
    send("claim", 3)
    daemon(2, DEVLOOP_GATE_PUBLIC_KEY="invalid")
    daemon(2, DEVLOOP_LEGACY_SESSION="untrusted")
    log("rejected-key-and-legacy")
    original = (home / "public.pem").read_text()
    (home / "public.pem").write_text("unknown")
    daemon(3)
    assert not (work / "agent0.prompt").exists()
    (home / "public.pem").write_text(original)
    log("reject-untrusted-repository-key")
    daemon(4)
    assert (work / "agent0.prompt").exists()
    git("switch", "-qc", "candidate")
    (work / "sample.txt").write_text("hello\n")
    git("add", "sample.txt")
    git("commit", "-qm", "sample " + secrets.token_hex(6))
    head = env["HEAD_SHA"] = git("rev-parse", "HEAD")
    obs = evidence(2)
    send(
        "check",
        4,
        pr=2,
        head=head,
        base=env["BASE"],
        generation=1,
        outcome="app",
        evidence=obs,
    )
    (work / "agent.reply").write_text(
        f"{args.repo} issue #1 generation 1 {head} " + obs["sha256"]
    )
    log("checked")
    (work / "agent.reply").write_text(
        f"{args.repo} issue #1 generation 2 {head} " + obs["sha256"]
    )
    daemon(3)
    log("reject-wrong-generation")
    (work / "agent.reply").write_text(
        f"{args.repo} issue #1 generation 1 {head} " + obs["sha256"]
    )
    daemon(3, HEAD_SHA="a" * 40)
    log("reject-stale-head")
    subprocess.run(
        [
            "git",
            "-C",
            main["path"],
            "fetch",
            "--no-write-fetch-head",
            "--no-tags",
            work,
            head,
        ],
        check=True,
    )

    def tree():
        return orca(
            "worktree", "list", "--repo", "id:" + args.workspace, "--limit", "100"
        )["worktrees"]

    def read():
        with sqlite3.connect(work / "gate.sqlite") as db:
            rows = db.execute("SELECT receipt FROM orca_gates").fetchall()
            assert len(rows) == 1
            return json.loads(rows[0][0])

    try:
        (home / "pattern").write_text("^wrong$\n")
        (work / "receipt.json").write_text(json.dumps(dict(result="passed", head=head)))
        before = state.read_bytes()
        daemon(3)
        assert state.read_bytes() == before
        r = read()
        assert r["WorktreeIdentity"] not in old and r["SessionID"] != "agent0"
        assert r["Reason"] == "request_accepted"
        entry = next(t for t in tree() if t["identity"]["key"] == r["WorktreeIdentity"])
        assert entry["head"] == head and Path(entry["path"]) != work
        log("resource-failure-no-signature")
        (home / "pattern").write_text("^hello$\n")
        daemon(0)
        assert read() == r
        event = json.loads(
            json.loads(state.read_text())["history"][-1]["body"].split(
                "<!-- unic-devloop: "
            )[1][:-4]
        )
        data = event["data"]
        sig = data["session_proof"]
        assert event["action"] == "verify"
        for name, value in (
            ("implementer", "agent0"),
            ("verifier", r["SessionID"]),
            ("turn", r["UserTurnID"]),
        ):
            assert sig[name] == hashlib.sha256(value.encode()).hexdigest()
        raw = subprocess.check_output(
            ["git", "cat-file", "blob", data["evidence"]["blob"]], cwd=work
        )
        assert hashlib.sha256(raw).hexdigest() == data["evidence"]["sha256"]
        resources = json.loads(raw)["resources"]
        assert (
            resources["head"] == head
            and resources["base"] == env["BASE"]
            and resources["gate"] == "gate3"
        )
        assert resources["profiles"] == {"sample": {"result": "passed", "exit": 0}}
        proof.update(
            resources=resources,
            verifier=sig["verifier"],
            turn=sig["turn"],
            gate3=data["evidence"]["sha256"],
        )
        log("app-confirmed")
        accepted = state.read_bytes()
        daemon(0)
        assert state.read_bytes() == accepted and read() == r
        log("restart-no-replay")
    finally:
        for t in tree():
            identity = t["identity"]["key"]
            if (
                identity in old
                or t["head"] != head
                or not t["displayName"].startswith("devloop-")
            ):
                continue
            ref = subprocess.check_output(
                ["git", "-C", t["path"], "symbolic-ref", "HEAD"], text=True
            ).strip()
            assert ref.startswith("refs/heads/") and t["displayName"] in ref
            result = orca(
                "worktree",
                "rm",
                "--worktree",
                "identity:" + identity,
                "--delete-branch",
            )
            assert result["removed"] and identity not in {
                w["identity"]["key"] for w in tree()
            }
            if not result["branchDeleted"]:
                subprocess.run(
                    ["git", "-C", main["path"], "update-ref", "-d", ref, head],
                    check=True,
                )
            assert (
                subprocess.run(
                    ["git", "-C", main["path"], "show-ref", "--verify", "--quiet", ref]
                ).returncode
                == 1
            )
            log("cleaned")
    assert "cleaned" in proof["checks"]
    proof["passed"] = True
    log("passed")


delivery.exercise(run / "devloop", scenario, filename="sample.txt", repo=args.repo)
