"""Run the service, CLI, Git evidence branch and App against isolated transports."""

import hashlib
import json
import os
from pathlib import Path
import re
import sqlite3
import subprocess
import sys
import tempfile
import time

import delivery


def fake(args):
    assert not any(k.startswith("DEVLOOP_") for k in os.environ)
    assert "GH_TOKEN" not in os.environ and "REPO_BOT_TOKEN" not in os.environ
    op = args[1]
    if op == "create":
        assert (
            "--parent" not in args
            and args[args.index("--repo") + 1] == os.environ["GITHUB_REPOSITORY"]
        )
        title = json.loads((Path.cwd().parent / "issue.json").read_text())["title"]
        assert args[args.index("--title") + 1] == f"#1 [{title}]"
        agent = args[args.index("--agent-config") + 1]
        if agent == "readonly":
            assert args[args.index("--mcp-server-ids") + 1] == "[]"
        sid = agent + str(len(list(Path.cwd().glob("*.prompt"))))
        Path(sid + ".prompt").write_text(args[args.index("--prompt") + 1])
    else:
        sid = args[2]
        agent = "readonly" if sid.startswith("readonly") else "agent"
    if op == "chat":
        assert agent == "agent"
        Path("resumed").write_text(args[args.index("--prompt") + 1])
    turn = "turn-" + sid
    if sid == "agent0" and Path("resumed").exists():
        turn = "resumed-" + sid
    response = dict(
        ok=True,
        sessionId=sid,
        userTurnId=turn,
        agentConfigId=agent,
        workspaceId="workspace",
        machineId="machine",
    )
    if op == "status":
        response.update(
            workspace=dict(id="workspace"),
            agent=dict(agentConfigId=agent),
            latestUserMsgId=turn,
            lastHandledUserMsgId=turn,
        )
    if op == "history":
        assert agent == "readonly", "the daemon must not read implementation history"
        assert args[args.index("--limit") + 1] == "1"
        response.update(
            total=120,
            hasMore=True,
            entries=[
                dict(
                    role="assistant",
                    text=Path(agent + ".reply").read_text(),
                    completedAt=time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime()),
                )
            ],
        )
    print(json.dumps(response))


def post_merge(home, work, env, state, cli, prior, receipt):
    # Reuse the confirmed in-review history. Never invoke the merge executor.
    (home / "merge-called").unlink(missing_ok=True)
    data = dict(
        post_merge=True,
        commit="d" * 40,
        human_approval=env["HEAD_SHA"],
        generation=2,
        evidence=receipt,
    )
    req = dict(v=1, id="late-approval", action="approve", revision=15, data=data)
    env["GITHUB_ACTOR"] = "admin"
    state.write_text(prior)
    cases = []

    def reject(case, reason, **changes):
        before = state.read_text()
        env["REQUEST"] = json.dumps(dict(req, data=dict(data, **changes)))
        result = cli("action", "transition", ok=False)
        assert reason in result["error"], (case, result)
        assert state.read_text() == before
        cases.append(case)

    reject("malformed-flag", "invalid post_merge", post_merge="true")
    reject("unmerged", "unconfirmed merge")
    (home / "merged").touch()
    reject("ordinary-approval-on-merged", "closed PR", post_merge=False)
    reject("missing-confirmation", "administrator", human_approval=None)
    reject("wrong-head", "administrator", human_approval="a" * 40)
    reject(
        "wrong-evidence-base",
        "wrong approval base",
        evidence=dict(receipt, base="b" * 40),
    )
    reject(
        "wrong-evidence-head", "stale evidence", evidence=dict(receipt, head="b" * 40)
    )
    reject("wrong-commit", "unconfirmed merge", commit="a" * 40)
    reject("stale-generation", "stale generation", generation=1)
    reject("bad-receipt", "receipt mismatch", evidence=dict(receipt, sha256="a" * 64))
    env["GITHUB_ACTOR"] = "worker"
    reject("non-admin", "administrator")
    env.update(GITHUB_ACTOR="admin", TEST_CHECK="FAILURE")
    reject("failed-check", "checks unresolved")
    del env["TEST_CHECK"]
    env["TEST_REQUIRED"] = "absent"
    reject("missing-check", "required checks missing")
    del env["TEST_REQUIRED"]
    held = json.loads(prior)
    held["labels"].append(dict(name="status:blocked"))
    state.write_text(json.dumps(held))
    reject("hold", "explicit hold")

    path = work / "late.json"
    path.write_text(json.dumps(req))
    for closed in (False, True):
        state.write_text(
            json.dumps(dict(json.loads(prior), state="closed" if closed else "open"))
        )
        if closed:
            # Simulate failure between the two confirmed App events.
            stop = home / "interrupt-merge"
            stop.touch()
            env["REQUEST"] = json.dumps(req)
            assert (
                "GitHub request failed"
                in cli("action", "transition", ok=False)["error"]
            )
            assert cli("status", "1")["state"]["phase"] == "verified"
            stop.unlink()
        for _ in range(2):
            result = cli("request", "1", str(path), "--wait")
            assert result["status"] == "confirmed" and result["phase"] == "merged"
            issue = json.loads(state.read_text())
            assert issue["state"] == "closed" and len(issue["history"]) == 17
            events = [
                json.loads(row["body"].split("<!-- unic-devloop: ")[1][:-4])
                for row in issue["history"][-2:]
            ]
            assert [e["action"] for e in events] == ["approve", "merge"]
            assert all(
                e["actor"] == "admin" and e["data"]["human_approval"] == env["HEAD_SHA"]
                for e in events
            )
            assert (
                events[0]["data"]["evidence"] == receipt
                and events[1]["data"]["commit"] == data["commit"]
            )
            assert not (home / "merge-called").exists()
    return dict(
        rejections=cases,
        confirmed=["open-issue", "closed-issue", "interrupted", "duplicate"],
        merge_calls=0,
    )


def simple_start(home, work, env, state, git, cli):
    from statelog import make_policy

    initial = state.read_bytes()
    log = home / "dispatches"
    args = ["begin", "1", "--plan", "Check the documented outcome", "--paths"]
    for path in (".github/devloop.yml", "go.mod", "../wrong"):
        cli(*args, path, ok=False)
    state.write_text(json.dumps(dict(json.loads(initial), body="<!-- devloop-dependencies: [2] -->")))
    cli(*args, "fix.go", ok=False)
    assert not log.exists()
    state.write_bytes(initial)
    first = cli(*args, "fix.go")
    assert first["level"] == "L1" and first["owner"] == "worker", first
    assert first["generation"] == 1 and first["revision"] == 3
    assert cli(*args, "fix.go")["status"] == "confirmed"
    cli(*args, "different.go", ok=False)
    assert log.read_text().splitlines() == ["batch"]

    # Same user command on a repository that prohibits batching at L2.
    state.write_bytes(initial)
    policy = make_policy("comment_log", "silent").replace(
        "  L3:", "  L2:\n    policy:\n      gates:\n        gate3: {mode: ci_only}\n  L3:"
    )
    (home / "policy").write_text(policy)
    env["DEVLOOP_POLICY_FILE"] = str(home / "policy")
    begin = ["begin", "1", "--level", "L2", *args[2:], "docs/overview.md"]
    env["LOSE_READY_DETAILS"] = "1"
    assert "pending request" in cli(*begin, ok=False)["error"]
    assert log.read_text().splitlines() == ["batch", "create", "ready"]
    del env["LOSE_READY_DETAILS"]
    lease = cli(*begin)
    assert lease["level"] == "L2" and lease["revision"] == 3, lease
    assert log.read_text().splitlines() == ["batch", "create", "ready", "claim"]
    view = cli("gate-status", "1")
    assert view["started"] and view["state"]["plan"] == args[3], view

    # Managed Lody dispatch should resume the original agent on the same
    # worktree once. No duplicate create or chat after a daemon restart.
    config = dict(Name="example/project", Repository=9, Issue=1, Operator=1,
                  Label="devloop", Workspace="workspace", Machine="machine",
                  Agent="agent", Verifier="readonly", CLI=[sys.executable, str(Path(__file__).resolve())])
    (work / "profile").write_text(json.dumps(config))
    intake = dict(Mode="dispatch", Phase="bound", SessionID="agent0",
                  UserTurnID="turn-agent0", Delivery="synthetic", Key="9:1:intake")
    db = sqlite3.connect(work / "db")
    try:
        db.execute("create table intake(issue integer primary key,phase text,receipt text)")
        db.execute("insert into intake values(1,'bound',?)", (json.dumps(intake),))
        db.commit()
        for expected in ("repair_required", "implementing", "implementing"):
            parked = intake if expected == "implementing" else dict(intake, UserTurnID="stale-turn")
            db.execute("update intake set phase='bound',receipt=?", (json.dumps(parked),))
            db.commit()
            with subprocess.Popen([binary, "-config", "profile", "-state", "db",
                                  "-budget", "40s", "-poll", "40s", "-report", "report.json",
                                  "dispatch"], cwd=work, env=env) as process:
                try:
                    deadline = time.monotonic() + 30
                    while time.monotonic() < deadline and process.poll() is None:
                        row = json.loads(db.execute("select receipt from intake").fetchone()[0])
                        if row.get("Reason") == expected:
                            break
                        time.sleep(0.05)
                    else:
                        raise AssertionError("managed implementation did not resume")
                finally:
                    if process.poll() is None:
                        process.terminate()
            if expected == "repair_required":
                assert not (work / "resumed").exists()
                assert not db.execute("select job from gate_sessions").fetchall()
        assert db.execute("select session,turn from gate_sessions").fetchall() == [("agent0", "resumed-agent0")]
        assert not list(work.glob("*.prompt"))
        assert "revision 3" in (work / "resumed").read_text()
    finally:
        db.close()


def scenario(home, work, env, state, git, cli):
    for name in list(env):
        if (
            name.startswith("LODY_")
            or name.startswith("DEVLOOP_")
            and name not in ("DEVLOOP_BOT_ID", "DEVLOOP_APP_ID", "DEVLOOP_BOT_LOGIN")
        ):
            del env[name]
    config = dict(
        Name="example/project",
        Repository=9,
        Issue=1,
        Label="devloop",
        Workspace="workspace",
        Machine="machine",
        Agent="agent",
        Verifier="readonly",
        CLI=[sys.executable, str(Path(__file__).resolve())],
    )
    (work / "profile").write_text(json.dumps(config))

    def send(action, revision, **data):
        req = dict(v=1, id=str(revision), revision=revision, action=action, data=data)
        env.update(ISSUE="1", REQUEST=json.dumps(req))
        cli("action", "transition")

    def daemon(expected, code=3, db="gate.sqlite"):
        report = work / "report.json"
        report.unlink(missing_ok=True)
        p = subprocess.Popen(
            [
                binary,
                "-config",
                "profile",
                "-state",
                db,
                "-budget",
                "60s",
                "-poll",
                "60s",
                "-report",
                "report.json",
                "gates",
            ],
            cwd=work,
            env=env,
            stderr=subprocess.PIPE,
            text=True,
        )
        try:
            if code == 4:
                # Restart at the durable report, independently of machine speed.
                deadline = time.monotonic() + 40
                while (
                    not report.exists()
                    and p.poll() is None
                    and time.monotonic() < deadline
                ):
                    time.sleep(0.05)
                assert report.exists() and json.loads(report.read_text())["Phase"] == expected
                assert p.poll() is None
                p.terminate()
            _, error = p.communicate(timeout=40)
            terminated = 1 if os.name == "nt" else -15
            assert p.returncode == (terminated if code == 4 else code), (
                p.returncode,
                error,
                report.read_text() if report.exists() else "",
            )
        finally:
            if p.poll() is None:
                p.kill()
                p.wait()
        actual = json.loads((work / "report.json").read_text())["Phase"]
        assert actual == expected, (expected, actual, p.stderr)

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

    send("create", 0, required=["app"], channels=[], level="L2", independent=True)
    send("plan", 1)
    send("ready", 2, plan="Check scoped behavior", evidence=evidence(1))
    send("claim", 3)
    # A valid claim may outlive local availability of a required capability.
    claimed = state.read_text()
    unavailable = json.loads(claimed)
    marker = "<!-- unic-devloop: "
    for index in (0, 3):
        row = unavailable["history"][index]
        event = json.loads(row["body"].split(marker)[1][:-4])
        event["data"]["capabilities"] = [
            "linux" if sys.platform == "darwin" else "darwin"
        ]
        row["body"] = marker + json.dumps(event) + " -->"
    state.write_text(json.dumps(unavailable))
    daemon("capability_unavailable")
    assert not list(work.glob("*.prompt"))
    state.write_text(claimed)
    template = home / "implementer.md"
    template.write_bytes(b"bad\x00prompt")
    daemon("inspection_required")
    assert not list(work.glob("*.prompt"))
    template.write_text("Build {{repo}}#{{issue}}.")
    daemon("implementing", 4)
    initial = (work / "agent0.prompt").read_text()
    assert initial == "Build example/project#1."
    template.write_text("Repair {{issue}}.")
    (home / "verifier.md").write_bytes(b"Review {{issue}}.\n{{default}}")
    daemon("implementing", 4)
    assert len(list(work.glob("*.prompt"))) == 1
    git("commit", "--allow-empty", "-qm", "candidate")
    env["HEAD_SHA"] = git("rev-parse", "HEAD")
    obs = evidence(2)
    send(
        "check",
        4,
        pr=2,
        head=env["HEAD_SHA"],
        base=env["BASE"],
        generation=1,
        outcome="app",
        evidence=obs,
    )
    before = state.read_text()
    daemon("repair_required", db="old.sqlite")

    def verdict(result):
        (work / "readonly.reply").write_text(
            json.dumps(
                dict(
                    result=result,
                    head=env["HEAD_SHA"],
                    base=env["BASE"],
                    environment="fixture",
                    execution="cli",
                    harness="git",
                    checks="git diff --check passed",
                    findings="sample outcome",
                )
            )
        )

    verdict("passed")
    daemon("in-review", 0)
    daemon("in-review", 0)
    assert len(list(work.glob("*.prompt"))) == 2
    review = (work / "readonly1.prompt").read_text()
    assert (
        review.startswith("Review 1.\nIndependently verify ")
        and "Repair 1." not in review
    )
    (home / "verifier.md").unlink()
    accepted = json.loads(state.read_text())["history"][-1]["body"]
    original = json.loads(accepted.split("<!-- unic-devloop: ")[1][:-4])
    request = {k: original[k] for k in ("v", "id", "revision", "action", "data")}
    assert original["actor"] == "worker" and original["action"] == "verify"
    env.update(
        GITHUB_ACTOR="admin",
        REQUEST=json.dumps(
            dict(
                v=1,
                id="reject-l2",
                action="approve",
                revision=6,
                data=dict(
                    generation=1,
                    post_merge=True,
                    commit="d" * 40,
                    human_approval=env["HEAD_SHA"],
                    evidence=evidence(4),
                ),
            )
        ),
    )
    assert "manual-merge level" in cli("action", "transition", ok=False)["error"]
    env["GITHUB_ACTOR"] = "worker"
    send("approve", 6, generation=1, evidence=evidence(4))
    cli("action", "integrate")
    assert (home / "merged").exists()
    (home / "merged").unlink()
    state.write_text(before)
    env["REQUEST"] = json.dumps(request)
    # Explicit Check Runs still require the configured producer.
    service = home / "check-app"
    service.write_text("service")
    env.update(DEVLOOP_CHECK_APP_ID="77", DEVLOOP_CHECK_TOKEN_FILE=str(service))
    assert "proof" in cli("action", "transition", ok=False)["error"]
    assert state.read_text() == before
    daemon("in-review", 0)
    daemon("in-review", 0)
    event = json.loads(json.loads(state.read_text())["history"][-1]["body"].split(marker)[1][:-4])
    assert event["data"]["session_proof"]["check_run"] == 321
    assert "signature" not in event["data"]["session_proof"]
    native = {k: event[k] for k in request}
    state.write_text(before)
    env["REQUEST"] = json.dumps(native)
    run_path = home / "run.json"
    run = json.loads(run_path.read_text())
    for change in (dict(app=dict(id=6)), dict(head_sha="0"*40), dict(external_id="x"), dict(status="queued")):
        run_path.write_text(json.dumps(dict(run, **change)))
        assert "proof" in cli("action", "transition", ok=False)["error"]
        assert state.read_text() == before
    run_path.write_text(json.dumps(run))
    cli("action", "transition")
    cli("action", "transition")
    assert len(json.loads(state.read_text())["history"]) == 6
    state.write_text(before)
    env.pop("DEVLOOP_CHECK_APP_ID")
    env.pop("DEVLOOP_CHECK_TOKEN_FILE")
    service.unlink()
    # Another repository writer cannot submit a report as the lease owner.
    env.update(GITHUB_ACTOR="admin", REQUEST=json.dumps(request))
    assert "owner" in cli("action", "transition", ok=False)["error"]
    env["GITHUB_ACTOR"] = "worker"
    assert state.read_text() == before
    for change in ("missing", "tamper", "same", "scope", "mixed", "legacy"):
        req = json.loads(json.dumps(request))
        proof = req["data"]["session_proof"]
        if change == "missing":
            del req["data"]["session_proof"]
        elif change == "tamper":
            proof["turn"] = "0" * 64
        elif change == "same":
            proof["verifier"] = proof["implementer"]
        elif change == "scope":
            proof["scope"] = "0" * 64
        elif change == "mixed":
            proof["check_run"] = 321
        else:
            del proof["scope"]
            proof["signature"] = "0" * 128
        env["REQUEST"] = json.dumps(req)
        result = cli("action", "transition", ok=False)
        assert "independent" in result["error"] or "proof" in result["error"], result
        assert state.read_text() == before
    # A changed PR cannot consume the previous verdict.
    env["HEAD_SHA"] = "a" * 40
    daemon("repair_required")
    env["REQUEST"] = json.dumps(request)
    assert "changed PR" in cli("action", "transition", ok=False)["error"]
    env["HEAD_SHA"] = git("rev-parse", "HEAD")
    verdict("blocked")
    daemon("blocked")
    daemon("blocked")
    assert cli("status", "1")["state"]["phase"] == "verifying"
    request["id"] = "stale-scope"
    request["revision"] = 6
    env["REQUEST"] = json.dumps(request)
    assert "proof" in cli("action", "transition", ok=False)["error"]
    env["DEVLOOP_RETRY_REVISION"] = "1:6"
    verdict("failed")
    daemon("repair", 4)
    snapshot = cli("status", "1")["state"]
    assert (
        snapshot["phase"] == "in-progress"
        and snapshot["first_failure"]["3"]["result"] == "failed"
    )
    assert (
        snapshot["observations"]["1"]["result"] == "passed"
        and snapshot["observations"]["2"]["result"] == "stale"
    )
    daemon("implementing", 4)
    assert (work / "resumed").read_text() == "Repair 1."
    git("commit", "--allow-empty", "-qm", "repair")
    env["HEAD_SHA"] = git("rev-parse", "HEAD")
    obs = evidence(2)
    send(
        "check",
        7,
        pr=2,
        head=env["HEAD_SHA"],
        base=env["BASE"],
        generation=1,
        outcome="app",
        evidence=obs,
    )
    verdict("passed")
    count = len(list(work.glob("readonly*.prompt")))
    daemon("in-review", 0)
    assert len(list(work.glob("readonly*.prompt"))) == count + 1

    # A new generation needs its own assignment. A historical reply cannot adopt it.
    old = json.loads(before)
    marker = "<!-- unic-devloop: "
    events = [json.loads(row["body"].split(marker)[1][:-4]) for row in old["history"]]
    events[0]["data"]["level"] = "L3"
    claim = events[3]
    check = events.pop()
    events.append(dict(claim, action="warn", data=dict(generation=1)))
    events.append(dict(claim, action="takeover", data=dict(generation=1)))
    for _ in range(7):
        events.append(dict(claim, action="renew", data=dict(generation=2)))
    check["data"]["generation"] = 2
    events.append(check)
    template = old["history"][0]
    old["history"] = []
    for i, event in enumerate(events):
        event.update(
            id="historical-" + str(i), revision=i, at=f"2025-12-17T{i:02}:00:00Z"
        )
        old["history"].append(dict(template, body=marker + json.dumps(event) + " -->"))
    state.write_text(json.dumps(old))
    env["HEAD_SHA"] = check["data"]["head"]
    verdict("passed")
    daemon("renew_lease", db="legacy.sqlite")
    for item in old["history"][-2:]:
        event = json.loads(item["body"].split(marker)[1][:-4])
        event["at"] = time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime())
        item["body"] = marker + json.dumps(event) + " -->"
    state.write_text(json.dumps(old))
    daemon("repair_required", db="legacy.sqlite")
    daemon("repair_required")
    state.write_text(json.dumps(dict(
        old, history=old["history"][:-1], labels=json.loads(claimed)["labels"]
    )))
    daemon("implementing", 4, db="legacy.sqlite")
    state.write_text(json.dumps(old))
    daemon("in-review", 0, db="legacy.sqlite")
    approved = cli("status", "1")["state"]
    assert approved["revision"] == 15 and approved["generation"] == 2
    assert (
        approved["observations"]["2"]["sha256"] == check["data"]["evidence"]["sha256"]
    )
    prior = state.read_text()
    receipt = evidence(4)
    # L3 has gate4.approve=human: non-admin worker without human_approval must be rejected.
    env["REQUEST"] = json.dumps(
        dict(v=1, id="reject-l3-worker", action="approve", revision=15, data=dict(generation=2, evidence=receipt))
    )
    assert "maintainer must confirm approved head" in cli("action", "transition", ok=False)["error"]
    # Admin with matching human_approval succeeds, and integrate stops for manual merge.
    env["GITHUB_ACTOR"] = "admin"
    send("approve", 15, generation=2, human_approval=env["HEAD_SHA"], evidence=receipt)
    assert cli("action", "integrate")["status"] == "manual integration required"
    assert not (home / "merged").exists()
    env["GITHUB_ACTOR"] = "worker"
    return dict(
        passed=True,
        post_merge=post_merge(home, work, env, state, cli, prior, receipt),
        scenarios=[
            "restart",
            "missing-source",
            "same-account",
            "native-check-run-producer-scope-restart-replay",
            "L2-integration",
            "L2-reject-post-merge",
            "missing-session-proof",
            "no-gate-keys",
            "wrong-actor",
            "mixed-or-legacy-proof",
            "check-run-required-when-configured",
            "stale-scope",
            "tamper",
            "same-session",
            "missing-assignment-after-takeover",
            "blocked",
            "repair",
            "changed-head",
            "repository-prompts",
            "resumed-implementation",
            "implementation-capability-unavailable",
            "implementation-and-verification-issue-titles",
            "fresh-verifier",
            "expired-L3-generation-2",
            "L3-manual-merge",
        ],
        live="not_run",
        daemon=hashlib.sha256(binary.read_bytes()).hexdigest(),
        cli=hashlib.sha256(binary.with_name("devloop").read_bytes()).hexdigest(),
    )


def check_action_metadata(root):
    # GitHub composite actions reject the `vars` and `secrets` contexts at load time.
    action = (root / "action.yml").read_text()
    assert "using: composite" in action
    for expr in re.findall(r"\$\{\{(.*?)\}\}", action, re.DOTALL):
        scrubbed = re.sub(r"'(?:''|[^'])*'", "", expr)
        assert not re.search(r"\b(vars|secrets)\s*(?:\.|\[|$)", scrubbed), (
            "unsupported composite action context",
            expr.strip(),
        )
    workflow = (root / "examples/workflows/devloop.yml").read_text()
    assert "DEVLOOP_GATE_" not in workflow


if __name__ == "__main__":
    if sys.argv[1:2] == ["session"]:
        fake(sys.argv[1:])
    else:
        assert __debug__
        root = Path(__file__).resolve().parents[1]
        check_action_metadata(root)
        out = root / "artifacts/e2e"
        out.mkdir(parents=True, exist_ok=True)
        run = Path(tempfile.mkdtemp(prefix="gates-", dir=out))
        binary = run / "devloopd"
        for name in ("devloop", "devloopd"):
            subprocess.run(
                ["go", "build", "-o", run / name, "./cmd/" + name], cwd=root, check=True
            )
        record = delivery.exercise(run / "devloop", scenario)
        delivery.exercise(run / "devloop", simple_start)
        record["scenarios"].append("automatic-start-and-single-session-restart")
        record["scenarios"].append("action-metadata")
        for level, filename in (("L0", "README.md"), ("L1", "fix.go")):
            delivery.exercise(run / "devloop", filename=filename)
            record["scenarios"].append(level + "-integration")
        record["scenarios"].append("dependency-intake-and-writer")
        (run / "receipt.json").write_text(json.dumps(record, indent=2) + "\n")
        print(run / "receipt.json")
