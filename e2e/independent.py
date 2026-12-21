#!/usr/bin/env python3
"""One local Orca installation, two sessions, a real Git diff and App transitions."""

import base64
from functools import partial
import hashlib
import json
from pathlib import Path
import re
import shutil
import sqlite3
import subprocess
import sys
import tempfile
import time

root = Path(__file__).resolve().parent


def orca(a):
    assert a[-3:] == ["--environment", "local", "--json"]
    import os

    assert not any(k.startswith("DEVLOOP_") for k in os.environ)
    db = root / "agents"
    work = root / "source"
    agents = json.loads(db.read_text()) if db.exists() else {}
    cmd = a[:2]
    project = dict(
        repoId="workspace", hostId="local", projectId="github:example/project"
    )
    if cmd == ["worktree", "list"]:
        assert a[a.index("--repo") + 1] == "id:workspace"
        main = dict(
            **project, path=str(work), id="workspace::main", isMainWorktree=True
        )
        return dict(
            truncated=False,
            totalCount=1 + len(agents),
            worktrees=[main] + [v["tree"] for v in agents.values()],
        )
    if cmd == ["worktree", "create"]:
        assert "--no-parent" in a and a[a.index("--setup") + 1] == "skip"
        name = a[a.index("--name") + 1]
        review = "--base-branch" in a
        assert name not in agents
        head = a[a.index("--base-branch") + 1] if review else "HEAD"
        path = root / name
        subprocess.run(
            ["git", "worktree", "add", "--detach", "-q", path, head],
            cwd=work,
            check=True,
        )
        tree = dict(
            **project,
            id="workspace::" + str(path),
            path=str(path),
            head=head,
            identity=dict(key="wt2:local:" + name),
        )
        agents[name] = dict(tree=tree, review=review, entries=[])
        db.write_text(json.dumps(agents))
        return dict(worktree=tree, lineage=None, workspaceLineage=None)
    if cmd == ["worktree", "set"]:
        return {}
    name = (a[a.index("--worktree") + 1] if "--worktree" in a else a[2]).split(":")[-1]
    v = agents[name]
    tree = v["tree"]["id"]
    if cmd == ["agent", "list"]:
        if v["entries"] and not v["review"]:
            return dict(truncated=False, agents=[])
        return dict(
            truncated=False,
            agents=[
                dict(
                    orcaSessionId=name,
                    agent="codex",
                    kind="chat",
                    worktreeId=tree,
                    hostId="local",
                    state="done",
                )
            ]
            if v["entries"]
            else [],
        )
    if cmd == ["agent", "launch"]:
        assert a[a.index("--agent") + 1] == "codex"
        assert a[a.index("--surface") + 1] == "chat"
        sid = next(iter(agents)) if (root / "reuse").exists() else name
        return dict(worktreeId=tree, outcome=dict(kind="structured", sessionId=sid))
    if cmd == ["agent", "read"]:
        if v["entries"] and not v["review"]:
            (root / "history-read").touch()
            raise AssertionError("implementation history is unavailable")
        assert a[a.index("--limit") + 1] == "1"
        if v["review"] and v["entries"] and (root / "change-ci").exists():
            (root / "ci-regression").touch()
        return dict(
            orcaSessionId=name,
            agent="codex",
            kind="chat",
            source="chat",
            limited=bool(v["entries"]),
            state="done" if v["entries"] else "",
            entries=v["entries"][-1:],
        )
    rid = "request:" + name
    if cmd == ["agent", "wait"]:
        if v["review"] and (root / "busy").exists():
            return dict(requestId=rid, orcaSessionId=name, status="timed_out")
        return dict(
            requestId=rid,
            orcaSessionId=name,
            status="done",
            turn="own",
            outcome="success",
        )
    assert cmd == ["agent", "send"] and not v["entries"]
    msg = a[3]
    assert "DEVLOOP_IMPLEMENTED" not in msg
    if v["review"]:
        base, head = re.search(r"base (\w+) head (\w+)", msg).groups()
        for required in (
            "Gate 4 human",
            "Export every selected row.",
            "Sample",
            "CSV round-trip passed",
            "Required CI checks passed",
            "build",
            "lint",
            "git",
            "diff",
        ):
            assert required in msg, required
        assert "private notes" not in msg
        path = v["tree"]["path"]
        assert (
            subprocess.check_output(
                ["git", "rev-parse", "HEAD"], cwd=path, text=True
            ).strip()
            == head
        )
        diff = subprocess.check_output(
            ["git", "diff", "--binary", base, head, "--"], cwd=path
        )
        assert len(diff) > 48000
        answer = json.dumps(
            dict(
                base=base,
                head=head,
                result="passed",
                checks="git diff " + hashlib.sha256(diff).hexdigest(),
                findings="no findings",
            )
        )
    else:
        assert "Leave independent Gate 3" in msg
        assert "end this turn" in msg
        answer = "private notes from a resumed session"
    v["entries"] = [
        dict(role="user", kind="message", text=msg),
        dict(role="assistant", kind="message", text=answer),
    ]
    if not v["review"]:
        v["entries"].extend(
            [
                dict(role="user", kind="message", text="follow up"),
                dict(role="assistant", kind="message", text="done"),
            ]
            * 60
        )
    db.write_text(json.dumps(agents))
    return dict(
        status="accepted",
        receipt=dict(
            kind="chat",
            orcaSessionId=name,
            requestId=rid,
            chat=dict(sessionId=name),
            delivery="admitted_submitted",
        ),
        mutation=dict(requestId=rid),
    )


def scenario(home, work, env, state, cli, *, resources, reuse):
    import orca_ci

    control = home / "control"
    control.mkdir()
    env.update(DEVLOOP_HOME=str(control))
    shutil.copyfile(__file__, home / "orca")
    (home / "orca").chmod(0o700)
    config = dict(
        Backend="orca",
        Name="example/project",
        Repository=9,
        Issue=1,
        Operator=1,
        Machine="local",
        Workspace="workspace",
        Label="devloop",
        Agent="codex",
        CLI=[str(home / "orca")],
    )
    if resources:
        (control / "resources.toml").write_text(
            '[nodes.here]\ntransport="local"\nmax_load=9999\n'
        )
        config["OrcaVerifier"] = dict(
            Commands=dict(review=["/usr/bin/grep", "-q", "example", "fix.go"])
        )
    (control / "worker.json").write_text(json.dumps(config))
    retired = control / "retired.json"
    retired.write_text(json.dumps(dict(config, Roles={})))
    rejected = subprocess.run(
        [
            daemon,
            "-config",
            retired,
            "-state",
            "unused.sqlite",
            "-report",
            "unused.json",
            "dispatch",
        ],
        cwd=control,
        env=env,
        capture_output=True,
        text=True,
        timeout=10,
    )
    assert rejected.returncode == 2 and "role services are retired" in rejected.stderr
    assert not (control / "unused.sqlite").exists()
    history = state.read_text()
    branch = home / "branch.json"
    branch.rename(home / "saved")
    state.write_text(
        json.dumps(dict(json.loads(history), labels=[dict(name="devloop")], history=[]))
    )
    assert cli("scan", "--intake", "1")[0]["requires_verifier"]
    dbfile = control / "intake.sqlite"
    report = control / "status-1.json"
    with sqlite3.connect(dbfile) as db:
        db.execute(
            "create table intake(issue integer primary key,phase text,receipt text)"
        )
        db.execute(
            "insert into intake values(1,'pending',?)",
            (
                json.dumps(
                    dict(
                        Key="9:1:intake",
                        Mode="dispatch",
                        Phase="pending",
                        Result="unknown",
                        Delivery="fixture",
                    )
                ),
            ),
        )

    def poll(reason, *, completed=None, case="green"):
        report.unlink(missing_ok=True)
        # Startup writes the old receipt before performing any work.
        with sqlite3.connect(dbfile) as db:
            prior = json.loads(db.execute("select receipt from intake").fetchone()[0])
            if prior.get("Reason") == reason and (
                completed is None or prior.get("Reply") == completed
            ):
                prior["Reason"] = "restart"
                db.execute("update intake set receipt=?", (json.dumps(prior),))
        with subprocess.Popen(
            [binary, "start", "--home", control, "--poll", "60s"],
            cwd=control,
            env=dict(env, CASE=case),
        ) as proc:
            try:
                deadline = time.monotonic() + 60
                while time.monotonic() < deadline and proc.poll() is None:
                    if report.exists():
                        row = json.loads(report.read_text())
                        if row["Reason"] == reason and (
                            completed is None or row["Reply"] == completed
                        ):
                            print(reason, flush=True)
                            return row
                    time.sleep(0.05)
                raise AssertionError(
                    (reason, report.read_text() if report.exists() else proc.poll())
                )
            finally:
                if proc.poll() is None:
                    proc.terminate()

    def restore(row):
        with sqlite3.connect(dbfile) as db:
            db.execute("update intake set receipt=?", (json.dumps(row),))

    poll("reporting_authority_unavailable", case="wrong-repository")
    assert not branch.exists() and not (home / "agents").exists()
    poll("awaiting_repository_closure", completed=False)
    (home / "saved").rename(branch)
    state.write_text(history)
    assigned = poll("awaiting_repository_closure", completed=True)
    assert not (home / "history-read").exists()
    pending = poll("ci_checks_unresolved", case="pending")
    assert pending["Gate2"]["SessionID"] == assigned["SessionID"]
    assert pending["Gate2"]["RequestID"] == assigned["UserTurnID"]
    assert pending["Gate2"]["Head"] == env["HEAD_SHA"]
    env["CASE"] = "pending"
    status = cli("gate-status", "1")
    assert status["state"]["phase"] == "verifying"
    assert status["ci_blocker"] == "checks unresolved"
    assert status["required_checks"] is None
    env["CASE"] = "green"
    poll("ci_candidate_changed", case="stale")
    poll("ci_candidate_changed", case="base")
    restore(dict(pending, StartBinding="invalid"))
    poll("ci_binding_mismatch")
    restore(pending)
    assert len(json.loads((home / "agents").read_text())) == 1
    if reuse:
        (home / "reuse").touch()
        poll("inspection_required")
        poll("inspection_required")
        agents = json.loads((home / "agents").read_text())
        assert len(agents) == 2 and list(agents.values())[1]["entries"] == []
        assert not (home / "history-read").exists() and not (home / "requests").exists()
        return dict(
            same_session="rejected before send",
            verify_transitions=0,
            implementation_history_reads=0,
        )

    (home / "busy").touch()
    waiting = poll("verifying")
    candidate = waiting["Gate2"]
    assert candidate == pending["Gate2"]
    assert candidate["Head"] == env["HEAD_SHA"] and candidate["CheckRevision"] == 5
    assert candidate["PR"] == 2 and candidate["Generation"] == 1
    assert not (home / "requests").exists()
    (home / "busy").unlink()
    restore(dict(waiting, Gate2=dict(candidate, Head="0" * 40)))
    poll("ci_scope_changed")
    restore(waiting)
    reviewers = json.loads((home / "agents").read_text())
    checkout = next(Path(a["tree"]["path"]) for a in reviewers.values() if a["review"])
    unexpected = checkout / "untracked.txt"
    unexpected.touch()
    poll("verifying")
    assert not (home / "requests").exists()
    unexpected.unlink()
    if not resources:
        (home / "change-ci").touch()
        poll("inspection_required")
        assert (home / "ci-regression").is_file() and not (home / "requests").exists()
        (home / "change-ci").unlink()
        (home / "ci-regression").unlink()
    poll("in-review")
    agents = json.loads((home / "agents").read_text())
    assert len(agents) == 2 and not (home / "history-read").exists()
    impl, verifier = agents
    assert impl == assigned["SessionID"] and agents[verifier]["review"]
    diff = subprocess.check_output(
        ["git", "diff", "--binary", env["BASE"], env["HEAD_SHA"]], cwd=work
    )
    digest = hashlib.sha256(diff).hexdigest()
    review = cli("gate4", "1")
    assert (
        review["Status"] == "pending" and review["Checks"] == "PASS" and review["Token"]
    ), review
    doc = json.loads(base64.b64decode(json.loads(branch.read_text())["content"]))
    assert doc["revision"] == 6 and doc["events"][-1]["action"] == "verify"
    data = doc["events"][-1]["data"]
    proof = data["session_proof"]
    assert proof["implementer"] == orca_ci.sha(impl)
    assert proof["verifier"] == orca_ci.sha(verifier)
    assert set(proof) == {"implementer", "verifier", "turn", "scope"}
    assert len(proof["scope"]) == 64
    raw = subprocess.check_output(
        ["git", "cat-file", "blob", data["evidence"]["blob"]], cwd=work
    )
    receipt = json.loads(raw)
    assert f"Candidate diff: {len(diff)} bytes sha256={digest}" in receipt["checks"]
    assert ("resources" in receipt) == resources
    assert len((home / "requests").read_text().splitlines()) == 1
    saved = branch.read_text()
    doc["events"].pop()
    branch.write_text(
        json.dumps(
            dict(
                json.loads(saved),
                content=base64.b64encode(json.dumps(doc).encode()).decode(),
            )
        )
    )
    assert "invalid branch history" in cli("status", "1", ok=False)["error"]
    branch.write_text(saved)
    return dict(
        head=env["HEAD_SHA"],
        base=env["BASE"],
        diff_bytes=len(diff),
        diff_sha256=digest,
        gate4=review["Status"],
        gate3="passed",
        revision=6,
        verify_transitions=1,
        sessions=[proof["implementer"], proof["verifier"]],
        same_agent=True,
        gate3_keys_required=False,
        implementation_listed=False,
        implementation_history_reads=0,
        restart="reused review",
        resources=resources,
        rejections=[
            "retired role configuration",
            "wrong repository",
            "pending CI",
            "changed head",
            "changed base",
            "bad assignment",
            "conflicting Gate 2",
            "dirty review checkout",
            "truncated App history",
        ]
        + ([] if resources else ["CI changed after review"]),
    )


if __name__ == "__main__":
    if Path(__file__).name == "orca":
        print(json.dumps(dict(ok=True, result=orca(sys.argv[1:]))))
    else:
        import orca_ci
        import delivery

        out = Path("artifacts/e2e") / f"independent-{time.time_ns()}"
        out.mkdir(parents=True)
        print(out, flush=True)
        result = dict(passed=False, live=False, scenarios=[])
        try:
            with tempfile.TemporaryDirectory() as tmp:
                binary = Path(tmp) / "devloop"
                daemon = Path(tmp) / "devloopd"
                subprocess.run(
                    ["go", "build", "-o", binary, "./cmd/devloop"], check=True
                )
                orca_ci.build_daemon(tmp, daemon)
                result.update(
                    cli=hashlib.sha256(binary.read_bytes()).hexdigest(),
                    daemon=hashlib.sha256(daemon.read_bytes()).hexdigest(),
                )
                for resources, reuse in [(False, False), (True, False), (False, True)]:
                    result["scenarios"].append(
                        delivery.exercise(
                            binary,
                            partial(
                                orca_ci.exercise,
                                independent=True,
                                profile_match=resources,
                                review=partial(
                                    scenario, resources=resources, reuse=reuse
                                ),
                            ),
                        )
                    )
                result["passed"] = True
        finally:
            (out / "receipt.json").write_text(json.dumps(result, indent=2))
