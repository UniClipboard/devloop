#!/usr/bin/env python3
"""Replay direct dispatch with real signed transitions, Git blobs and synthetic transports."""

import base64
import hashlib
import json
import os
from datetime import datetime
from pathlib import Path
import shutil
import sqlite3
import subprocess
import sys
import tempfile
import time

import delivery

root = Path(__file__).resolve().parent
repo = "example/project"


def sha(s):
    return hashlib.sha256(s.encode()).hexdigest()


def gh(a):
    # The mock API serves repository blobs even when the launcher runs outside Git.
    os.chdir(root / "source")
    path = a[-1]
    case = os.getenv("CASE")
    if a[:3] == ["api", "--hostname", "github.com"]:
        assert path == f"repos/{repo}/issues/1"
        labels = [dict(name="devloop")]
        if os.getenv("REVIEW_LABEL") or (root / "verified").exists():
            labels.append(dict(name="status:in-review"))
        return dict(repository_url=f"https://api.github.com/repos/{repo}", number=1,
                    labels=labels, state="closed" if os.getenv("CLOSED_ISSUE") else "open")
    if "/issues?state=open" in path:
        return [[json.loads((root / "issue.json").read_text())]]
    request = delivery.dispatch_request(a)
    if request is not None:
        # The hosted writer does not inherit the developer machine's tools.
        os.environ.pop("DEVLOOP_CAPABILITIES", None)
        if request["id"].startswith("gate4-approve-auto-"):
            assert request["data"]["automatic_token"]
            assert "human_approval" not in request["data"]
            assert "gate4_token" not in request["data"]
            # The merge credential belongs only to the simulated Actions job.
            assert "REPO_BOT_TOKEN" not in os.environ
            os.environ["REPO_BOT_TOKEN"] = "executor"
        with (root / "requests").open("a") as f:
            print(request["id"], file=f)
        if os.getenv("DROP_REQUEST"):
            sys.exit(1)
        if (root / "key.pem").exists():
            os.environ["DEVLOOP_STATE_PRIVATE_KEY"] = str(root / "key.pem")
        os.environ["DEVLOOP_POLICY_FILE"] = str(root / "policy")
    if os.getenv("REVIEW_ADMIN") and a[1] == "user":
        return "admin"
    if case == "notify-error" and a[1:3] == ["-X", "POST"]:
        sys.exit(1)
    if a[1] == "user" and case == "owner":
        return "other"
    if case in ("notify-error", "owner"):
        # Isolate the actor/notification failure from check readiness.
        case = "green"
    if path.endswith("devloop.yml?ref=main"):
        policy = (root / "policy").read_text()
        if case == "expired":
            policy += "\nlifecycle:\n  lease_minutes: 1\n"
        return dict(content=base64.b64encode(policy.encode()).decode())
    if a[1:3] == ["-X", "PATCH"] and "/comments/" in a[3]:
        p = root / "issue.json"
        issue = json.loads(p.read_text())
        comment = issue["history"][0]
        comment.update(json.load(sys.stdin))
        p.write_text(json.dumps(issue))
        return comment
    if a[1:3] == ["-X", "POST"] and a[3].endswith("/comments"):
        row = delivery.transport(a)
        p = root / "issue.json"
        issue = json.loads(p.read_text())
        if "Action required (Gate 4)" in row["body"]:
            row["user"] = dict(login="worker")
        row["id"] = 7
        issue["history"][-1] = row
        p.write_text(json.dumps(issue))
        return row
    if "/actions/jobs/" in path:
        job = int(path.split("/")[-1])
        return dict(
            id=job,
            run_id=9,
            run_attempt=1,
            name=["build", "lint"][job - 1],
            status="completed",
            conclusion="failure",
        )
    v = delivery.transport(a, request)
    if request and request["action"] == "verify" and (root / "release-jobs").exists():
        (root / "verified").touch()
        return v
    if request is not None and os.getenv("LOSE_RESPONSE"):
        sys.exit(1)
    if path.endswith("/issues/1") and (
        case == "hold" or case == "hold-after" and (root / "requests").exists()
    ):
        v.update(locked=True)
    if path == f"repos/{repo}":
        v.update(archived=False)
        if case in ("trunk", "wrong-target"):
            v["default_branch"] = "trunk"
        if case == "wrong-repository":
            v["id"] = 10
    if path.endswith("/pulls/2"):
        v.update(number=2, state="closed" if case == "closed" else "open", merged=False)
        v["base"].update(sha=os.environ["BASE"], repo=dict(id=9))
        if case == "trunk":
            v["base"]["ref"] = "trunk"
        if case == "wrong-target":
            v["base"]["repo"]["default_branch"] = "trunk"
        v["head"]["repo"]["id"] = 9
        if (root / "merged").exists():
            v.update(merged=True, state="closed", merge_commit_sha="d" * 40)
        if case == "base":
            v["base"]["sha"] = "a" * 40
        if case == "stale":
            v["head"]["sha"] = "e" * 40
    if path.endswith("/actions/runs/9"):
        v.update(
            id=9,
            run_attempt=2 if case in ("rerun", "superseded") else 1,
            conclusion="success" if case in ("green", "rerun") else "failure",
        )
    if a[1] == "graphql":
        ctx = v[0]["data"]["repository"]["pullRequest"]["commits"]["nodes"][0][
            "commit"
        ]["statusCheckRollup"]["contexts"]
        jobs = [
            dict(
                isRequired=True,
                name=name,
                status="COMPLETED",
                conclusion="FAILURE",
                checkSuite=dict(app=dict(slug="github-actions")),
                detailsUrl=f"https://github.com/{repo}/actions/runs/9/job/{j}",
            )
            for j, name in enumerate(["build", "lint"], 1)
        ]
        if case == "advisory":
            jobs[0]["conclusion"] = "SUCCESS"
            jobs[1]["isRequired"] = False
        if case in ("green", "absent-green", "duplicate-green"):
            for job in jobs:
                job["conclusion"] = "SUCCESS"
        if (root / "merged").exists() and (root / "release-jobs").exists():
            # Only after squash do the release conditions get evaluated.
            observed = root / "release-queued"
            waiting = not observed.exists()
            observed.touch()
            for name in ("release", "publish"):
                jobs.append(dict(
                    name=name, isRequired=False,
                    status="QUEUED" if waiting else "COMPLETED",
                    conclusion=None if waiting else "SKIPPED",
                    checkSuite=dict(app=dict(slug="github-actions")),
                ))
        if case == "pending" or (root / "ci-regression").exists():
            jobs[1].update(status="QUEUED", conclusion=None)
        if case == "cancelled":
            jobs[1]["conclusion"] = "CANCELLED"
        if case in ("missing", "absent-green"):
            jobs.pop(0)
        if case in ("duplicate", "duplicate-green"):
            jobs.append(jobs[0])
        if (root / "run.json").exists():
            jobs.append(dict(name="DevLoop Gate 3 evidence",isRequired=False,status="COMPLETED",conclusion="NEUTRAL",checkSuite=dict(app=dict(slug="fixture-verifier"))))
        ctx.update(nodes=jobs, totalCount=len(jobs))
    return v


def orca(a):
    assert a[-3:] == ["--environment", "local", "--json"]
    chat = json.loads((root / "chat").read_text())
    sid, tree = chat["session"], chat["tree"]
    case = (root / "case").read_text()
    op = a[1]
    if op == "read":
        (root / "history-read").touch()
        raise AssertionError("CI must use the saved assignment")
    if a[0] == "worktree":
        if case == "automatic":
            return dict(totalCount=1, truncated=False, worktrees=[dict(
                id="main", repoId="workspace", hostId="local", projectId="github:" + repo,
                path=str(root / "source"), isMainWorktree=True,
            )])
        return dict(
            totalCount=1,
            truncated=False,
            worktrees=[
                dict(
                    id=tree,
                    repoId="workspace",
                    hostId="local",
                    projectId="github:" + repo,
                    path=chat["path"],
                    identity=dict(
                        key="wt2:local:other" if case == "tree" else chat["identity"]
                    ),
                )
            ],
        )
    if op == "list":
        if case == "missing-session":
            sys.exit(1)
        return dict(
            truncated=False,
            agents=[dict(orcaSessionId="unrelated", agent="codex",kind="chat", hostId="local",worktreeId=tree,state="done"),
                dict(
                    orcaSessionId=sid,
                    agent="codex",
                    kind="chat",
                    hostId="local",
                    worktreeId=tree,
                    state="working" if case == "busy" else "done",
                )
            ],
        )
    if op == "wait":
        if case in ("restart", "wrong-request"):
            assert a[2] == "req-" + chat["head"]
        return dict(
            requestId="other" if case == "wrong-request" else a[2],
            orcaSessionId=sid,
            status="done",
            turn="own",
            outcome="success",
        )
    assert op == "send" and a[2] == "orca_session_id:" + sid
    msg = a[3]
    assert "DEVLOOP_IMPLEMENTED" not in msg
    assert (
        all(
            x in msg
            for x in [
                repo,
                "PR #2",
                "attempt 1",
                '"build"',
                '"lint"',
                chat["head"],
                "Gate 2",
            ]
        )
        and len(msg) < 4096
    )
    with (root / "sends").open("a") as f:
        print(json.dumps(msg), file=f)
    if case == "uncertain":
        sys.exit(1)
    req = "req-" + chat["head"]
    return dict(
        status="accepted",
        receipt=dict(
            kind="chat",
            orcaSessionId=sid,
            requestId=req,
            delivery="admitted_submitted",
            chat=dict(sessionId=sid),
        ),
        mutation=dict(requestId=req),
    )


def exercise(
    home, work, env, state, git, cli, *, level="L2", independent=False, review=None,
    profile_match=True, worker_capabilities=(),
):
    from statelog import gen_rsa_pkcs1, make_policy

    native = bool(review and independent)
    if not native:
        gen_rsa_pkcs1(home, "key")
    for name in list(env):
        if name.startswith(("LODY_", "DEVLOOP_")) and not name.startswith(
            ("DEVLOOP_BOT_", "DEVLOOP_APP_")
        ):
            del env[name]
    policy = make_policy("single_comment", "silent").replace(
        "  L3:",
        """  L2:
    policy:
      gates:
        gate3:
          mode: ci_only
  L3:""",
    )
    if independent:
        policy = policy.replace("mode: ci_only", "mode: independent")
    if independent and profile_match:
        policy += """
verification:
  profiles:
    - id: review
      match_paths: ["fix.go"]
      applies_to: [gate3]
      requires: [git]
      network: offline
      on_unavailable: queue
"""
    if level == "L0":
        policy = policy.replace(
            "  L1:",
            "  L0:\n    match:\n      paths: ['fix.go']\n      all_paths_match: true\n  L1:",
        )
    if level == "custom":
        policy = (
            policy.split("levels:")[0].replace("version: 1", "version: 2")
            + """levels:
  default: custom
  tiers:
    - id: custom
      kind: allowlist
      match: {paths: ["fix.go"]}
    - id: restricted
      kind: escalate
      match: {paths: [".github/devloop.yml"]}
      policy:
        gates:
          gate4: {approve: human, merge: manual}
"""
        )
    if review:
        policy += """
pr_guards:
  - id: ui-visual-review
    match_paths: ["fix.go"]
    require_pr_media: true
    require_human_gate4: true
"""
        env.update(
            CASE="green",
            TEST_PR_BODY="![Preview](https://github.com/user-attachments/assets/abc)",
        )
    if native:
        policy = policy.replace("store: single_comment", "store: protected_branch")
        policy += """
ci:
  advisory_checks:
    - name: DevLoop Gate 3 evidence
      app_slug: fixture-verifier
"""
    (home / "policy").write_text(policy)
    env.update(
        DEVLOOP_STATE_PRIVATE_KEY=str(home / "key.pem"),
        DEVLOOP_STATE_PUBLIC_KEY=str(home / "key.pub.pem"),
        DEVLOOP_POLICY_FILE=str(home / "policy"),
        ISSUE="1",
    )
    if native:
        env.pop("DEVLOOP_STATE_PRIVATE_KEY")
        env.pop("DEVLOOP_STATE_PUBLIC_KEY")
    shutil.copyfile(root / "delivery.py", home / "delivery.py")
    for f in ["gh", "fake-orca"]:
        shutil.copyfile(__file__, home / f)
        (home / f).chmod(0o700)
    state.write_text(json.dumps(dict(json.loads(state.read_text()), locked=False, body="Export every selected row.")))

    def event(action, **data):
        nonlocal rev
        env["REQUEST"] = json.dumps(
            dict(v=1, id=str(rev), revision=rev, action=action, data=data)
        )
        cli("action", "transition")
        rev += 1

    def evidence(g):
        (work / "receipt").write_text(
            json.dumps(
                dict(
                    issue=1,
                    gate=g,
                    base=env["BASE"],
                    head=env["HEAD_SHA"],
                    result="passed",
                    time="2026-12-16T01:00:00Z",
                    environment="fixture",
                    execution="cli",
                    harness="git",
                    checks="CSV round-trip passed",
                )
            )
        )
        return cli("receipts", "1", "receipt")[0]

    rev = 0
    if worker_capabilities:
        env["DEVLOOP_CAPABILITIES"] = ",".join(worker_capabilities)
    event("create", required=["app"], channels=[], level=level, independent=independent,
          capabilities=worker_capabilities)
    event("plan")
    event("ready", plan="Sample", evidence=evidence(1))
    if worker_capabilities:
        before = state.read_bytes()
        env["REQUEST"] = json.dumps(
            dict(v=1, id="missing-platform", revision=rev, action="claim", data={})
        )
        denied = cli("action", "transition", ok=False)
        assert "required capability unavailable" in denied["error"], denied
        assert state.read_bytes() == before
    event("claim", capabilities=worker_capabilities)
    key = "9:1:intake"
    sid, tree, identity = "original", "workspace::tree", "wt2:local:fixture"
    chat = dict(
        session=sid,
        tree=tree,
        identity=identity,
        path="devloop-" + sha(key)[:20],
        entries=[],
    )

    if review and independent:
        (work / "fix.go").write_text("// example data for functional review\n"*1800)
        git("add", "fix.go")

    def candidate(prompt):
        git("commit", "--allow-empty", "-qm", f"change-{rev}")
        chat["head"] = env["HEAD_SHA"] = git("rev-parse", "HEAD")
        obs = evidence(2)
        event(
            "check",
            pr=2,
            head=chat["head"],
            base=env["BASE"],
            generation=1,
            outcome="app",
            evidence=obs,
        )
        if review:
            assert not cli("gate4", "1")["Status"]
            if not independent:
                before = state.read_text()
                (home / "checked.json").write_text(before)
                (home / "merged").touch()
                v = cli("gate-status", "1")
                assert v["state"]["phase"] == "verifying" and v["actions"] == []
                assert v["external_merge"]["Matches"] and v["external_merge"]["Commit"] == "d" * 40
                assert cli("ci-status", "1")["Reason"] == "external_merge"
                env["CASE"] = "stale"
                v = cli("gate4", "1", "advance", "9")
                assert v["Status"] == "external" and not v["ExternalMerge"]["Matches"]
                assert not v["Token"] and not (home / "requests").exists()
                assert state.read_text() == before
                (home / "merged").unlink()
                env["CASE"] = "green"
        if independent:
            env["REQUEST"] = json.dumps(
                dict(
                    v=1,
                    id="self",
                    revision=rev,
                    action="verify",
                    data=dict(generation=1, evidence=evidence(3)),
                )
            )
            assert "independent" in cli("action", "transition", ok=False)["error"]
            assert cli("summary", "1")["phase"] == "verifying"
        else:
            event("verify", generation=1, evidence=evidence(3))
        chat["entries"].extend(
            [
                dict(role="user", kind="message", text=prompt),
                dict(
                    role="assistant",
                    kind="message",
                    text="Finished. Private implementation notes.",
                ),
            ]
        )
        (home / "chat").write_text(json.dumps(chat))

    candidate("implement")
    initial_head = chat["head"]
    if review:
        return review(home, work, env, state, cli)
    first_status = cli("ci-status", "1")
    assert first_status["Level"] == level, first_status
    assert first_status["Failures"] == [dict(Run=9, Attempt=1, Jobs=["build", "lint"])]
    expires = (
        datetime.fromisoformat(first_status["Until"].replace("Z", "+00:00")).timestamp()
        - 29 * 60
    )
    original = state.read_text()
    env["REQUEST"] = json.dumps(
        dict(
            v=1,
            id="approval",
            revision=rev,
            action="approve",
            data=dict(generation=1, evidence=evidence(4)),
        )
    )
    if level == "L3":
        env["CASE"] = "green"
        assert (
            "maintainer must confirm" in cli("action", "transition", ok=False)["error"]
        )
    if level == "L2" and not independent:
        for case in ("absent-green", "duplicate-green", "pending", "cancelled"):
            env["CASE"] = case
            result = cli("action", "transition", ok=False)
            assert (
                "required checks missing" in result["error"]
                or "checks unresolved" in result["error"]
            ), result
            assert state.read_text() == original
        env["CASE"] = "green"
        cli("action", "transition")
        assert cli("summary", "1")["phase"] == "verified"
        state.write_text(original)

    if level == "L1":
        env["CASE"] = "green"
        cli("action", "transition")
        assert cli("summary", "1")["phase"] == "verified"
    env["CASE"] = "initial"
    profile = dict(
        Backend="orca",
        Name=repo,
        Repository=9,
        Operator=1,
        Issue=1,
        Label="devloop",
        Machine="local",
        Workspace="workspace",
        Agent="codex",
        CLI=[str(home / "fake-orca")],
    )
    (work / "profile").write_text(json.dumps(profile))
    binding = sha(
        json.dumps([key, tree, identity, sid, sha("implement")], separators=(",", ":"))
    )
    receipt = dict(
        Mode="dispatch",
        Key=key,
        Phase="bound",
        SessionID=sid,
        UserTurnID="first",
        WorktreeID=tree,
        WorktreeIdentity=identity,
        StartBinding=binding,
        PromptDigest=sha("implement"),
        Reply=False,
        Delivery="synthetic",
    )
    db = sqlite3.connect(work / "db")
    db.execute("create table intake(issue integer primary key,phase text,receipt text)")
    db.execute("insert into intake values(1,'bound',?)", (json.dumps(receipt),))
    db.commit()

    def lines(name):
        p = home / name
        return p.read_text().splitlines() if p.exists() else []

    def poll(case, expected, requests, sends):
        (home / "case").write_text(case)
        env["CASE"] = case
        # Require a post-restart reconciliation, not the startup report.
        stored = json.loads(db.execute("select receipt from intake").fetchone()[0])
        if stored.get("Reason") == "ci_" + expected:
            stored["Reason"] = "restart"
            db.execute("update intake set receipt=?", (json.dumps(stored),))
            db.commit()
        report = work / "report-1.json"
        report.unlink(missing_ok=True)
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
            env=env,
        ) as p:
            try:
                deadline = time.monotonic() + 42
                while time.monotonic() < deadline and p.poll() is None:
                    if report.exists():
                        current = json.loads(report.read_text())
                        if current.get("Reason") == (
                            "ci_" + expected
                            if expected
                            else "awaiting_repository_closure"
                        ):
                            break
                    time.sleep(0.05)
                else:
                    raise AssertionError(
                        (case, report.read_text() if report.exists() else p.poll())
                    )
            finally:
                if p.poll() is None:
                    p.terminate()
        result = cli("summary", "1")
        trace.append(
            dict(
                case=case,
                level=level,
                independent=independent,
                pr=2,
                issue=1,
                observed_run=9,
                observed_attempt=2 if case in ("rerun", "superseded") else 1,
                request_hashes=[
                    sha(r["RequestID"])
                    for r in current.get("CIRepairs", [])
                    if r["RequestID"]
                ],
                stages=[r["Stage"] for r in current.get("CIRepairs", [])],
                reason=current["Reason"],
                head=chat["head"],
                base=env["BASE"],
                revision=result["revision"],
                generation=result["generation"],
                phase=result["phase"],
                requests=len(lines("requests")),
                sends=len(lines("sends")),
                session=sha(sid),
                worktree=sha(identity),
                attempts=[
                    f["Attempt"]
                    for r in current.get("CIRepairs", [])
                    for f in r["Candidate"]["Failures"]
                ],
            )
        )
        print(case, trace[-1]["reason"], flush=True)
        assert not (home / "history-read").exists()
        assert len(lines("requests")) == requests and len(lines("sends")) == sends
        return current

    receipt = poll("initial", "", 0, 0)
    assert receipt["Reply"]
    if level != "L2" or independent:
        current = poll("failure", "accepted", 1, 1)
        assert current["CIRepairs"][0]["Candidate"]["Level"] == level
        assert trace[-1]["phase"] == "in-progress"
        poll("restart", "already_sent", 1, 1)
        db.close()
        return
    for case, reason in dict(
        advisory="no_required_failure",
        pending="checks_unresolved",
        cancelled="checks_unresolved",
        missing="missing_check",
        duplicate="ambiguous_checks",
        rerun="superseded_run",
        superseded="superseded_job",
        owner="owner_changed",
        closed="pr_closed",
        stale="candidate_changed",
        hold="held_or_inconsistent",
        busy="identity_unconfirmed",
        tree="identity_unconfirmed",
    ).items():
        poll(case, reason, 0, 0)
    poll("missing-session", "identity_unconfirmed", 0, 0)
    before = state.read_text()
    poll("hold-after", "held_or_inconsistent", 1, 0)
    for j in range(1, 4):
        if j == 2:
            poll("green", "no_required_failure", 1, 1)
        current = poll("failure", "accepted" if j < 3 else "planning", j, min(2, j))
        if j == 3:
            break
        assert current["CIRepairs"][-1]["RequestID"] == "req-" + chat["head"]
        poll("wrong-request", "turn_unconfirmed", j, j)
        poll("restart", "already_sent", j, j)
        rev += 1
        candidate(json.loads(lines("sends")[-1]))
    assert trace[-1]["phase"] == "planning"
    state.write_text(before)
    db.execute("update intake set receipt=?", (json.dumps(receipt),))
    db.commit()
    first = chat["entries"][:2]
    chat.update(head=initial_head, entries=first)
    env["HEAD_SHA"] = chat["head"]
    (home / "chat").write_text(json.dumps(chat))
    time.sleep(max(0, expires - time.time() + 1))
    poll("expired", "lease_expired", 3, 2)
    poll("uncertain", "send_uncertain", 4, 3)
    poll("restart-uncertain", "send_uncertain", 4, 3)
    db.close()


def build_daemon(tmp, daemon):
    # Only replace the HTTP transport. The sibling CLI uses fake gh.
    stub = Path(tmp) / "http.go"
    stub.write_text("""package main
import ("net/http";"strings";"io")
type fakeGitHub struct{}
func(fakeGitHub) RoundTrip(r *http.Request)(*http.Response,error){
 body:="[]"
 if strings.HasSuffix(r.URL.Path,"/repos/example/project"){body=`{"id":9,"full_name":"example/project","archived":false}`}
 if strings.HasSuffix(r.URL.Path,"/issues/1"){body=`{"repository_url":"https://api.github.com/repos/example/project","number":1,"state":"open","labels":[{"name":"devloop"}]}`}
 if strings.HasSuffix(r.URL.Path,"/issues/1/events"){body=`[{"id":3,"event":"labeled","label":{"name":"devloop"},"actor":{"type":"User","id":1},"created_at":"2026-12-16T02:00:00Z"}]`}
 return &http.Response{StatusCode:200,Body:io.NopCloser(strings.NewReader(body)),Header:http.Header{}},nil
}
func init(){client.Transport=fakeGitHub{}}
""")
    overlay = Path(tmp) / "overlay.json"
    overlay.write_text(
        json.dumps(
            {
                "Replace": {
                    str(Path("cmd/devloopd/fixture_http.go").resolve()): str(stub)
                }
            }
        )
    )
    subprocess.run(
        [
            "go",
            "build",
            "-overlay",
            overlay,
            "-o",
            daemon,
            "./cmd/devloopd",
        ],
        check=True,
    )


if __name__ == "__main__":
    if Path(__file__).name == "gh":
        out = gh(sys.argv[1:])
        if out is not None:
            print(out if isinstance(out, str) else json.dumps(out))
    elif Path(__file__).name == "fake-orca":
        print(json.dumps(dict(ok=True, result=orca(sys.argv[1:]))))
    else:
        trace = []
        folder = Path("artifacts/e2e") / f"orca-ci-{time.time_ns()}"
        folder.mkdir(parents=True)
        passed = False
        try:
            with tempfile.TemporaryDirectory() as tmp:
                binary = Path(tmp) / "devloop"
                daemon = Path(tmp) / "devloopd"
                subprocess.run(
                    ["go", "build", "-o", binary, "./cmd/devloop"], check=True
                )
                build_daemon(tmp, daemon)
                from functools import partial

                for level, independent in [
                    ("L0", False),
                    ("L1", False),
                    ("L2", True),
                    ("L3", False),
                    ("custom", False),
                    ("L2", False),
                ]:
                    delivery.exercise(
                        binary, partial(exercise, level=level, independent=independent)
                    )
                passed = True
        finally:
            output = folder / "receipt.json"
            output.write_text(
                json.dumps(
                    dict(
                        passed=passed,
                        trace=trace,
                        gate4_rejections=[
                            "absent-green",
                            "duplicate-green",
                            "pending",
                            "cancelled",
                        ]
                        if passed
                        else [],
                        devloop=subprocess.check_output(
                            ["git", "rev-parse", "HEAD"], text=True
                        ).strip(),
                        orca="fake CLI 1.4.314 contract",
                        live=False,
                    ),
                    indent=2,
                )
            )
            print(output)
