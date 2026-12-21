"""Opt-in real Orca verifier against a synthetic GitHub transport."""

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
parser.add_argument("--implementer")
args = parser.parse_args()
dual = bool(args.implementer)
if dual and not args.repo.startswith("devloop-fixture/"):
    parser.error(
        "the implementation turn requires a disposable devloop-fixture repository"
    )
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
    "real_implementation": dual,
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
    if dual:
        # Use only a selected, empty fixture. Keep its main branch untouched.
        impl = Path(main["path"])
        assert len(old) == 1 and git("-C", impl, "branch", "--show-current") == "main"
        assert not git("-C", impl, "status", "--porcelain")
        assert not git("-C", impl, "ls-files")
        assert git("-C", impl, "rev-list", "--count", "HEAD") == "1"
        profile.update(
            Backend="orca",
            Machine="local",
            CLI=[args.cli],
            Workspace=args.workspace,
            Agent=args.implementer,
        )
    (work / "profile").write_text(json.dumps(profile))
    (work / "resources.toml").write_text(
        '[nodes.here]\ntransport = "local"\nmax_load = 8.0\n'
    )
    env["DEVLOOP_POLICY_FILE"] = str(home / "policy")
    (home / "policy").write_text("""version: 1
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
      applies_to: [gate2, gate3]
      requires: [git]
      on_unavailable: queue
""")
    if dual:
        git("fetch", "--no-tags", impl, "HEAD")
        git("switch", "-q", "--detach", "FETCH_HEAD")
        env["DEVLOOP_HOME"] = str(work)
        (work / ".github").mkdir()
        (work / ".github/devloop.yml").write_bytes((home / "policy").read_bytes())
        git("add", ".github/devloop.yml")
        git("commit", "-qm", "fixture policy")
        env["BASE"] = env["HEAD_SHA"] = git("rev-parse", "HEAD")
        git(
            "-C", impl, "fetch", "--no-write-fetch-head", "--no-tags", work, env["BASE"]
        )
        (home / "implementer.md").write_text(
            "Local fixture only. No network, gh, push, delegation or external services. "
            f"First run git merge --ff-only {env['BASE']} to load the local test policy. "
            "Create sample.txt containing exactly hello and one LF. Verify it locally. "
            "Commit only sample.txt with git -c user.name=Fixture "
            "-c user.email=fixture@example.invalid commit -m sample. "
            "The controller publishes the synthetic PR and Gate 2. Stop after the commit. "
            "For any later Gate 3 messages in this rehearsal, reply only RECEIVED. "
            "The controller handles all follow-up. Never use tools on those turns."
        )
    issue = json.loads(state.read_text())
    issue.update(
        title="Add a greeting",
        body="Add sample.txt with hello followed by a single LF.",
    )
    state.write_text(json.dumps(issue))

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
                    checks="Checked sample.txt bytes"
                    if gate == 2
                    else "Approved fixture plan",
                    result="passed",
                    time="2026-12-16T01:00:00Z",
                )
            )
        )
        return cli("receipts", "1", "receipt")[0]

    def daemon(code, db="gate.sqlite", **override):
        (work / "report.json").unlink(missing_ok=True)
        p = subprocess.run(
            [
                run / "devloopd",
                "-config",
                "profile",
                "-state",
                db,
                "-report",
                "report.json",
                "-poll",
                "2s",
                "-budget",
                "90s" if code in (0, 3) else ("18s" if dual else "5s"),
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
    send("claim", 3, paths=["sample.txt"])
    daemon(2, DEVLOOP_LEGACY_SESSION="untrusted")
    assert not (work / "agent0.prompt").exists()
    log("rejected-session-import")

    def record(role):
        with sqlite3.connect(work / "gate.sqlite") as db:
            rows = db.execute(
                "SELECT receipt FROM orca_gates WHERE job LIKE ?", ("%:" + role + "%",)
            ).fetchall()
            assert len(rows) == 1
            return json.loads(rows[0][0])

    def expired():
        saved = state.read_bytes()
        history = json.loads(saved)
        marker = "<!-- unic-devloop: "
        for i, row in enumerate(history["history"]):
            event = json.loads(row["body"].split(marker)[1][:-4])
            event["at"] = f"2025-12-17T{i:02}:00:00Z"
            row["body"] = marker + json.dumps(event) + " -->"
        state.write_text(json.dumps(history))
        assert cli("gate-status", "1")["state"]["until"].startswith("2025")
        daemon(3)
        assert json.loads((work / "report.json").read_text())["Phase"] == "renew_lease"
        state.write_bytes(saved)
        log("expired-" + str(len(history["history"])))

    expired()
    daemon(4)
    if dual:
        origin = record("implement")
        assert origin["Reason"] == "request_accepted"
        entries = orca("worktree", "list", "--repo", "id:" + args.workspace)[
            "worktrees"
        ]
        it = next(
            t for t in entries if t["identity"]["key"] == origin["WorktreeIdentity"]
        )
        ip = Path(it["path"])
        done = orca("agent", "wait", origin["UserTurnID"], "--timeout", "120")
        assert (
            done["orcaSessionId"] == origin["SessionID"]
            and done["requestId"] == origin["UserTurnID"]
        )
        assert (
            done["status"] == "done"
            and done["turn"] == "own"
            and done["outcome"] == "success"
        )
        assert git("-C", ip, "rev-parse", "HEAD^") == env["BASE"]
        assert git("-C", ip, "diff", "--name-only", env["BASE"], "HEAD") == "sample.txt"
        assert (ip / "sample.txt").read_bytes() == b"hello\n"
        git("fetch", "--no-tags", ip, "HEAD")
        git("switch", "-qc", "candidate", "FETCH_HEAD")
        log("implementation-commit")
    else:
        assert (work / "agent0.prompt").exists()
        git("switch", "-qc", "candidate")
        (work / "sample.txt").write_text("hello\n")
        git("add", "sample.txt")
        git("commit", "-qm", "sample " + secrets.token_hex(6))
    head = env["HEAD_SHA"] = git("rev-parse", "HEAD")
    if dual:
        commands = home / "gate2.json"
        commands.write_text(
            json.dumps({"sample": ["/usr/bin/grep", "-q", "^hello$", "sample.txt"]})
        )
        subprocess.run(
            [
                run / "devloop",
                "resource",
                "verify",
                "--gate",
                "gate2",
                "--base",
                env["BASE"],
                "--head",
                head,
                "--commands",
                commands,
                "--out",
                home / "gate2",
            ],
            env=env,
            cwd=ip,
            check=True,
        )
        gate2 = json.loads((home / "gate2/receipt.json").read_text())
        assert gate2["profiles"]["sample"]["result"] == "passed"
        proof["gate2_source"] = gate2["source_sha256"]
        log("implementation-check")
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
    assert (
        cli("gate-status", "1")["state"]["observations"]["2"]["sha256"] == obs["sha256"]
    )
    expired()
    log("checked")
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
        return record("verify")

    def feedback(expected):
        notes = json.loads((work / "report.json").read_text())["Gate3"]
        assert [note["Result"] for note in notes] == expected
        note = notes[-1]
        assert note["Stage"] == "accepted" and note["SessionID"] == origin["SessionID"]
        assert note["RequestID"] not in (origin["UserTurnID"], r["UserTurnID"])
        done = orca("agent", "wait", note["RequestID"], "--timeout", "120")
        assert done["requestId"] == note["RequestID"]
        assert done["orcaSessionId"] == origin["SessionID"]
        assert (
            done["status"] == "done"
            and done["turn"] == "own"
            and done["outcome"] == "success"
        )
        log("received-" + expected[-1])
        return notes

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
    if dual:
        assert all(
            origin[k] != r[k] for k in ("WorktreeIdentity", "SessionID", "UserTurnID")
        )
        assert r["ParentWorktreeIdentity"] == origin["WorktreeIdentity"]
        assert (
            entry["parentWorktreeId"] == r["ParentWorktreeID"] == origin["WorktreeID"]
        )
        feedback(["error"])
        proof.update(
            implementer=hashlib.sha256(origin["SessionID"].encode()).hexdigest(),
            gate2=obs["sha256"],
        )
        proof.update(
            generation=1,
            implementer_turn=hashlib.sha256(origin["UserTurnID"].encode()).hexdigest(),
            agents=[args.implementer, args.agent],
        )
        log("two-distinct-sessions")
    log("resource-failure-no-verdict")
    (home / "pattern").write_text("^hello$\n")
    daemon(0)
    assert read() == r
    if dual:
        notes = feedback(["error", "passed"])
    event = json.loads(
        json.loads(state.read_text())["history"][-1]["body"].split(
            "<!-- unic-devloop: "
        )[1][:-4]
    )
    data = event["data"]
    sessions = data["session_proof"]
    assert set(sessions) == {"implementer", "verifier", "turn", "scope"}
    assert event["action"] == "verify"
    for name, value in (
        ("implementer", origin["SessionID"] if dual else "agent0"),
        ("verifier", r["SessionID"]),
        ("turn", r["UserTurnID"]),
    ):
        assert sessions[name] == hashlib.sha256(value.encode()).hexdigest()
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
    if dual:
        assert resources["source_sha256"] == proof["gate2_source"]
    assert resources["profiles"] == {"sample": {"result": "passed", "exit": 0}}
    proof.update(
        resources=resources,
        verifier=sessions["verifier"],
        turn=sessions["turn"],
        gate3=data["evidence"]["sha256"],
    )
    log("app-confirmed")
    accepted = state.read_bytes()
    daemon(0)
    assert state.read_bytes() == accepted and read() == r
    if dual:
        assert json.loads((work / "report.json").read_text())["Gate3"] == notes
    log("restart-no-replay")
    # Only remove the exact clean worktrees recorded by this rehearsal.
    assigned = {r["WorktreeIdentity"]}
    if dual:
        assigned.add(origin["WorktreeIdentity"])
    for t in sorted(
        tree(), key=lambda t: t["identity"]["key"] != r["WorktreeIdentity"]
    ):
        identity = t["identity"]["key"]
        if identity not in assigned or identity in old:
            continue
        assert git("-C", t["path"], "rev-parse", "HEAD") == head
        assert not git("-C", t["path"], "status", "--porcelain")
        assert Path(t["path"]).name.startswith("devloop-")
        repo_path = main["path"]
        ref = subprocess.check_output(
            ["git", "-C", t["path"], "symbolic-ref", "HEAD"], text=True
        ).strip()
        assert ref.startswith("refs/heads/") and Path(t["path"]).name in ref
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
                ["git", "-C", repo_path, "update-ref", "-d", ref, head],
                check=True,
            )
        assert (
            subprocess.run(
                ["git", "-C", repo_path, "show-ref", "--verify", "--quiet", ref]
            ).returncode
            == 1
        )
        log("cleaned")
    assert proof["checks"].count("cleaned") == (2 if dual else 1)
    assert {t["identity"]["key"] for t in tree()} == old
    proof["passed"] = True
    log("passed")


delivery.exercise(run / "devloop", scenario, filename="sample.txt", repo=args.repo)
