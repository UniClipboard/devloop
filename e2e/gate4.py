"""Replay signed Gate 4 decisions without network access."""

import json
from contextlib import closing
from datetime import datetime
from pathlib import Path
import sqlite3
import subprocess
import sys
import tempfile
import time

import delivery
import orca_ci

folder = Path("artifacts/e2e") / f"gate4-{time.time_ns()}"
folder.mkdir(parents=True)
trace = []
worker_platform = "darwin" if sys.platform == "win32" else "win32"


def restart(work, env, automatic=False):
    profile = dict(
        Backend="orca",
        Name="example/project",
        Repository=9,
        Operator=1,
        Issue=1,
        Label="devloop",
        Machine="local",
        Workspace="workspace",
        Agent="codex",
        Provides=[worker_platform],
        CLI=[str(work.parent / "fake-orca")],
    )
    (work / "profile").write_text(json.dumps(profile))
    name = "automatic.db" if automatic else "db"
    with closing(sqlite3.connect(work / name)) as db:
        observe_starts(work, env, name, db, automatic)


def observe_starts(work, env, name, db, automatic):
    db.execute("create table intake(issue integer primary key,phase text,receipt text)")
    initial = dict(
        Mode="dispatch",
        Key="9:1:intake",
        Phase="bound",
        SessionID="original",
        UserTurnID="first",
        WorktreeID="workspace::tree",
        WorktreeIdentity="wt2:local:fixture",
        PromptDigest=orca_ci.sha("implement"),
        Reply=True,
        Delivery="synthetic",
    )
    initial["StartBinding"] = orca_ci.sha(json.dumps(
        [initial[k] for k in ("Key", "WorktreeID", "WorktreeIdentity", "SessionID", "PromptDigest")],
        separators=(",", ":"),
    ))
    db.execute("insert into intake values(1,'bound',?)", (json.dumps(initial),))
    db.commit()
    stages = ("gate4_integrating", "gate4_merged") if automatic else ("gate4_pending",) * 2
    for i, expected in enumerate(stages):
        before = db.execute("select receipt from intake").fetchone()[0]
        settings = dict(env, REVIEW_LABEL="1")
        if expected == "gate4_integrating":
            del settings["REVIEW_LABEL"]
        if expected == "gate4_merged":
            settings["CLOSED_ISSUE"] = "1"
        with subprocess.Popen(
            [
                daemon,
                "-state",
                name,
                "-config",
                "profile",
                "-report",
                "report.json",
                "-budget",
                "50s",
                "-poll",
                "50s",
                "dispatch",
            ],
            cwd=work,
            env=settings,
        ) as process:
            try:
                deadline = time.monotonic() + 45
                while time.monotonic() < deadline and process.poll() is None:
                    row = db.execute("select receipt from intake").fetchone()[0]
                    if before != row:
                        current = json.loads(row)
                        if expected == "gate4_integrating" and current.get("Reason") in (None, "", "in-review"):
                            # The daemon must continue from CI to approval before its next poll.
                            time.sleep(0.1)
                            continue
                        assert current["Reason"] == expected, current
                        if expected == "gate4_integrating":
                            assert current["Gate2"]["SessionID"] == "original" and not current.get("Gate3")
                            trace.append(["CI-only to approval in one poll", current["Gate2"]["SHA256"]])
                        if automatic:
                            assert current["Phase"] == ("closed" if expected == "gate4_merged" else "waiting"), current
                            assert not current["Gate4"]["Token"]
                        else:
                            assert current["Gate4"]["Delivery"] == "sent"
                        trace.append(["startup", i, current["Gate4"]["Key"]])
                        break
                    time.sleep(0.1)
                else:
                    raise AssertionError("no fresh daemon observation")
            finally:
                process.terminate()
    assert trace[-1][-1] == trace[-2][-1]


def replay(home, work, env, state, cli):
    env["DEVLOOP_HOME"] = str(home / "private")
    policy = home / "policy"
    config = policy.read_text()

    def read(case="green"):
        env["CASE"] = case
        v = cli("gate4", "1", "notify", "9")
        trace.append([case, v["Status"], v["Blocker"], v["Delivery"]])
        return v

    v = read()
    assert v["Token"] and v["Delivery"] == "silent", v
    (folder / "pending.json").write_text(json.dumps(v))
    args = ["gate4", "1", "approve", v["Head"], v["Token"]]
    assert "administrator" in cli(*args, ok=False)["error"]
    for case in ["stale", "base", "pending"]:
        assert not read(case)["Token"]
    media = env.pop("TEST_PR_BODY")
    assert not read()["Token"]
    env["TEST_PR_BODY"] = media
    policy.write_text(config.split("pr_guards:")[0])
    declared = env.pop("DEVLOOP_CAPABILITIES")
    missing = cli("gate4", "1", "advance", "9")
    assert missing["Blocker"] == "local implementation capabilities missing", missing
    assert not (home / "requests").exists()
    trace.append(["missing local platform", missing["Blocker"]])
    env["DEVLOOP_CAPABILITIES"] = declared
    auto = read()
    assert auto["Status"] == "automatic" and auto["Checks"] == "PASS" and not auto["Token"], auto
    for case in ["stale", "base", "pending", "hold", "owner"]:
        env["CASE"] = case
        blocked = cli("gate4", "1", "advance", "9")
        assert blocked["Blocker"] and not blocked["Token"], blocked
    assert not (home / "requests").exists()
    manual = config.replace(
        "mode: ci_only", "mode: ci_only\n        gate4: {approve: human, merge: manual}"
    )
    policy.write_text(manual)
    manual_view = read()
    assert manual_view["Merge"] == "manual" and manual_view["Token"] != v["Token"]
    cli(*args, ok=False)
    policy.write_text(config.replace("silent", "human_only"))
    assert read("pending")["Delivery"] == ""
    assert read("notify-error")["Delivery"] == "retry"
    env["CASE"] = "green"
    restart(work, env)
    assert read()["Delivery"] == "sent"
    assert state.read_text().count("Action required (Gate 4)") == 1
    original = state.read_text()
    (home / "merged").touch()
    assert read()["Status"] == "external"
    cli(*args, ok=False)
    assert not (home / "merge-called").exists()
    (home / "merged").unlink()
    env.update(REVIEW_ADMIN="1", GITHUB_ACTOR="admin")
    cli("gate4", "1", "repair", v["Head"], v["Token"])
    assert cli("summary", "1")["phase"] == "in-progress"
    cli(*args, ok=False)
    state.write_text(original)
    policy.write_text(manual)
    env["DEVLOOP_HOME"] = str(home / "manual")
    cli(*args[:-1], manual_view["Token"])
    assert read()["Status"] == "integrating" and not (home / "merge-called").exists()
    state.write_text(original)
    policy.write_text(config)
    # Restore a separate installation for the approval fork.
    env.update(DEVLOOP_HOME=str(home / "other"), LOSE_RESPONSE="1")
    assert cli(*args)["status"] == "confirmed"
    cli(*args, ok=False)
    assert read()["Status"] == "merged", trace
    (home / "merged").unlink()
    state.write_text(original)
    # Recompute the same signed history under the one-minute fixture lease.
    deadline = (
        datetime.fromisoformat(v["Until"].replace("Z", "+00:00")).timestamp() - 29 * 60
    )
    time.sleep(max(0, deadline - time.time() + 1))
    expired = read("expired")
    assert not expired["Token"] and expired["Blocker"] == "lease expired", expired
    cli(*args, ok=False)
    assert len((home / "requests").read_text().splitlines()) == 3
    env["CASE"] = "green"
    policy.write_text(config + "\nlifecycle:\n  lease_minutes: 1\n")
    assert "warn" in cli("scan")[0]["actions"]
    (home / "merged").touch()
    assert cli("scan") == [] and cli("next", "1") == []
    assert cli("summary", "1")["external_merge"]["Matches"]
    default_branch = env.pop("DEFAULT_BRANCH")
    for case, matches in (("trunk", True), ("wrong-target", False)):
        env["CASE"] = case
        for command in ("status", "summary"):
            observed = cli(command, "1")
            assert observed["external_merge"]["Matches"] is matches
            assert observed["actions"] == []
        trace.append([case, matches])
    env.update(CASE="green", DEFAULT_BRANCH=default_branch)
    (home / "merged").unlink()
    assert state.read_text() == original
    # Fork at Gate 2 so the daemon drives both CI-only verification and
    # integration. Lose the approval response and restart before observing closure.
    state.write_text((home / "checked.json").read_text())
    (home / "case").write_text("automatic")
    policy.write_text(config.split("pr_guards:")[0])
    env.pop("REVIEW_ADMIN")
    env.update(CASE="green", GITHUB_ACTOR="worker", DEVLOOP_HOME=str(home / "automatic"))
    (home / "release-jobs").touch()
    restart(work, env, automatic=True)
    assert (home / "release-queued").exists()
    assert all(name in state.read_text() for name in ("release", "publish"))
    trace.append(["post-merge checks", "queued then skipped", "one squash"])
    assert cli("summary", "1")["phase"] == "merged"
    assert read()["Status"] == "merged"
    requests = (home / "requests").read_text().splitlines()
    assert len(requests) == 5 and requests[-2].startswith("gate3-ci-"), requests
    assert requests[-1].startswith("gate4-approve-auto-"), requests

    # Resume integration after the default branch adds a human PR guard.
    # The signed automatic approval still matches and squash is still enabled.
    (home / "merged").unlink()
    (home / "merge-called").unlink()
    state.write_bytes((home / "approved.json").read_bytes())
    env["REQUEST"] = (home / "approval.json").read_text()
    policy.write_text(config)
    assert cli("summary", "1")["phase"] == "verified"
    rejected = cli("action", "integrate", ok=False)
    assert "maintainer must confirm approved head" in rejected["error"], rejected
    assert not (home / "merge-called").exists()
    assert state.read_bytes() == (home / "approved.json").read_bytes()
    trace.append(["new human guard", "integration blocked"])

    # With no matching signed event, a second poll must not submit again.
    policy.write_text(config.split("pr_guards:")[0])
    state.write_text(original)
    env.update(DEVLOOP_HOME=str(home / "uncertain"), DROP_REQUEST="1")
    env.pop("REPO_BOT_TOKEN", None)
    result = cli("gate4", "1", "advance", "9")
    assert "dispatch uncertain" in result["Blocker"], result
    result = cli("gate4", "1", "advance", "9")
    assert "already submitted" in result["Blocker"], result
    assert len((home / "requests").read_text().splitlines()) == 6
    assert state.read_text() == original and not (home / "merged").exists()
    trace.append(["no confirmation", "duplicate suppressed"])


passed = False
try:
    with tempfile.TemporaryDirectory() as tmp:
        binary = Path(tmp) / "devloop"
        subprocess.run(["go", "build", "-o", binary, "./cmd/devloop"], check=True)
        daemon = Path(tmp) / "devloopd"
        orca_ci.build_daemon(tmp, daemon)
        delivery.exercise(binary, lambda *a: orca_ci.exercise(
            *a, review=replay, worker_capabilities=[worker_platform]
        ))
        passed = True
finally:
    (folder / "receipt.json").write_text(
        json.dumps(dict(passed=passed, trace=trace), indent=2)
    )
    print(folder)
