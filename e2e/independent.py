#!/usr/bin/env python3
"""Exercise the daemon with a simulated Orca CLI, real Git and App transitions."""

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
    outcome = (root / "outcome").read_text()
    project = dict(
        repoId="workspace", hostId="local", projectId="github:example/project"
    )
    if cmd == ["worktree", "list"]:
        assert a[a.index("--repo") + 1] == "id:workspace"
        main = dict(
            **project,
            path=str(work),
            id="workspace::main",
            isMainWorktree=not (root / "no-main").exists(),
        )
        return dict(
            truncated=False,
            totalCount=1 + len(agents),
            worktrees=[main] + [v["tree"] for v in agents.values()],
        )
    if cmd == ["worktree", "create"]:
        assert a[a.index("--setup") + 1] == "skip"
        name = a[a.index("--name") + 1]
        review = "--base-branch" in a
        parent = None
        if review:
            impl = next(v["tree"] for v in agents.values() if not v["review"])
            parent = a[a.index("--parent-worktree") + 1]
            assert parent == "identity:" + impl["identity"]["key"]
            assert "--no-parent" not in a and "--agent" not in a
        else:
            assert "--no-parent" in a and "--parent-worktree" not in a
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
            parentWorktreeId=impl["id"] if review else None,
        )
        lineage = dict(parentWorktreeId=impl["id"]) if review else None
        if review and outcome == "wrong-parent":
            tree["parentWorktreeId"] = "workspace::other"
        agents[name] = dict(tree=tree, review=review, parent=parent, entries=[])
        db.write_text(json.dumps(agents))
        if review and outcome == "wrong-parent":
            # The create response looks correct. Only catalog readback reveals the mismatch.
            tree = dict(tree, parentWorktreeId=impl["id"])
        return dict(worktree=tree, lineage=lineage, workspaceLineage=lineage)
    if cmd == ["worktree", "set"]:
        return {}
    name = (a[a.index("--worktree") + 1] if "--worktree" in a else a[2]).split(":")[-1]
    v = agents[name]
    tree = v["tree"]["id"]
    if cmd == ["agent", "list"]:
        if v["entries"] and not v["review"] and (root / "archived").exists():
            return dict(truncated=False, agents=[])
        if v["entries"] and not v["review"] and (root / "cannot-start").exists():
            (root / "orca").chmod(0o600)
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
        if v["review"]:
            (root / "review-launched").touch()
            assert outcome != "wrong-parent"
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
    if cmd == ["agent", "wait"]:
        rid = a[2]
        if not v["review"] and not rid.startswith("request:"):
            assert (
                rid
                == json.loads((root / "deliveries").read_text().splitlines()[-1])[
                    "request"
                ]
            )
            (root / "repair-observed").touch()
            if (root / "repair-running").exists():
                return dict(requestId=rid, orcaSessionId=name, status="timed_out")
        if v["review"] and (root / "busy").exists():
            return dict(requestId=rid, orcaSessionId=name, status="timed_out")
        return dict(
            requestId=rid,
            orcaSessionId=name,
            status="done",
            turn="own",
            outcome="failed" if v["review"] and outcome == "error" else "success",
        )
    assert cmd == ["agent", "send"] and a[2] == "orca_session_id:" + name
    rid = "request:" + name
    msg = a[3]
    assert "DEVLOOP_IMPLEMENTED" not in msg
    if v["review"]:
        assert not v["entries"]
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
                result=outcome,
                checks="git diff " + hashlib.sha256(diff).hexdigest(),
                findings={
                    "failed": "CSV misses the last row",
                    "blocked": "Missing Windows evidence",
                }.get(outcome, "no findings"),
            )
        )
    elif v["entries"]:
        assert "Gate 3" in msg and "private notes" not in msg
        assert "--now" not in a
        rid = hashlib.sha256(msg.encode()).hexdigest() + ":" + name
        sent = root / "deliveries"
        entry = dict(session=name, message=msg, request=rid)
        if "--retry-request" in a:
            assert a[a.index("--retry-request") + 1] == rid
            assert json.loads(sent.read_text().splitlines()[-1]) == entry
            (root / "replayed").touch()
        else:
            with sent.open("a") as log:
                print(json.dumps(entry), file=log)
            if (root / "lose-send").exists():
                print(
                    json.dumps(
                        dict(
                            ok=False,
                            error=dict(
                                code="runtime_timeout", details=dict(requestId=rid)
                            ),
                        )
                    )
                )
                sys.exit(1)
            if (root / "drop-send").exists():
                sys.exit(1)
        answer = "Received"
    else:
        if (root / "standalone").exists():
            assert "Implement only" in msg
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


def scenario(
    home,
    work,
    env,
    state,
    cli,
    *,
    resources=False,
    reuse=False,
    outcome="passed",
    fault="",
    single=False,
):
    import orca_ci

    control = home / "control"
    control.mkdir()
    (home / "outcome").write_text(outcome)
    (home / "archived").touch()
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
    if single:
        return single_issue(home, work, env, state, cli, config)
    if resources:
        # The synthetic local worker must not contend with the operator's
        # account. Use the same isolation as resources-preflight.sh.
        worker_home = home / "fixture-user"
        (worker_home / ".unic-pool").mkdir(parents=True)
        env["HOME"] = str(worker_home)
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
    deliveries = home / "deliveries"

    def messages():
        if not deliveries.exists():
            return []
        rows = [json.loads(line) for line in deliveries.read_text().splitlines()]
        assert all(row["session"] == assigned["SessionID"] for row in rows)
        return rows

    if fault:
        if fault == "closed":
            row = poll("in-review")
            assert row["Gate3"][0]["Stage"] == "pending" and not messages()
            env["CLOSED_ISSUE"] = "1"
            row = poll("gate3_delivery_pending")
            assert row["Phase"] == "waiting"
            (home / "archived").unlink()
            # A replacement worktree with the same path must never receive the message.
            catalog = home / "agents"
            original = catalog.read_text()
            agents = json.loads(original)
            agents[assigned["SessionID"]]["tree"]["identity"]["key"] += "-other"
            catalog.write_text(json.dumps(agents))
            poll("gate3_delivery_pending")
            assert not messages()
            catalog.write_text(original)
            row = poll("closure_observed_integration_unverified")
            assert row["Phase"] == "closed" and row["Gate3"][0]["Stage"] == "accepted"
            assert len(messages()) == 1
            return dict(case=fault, stage="accepted", sends=1, replacement_sends=0)
        (home / "archived").unlink()
        (home / fault).touch()
        if fault == "no-main":
            row = poll("ci_repository_unavailable")
            (note,) = row["Gate3"]
            assert note["Stage"] == "accepted" and note["Result"] == "error"
            assert "repository checkout unavailable" in messages()[0]["message"]
            assert not (home / "requests").exists()
            poll("ci_repository_unavailable")
            assert len(messages()) == 1
            (home / fault).unlink()
            row = poll("in-review")
            assert [d["Result"] for d in row["Gate3"]] == ["error", "passed"]
            assert len(messages()) == 2
            return dict(case=fault, stage="accepted", sends=2, restart_duplicates=0)
        if fault == "cannot-start":
            row = poll("in-review")
            assert row["Gate3"][0]["Stage"] == "pending" and not messages()
            (home / fault).unlink()
            (home / "orca").chmod(0o700)
            env["REVIEW_LABEL"] = "1"
            row = poll("gate4_pending")
            assert row["Gate3"][0]["Stage"] == "accepted" and len(messages()) == 1
            return dict(case=fault, stage="accepted", sends=1)
        if fault == "crash-app":
            # Lose the checkpoint after the real writer committed the event.
            with sqlite3.connect(dbfile) as db:
                db.execute("""create trigger interrupt_confirmation before update on intake
                    when json_extract(old.receipt, '$.Gate3[0].Stage') = 'app_pending'
                    begin select raise(abort, 'simulated checkpoint failure'); end""")
            interrupted = subprocess.run(
                [binary, "start", "--home", control, "--poll", "60s"],
                cwd=control,
                env=dict(env, CASE="green"),
                timeout=60,
            )
            assert interrupted.returncode != 0 and not messages()
            with sqlite3.connect(dbfile) as db:
                row = json.loads(db.execute("select receipt from intake").fetchone()[0])
                db.execute("drop trigger interrupt_confirmation")
            (pending,) = row["Gate3"]
            assert pending["Stage"] == "app_pending"
            assert (
                cli("gate-status", "1")["gate3_requests"][str(pending["Revision"])]
                == pending["AppDigest"]
            )
            env["REVIEW_LABEL"] = "1"
            # A matching phase and request ID alone must not authorize delivery.
            digest = pending["AppDigest"]
            pending["AppDigest"] = "0" * 64
            restore(row)
            row = poll("gate4_pending")
            assert row["Gate3"][0]["Stage"] == "app_pending" and not messages()
            row["Gate3"][0]["AppDigest"] = digest
            restore(row)
            row = poll("gate4_pending")
            assert row["Gate3"][0]["Stage"] == "accepted" and len(messages()) == 1
            poll("gate4_pending")
            assert (
                len(messages())
                == len((home / "requests").read_text().splitlines())
                == 1
            )
            return dict(
                case=fault,
                stage="accepted",
                sends=1,
                verify_transitions=1,
                mismatched_digest_sends=0,
            )
        if fault == "lose-app":
            env["LOSE_RESPONSE"] = "1"
        row = poll("in-review")
        (note,) = row["Gate3"]
        (feedback,) = messages()
        assert note["Result"] == "passed"
        if fault != "lose-app":
            assert note["Stage"] == "send_uncertain"
        else:
            assert note["Stage"] == "accepted"
        env.pop("LOSE_RESPONSE", None)
        env["REVIEW_LABEL"] = "1"
        row = poll("gate4_pending")
        (note,) = row["Gate3"]
        if fault == "drop-send":
            assert note["Stage"] == "send_uncertain" and not note["RequestID"]
        else:
            assert (
                note["Stage"] == "accepted" and note["RequestID"] == feedback["request"]
            )
        assert (home / "replayed").exists() == (fault == "lose-send")
        assert messages() == [feedback]
        assert len((home / "requests").read_text().splitlines()) == 1
        return dict(case=fault, stage=note["Stage"], sends=1, verify_transitions=1)

    if outcome != "passed":
        if outcome == "failed":
            row = poll("repair")
            assert row["Gate3"][0]["Stage"] == "pending" and not messages()
            poll("ci_review_delivery_pending")
            (home / "repair-running").touch()
        (home / "archived").unlink()
        phase = {"failed": "ci_turn_unconfirmed", "blocked": "blocked"}.get(
            outcome, "inspection_required"
        )
        row = poll(phase)
        if outcome == "failed":
            (home / "repair-running").unlink()
            assert row["Gate2"]["RequestID"] == assigned["UserTurnID"]
        (note,) = row["Gate3"]
        (feedback,) = messages()
        assert note["Stage"] == "accepted" and note["RequestID"] == feedback["request"]
        assert row["UserTurnID"] == assigned["UserTurnID"]
        assert env["HEAD_SHA"] in feedback["message"]
        if outcome in ("failed", "blocked"):
            assert note["Result"] == outcome
            expected = {
                "failed": (
                    "CSV misses the last row",
                    "repair",
                    "Gate 2",
                    "independent",
                ),
                "blocked": ("Missing Windows evidence", "blocked", "retry"),
            }[outcome]
            assert all(s in feedback["message"] for s in expected), feedback
            assert len((home / "requests").read_text().splitlines()) == 1
            poll("blocked" if outcome == "blocked" else "ci_awaiting_implementation")
        else:
            assert note["Result"] == "error" and "Recover" in feedback["message"]
            assert not (home / "requests").exists()
            if outcome == "wrong-parent":
                assert not (home / "review-launched").exists()
            else:
                assert "turn_failed" in feedback["message"]
            poll("inspection_required")
        assert messages() == [feedback] and not (home / "history-read").exists()
        if outcome == "failed":
            assert (home / "repair-observed").exists()
            assert (
                cli("status", "1")["state"]["first_failure"]["3"]["result"] == "failed"
            )
            replace_candidate(work, env, cli)
        if outcome == "blocked":
            env["DEVLOOP_RETRY_REVISION"] = "1:6"
        if outcome in ("failed", "blocked"):
            (home / "outcome").write_text("passed")
            row = poll("in-review")
            assert [note["Result"] for note in row["Gate3"]] == [outcome, "passed"]
            assert (
                len(messages()) == 2
                and len((home / "requests").read_text().splitlines()) == 2
            )
            if outcome == "failed":
                assert row["Gate2"]["RequestID"] == feedback["request"]
                assert row["Gate2"]["CheckRevision"] == 7
            agents = json.loads((home / "agents").read_text())
            assert len(agents) == 3 and sum(a["review"] for a in agents.values()) == 2
        return dict(
            case=outcome,
            result=note["Result"],
            stage=note["Stage"],
            sends=len(messages()),
            restart_duplicates=0,
            target=orca_ci.sha(feedback["session"]),
        )
    pending = poll("ci_checks_unresolved", case="pending")
    assert not pending.get("Gate3") and not messages()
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
        (home / "archived").unlink()
        (home / "reuse").touch()
        poll("inspection_required")
        poll("inspection_required")
        agents = json.loads((home / "agents").read_text())
        assert len(agents) == 2 and list(agents.values())[1]["entries"] == []
        (error,) = messages()
        assert "Execution error" in error["message"]
        assert not (home / "history-read").exists() and not (home / "requests").exists()
        return dict(
            same_session="rejected before send",
            verify_transitions=0,
            implementation_history_reads=0,
        )

    if resources:
        import fcntl

        with (worker_home / ".unic-pool" / "host.lock").open("a") as lock:
            fcntl.flock(lock, fcntl.LOCK_EX)
            row = poll("capability_unavailable")
            (error,) = row["Gate3"]
            assert error["Stage"] == "pending"
            assert error["Cause"] == "verification resources unavailable"
            assert not (home / "review-launched").exists() and not messages()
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
    if not resources:
        copy = (home / "agents").read_text()
        next(a["tree"] for a in reviewers.values() if a["review"])[
            "parentWorktreeId"
        ] = "workspace::other"
        (home / "agents").write_text(json.dumps(reviewers))
        row = poll("verifying")
        assert row["Gate3"][0]["Result"] == "error" and not (home / "requests").exists()
        (home / "agents").write_text(copy)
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
    row = poll("in-review")
    assert row["Gate3"][-1]["Stage"] == "pending" and not messages()
    (home / "archived").unlink()
    env["REVIEW_LABEL"] = "1"
    row = poll("gate4_pending")
    assert row["Gate3"][-1]["Stage"] == "accepted"
    assert row["UserTurnID"] == assigned["UserTurnID"]
    assert row["Gate3"][-1]["RequestID"] == messages()[-1]["request"]
    assert row["Gate3"][-1]["Result"] == "passed"
    sent = messages()
    poll("gate4_pending")
    assert sent == messages()
    agents = json.loads((home / "agents").read_text())
    assert len(agents) == 2 and not (home / "history-read").exists()
    impl, verifier = agents
    assert impl == assigned["SessionID"] and agents[verifier]["review"]
    expected = "identity:" + agents[impl]["tree"]["identity"]["key"]
    sends = len(deliveries.read_text().splitlines()) if deliveries.exists() else 0
    assert [d["Result"] for d in row["Gate3"]] == ["error", "passed"]
    assert agents[verifier]["parent"] == expected and sends == 2, dict(
        review_parent=agents[verifier]["parent"], expected=expected, result_sends=sends
    )
    feedback = json.loads(deliveries.read_text().splitlines()[-1])
    assert feedback["session"] == impl
    for item in ("passed", "git diff", "no findings", "Gate 4", env["HEAD_SHA"]):
        assert item in feedback["message"], item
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
        implementation_listed_during_review=False,
        worktree_parent=orca_ci.sha(expected),
        result_sends=sends,
        delivery=row["Gate3"][-1]["Stage"],
        implementation_history_reads=0,
        restart="reused review",
        resources=resources,
        resource_lock="busy then released" if resources else "not applicable",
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
        + ([] if resources else ["changed review parent", "CI changed after review"]),
    )


def single_issue(home, work, env, state, cli, config):
    """Exercise gates with the same two Orca roles and a failed first attempt."""
    (home / "standalone").touch()
    (home / "archived").unlink()
    del config["Operator"]
    profile = home / "issue.json.config"
    profile.write_text(json.dumps(config))
    report = home / "report.json"

    def poll(phase, *, delayed=False):
        report.unlink(missing_ok=True)
        with subprocess.Popen(
            [
                daemon,
                "-state",
                home / "gates.sqlite",
                "-config",
                profile,
                "-report",
                report,
                "-budget",
                "60s",
                "-poll",
                "1s" if delayed else "60s",
                "gates",
            ],
            cwd=work,
            env=env,
        ) as proc:
            try:
                while not report.exists() and proc.poll() is None:
                    time.sleep(0.05)
                row = json.loads(report.read_text())
                assert row["Phase"] == phase, row
                if delayed:
                    assert row["Gate3"][-1]["Stage"] == "pending"
                    (home / "archived").unlink()
                if phase == "in-review":
                    assert proc.wait(timeout=10) == 0
                    row = json.loads(report.read_text())
                    assert row["Gate3"][-1]["Stage"] == "accepted", {
                        "exit": proc.returncode,
                        "stage": row["Gate3"][-1]["Stage"],
                    }
                return row
            finally:
                if proc.poll() is None:
                    proc.terminate()

    # Replay through claim, let gates start the implementer, then present the
    # fixture's App-confirmed check as the result of that assignment.
    branch = home / "branch.json"
    original, previous = branch.read_text(), state.read_text()
    blob = json.loads(original)
    doc = json.loads(base64.b64decode(blob["content"]))
    assert doc["events"].pop()["action"] == "check"
    doc["revision"] = 4
    blob["content"] = base64.b64encode(json.dumps(doc).encode()).decode()
    branch.write_text(json.dumps(blob))
    state.write_text(previous.replace("status:verifying", "status:in-progress"))
    poll("implementing")
    branch.write_text(original)
    state.write_text(previous)
    row = poll("repair")
    assert row["Gate3"][0]["Stage"] == "accepted"
    poll("implementing")
    replace_candidate(work, env, cli)
    (home / "outcome").write_text("passed")
    (home / "archived").touch()
    row = poll("in-review", delayed=True)
    assert [d["Result"] for d in row["Gate3"]] == ["failed", "passed"]
    assert poll("in-review")["Gate3"] == row["Gate3"]
    trees = json.loads((home / "agents").read_text())
    (impl,) = [name for name, info in trees.items() if not info["review"]]
    assert len(trees) == 3 and all(d["SessionID"] == impl for d in row["Gate3"])
    assert len((home / "deliveries").read_text().splitlines()) == 2
    return dict(
        case="gates",
        implementers=1,
        reviewers=2,
        sends=2,
        restart_duplicates=0,
        delivered_before_exit=True,
    )


def replace_candidate(work, env, cli):
    with (work / "fix.go").open("a") as f:
        f.write("// Include the last row.\n")
    subprocess.run(["git", "commit", "-qam", "fix export"], cwd=work, check=True)
    env["HEAD_SHA"] = subprocess.check_output(
        ["git", "rev-parse", "HEAD"], cwd=work, text=True
    ).strip()
    receipt = work / "receipt"
    data = json.loads(receipt.read_text())
    data.update(gate=2, head=env["HEAD_SHA"], checks="CSV round-trip passed")
    receipt.write_text(json.dumps(data))
    evidence = cli("receipts", "1", "receipt")[0]
    env["REQUEST"] = json.dumps(
        dict(
            v=1,
            id="replacement",
            action="check",
            revision=6,
            data=dict(
                pr=2,
                generation=1,
                head=env["HEAD_SHA"],
                base=env["BASE"],
                outcome="app",
                evidence=evidence,
            ),
        )
    )
    cli("action", "transition")


if __name__ == "__main__":
    if Path(__file__).name == "orca":
        print(json.dumps(dict(ok=True, result=orca(sys.argv[1:]))))
    else:
        import orca_ci
        import delivery

        if not __debug__:
            raise RuntimeError("Assertions required")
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
                for case in [
                    dict(resources=True),
                    dict(single=True, outcome="failed"),
                    dict(fault="crash-app"),
                    dict(fault="closed"),
                    dict(fault="no-main"),
                    dict(fault="cannot-start"),
                    dict(fault="lose-app"),
                    dict(fault="lose-send"),
                    dict(fault="drop-send"),
                    dict(outcome="failed"),
                    dict(outcome="blocked"),
                    dict(outcome="error"),
                    dict(outcome="wrong-parent"),
                    {},
                    dict(reuse=True),
                ]:
                    result["scenarios"].append(
                        delivery.exercise(
                            binary,
                            partial(
                                orca_ci.exercise,
                                independent=True,
                                profile_match=case.get("resources", False),
                                review=partial(scenario, **case),
                            ),
                        )
                    )
                result["passed"] = True
        finally:
            (out / "receipt.json").write_text(json.dumps(result, indent=2))
