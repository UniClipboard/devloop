"""Offline end-to-end acceptance for repository-owned .github/devloop.yml policy."""

import hashlib
import json
import os
from pathlib import Path
import platform
import secrets
import shutil
import subprocess
import tempfile
import time

import delivery

if not __debug__:
    raise RuntimeError("Assertions required")


def run_cmd(cmd, *, cwd, env, ok=True, expect_code=None):
    p = subprocess.run(cmd, cwd=cwd, env=env, capture_output=True, text=True)
    if expect_code is not None:
        assert p.returncode == expect_code, (cmd, p.returncode, p.stdout, p.stderr)
    else:
        assert (p.returncode == 0) == ok, (cmd, p.returncode, p.stdout, p.stderr)
    return p


def exercise_policy_cli_and_classification(devloop):
    with tempfile.TemporaryDirectory() as folder:
        work = Path(folder)
        env = dict(
            os.environ,
            GIT_CONFIG_GLOBAL=os.devnull,
            GIT_CONFIG_NOSYSTEM="1",
            GIT_AUTHOR_NAME="Sample",
            GIT_AUTHOR_EMAIL="sample@example.invalid",
            GIT_COMMITTER_NAME="Sample",
            GIT_COMMITTER_EMAIL="sample@example.invalid",
        )
        env.pop("DEVLOOP_POLICY_FILE", None)

        def git(*args):
            return subprocess.check_output(
                ["git", *args], cwd=work, env=env, text=True
            ).strip()

        git("init", "-q", "-b", "main")
        git("commit", "--allow-empty", "-qm", "seed")

        # 1. devloop policy init + validate + show
        init_res = json.loads(
            run_cmd([devloop, "policy", "init"], cwd=work, env=env).stdout
        )
        assert init_res["changed"] and init_res["path"] == ".github/devloop.yml"
        # Refuses overwrite without --force
        run_cmd([devloop, "policy", "init"], cwd=work, env=env, ok=False)
        val_res = json.loads(
            run_cmd([devloop, "policy", "validate"], cwd=work, env=env).stdout
        )
        assert val_res["valid"] and val_res["version"] == 2
        assert val_res["levels"] == ["L0", "L1", "L2", "L3"]
        assert val_res["pr_guards"] == 1
        show_res = json.loads(
            run_cmd([devloop, "policy", "show"], cwd=work, env=env).stdout
        )
        assert show_res["source"] == ".github/devloop.yml"

        # 2. Fail-closed validation cases
        bad_file = work / "bad.yml"
        for bad_yaml in (
            "version: 2\nlevels:\n  L3: {}\n",
            "version: 1\nunknown_key: true\nlevels:\n  L3: {}\n",
            "version: 1\nlevels:\n  L3:\n    policy:\n      gates:\n        gate4:\n          merge: auto_squash\n",
            "version: 1\nlevels:\n  L3: {}\nverification:\n  profiles:\n    - id: sim\n      match_paths: ['app/**']\n      requires: [undeclared-sim]\n",
        ):
            bad_file.write_text(bad_yaml)
            err = json.loads(
                run_cmd(
                    [devloop, "policy", "validate", str(bad_file)],
                    cwd=work,
                    env=env,
                    ok=False,
                ).stdout
            )
            assert err["error"]

        # 3. Custom repository policy with L0/L1/L2/L3 + invariant + offline simulator profile
        custom_policy = """version: 1
repository:
  dispatch_label: devloop
  transition_workflow: devloop.yml
  capabilities:
    platforms: [darwin, linux, win32]
    tools: [git, gh, go]
    environments: [ios-simulator]
levels:
  default: L1
  L0:
    match:
      all_paths_match: true
      max_files: 5
      paths: ["docs/**/*.md", "README.md", ".github/**"]
    policy:
      intake: daemon
      agent_tier: fast
      batch: true
      gates:
        gate1: on_plan
        gate2:
          mode: ci_only
        gate3:
          mode: ci_only
        gate4:
          approve: auto
          merge: auto_squash
  L1:
    match:
      max_files: 3
      max_dirs: 1
    policy:
      intake: daemon
      agent_tier: fast
      batch: true
      gates:
        gate1: on_plan
        gate2:
          mode: local_cmd
        gate3:
          mode: ci_only
        gate4:
          approve: auto
          merge: auto_squash
  L2:
    match:
      min_files: 4
      min_dirs: 2
      paths: ["mobile/**"]
    policy:
      intake: daemon
      agent_tier: standard
      batch: false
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
  L3:
    match:
      paths: ["security/**"]
    policy:
      intake: coordinator
      agent_tier: reasoning
      batch: false
      gates:
        gate1: required_human
        gate2:
          mode: local_cmd
        gate3:
          mode: independent
          verifier_tier: verifier
        gate4:
          approve: human
          merge: manual
verification:
  profiles:
    - id: ios-sim
      match_paths: ["mobile/ios/**"]
      applies_to: [gate2, gate3]
      requires: [ios-simulator]
      network: offline
      on_unavailable: queue
invariants:
  - id: schema-sync
    when_changed: ["api/schema.json"]
    require_changed: ["api/generated.go"]
    on_violation: escalate
    escalate_to: L3
"""
        policy_path = work / ".github/devloop.yml"
        policy_path.write_text(custom_policy)
        git("add", ".github/devloop.yml")
        git("commit", "-qm", "commit custom policy on main")

        # Tamper working tree policy — check-escalation --base main must still read committed main!
        policy_path.write_text("version: 999\n")

        # L0 docs
        l0 = json.loads(
            run_cmd(
                [devloop, "check-escalation", "--base", "main", "--files", "docs/intro.md"],
                cwd=work,
                env=env,
                expect_code=0,
            ).stdout
        )
        assert l0["level"] == "L0"
        assert l0["policy"]["gates"]["gate2"]["mode"] == "ci_only"
        assert l0["policy"]["gates"]["gate3"]["mode"] == "ci_only"
        assert l0["policy"]["agent_tier"] == "fast"

        # Self-modification forced to L3 even though L0 listed .github/**!
        self_mod = json.loads(
            run_cmd(
                [devloop, "check-escalation", "--base", "main", "--files", ".github/devloop.yml"],
                cwd=work,
                env=env,
                expect_code=3,
            ).stdout
        )
        assert self_mod["level"] == "L3" and self_mod["self_modified"] is True
        assert "policy_self_modification:L3" in self_mod["reasons"]

        # L2 mobile iOS -> triggers offline ios-simulator capability requirement
        mob = json.loads(
            run_cmd(
                [devloop, "check-escalation", "--base", "main", "--files", "mobile/ios/App.swift"],
                cwd=work,
                env=env,
                expect_code=3,
            ).stdout
        )
        assert mob["level"] == "L2"
        assert mob["required_capabilities"] == ["ios-simulator"]
        assert mob["verification_profiles"][0]["network"] == "offline"

        # Invariant escalation: api/schema.json without api/generated.go -> L3
        inv = json.loads(
            run_cmd(
                [devloop, "check-escalation", "--base", "main", "--files", "api/schema.json"],
                cwd=work,
                env=env,
                expect_code=3,
            ).stdout
        )
        assert inv["level"] == "L3"
        assert len(inv["invariant_violations"]) == 1

        return {
            "l0_gate3_mode": l0["policy"]["gates"]["gate3"]["mode"],
            "self_mod_level": self_mod["level"],
            "ios_required_caps": mob["required_capabilities"],
            "invariant_level": inv["level"],
        }


def exercise_v2_five_tier_and_pr_guards(devloop):
    """Exercise version: 2 5-tier (L0-L4), pr_guards, gate4.approve=human + auto_squash, and require_pr_media."""

    def scenario(home, work, env, state, git, cli):
        policy_file = work / ".github/devloop.yml"
        policy_file.parent.mkdir(parents=True, exist_ok=True)
        policy_file.write_text("""version: 2
repository:
  dispatch_label: devloop
  transition_workflow: devloop.yml
  capabilities:
    platforms: [darwin, linux, win32]
    tools: [git, gh, go]
levels:
  default: L1
  escalations:
    multi_outcome: L2
    release_channels: L3
    independent_flag: L2
  tiers:
    - id: L0
      kind: allowlist
      match:
        all_paths_match: true
        max_files: 7
        paths: ["README.md", "docs/**/*.md"]
      policy:
        intake: daemon
        agent_tier: fast
        batch: true
        gates:
          gate1: on_plan
          gate2: { mode: ci_only }
          gate3: { mode: ci_only }
          gate4: { approve: auto, merge: auto_squash }
    - id: L1
      kind: allowlist
      match:
        max_files: 4
        max_dirs: 1
        ignore_lower_allowlists: true
        exclude_paths: ["app/**", "engine/**", "security/**"]
      policy:
        intake: daemon
        agent_tier: fast
        batch: true
        gates:
          gate1: on_plan
          gate2: { mode: local_cmd }
          gate3: { mode: ci_only }
          gate4: { approve: auto, merge: auto_squash }
    - id: L2
      kind: escalate
      match:
        allow_lower_allowlist: true
        min_files: 5
        min_dirs: 2
        ignore_lower_allowlists: true
        paths: ["app/**"]
      policy:
        intake: daemon
        agent_tier: standard
        batch: false
        gates:
          gate1: on_plan
          gate2: { mode: local_cmd }
          gate3: { mode: same_actor }
          gate4: { approve: auto, merge: auto_squash }
    - id: L3
      kind: escalate
      match:
        paths: ["engine/**"]
      policy:
        intake: daemon
        agent_tier: reasoning
        batch: false
        gates:
          gate1: on_plan
          gate2: { mode: local_cmd }
          gate3: { mode: same_actor }
          gate4: { approve: human, merge: auto_squash }
    - id: L4
      kind: escalate
      match:
        paths: ["security/**"]
      policy:
        intake: coordinator
        agent_tier: reasoning
        batch: false
        gates:
          gate1: required_human
          gate2: { mode: local_cmd }
          gate3: { mode: same_actor }
          gate4: { approve: human, merge: manual }
pr_guards:
  - id: ui-visual
    match_paths: ["app/**/*.tsx"]
    require_pr_media: true
    require_human_gate4: true
ci:
  required_workflows:
    - name: "PR checks"
      path: ".github/workflows/pr-checks.yml"
""")
        git("add", ".github/devloop.yml")
        git("commit", "-qm", "add v2 5-tier policy")
        git("push", "-q", "origin", "main")
        env["BASE"] = env["HEAD_SHA"] = git("rev-parse", "HEAD")

        # 1. check-escalation for L2+UI, L3, L4+UI, L4-non-UI, self-mod -> L4
        def eval_files(*files, expect_code=3):
            p = run_cmd(
                [devloop, "check-escalation", "--base", "main", "--files", *files],
                cwd=work, env=env, expect_code=expect_code,
            )
            return json.loads(p.stdout)

        l2_ui = eval_files("app/Home.tsx")
        assert l2_ui["level"] == "L2" and l2_ui["pr_guards"] == ["ui-visual"]
        assert l2_ui["policy"]["gates"]["gate4"]["approve"] == "human"
        assert l2_ui["policy"]["gates"]["gate4"]["merge"] == "auto_squash"
        assert l2_ui["policy"]["gates"]["gate4"]["require_pr_media"] is True

        l4_self = eval_files(".github/devloop.yml")
        assert l4_self["level"] == "L4" and l4_self["self_modified"] is True

        # Helper to publish gate receipts and run writer actions
        def receipt_for(gate):
            f = home / f"g{gate}.json"
            f.write_text(json.dumps(dict(
                issue=1, gate=gate, head=env["HEAD_SHA"], base=env["BASE"], result="passed",
                environment="fixture", execution="v2-test", harness="ci", time="2026-12-16T01:00:00Z",
            )))
            return cli("receipts", "1", str(f))[0]

        def transition(item_id, rev, action, data, *, actor="worker", ok=True):
            env["ISSUE"] = "1"
            env["GITHUB_ACTOR"] = actor
            env["REQUEST"] = json.dumps(dict(v=1, id=item_id, revision=rev, action=action, data=data))
            return cli("action", "transition", ok=ok)

        # 2. Exercise L2 + ui-visual PR media guard and human Gate 4 approval + auto_squash!
        env["TEST_PATH"] = "app/Home.tsx"
        (work / "app").mkdir(exist_ok=True)
        (work / "app/Home.tsx").write_text("export const Home = () => null;\n")
        git("add", "app/Home.tsx")
        git("commit", "-qm", "ui change")
        env["HEAD_SHA"] = git("rev-parse", "HEAD")

        transition("v2-c0", 0, "create", dict(required=["ui"], channels=[], level="L2"))
        transition("v2-r1", 1, "ready", {})
        transition("v2-cl2", 2, "claim", dict(capabilities=[]))
        g2 = receipt_for(2)

        # Missing PR media -> check fails closed!
        env["TEST_PR_BODY"] = "Updated Home screen."
        err_missing = transition("v2-chk-miss", 3, "check", dict(generation=1, outcome="ui", pr=2, head=env["HEAD_SHA"], base=env["BASE"], evidence=g2), ok=False)
        assert "gh pr create --attach" in err_missing["error"]

        # Local relative path -> check fails closed!
        env["TEST_PR_BODY"] = "![local](./home.png)"
        err_local = transition("v2-chk-local", 3, "check", dict(generation=1, outcome="ui", pr=2, head=env["HEAD_SHA"], base=env["BASE"], evidence=g2), ok=False)
        assert "gh pr edit --attach" in err_local["error"]

        # Real uploaded GitHub attachment -> check + verify succeed!
        env["TEST_PR_BODY"] = "Screenshot:\nhttps://github.com/user-attachments/assets/51763d4a-1234-5678-9abc-def012345678"
        transition("v2-chk3", 3, "check", dict(generation=1, outcome="ui", pr=2, head=env["HEAD_SHA"], base=env["BASE"], evidence=g2))
        g3 = receipt_for(3)
        transition("v2-ver4", 4, "verify", dict(generation=1, evidence=g3))
        g4 = receipt_for(4)

        # Non-admin worker approve must be rejected because ui-visual upgraded gate4.approve to human!
        err_worker = transition("v2-app-worker", 5, "approve", dict(generation=1, evidence=g4), actor="worker", ok=False)
        assert "maintainer must confirm approved head" in err_worker["error"]

        # Admin without human_approval must also be rejected!
        err_no_head = transition("v2-app-nohead", 5, "approve", dict(generation=1, evidence=g4), actor="admin", ok=False)
        assert "maintainer must confirm approved head" in err_no_head["error"]

        # Admin with human_approval succeeds!
        approve_req = dict(v=1, id="v2-app5", revision=5, action="approve", data=dict(generation=1, human_approval=env["HEAD_SHA"], evidence=g4))
        env["GITHUB_ACTOR"] = "admin"
        env["REQUEST"] = json.dumps(approve_req)
        assert cli("action", "transition")["integrate"] is True

        # If PR media is stripped before integrate, integrate fails closed!
        env["TEST_PR_BODY"] = "Removed screenshot"
        err_int = cli("action", "integrate", ok=False)
        assert "gh pr edit --attach" in err_int["error"]
        assert not (home / "merged").exists()

        # Restoring uploaded PR media lets integrate auto-squash!
        env["TEST_PR_BODY"] = "![UI](https://github.com/user-attachments/assets/51763d4a-1234-5678-9abc-def012345678)"
        int_res = cli("action", "integrate")
        assert int_res["status"] == "merged" and (home / "merged").exists()

        # 3. Exercise L3 (gate4.approve=human, gate4.merge=auto_squash) without PR media requirement
        (home / "merged").unlink()
        state.write_text(json.dumps(dict(number=1, state="open", created_at="2026-12-16T01:00:00Z", labels=[], history=[])))
        env["TEST_PATH"] = "engine/sync.go"
        env["TEST_PR_BODY"] = "No UI changes"
        transition("l3-c0", 0, "create", dict(required=["eng"], channels=[], level="L3"))
        transition("l3-r1", 1, "ready", {})
        transition("l3-cl2", 2, "claim", dict(capabilities=[]))
        transition("l3-chk3", 3, "check", dict(generation=1, outcome="eng", pr=2, head=env["HEAD_SHA"], base=env["BASE"], evidence=g2))
        transition("l3-ver4", 4, "verify", dict(generation=1, evidence=g3))
        err_l3 = transition("l3-app-worker", 5, "approve", dict(generation=1, evidence=g4), actor="worker", ok=False)
        assert "maintainer must confirm approved head" in err_l3["error"]
        l3_approve = dict(v=1, id="l3-app5", revision=5, action="approve", data=dict(generation=1, human_approval=env["HEAD_SHA"], evidence=g4))
        env["GITHUB_ACTOR"] = "admin"
        env["REQUEST"] = json.dumps(l3_approve)
        assert cli("action", "transition")["integrate"] is True
        assert cli("action", "integrate")["status"] == "merged" and (home / "merged").exists()

        # 4. Exercise L4 create (proves L4 is accepted and requires Gate 1 plan!)
        state.write_text(json.dumps(dict(number=1, state="open", created_at="2026-12-16T01:00:00Z", labels=[], history=[])))
        transition("l4-c0", 0, "create", dict(required=["sec"], channels=[], level="L4"))
        err_l4_ready = transition("l4-r1", 1, "ready", {}, ok=False)
        assert "L4 requires an approved plan" in err_l4_ready["error"]

        return {
            "l2_ui_pr_guards": l2_ui["pr_guards"],
            "l4_self_mod": l4_self["level"],
            "l2_ui_auto_squashed_after_human_gate4": True,
            "l3_auto_squashed_after_human_gate4": True,
            "l4_requires_plan": True,
        }

    return delivery.exercise(devloop, scenario, filename="README.md")


def exercise_l0_ci_only_lane_and_daemon(devloop, devloopd):
    """Exercise L0 ci_only lane (no --test required) + daemon ci_only fast path (0 verifier sessions) + offline probe gating."""

    def scenario(home, work, env, state, git, cli):
        env["DEVLOOP_HOME"] = str(home)
        # Commit a repo policy with L0 ci_only gate2/gate3 + L2 mobile ios-simulator probe.
        policy_file = work / ".github/devloop.yml"
        policy_file.parent.mkdir(parents=True, exist_ok=True)
        policy_file.write_text("""version: 1
repository:
  dispatch_label: devloop
  transition_workflow: devloop.yml
  capabilities:
    platforms: [darwin, linux, win32]
    tools: [git, gh, go]
    environments: [ios-simulator]
levels:
  default: L1
  L0:
    match:
      all_paths_match: true
      max_files: 5
      paths: ["README.md", "docs/**/*.md"]
    policy:
      intake: daemon
      agent_tier: fast
      batch: true
      gates:
        gate1: on_plan
        gate2:
          mode: ci_only
        gate3:
          mode: ci_only
        gate4:
          approve: auto
          merge: auto_squash
  L1:
    match:
      max_files: 4
      max_dirs: 1
    policy:
      intake: daemon
      agent_tier: fast
      batch: true
      gates:
        gate1: on_plan
        gate2:
          mode: local_cmd
        gate3:
          mode: ci_only
        gate4:
          approve: auto
          merge: auto_squash
  L2:
    match:
      paths: ["mobile/**"]
    policy:
      intake: daemon
      agent_tier: standard
      batch: false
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
  L3:
    match:
      paths: ["go.mod"]
    policy:
      intake: coordinator
      agent_tier: reasoning
      batch: false
      gates:
        gate1: required_human
        gate2:
          mode: local_cmd
        gate3:
          mode: same_actor
        gate4:
          approve: human
          merge: manual
verification:
  profiles:
    - id: ios-sim
      match_paths: ["mobile/ios/**"]
      applies_to: [gate2, gate3]
      requires: [ios-simulator]
      network: offline
      on_unavailable: queue
ci:
  required_workflows:
    - name: "PR checks"
      path: ".github/workflows/pr-checks.yml"
""")
        git("add", ".github/devloop.yml")
        git("commit", "-qm", "add repo policy")
        git("push", "-q", "origin", "main")
        env["BASE"] = env["HEAD_SHA"] = git("rev-parse", "HEAD")

        # Part A: L0 ci_only fast lane (no --test command needed!)
        assert cli("l1", "start", "1", "--plan", "Update README", "--paths", "README.md")["revision"] == 3
        (work / "README.md").write_text("Updated doc\n")
        git("add", "README.md")
        git("commit", "-qm", "docs update")
        env["HEAD_SHA"] = git("rev-parse", "HEAD")
        res = cli("l1", "finish", "1", "--pr", "2")
        assert res["phase"] == "merged"
        l0_lane_merged = True

        # Part B: Managed daemon L0 ci_only fast path (uses Agents["fast"], 0 Verifier LLM launches!)
        (home / "merged").unlink()
        (home / "merge-called").unlink(missing_ok=True)
        # Reset issue state to fresh open issue on main
        state.write_text(
            json.dumps(
                dict(
                    number=1,
                    state="open",
                    created_at="2026-12-16T01:00:00Z",
                    labels=[],
                    history=[],
                )
            )
        )
        # Generate Ed25519 key for devloopd gates
        key = home / "gate.pem"
        subprocess.run(
            ["openssl", "genpkey", "-algorithm", "ED25519", "-out", key],
            check=True,
            capture_output=True,
        )
        subprocess.run(
            ["openssl", "pkey", "-in", key, "-pubout", "-out", home / "public.pem"],
            check=True,
            capture_output=True,
        )
        env["DEVLOOP_GATE_KEY"] = str(key)
        env["DEVLOOP_GATE_PUBLIC_KEY"] = (home / "public.pem").read_text()
        env.pop("LODY_SESSION_ID", None)

        # Copy fake Lody helper supporting custom tier agent IDs (flash-agent / readonly)
        lody = home / "fake-lody"
        lody.write_text("""#!/usr/bin/env python3
import json, os, sys, time
from pathlib import Path

args = sys.argv[1:]
op = args[1]
if op == "create":
    agent = args[args.index("--agent-config") + 1]
    sid = agent + "-" + str(len(list(Path.cwd().glob("*.prompt"))))
    Path(sid + ".prompt").write_text(args[args.index("--prompt") + 1])
    with open("launches.log", "a") as f:
        f.write(agent + "\\n")
else:
    sid = args[2]
    agent = sid.rsplit("-", 1)[0]
turn = "turn-" + sid
resp = dict(ok=True, sessionId=sid, userTurnId=turn, agentConfigId=agent, workspaceId="workspace", machineId="machine")
if op == "status":
    resp.update(workspace=dict(id="workspace"), agent=dict(agentConfigId=agent), latestUserMsgId=turn, lastHandledUserMsgId=turn)
if op == "history":
    reply = Path("resource.reply" if agent == "readonly" else "impl.reply").read_text()
    resp.update(total=2, entries=[
        dict(role="user", id=turn, text=Path(sid + ".prompt").read_text()),
        dict(role="assistant", text=reply, completedAt=time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime())),
    ])
print(json.dumps(resp))
""")
        lody.chmod(0o700)

        # Pair binaries in one directory for sibling discovery
        bindir = home / "bin"
        bindir.mkdir()
        shutil.copy2(devloop, bindir / "devloop")
        shutil.copy2(devloopd, bindir / "devloopd")

        # Enroll issue #1 as L0 and claim it
        def req(item_id, rev, action, data):
            p = home / f"{item_id}.json"
            p.write_text(json.dumps(dict(v=1, id=item_id, revision=rev, action=action, data=data)))
            return cli("request", "1", str(p), "--wait")

        req("c0", 0, "create", dict(required=["docs"], channels=[], level="L0"))
        req("r1", 1, "ready", {})
        req("cl2", 2, "claim", dict(capabilities=[]))

        cfg = home / "gate-cfg.json"
        cfg.write_text(json.dumps(dict(
            Repository=42, Name="example/project", Issue=1, Label="devloop",
            Workspace="workspace", Machine="machine",
            Agent="standard-agent", Verifier="readonly",
            Agents=dict(fast="flash-agent", standard="standard-agent", verifier="readonly"),
            CLI=[str(lody)],
        )))
        db = home / "gate.sqlite"
        report = home / "report.json"

        # These launch-only steps expect one turn and a budget exit. Polling
        # again before the fixture can publish its reply races the deadline.
        launch_window = ["-budget", "4s", "-poll", "5s"]
        # Step 1: in-progress -> devloopd launches flash-agent (tier=fast for L0!)
        p1 = subprocess.run(
            [bindir / "devloopd", "-config", cfg, "-state", db, "-report", report, *launch_window, "gates"],
            cwd=work, env=env, capture_output=True, text=True,
        )
        assert p1.returncode == 4, (p1.returncode, p1.stderr)
        launches = (work / "launches.log").read_text().splitlines()
        assert launches == ["flash-agent"], launches

        # Publish Gate 2 receipt + check (enters verifying)
        g2file = home / "g2.json"
        g2file.write_text(json.dumps(dict(
            issue=1, gate=2, head=env["HEAD_SHA"], base=env["BASE"], result="passed",
            environment="local", execution="l0-check", harness="ci_only", time="2026-12-16T01:00:00Z",
        )))
        obs2 = cli("receipts", "1", str(g2file))[0]
        req("chk3", 3, "check", dict(generation=1, outcome="docs", pr=2, head=env["HEAD_SHA"], base=env["BASE"], evidence=obs2))
        (work / "impl.reply").write_text(f"example/project issue #1 generation 1 {env['HEAD_SHA']} {obs2['sha256']}")

        # Step 2: verifying -> L0 has gate3.mode=ci_only -> advances straight to in-review with 0 Verifier launches!
        p2 = subprocess.run(
            [bindir / "devloopd", "-config", cfg, "-state", db, "-report", report, "-budget", "10s", "-poll", "1s", "gates"],
            cwd=work, env=env, capture_output=True, text=True,
        )
        assert p2.returncode == 0, (p2.returncode, p2.stderr, report.read_text() if report.exists() else "")
        assert json.loads(report.read_text())["Phase"] == "in-review"
        launches_after = (work / "launches.log").read_text().splitlines()
        assert launches_after == ["flash-agent"], f"expected 0 verifier launches for L0 ci_only, got {launches_after}"

        # Part C: Capability probe gating for mobile/ios/** (requires ios-simulator)
        env["TEST_PATH"] = "mobile/ios/App.swift"
        candidate = work / env["TEST_PATH"]
        candidate.parent.mkdir(parents=True, exist_ok=True)
        candidate.write_text("// fixture")
        git("add", env["TEST_PATH"])
        git("commit", "-qm", "iOS change")
        env["HEAD_SHA"] = git("rev-parse", "HEAD")
        g2file.write_text(json.dumps(dict(json.loads(g2file.read_text()), head=env["HEAD_SHA"])))
        obs2 = cli("receipts", "1", str(g2file))[0]
        # Reset issue to verifying with mobile/ios/App.swift candidate
        state.write_text(json.dumps(dict(number=1, state="open", created_at="2026-12-16T01:00:00Z", labels=[], history=[])))
        req("mc0", 0, "create", dict(required=["ios"], channels=[], level="L2"))
        req("mr1", 1, "ready", {})
        req("mcl2", 2, "claim", dict(capabilities=[]))
        db2 = home / "gate-ios.sqlite"
        cfg_fail_probe = home / "gate-ios-fail.json"
        cfg_fail_probe.write_text(json.dumps(dict(
            Repository=42, Name="example/project", Issue=1, Label="devloop",
            Workspace="workspace", Machine="machine",
            Agent="standard-agent", Verifier="readonly",
            Agents=dict(fast="flash-agent", standard="standard-agent", verifier="readonly"),
            Probes={"ios-simulator": {"check": "exit 1", "offline_ready": True, "timeout_sec": 3}},
            CLI=[str(lody)],
        )))
        # Launch standard-agent in-progress
        launch = subprocess.run(
            [bindir / "devloopd", "-config", cfg_fail_probe, "-state", db2, "-report", report, *launch_window, "gates"],
            cwd=work, env=env, capture_output=True, text=True,
        )
        assert launch.returncode == 4, (launch.returncode, launch.stderr)
        req("mchk3", 3, "check", dict(generation=1, outcome="ios", pr=2, head=env["HEAD_SHA"], base=env["BASE"], evidence=obs2))
        (work / "impl.reply").write_text(f"example/project issue #1 generation 1 {env['HEAD_SHA']} {obs2['sha256']}")

        # Verifying with failing ios-simulator probe -> must stop with capability_unavailable and 0 readonly launches!
        p3 = subprocess.run(
            [bindir / "devloopd", "-config", cfg_fail_probe, "-state", db2, "-report", report, "-budget", "10s", "-poll", "1s", "gates"],
            cwd=work, env=env, capture_output=True, text=True,
        )
        assert p3.returncode == 3, (p3.returncode, p3.stderr)
        assert json.loads(report.read_text())["Phase"] == "capability_unavailable"
        all_launches = (work / "launches.log").read_text().splitlines()
        assert "readonly" not in all_launches, all_launches

        # A private inventory admits Gate 3 only after a booted fixture appears.
        (home / "resources.toml").write_text('[nodes.local]\ntransport="local"\nmax_load=9999\n')
        # The synthetic worker must never contend with a real host reservation.
        env["HOME"] = str(home)
        env["DEVLOOP_HOME"] = str(home)
        env["PATH"] = str(bindir) + os.pathsep + env["PATH"]
        xcrun = bindir / "xcrun"
        devices = {"devices":{"runtime.iOS-18":[dict(udid="fixture",name="Phone",state="Booted",isAvailable=True)]}}
        xcrun.write_text("#!/bin/sh\necho '" + json.dumps(devices) + "'\n")
        xcrun.chmod(0o700)
        commands = home / "commands.json"
        commands.write_text(json.dumps({"ios-sim":["test","-f",env["TEST_PATH"]]}))
        result = run_cmd([bindir / "devloop", "resource", "verify", "--base", env["BASE"],
                          "--head", env["HEAD_SHA"], "--commands", commands, "--out", home / "outputs"],
                         cwd=work, env=env)
        (work / "resource.reply").write_text(json.dumps(dict(
            head=env["HEAD_SHA"], base=env["BASE"], result="passed", environment="fixture",
            execution="isolated", harness="devloop resource verify", checks="file exists",
            findings="offline fixture", resource_receipt=result.stdout.strip())))
        p4 = run_cmd(p3.args, cwd=work, env=env)
        assert json.loads(report.read_text())["Phase"] == "in-review", p4.stderr
        assert "devloop resource verify" in next(work.glob("readonly-*.prompt")).read_text()

        return {
            "l0_ci_only_lane_merged": l0_lane_merged,
            "l0_fast_tier_agent": launches[0],
            "l0_verifier_launches": 0,
            "resource_gate3": "in-review",
            "ios_missing_probe_phase": "capability_unavailable",
            "launches": all_launches,
        }

    return delivery.exercise(devloop, scenario, filename="README.md")


def main():
    root = Path(__file__).resolve().parents[1]
    out = root / "artifacts/e2e" / ("policy-" + secrets.token_hex(5))
    out.mkdir(parents=True)
    devloop = out / "devloop"
    devloopd = out / "devloopd"
    subprocess.run(["go", "build", "-o", devloop, "./cmd/devloop"], cwd=root, check=True)
    subprocess.run(["go", "build", "-o", devloopd, "./cmd/devloopd"], cwd=root, check=True)
    start = time.monotonic()

    cli_result = exercise_policy_cli_and_classification(devloop)
    daemon_result = exercise_l0_ci_only_lane_and_daemon(devloop, devloopd)
    v2_result = exercise_v2_five_tier_and_pr_guards(devloop)

    receipt = dict(
        os=platform.platform(),
        live="not_run",
        result="passed",
        elapsed_ms=int((time.monotonic() - start) * 1000),
        cli_and_classification=cli_result,
        l0_and_probes=daemon_result,
        v2_tiers_and_pr_guards=v2_result,
        devloop_sha256=hashlib.sha256(devloop.read_bytes()).hexdigest(),
        devloopd_sha256=hashlib.sha256(devloopd.read_bytes()).hexdigest(),
        base=subprocess.check_output(["git", "rev-parse", "HEAD"], cwd=root, text=True).strip(),
    )
    receipt_path = out / "receipt.json"
    receipt_path.write_text(json.dumps(receipt, indent=2) + "\n")
    print(receipt_path)


if __name__ == "__main__":
    main()
