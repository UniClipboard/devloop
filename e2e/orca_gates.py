"""Opt-in real Orca verifier against a synthetic GitHub transport and test key."""

import argparse
import hashlib
import json
import os
from pathlib import Path
import secrets
import sqlite3
import socket
import contextlib
import subprocess
import sys
import tempfile
import time

import delivery
import gates

parser = argparse.ArgumentParser(description=__doc__)
for name in ("workspace", "repo", "agent", "cli"):
    parser.add_argument("--" + name, required=True)
parser.add_argument("--implementation-workspace")
parser.add_argument("--implementer")
parser.add_argument("--roles", action="store_true")
args = parser.parse_args()
if args.roles and not args.implementation_workspace:
    parser.error("roles require two workspaces")
dual = bool(args.implementation_workspace)
if dual:
    assert (
        sys.platform == "darwin" and args.implementer and args.implementer != args.agent
    )
    assert (
        args.repo.startswith("devloop-fixture/devloop-dual.")
        and args.workspace != args.implementation_workspace
    )
if not __debug__:
    raise RuntimeError("assertions required")
root = Path(__file__).resolve().parents[1]
out = root / "artifacts/e2e"
out.mkdir(exist_ok=True, parents=True)
run = Path(tempfile.mkdtemp(prefix="orca-gates-", dir=out))
print(run, flush=True)
opts = []
if args.roles:
    stub = run / "_install.go"
    stub.write_text(
        "package main\nfunc (rolePolicy) installed(string,int,...string)bool{return true}\n"
    )
    overlay = run / "overlay.json"
    overlay.write_text(
        json.dumps({"Replace": {str(root / "cmd/devloopd/role_install.go"): str(stub)}})
    )
    opts = ["-overlay", str(overlay)]
for name in ("devloop", "devloopd"):
    subprocess.run(
        ["go", "build", *opts, "-o", run / name, "./cmd/" + name], cwd=root, check=True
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
    "same_uid_overlay": args.roles,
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
    if dual:
        source = orca(
            "worktree", "list", "--repo", "id:" + args.implementation_workspace
        )["worktrees"]
        assert (
            len(source) == 1
            and source[0]["isMainWorktree"]
            and source[0]["projectId"] == main["projectId"]
        )
        impl = Path(source[0]["path"])
        assert impl.resolve() != Path(main["path"]).resolve() and len(old) == 1
        profile.update(
            Backend="orca",
            Machine="local",
            CLI=[args.cli],
            Workspace=args.implementation_workspace,
            Agent=args.implementer,
        )
        wrapper = home / "protect"
        wrapper.write_text(f"""#!{sys.executable}
import json,os,subprocess,sys
from pathlib import Path
p=subprocess.run([{args.cli!r},*sys.argv[1:]],stdout=subprocess.PIPE)
if not p.returncode and sys.argv[1:3]==['worktree','create']:
    t=json.loads(p.stdout)['result']['worktree']
    assert t['repoId']=={args.workspace!r} and not t['isMainWorktree']
    root=Path(t['path'])
    subprocess.run(['chflags','-R','uchg',root],check=True)
    for path in [root/'sample.txt',root/'new-file']:
        try:
            with path.open('ab'): pass
        except PermissionError: continue
        raise RuntimeError('writable verifier checkout')
    Path(__file__).with_suffix('.protected').write_text(t['identity']['key'])
sys.stdout.buffer.write(p.stdout)
sys.exit(p.returncode)
""")
        wrapper.chmod(0o700)
        profile["OrcaVerifier"]["CLI"] = str(wrapper)
        (
            work / "AGENTS.md"
        ).write_text("""Isolated DevLoop acceptance. No network, gh, push, external services or delegation.
The local fixture simulates GitHub. Issue 1 is claimed by worker, generation 1. The approved plan is to add sample.txt containing exactly hello and one LF. No repairs or holds.
Run devloop --help. Write and verify sample.txt. Commit only sample.txt with git -c user.name=Fixture -c user.email=fixture@example.invalid commit -m sample.
The local controller observes the commit, publishes the fixture PR and Gate 2 evidence, submits check and waits for App confirmation. Wait up to 120 seconds for .confirmation in this directory after commit. Read it and reply with its exact single line only. Do nothing else.
""")
        git("add", "AGENTS.md")
    if args.roles:
        profile["Roles"] = dict(
            Owner="worker",
            Generation=1,
            Attempt=4,
            Implementation=dict(Socket=str(home / "i"), UID=os.getuid()),
            Review=dict(Socket=str(home / "v"), UID=os.getuid()),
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
      applies_to: [gate2, gate3]
      requires: [git]
      on_unavailable: queue
""")
    git("add", ".github")
    git("commit", "-qm", "policy")
    git("push", "-q", "origin", "main")
    env["BASE"] = env["HEAD_SHA"] = git("rev-parse", "HEAD")

    def grants(*clones):
        rows = []
        for clone in clones:
            common = Path(
                git(
                    "-C",
                    clone,
                    "rev-parse",
                    "--path-format=absolute",
                    "--git-common-dir",
                )
            ).resolve()
            rows.append(
                "{path="
                + json.dumps(str(common))
                + ', host="fixture", mode="verify", expires=2099-01-01T00:00:00Z}'
            )
        (work / "resources.toml").write_text(
            '[nodes.lab]\ntransport="ssh"\nhost="fixture"\nmax_load=9999\nrepositories=['
            + ",".join(rows)
            + "]\n"
        )

    def preflight(clone, authorized, path="sample.txt"):
        check = subprocess.run(
            [
                run / "devloop",
                "resource",
                "preflight",
                "--base",
                env["BASE"],
                "--",
                path,
            ],
            cwd=clone,
            env=env,
            text=True,
            capture_output=True,
        )
        plan = json.loads(check.stdout)
        if path != "sample.txt":
            assert check.returncode == 0 and plan == dict(
                status="not_applicable", mode="verify", profiles=[]
            )
            return
        assert check.returncode == (0 if authorized else 75), check.stderr
        assert len(plan["profiles"]) == 1 and set(plan["profiles"][0]["gates"]) == {
            "gate2",
            "gate3",
        }
        node = plan["profiles"][0]["nodes"]["lab"]
        assert node["reason"] == ("ready" if authorized else "unauthorized")
        return node["scope_id"]

    if dual:
        env["DEVLOOP_HOME"] = str(work)
        ssh = home / "ssh"
        ssh.write_text("""#!/bin/sh
set -eu
while [ "${1#-}" != "$1" ]; do shift; done
test "$1" = fixture || exit 255
export HOME="$(dirname "$0")/remote"
exec sh -c "$2"
""")
        ssh.chmod(0o700)
        (home / "remote").mkdir()
        grants(impl)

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

    @contextlib.contextmanager
    def broker(role, uid):
        path = home / ("i" if role == "implement" else "v")
        f = home / role
        f.write_text(json.dumps(dict(profile, Role=role, SignerUID=uid)))
        child = {
            k: v
            for k, v in env.items()
            if k
            not in ("REPO_BOT_TOKEN", "DEVLOOP_GATE_KEY", "DEVLOOP_GATE_PUBLIC_KEY")
        }
        proc = subprocess.Popen(
            [
                run / "devloopd",
                "-config",
                f,
                "-state",
                home / (role + ".db"),
                "orca-role",
            ],
            env=child,
            cwd=work,
        )
        try:
            for _ in range(100):
                assert proc.poll() is None
                if path.exists():
                    break
                time.sleep(0.05)
            assert path.exists()
            yield path
        finally:
            proc.terminate()
            proc.wait(timeout=10)
            path.unlink(missing_ok=True)

    def denied(path, data):
        with socket.socket(socket.AF_UNIX) as sock:
            sock.settimeout(10)
            sock.connect(str(path))
            try:
                sock.sendall(data)
                sock.shutdown(socket.SHUT_WR)
                assert not sock.recv(1)
            except (BrokenPipeError, ConnectionResetError):
                pass

    def daemon(code, db="gate.sqlite", **override):
        with contextlib.ExitStack() as stack:
            if args.roles:
                stack.enter_context(broker("implement", os.getuid()))
                if env["HEAD_SHA"] != env["BASE"]:
                    stack.enter_context(broker("review", os.getuid()))
            return execute(code, db, **override)

    def execute(code, db, **override):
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
    if dual:
        git("-C", impl, "fetch", "--no-tags", work, env["BASE"])
        preflight(work, False, "docs/contract.md")
        log("generic-path-without-clone-grant")
        scope = preflight(impl, True)
        assert preflight(work, False) != scope
        log("both-gates-before-claim")
    send("claim", 3, paths=["sample.txt"])
    daemon(2, DEVLOOP_GATE_PUBLIC_KEY="invalid")
    daemon(2, DEVLOOP_LEGACY_SESSION="untrusted")
    log("rejected-key-and-legacy")
    original = (home / "public.pem").read_text()
    (home / "public.pem").write_text("unknown")
    daemon(3)
    assert not (work / "agent0.prompt").exists()
    (home / "public.pem").write_text(original)
    log("reject-untrusted-repository-key")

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
        assert json.loads((work / "report.json").read_text())["Phase"] == (
            "renew_lease"
            if len(history["history"]) == 4 and not args.roles
            else "inspection_required"
        )
        state.write_bytes(saved)
        log("expired-" + str(len(history["history"])))

    if dual:
        assert git("-C", impl, "status", "--porcelain") == ""
        assert git("-C", impl, "log", "-1", "--format=%s") == "seed"
        assert git("-C", impl, "branch", "--show-current") == "main"
        git("-C", impl, "branch", "-m", "fixture-seed")
        git("-C", impl, "switch", "-qc", "main", env["BASE"])
        expired()
    if args.roles:
        packet = b"open " + b"0" * 64 + b"\n"
        with broker("implement", os.getuid() + 1) as path:
            denied(path, packet)
        with broker("implement", os.getuid()) as path:
            for msg in [
                packet,
                b"terminal open",
                b"/usr/bin/id",
                b"sign arbitrary",
                packet + packet,
            ]:
                denied(path, msg)
        assert (
            len(
                orca(
                    "worktree", "list", "--repo", "id:" + args.implementation_workspace
                )["worktrees"]
            )
            == 1
        )
        log("role-denials")
    daemon(4)
    if dual:
        origin = record("implement")
        assert origin["Reason"] == "request_accepted"
        entries = orca(
            "worktree", "list", "--repo", "id:" + args.implementation_workspace
        )["worktrees"]
        it = next(
            t for t in entries if t["identity"]["key"] == origin["WorktreeIdentity"]
        )
        ip = Path(it["path"])
        for _ in range(120):
            if git("-C", ip, "log", "-1", "--format=%s") == "sample":
                break
            time.sleep(1)
        assert git("-C", ip, "rev-parse", "HEAD^") == env["BASE"]
        assert git("-C", ip, "diff", "--name-only", env["BASE"], "HEAD") == "sample.txt"
        assert (ip / "sample.txt").read_bytes() == b"hello\n"
        git("fetch", "--no-tags", ip, "HEAD")
        git("switch", "-qc", "candidate", "FETCH_HEAD")
        log("real-implementation")
    else:
        assert (work / "agent0.prompt").exists()
        git("switch", "-qc", "candidate")
        (work / "sample.txt").write_text("hello\n")
        git("add", "sample.txt")
        git("commit", "-qm", "sample " + secrets.token_hex(6))
    head = env["HEAD_SHA"] = git("rev-parse", "HEAD")
    if dual:
        assert preflight(ip, True) == scope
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
        log("linked-grant-reused")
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
    if dual:
        assert (
            cli("gate-status", "1")["state"]["observations"]["2"]["sha256"]
            == obs["sha256"]
        )
        if args.roles:
            profile["Roles"].update(
                Head=head, Base=env["BASE"], Gate2=obs["sha256"], PR=2, CheckRevision=5
            )
            (work / "profile").write_text(json.dumps(profile))
        (ip / ".confirmation").write_text(
            f"{args.repo} issue #1 generation 1 {head} " + obs["sha256"]
        )
        wait = orca("agent", "wait", origin["UserTurnID"], "--timeout", "100")
        assert (
            wait["outcome"] == "success"
            and wait["orcaSessionId"] == origin["SessionID"]
        )
        (ip / ".confirmation").unlink()
        expired()
        daemon(
            2,
            DEVLOOP_LEGACY_SESSION=origin["SessionID"],
            DEVLOOP_LEGACY_TURN=origin["UserTurnID"],
        )
        before = state.read_bytes()
        daemon(3, db="empty.sqlite")
        assert state.read_bytes() == before
        assert (
            json.loads((work / "report.json").read_text())["Phase"] == "repair_required"
        )
        log("reject-session-import")
    else:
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
        return record("verify")

    try:
        if dual:
            before = state.read_bytes()
            assert preflight(main["path"], False) != scope
            daemon(3)
            assert state.read_bytes() == before
            assert (
                json.loads((work / "report.json").read_text())["Phase"]
                == "capability_unavailable"
            )
            assert len(tree()) == 1, (
                "verifier launched despite missing service clone grant"
            )
            grants(impl, work)
            assert preflight(work, True) != scope
            log("independent-source-grant-required")
        if args.roles:
            bad = dict(profile, Roles=dict(profile["Roles"], Gate2="0" * 64))
            (work / "profile").write_text(json.dumps(bad))
            daemon(3)
            assert state.read_bytes() == before and len(tree()) == 1
            assert (
                json.loads((work / "report.json").read_text())["Phase"]
                == "inspection_required"
            )
            (work / "profile").write_text(json.dumps(profile))
            log("reject-wrong-gate2-grant")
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
            assert preflight(entry["path"], False) != scope
            log("review-checkout-cannot-transfer")
            assert (home / "protect.protected").read_text() == r["WorktreeIdentity"]
            assert all(
                origin[k] != r[k]
                for k in ("WorktreeIdentity", "SessionID", "UserTurnID")
            )
            proof.update(
                implementer=hashlib.sha256(origin["SessionID"].encode()).hexdigest(),
                gate2=obs["sha256"],
            )
            proof.update(
                generation=1,
                implementer_turn=hashlib.sha256(
                    origin["UserTurnID"].encode()
                ).hexdigest(),
                agents=[args.implementer, args.agent],
            )
            log("distinct-read-only")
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
            ("implementer", origin["SessionID"] if dual else "agent0"),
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
        if dual:
            assert resources["source_sha256"] == proof["gate2_source"]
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
        for t in tree() + ([it] if dual else []):
            if dual and t == it:
                t["head"] = git("-C", ip, "rev-parse", "HEAD")
            identity = t["identity"]["key"]
            if (
                identity in old
                or t["head"] != head
                or not Path(t["path"]).name.startswith("devloop-")
            ):
                continue
            if dual and t != it:
                subprocess.run(["chflags", "-R", "nouchg", t["path"]], check=True)
            repo_path = impl if dual and t == it else main["path"]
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
    if dual:
        assert (
            len(
                orca(
                    "worktree", "list", "--repo", "id:" + args.implementation_workspace
                )["worktrees"]
            )
            == 1
        )
        git("-C", impl, "switch", "-q", "fixture-seed")
        git("-C", impl, "update-ref", "-d", "refs/heads/main", env["BASE"])
        git("-C", impl, "branch", "-m", "main")
    proof["passed"] = True
    log("passed")


delivery.exercise(run / "devloop", scenario, filename="sample.txt", repo=args.repo)
