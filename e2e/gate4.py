"""Replay signed Gate 4 decisions without network access."""

import json
from datetime import datetime
from pathlib import Path
import sqlite3
import subprocess
import tempfile
import time

import delivery
import orca_ci

folder = Path("artifacts/e2e") / f"gate4-{time.time_ns()}"
folder.mkdir(parents=True)
trace = []


def restart(work, env):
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
        CLI=[str(work.parent / "fake-orca")],
    )
    (work / "profile").write_text(json.dumps(profile))
    db = sqlite3.connect(work / "db")
    db.execute("create table intake(issue integer primary key,phase text,receipt text)")
    initial = dict(
        Mode="dispatch",
        Key="9:1:intake",
        Phase="bound",
        SessionID="original",
        Reply=True,
        Delivery="synthetic",
    )
    db.execute("insert into intake values(1,'bound',?)", (json.dumps(initial),))
    db.commit()
    for i in range(2):
        before = db.execute("select receipt from intake").fetchone()[0]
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
                "50s",
                "-poll",
                "50s",
                "dispatch",
            ],
            cwd=work,
            env=dict(env, REVIEW_LABEL="1"),
        ) as process:
            try:
                deadline = time.monotonic() + 30
                while time.monotonic() < deadline and process.poll() is None:
                    row = db.execute("select receipt from intake").fetchone()[0]
                    if before != row:
                        current = json.loads(row)
                        assert current["Reason"] == "gate4_pending", current
                        assert current["Gate4"]["Delivery"] == "sent"
                        trace.append(["startup", i, current["Gate4"]["Key"]])
                        break
                    time.sleep(0.1)
                else:
                    raise AssertionError("no fresh daemon observation")
            finally:
                process.terminate()
    assert trace[-1][-1] == trace[-2][-1]
    db.close()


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
    assert not read()["Status"]
    manual = config.replace(
        "mode: ci_only", "mode: ci_only\n        gate4: {approve: human, merge: manual}"
    )
    policy.write_text(manual)
    manual_view = read()
    assert manual_view["Merge"] == "manual" and manual_view["Token"] != v["Token"]
    cli(*args, ok=False)
    policy.write_text(config.replace("silent", "human_only"))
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


passed = False
try:
    with tempfile.TemporaryDirectory() as tmp:
        binary = Path(tmp) / "devloop"
        subprocess.run(["go", "build", "-o", binary, "./cmd/devloop"], check=True)
        daemon = Path(tmp) / "devloopd"
        orca_ci.build_daemon(tmp, daemon)
        delivery.exercise(binary, lambda *a: orca_ci.exercise(*a, review=replay))
        if (Path("web/node_modules/esbuild")).exists():
            subprocess.run(
                ["node", "scripts/gate4-evidence.mjs", folder.resolve()],
                cwd="web",
                check=True,
            )
        passed = True
finally:
    (folder / "receipt.json").write_text(
        json.dumps(dict(passed=passed, trace=trace), indent=2)
    )
    print(folder)
