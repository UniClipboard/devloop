#!/usr/bin/env python3
"""Offline dispatch handoff, segmented review and human Gate 4."""

import json
import base64
from pathlib import Path
import re
import shutil
import sqlite3
import subprocess
import sys
import tempfile
import time
from functools import partial

root = Path(__file__).resolve().parent


def verifier(a):
    db = root / "agents"
    agents = json.loads(db.read_text()) if db.exists() else {}
    cmd = a[:2]
    if cmd == ["worktree", "list"]:
        trees = [
            dict(
                repoId="review",
                hostId="local",
                projectId="github:example/project",
                path="main",
                id="review::main",
                isMainWorktree=True,
            )
        ]
        return dict(
            truncated=False,
            totalCount=1 + len(agents),
            worktrees=trees + [v["tree"] for v in agents.values()],
        )
    if cmd == ["worktree", "create"]:
        name = a[a.index("--name") + 1]
        head = a[a.index("--base-branch") + 1]
        path = root / name
        subprocess.run(
            ["git", "worktree", "add", "--detach", "-q", path, head], check=True
        )
        tree = dict(
            id="review::" + name,
            repoId="review",
            hostId="local",
            projectId="github:example/project",
            path=str(path),
            head=head,
            identity=dict(key="wt2:local:" + name),
        )
        agents[name] = dict(tree=tree, entries=[])
        db.write_text(json.dumps(agents))
        return dict(worktree=tree, lineage=None, workspaceLineage=None)
    if cmd == ["worktree", "set"]:
        return {}
    name = (a[a.index("--worktree") + 1] if "--worktree" in a else a[2]).split(":")[-1]
    v = agents[name]
    tree = v["tree"]["id"]
    if cmd == ["agent", "list"]:
        return dict(
            truncated=False,
            agents=[
                dict(
                    orcaSessionId=name,
                    agent="reader",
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
        return dict(worktreeId=tree, outcome=dict(kind="structured", sessionId=name))
    if cmd == ["agent", "read"]:
        return dict(
            orcaSessionId=name,
            agent="reader",
            kind="chat",
            source="chat",
            limited=False,
            state="done" if v["entries"] else "",
            entries=v["entries"],
        )
    rid = "request:" + name
    if cmd == ["agent", "wait"]:
        return dict(
            requestId=rid,
            orcaSessionId=name,
            status="done",
            turn="own",
            outcome="success",
        )
    assert cmd == ["agent", "send"] and not v["entries"]
    msg = a[3]
    base, head = re.search(r"base (\w+) head (\w+)", msg).groups()
    assert "Gate 4 human" in msg
    reply = dict(
        base=base,
        head=head,
        result="passed",
        checks="range read",
        findings="no findings",
    )
    v["entries"] = [
        dict(role="user", kind="message", text=msg),
        dict(role="assistant", kind="message", text=json.dumps(reply)),
    ]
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


def scenario(home, work, env, state, cli):
    import orca_ci

    sha = orca_ci.sha
    token = home / "check-app"
    token.write_text("service")
    (home / "case").write_text("green")
    env.update(DEVLOOP_CHECK_APP_ID="77", DEVLOOP_CHECK_TOKEN_FILE=str(token))
    shutil.copyfile(__file__, home / "reader")
    (home / "reader").chmod(0o700)
    (work / "resources.toml").write_text(
        '[nodes.here]\ntransport="local"\nmax_load=9999\n'
    )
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
        CLI=[str(home / "fake-orca")],
        Verifier="reader",
        OrcaVerifier=dict(
            Workspace="review",
            CLI=str(home / "reader"),
            Commands=dict(review=["/usr/bin/grep", "-q", "example", "fix.go"]),
        ),
    )
    (work / "profile").write_text(json.dumps(config))
    # Exercise pending intake with a fresh, unclaimed issue.
    history = state.read_text()
    branch = home / "branch.json"
    branch.rename(home / "saved")
    state.write_text(
        json.dumps(dict(json.loads(history), labels=[dict(name="devloop")], history=[]))
    )
    assert cli("scan", "--intake", "1")[0]["requires_verifier"]
    for reason, profile in [
        (
            "verifier_unavailable",
            {k: v for k, v in config.items() if k not in ("Verifier", "OrcaVerifier")},
        ),
        ("reporting_authority_unavailable", config),
    ]:
        (work / "profile").write_text(json.dumps(profile))
        with sqlite3.connect(work / reason) as db:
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
                            Delivery="fixture",
                        )
                    ),
                ),
            )
        report = work / (reason + "-1.json")
        with subprocess.Popen(
            [
                daemon,
                "-state",
                reason,
                "-config",
                "profile",
                "-report",
                reason + ".json",
                "-budget",
                "20s",
                "-poll",
                "10s",
                "dispatch",
            ],
            cwd=work,
            env=dict(env, DEVLOOP_CHECK_TOKEN_FILE=str(home / "missing")),
        ) as proc:
            try:
                for _ in range(150):
                    if (
                        report.exists() and json.loads(report.read_text())["Reason"]
                    ) or proc.poll() is not None:
                        break
                    time.sleep(0.1)
                assert (
                    report.exists()
                    and json.loads(report.read_text())["Reason"] == reason
                ), report.read_text() if report.exists() else proc.poll()
                assert not branch.exists() and not (home / "agents").exists()
            finally:
                if proc.poll() is None:
                    proc.terminate()
    (home / "saved").rename(branch)
    state.write_text(history)
    chat = json.loads((home / "chat").read_text())
    binding = [
        "9:1:intake",
        chat["tree"],
        chat["identity"],
        chat["session"],
        sha("implement"),
    ]
    receipt = dict(
        Mode="dispatch",
        Key=binding[0],
        Phase="bound",
        SessionID=binding[3],
        UserTurnID="first",
        WorktreeID=binding[1],
        WorktreeIdentity=binding[2],
        StartBinding=sha(json.dumps(binding, separators=(",", ":"))),
        PromptDigest=binding[4],
        Reply=True,
        Delivery="fixture",
    )
    with sqlite3.connect(work / "db") as db:
        db.execute(
            "create table intake(issue integer primary key,phase text,receipt text)"
        )
        db.execute("insert into intake values(1,'bound',?)", (json.dumps(receipt),))
    report = work / "report-1.json"
    with subprocess.Popen(
        [
            daemon,
            "-state",
            "db",
            "-config",
            "profile",
            "-report",
            "report.json",
            "-budget",
            "80s",
            "-poll",
            "60s",
            "dispatch",
        ],
        cwd=work,
        env=env,
    ) as proc:
        try:
            for _ in range(700):
                if (
                    proc.poll() is not None
                    or report.exists()
                    and json.loads(report.read_text())["Reason"]
                ):
                    break
                time.sleep(0.1)
            assert (
                report.exists()
                and json.loads(report.read_text())["Reason"] == "in-review"
            ), report.read_text() if report.exists() else proc.poll()
        finally:
            if proc.poll() is None:
                proc.terminate()
    agents = json.loads((home / "agents").read_text())
    ranges = []
    diff = subprocess.check_output(
        ["git", "diff", env["BASE"], env["HEAD_SHA"]], cwd=work
    )
    offset = 0
    for v in agents.values():
        text = v["entries"][0]["text"]
        start, end, total, digest = re.search(
            r"bytes \[(\d+),(\d+)\)/(\d+) sha256=(\w+)", text
        ).groups()
        assert int(start) == offset and int(total) == len(diff)
        chunk = diff[offset : int(end)].decode()
        assert sha(chunk) == digest and chunk in text
        offset = int(end)
        ranges.append([int(start), offset, digest])
    assert offset == len(diff) > 48000 and len(agents) > 1
    review = cli("gate4", "1")
    assert review["Status"] == "pending" and review["Checks"]=="PASS" and review["Token"], review
    doc = json.loads(base64.b64decode(json.loads(branch.read_text())["content"]))
    assert doc["revision"] == 6 and doc["events"][-1]["action"] == "verify"
    assert doc["events"][-1]["data"]["session_proof"]["check_run"] == 321
    assert len((home / "requests").read_text().splitlines()) == 1
    # A fresh reader must reject a truncated tail even if all comments survive.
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
        ranges=ranges,
        gate4=review["Status"],
        gate3="passed",
        revision=6,
        verify_transitions=1,
        preflight_blockers=["verifier_unavailable", "reporting_authority_unavailable"],
        truncated_history="rejected",
        live=False,
    )


if __name__ == "__main__":
    if Path(__file__).name == "reader":
        print(json.dumps(dict(ok=True, result=verifier(sys.argv[1:]))))
    else:
        import orca_ci
        import delivery

        out = Path("artifacts/e2e") / f"independent-{time.time_ns()}"
        out.mkdir(parents=True)
        print(out, flush=True)
        with tempfile.TemporaryDirectory() as tmp:
            binary = Path(tmp) / "devloop"
            daemon = Path(tmp) / "devloopd"
            subprocess.run(["go", "build", "-o", binary, "./cmd/devloop"], check=True)
            orca_ci.build_daemon(tmp, daemon)
            result = delivery.exercise(
                binary, partial(orca_ci.exercise, independent=True, review=scenario)
            )
            (out / "receipt.json").write_text(json.dumps(result, indent=2))
