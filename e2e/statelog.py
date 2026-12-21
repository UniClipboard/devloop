"""Offline end-to-end acceptance for compact signed DevLoop state logs (single_comment & issue_artifact)."""

import hashlib
import json
import os
from pathlib import Path
import platform
import plistlib
import secrets
import stat
import subprocess
import sys
import tempfile
import time

if not __debug__:
    raise RuntimeError("Assertions required")


def run_cmd(cmd, *, cwd, env, ok=True):
    p = subprocess.run(cmd, cwd=cwd, env=env, capture_output=True, text=True)
    assert (p.returncode == 0) == ok, (cmd, p.returncode, p.stdout, p.stderr)
    return p


def write_fake_gh(path: Path):
    script = r'''#!''' + sys.executable + r'''
import base64
import json
import os
import re
import sys
from pathlib import Path
from urllib.parse import unquote, urlsplit

assert "DEVLOOP_STATE_PRIVATE_KEY" not in os.environ
assert "DEVLOOP_STATE_PUBLIC_KEY" not in os.environ
assert "DEVLOOP_GATE_KEY" not in os.environ
assert "DEVLOOP_CANARY" not in os.environ
assert "LODY_CANARY" not in os.environ
assert "REPO_BOT_TOKEN" not in os.environ
STATE_PATH = Path(os.environ["SL_STATE_FILE"])
REPO = os.environ["REPO_NAME"]


def load_state():
    return json.loads(STATE_PATH.read_text())


def save_state(st):
    STATE_PATH.write_text(json.dumps(st, indent=2))


def fail(msg, code=1):
    sys.stderr.write(msg + "\n")
    sys.exit(code)


def parse_api(args):
    method = "GET"
    fields = []
    use_stdin = False
    endpoint = None
    i = 0
    while i < len(args):
        a = args[i]
        if a in ("-X", "--method"):
            method = args[i + 1]
            i += 2
        elif a in ("-f", "-F"):
            fields.append(args[i + 1])
            i += 2
        elif a == "--input":
            assert args[i + 1] == "-"
            use_stdin = True
            i += 2
        elif a in ("--paginate", "--slurp"):
            i += 1
        elif a.startswith("-"):
            i += 1
        else:
            endpoint = a
            i += 1
    body = json.loads(sys.stdin.read()) if use_stdin else None
    return method, endpoint, fields, body


def main():
    args = sys.argv[1:]
    if not args or args[0] != "api":
        fail("unsupported gh call: " + " ".join(args))
    method, endpoint, fields, body = parse_api(args[1:])
    st = load_state()
    path = urlsplit(endpoint).path

    if path.endswith("/rules/branches/devloop-state"):
        print(json.dumps([dict(type=k) for k in ("update","deletion","non_fast_forward") if k != st.get("missing")]))
        return
    if path.endswith("/git/ref/heads/devloop-state"):
        print(json.dumps(dict(ref="refs/heads/devloop-state",object=dict(type="commit",sha="b"*40))))
        return
    if path.endswith("/git/commits/"+"b"*40):
        print(json.dumps(dict(sha="b"*40,tree=dict(sha="c"*40))))
        return
    if path.endswith("/git/trees/"+"c"*40):
        files = [dict(path="10.json", mode="100644", type="blob", sha=st["blob"])] if "blob" in st else []
        print(json.dumps(dict(sha="c"*40, truncated=st.get("partial", False), tree=files)))
        return
    if "/git/blobs/" in path:
        print(json.dumps(dict(sha=st["blob"], encoding="base64", content=st["content"])))
        return
    if path.endswith("/contents/10.json") and method == "PUT":
        import hashlib
        assert body["branch"] == "devloop-state" and body.get("sha") == st.get("blob")
        st.update(content=body["content"], blob=hashlib.sha1(body["content"].encode()).hexdigest())
        save_state(st)
        print("{}")
        return
    if path == f"repos/{REPO}/contents/.github/devloop.yml":
        pol = st["policy_yaml"]
        print(json.dumps({"content": base64.b64encode(pol.encode()).decode()}))
        return

    if path == f"repos/{REPO}":
        print(json.dumps({"default_branch": "main"}))
        return

    if path == f"repos/{REPO}/pulls" and method == "GET":
        print(json.dumps([[]]))
        return

    m = re.fullmatch(rf"repos/{re.escape(REPO)}/collaborators/([^/]+)/permission", path)
    if m:
        login = unquote(m.group(1))
        perm = "admin" if login == "admin" else "write"
        print(json.dumps({"permission": perm, "user": {"login": login, "type": "User"}}))
        return

    # Issue GET / PATCH
    m = re.fullmatch(rf"repos/{re.escape(REPO)}/issues/(\d+)", path)
    if m:
        n = m.group(1)
        iss = st["issues"][n]
        if method == "PATCH":
            for f in fields:
                k, v = f.split("=", 1)
                iss[k] = v
            save_state(st)
        print(json.dumps({k: v for k, v in iss.items() if k != "history"} | {"comments": len(iss["history"])}))
        return

    # Issue events
    m = re.fullmatch(rf"repos/{re.escape(REPO)}/issues/(\d+)/events", path)
    if m and method == "GET":
        iss = st["issues"][m.group(1)]
        print(json.dumps([iss.get("events", [])]))
        return

    # Issue comments GET / POST
    m = re.fullmatch(rf"repos/{re.escape(REPO)}/issues/(\d+)/comments", path)
    if m:
        n = m.group(1)
        iss = st["issues"][n]
        if method == "GET":
            print(json.dumps([iss["history"]]))
            return
        if method == "POST":
            body_val = ""
            for f in fields:
                if f.startswith("body="):
                    body_val = f[5:]
            st["next_comment_id"] = st.get("next_comment_id", 100) + 1
            now = "2026-12-16T09:00:00Z"
            c = {
                "id": st["next_comment_id"],
                "body": body_val,
                "created_at": now,
                "updated_at": now,
                "user": {"login": "example-devloop[bot]", "type": "Bot", "id": 9001},
                "performed_via_github_app": {"id": 8001},
            }
            iss["history"].append(c)
            save_state(st)
            print(json.dumps(c))
            return

    # Comment PATCH (single_comment rolling update)
    m = re.fullmatch(rf"repos/{re.escape(REPO)}/issues/comments/(\d+)", path)
    if m and method == "PATCH":
        cid = int(m.group(1))
        for iss in st["issues"].values():
            for c in iss["history"]:
                if c["id"] == cid:
                    c["body"] = body["body"]
                    c["updated_at"] = "2026-12-16T09:05:00Z"
                    st["comment_patch_count"] = st.get("comment_patch_count", 0) + 1
                    save_state(st)
                    print(json.dumps(c))
                    return
        fail("HTTP 404: comment not found")

    # Labels
    m = re.fullmatch(rf"repos/{re.escape(REPO)}/issues/(\d+)/labels", path)
    if m and method == "POST":
        iss = st["issues"][m.group(1)]
        existing = {l["name"] for l in iss["labels"]}
        for f in fields:
            if f.startswith("labels[]="):
                name = f.split("=", 1)[1]
                if name not in existing:
                    iss["labels"].append({"name": name})
                    existing.add(name)
                    ev_list = iss.setdefault("events", [])
                    ev_list.append({
                        "id": len(ev_list) + 1,
                        "event": "labeled",
                        "label": {"name": name},
                        "created_at": "2026-12-16T09:05:00Z",
                        "actor": {"login": "example-devloop[bot]", "type": "Bot", "id": 9001},
                        "performed_via_github_app": {"id": 8001},
                    })
        save_state(st)
        print(json.dumps(iss["labels"]))
        return

    m = re.fullmatch(rf"repos/{re.escape(REPO)}/issues/(\d+)/labels/(.+)", path)
    if m and method == "DELETE":
        iss = st["issues"][m.group(1)]
        name = unquote(m.group(2))
        iss["labels"] = [l for l in iss["labels"] if l["name"] != name]
        save_state(st)
        print(json.dumps(iss["labels"]))
        return

    # Issue Artifacts GET / POST / PATCH
    m = re.fullmatch(rf"repos/{re.escape(REPO)}/issues/(\d+)/artifacts", path)
    if m:
        n = m.group(1)
        bucket = st["issue_artifacts"].setdefault(n, {})
        if method == "GET":
            print(json.dumps({"artifacts": list(bucket.values())}))
            return
        if method == "POST":
            st["next_art_num"] = st.get("next_art_num", 0) + 1
            art_num = st["next_art_num"]
            now = "2026-12-16T09:00:00Z"
            art = {
                "id": 5000 + art_num,
                "number": art_num,
                "name": body["name"],
                "type": body["type"],
                "body": body["body"],
                "created_at": now,
                "updated_at": now,
            }
            bucket[str(art_num)] = art
            save_state(st)
            print(json.dumps(art))
            return

    m = re.fullmatch(rf"repos/{re.escape(REPO)}/issues/(\d+)/artifacts/(\d+)", path)
    if m:
        n, art_num = m.group(1), m.group(2)
        bucket = st["issue_artifacts"].setdefault(n, {})
        if art_num not in bucket:
            fail("HTTP 404: artifact not found")
        art = bucket[art_num]
        if method == "GET":
            print(json.dumps(art))
            return
        if method == "PATCH":
            art["body"] = body["body"]
            if "name" in body:
                art["name"] = body["name"]
            art["updated_at"] = "2026-12-16T09:05:00Z"
            st["artifact_patch_count"] = st.get("artifact_patch_count", 0) + 1
            save_state(st)
            print(json.dumps(art))
            return

    fail(f"unhandled endpoint: {method} {endpoint}")


if __name__ == "__main__":
    main()
'''
    path.write_text(script)
    path.chmod(path.stat().st_mode | stat.S_IEXEC)


def make_policy(store: str, notifications: str = "human_only", evidence_store: str = "branch") -> str:
    return f"""version: 1
repository:
  dispatch_label: devloop
  transition_workflow: devloop.yml
  evidence:
    store: {evidence_store}
  state_log:
    store: {store}
    notifications: {notifications}
levels:
  default: L1
  L1:
    policy:
      batch: true
  L3:
    match:
      paths: [".github/devloop.yml"]
    policy:
      gates:
        gate1: required_human
        gate4:
          approve: human
          merge: manual
"""


def gen_rsa_pkcs1(home: Path, prefix: str) -> tuple[str, str]:
    priv = home / f"{prefix}.pem"
    pub = home / f"{prefix}.pub.pem"
    subprocess.run(["openssl", "genrsa", "-traditional", "-out", str(priv), "2048"], check=True, capture_output=True)
    subprocess.run(["openssl", "rsa", "-in", str(priv), "-pubout", "-out", str(pub)], check=True, capture_output=True)
    return priv.read_text(), pub.read_text()


def gen_ed25519(home: Path, prefix: str) -> tuple[str, str]:
    priv = home / f"{prefix}.pem"
    pub = home / f"{prefix}.pub.pem"
    subprocess.run(["openssl", "genpkey", "-algorithm", "ED25519", "-out", str(priv)], check=True, capture_output=True)
    subprocess.run(["openssl", "pkey", "-in", str(priv), "-pubout", "-out", str(pub)], check=True, capture_output=True)
    return priv.read_text(), pub.read_text()


def exercise_state_logs(devloop: Path):
    with tempfile.TemporaryDirectory() as folder:
        home = Path(folder)
        work = home / "work"
        work.mkdir()
        bin_dir = home / "bin"
        bin_dir.mkdir()
        write_fake_gh(bin_dir / "gh")

        rsa_priv, rsa_pub = gen_rsa_pkcs1(home, "app-rsa")
        ed_priv, ed_pub = gen_ed25519(home, "state-ed")
        _, other_pub = gen_ed25519(home, "other-ed")

        repo = "example/project"
        state_file = home / "state.json"

        base_env = dict(
            HOME=str(home),
            PATH=str(bin_dir) + os.pathsep + os.environ["PATH"],
            SL_STATE_FILE=str(state_file),
            REPO_NAME=repo,
            GITHUB_REPOSITORY=repo,
            DEFAULT_BRANCH="main",
            DEVLOOP_BOT_LOGIN="example-devloop[bot]",
            DEVLOOP_BOT_ID="9001",
            DEVLOOP_APP_ID="8001",
            GITHUB_ACTOR="worker",
        )
        base_env.pop("DEVLOOP_POLICY_FILE", None)

        def transition(issue: int, req: dict, *, priv_pem: str, pub_pem: str = "", ok: bool = True):
            e = dict(
                base_env,
                ISSUE=str(issue),
                REQUEST=json.dumps(req),
                DEVLOOP_STATE_PRIVATE_KEY=priv_pem,
                DEVLOOP_STATE_PUBLIC_KEY=pub_pem,
            )
            p = run_cmd([str(devloop), "action", "transition"], cwd=work, env=e, ok=ok)
            return json.loads(p.stdout)

        def status(issue: int, *, pub_pem: str, ok: bool = True):
            e = dict(base_env, DEVLOOP_STATE_PUBLIC_KEY=pub_pem)
            e.pop("DEVLOOP_STATE_PRIVATE_KEY", None)
            p = run_cmd([str(devloop), "--repo", repo, "status", str(issue)], cwd=work, env=e, ok=ok)
            return json.loads(p.stdout)

        # === Scenario 1: single_comment mode with RSA App key + batch + 3x renew + human_only ===
        st = {
            "policy_yaml": make_policy("single_comment", "human_only"),
            "issues": {
                "10": {
                    "number": 10, "state": "open", "created_at": "2026-12-16T08:00:00Z",
                    "user": {"login": "admin", "id": 100},
                    "labels": [{"name": "devloop"}], "history": [],
                }
            },
            "issue_artifacts": {},
        }
        state_file.write_text(json.dumps(st, indent=2))

        state_file.write_text(json.dumps(dict(st,policy_yaml=make_policy("protected_branch"))))
        for rev, action in enumerate(("create","ready","claim")):
            req = dict(v=1,id=str(rev),revision=rev,action=action,data=dict(level="L1",required=["l1"],channels=[],capabilities=[]) if not rev else {})
            transition(10,req,priv_pem="")
            transition(10,req,priv_pem="")
        assert status(10,pub_pem="")["state"]["revision"] == 3
        branch=json.loads(state_file.read_text())
        assert not branch["issues"]["10"]["history"]
        for change in (dict(partial=True),dict(missing="update"),dict(content="e30=")):
            state_file.write_text(json.dumps(dict(branch,**change)))
            status(10,pub_pem="",ok=False)
        state_file.write_text(json.dumps(st))
        # 3-step batch (create + ready + claim) -> 1 rolling comment (1 POST + 2 PATCHes)
        transition(10, {
            "action": "batch",
            "requests": [
                {"v": 1, "id": "b0", "revision": 0, "action": "create", "data": {"level": "L1", "required": ["l1"], "channels": [], "capabilities": []}},
                {"v": 1, "id": "b1", "revision": 1, "action": "ready", "data": {}},
                {"v": 1, "id": "b2", "revision": 2, "action": "claim", "data": {"capabilities": []}},
            ],
        }, priv_pem=rsa_priv)

        # 3 lease renewals -> still 1 comment!
        for rev in (3, 4, 5):
            transition(10, {"v": 1, "id": f"rn-{rev}", "revision": rev, "action": "renew", "data": {"generation": 1}}, priv_pem=rsa_priv)

        # block:dependency -> silent; block:visual -> 1 human notification comment
        transition(10, {"v": 1, "id": "blk-dep", "revision": 6, "action": "block", "data": {"reason": "dependency"}}, priv_pem=rsa_priv)
        transition(10, {"v": 1, "id": "blk-vis", "revision": 7, "action": "block", "data": {"reason": "visual"}}, priv_pem=rsa_priv)

        st_after_sc = json.loads(state_file.read_text())
        comments_10 = st_after_sc["issues"]["10"]["history"]
        assert len(comments_10) == 2, f"expected 1 rolling state comment + 1 visual human notice across 8 revisions, got {len(comments_10)}"
        assert "<!-- unic-devloop-log-v1: " in comments_10[0]["body"]
        assert comments_10[0]["updated_at"] != comments_10[0]["created_at"]
        assert "blocked:visual" in comments_10[1]["body"] and "<!-- unic-devloop" not in comments_10[1]["body"]
        assert st_after_sc["comment_patch_count"] == 7

        # Verify read-only status with ONLY RSA public key!
        st10 = status(10, pub_pem=rsa_pub)
        assert st10["state"]["revision"] == 8 and st10["state"]["blockers"] == ["dependency", "visual"]

        # Security failure matrix on single_comment
        failures = []
        assert "missing DEVLOOP_STATE_PUBLIC_KEY" in status(10, pub_pem="", ok=False)["error"]
        failures.append("missing-public-key")
        assert "invalid state log signature" in status(10, pub_pem=other_pub, ok=False)["error"]
        failures.append("wrong-public-key")

        saved_sc = state_file.read_text()
        st_tamper = json.loads(saved_sc)
        st_tamper["issues"]["10"]["history"][0]["body"] = st_tamper["issues"]["10"]["history"][0]["body"].replace('"worker"', '"evil"', 1)
        state_file.write_text(json.dumps(st_tamper))
        assert "corrupted state log entry" in status(10, pub_pem=rsa_pub, ok=False)["error"]
        failures.append("tampered-single-comment")

        st_dup = json.loads(saved_sc)
        st_dup["issues"]["10"]["history"].append(dict(st_dup["issues"]["10"]["history"][0], id=9999))
        state_file.write_text(json.dumps(st_dup))
        assert "ambiguous state log" in status(10, pub_pem=rsa_pub, ok=False)["error"]
        failures.append("duplicate-state-comment")

        # === Scenario 2: issue_artifact mode (Ed25519) -> 0 state comments! ===
        st_ia = {
            "policy_yaml": make_policy("issue_artifact", "human_only", "artifact"),
            "issues": {
                "20": {
                    "number": 20, "state": "open", "created_at": "2026-12-16T08:00:00Z",
                    "user": {"login": "admin", "id": 100},
                    "labels": [{"name": "devloop"}], "history": [],
                },
                "21": {
                    "number": 21, "state": "open", "created_at": "2026-12-16T08:00:00Z",
                    "user": {"login": "admin", "id": 100},
                    "labels": [{"name": "devloop"}], "history": [],
                },
            },
            "issue_artifacts": {},
        }
        state_file.write_text(json.dumps(st_ia, indent=2))

        transition(20, {"v": 1, "id": "a0", "revision": 0, "action": "create", "data": {"level": "L3", "required": ["core"], "channels": [], "capabilities": []}}, priv_pem=ed_priv)
        # No comment yet after create!
        assert len(json.loads(state_file.read_text())["issues"]["20"]["history"]) == 0

        # Entering planning on L3 -> posts 1 human Gate 1 notice
        transition(20, {"v": 1, "id": "a1", "revision": 1, "action": "plan", "data": {}}, priv_pem=ed_priv)
        transition(20, {"v": 1, "id": "a2", "revision": 2, "action": "block", "data": {"reason": "decision"}}, priv_pem=ed_priv)
        # Idempotent retry must NOT post another human notice!
        transition(20, {"v": 1, "id": "a2", "revision": 2, "action": "block", "data": {"reason": "decision"}}, priv_pem=ed_priv)
        transition(20, {"v": 1, "id": "a3", "revision": 3, "action": "unblock", "data": {"reason": "decision"}}, priv_pem=ed_priv)

        st_after_ia = json.loads(state_file.read_text())
        assert len(st_after_ia["issue_artifacts"]["20"]) == 1
        assert st_after_ia["artifact_patch_count"] == 3
        comments_20 = st_after_ia["issues"]["20"]["history"]
        assert len(comments_20) == 2, f"expected only 2 human notices (L3 plan + blocked:decision), got {len(comments_20)}"
        assert "Gate 1" in comments_20[0]["body"] and "blocked:decision" in comments_20[1]["body"]
        assert all("<!-- unic-devloop" not in c["body"] for c in comments_20)

        st20 = status(20, pub_pem=ed_pub)
        assert st20["state"]["revision"] == 4 and st20["state"]["phase"] == "planning" and st20["state"]["blockers"] == []

        # Tampered issue_artifact fails closed
        saved_ia = state_file.read_text()
        st_ia_tamper = json.loads(saved_ia)
        art_k = next(iter(st_ia_tamper["issue_artifacts"]["20"]))
        st_ia_tamper["issue_artifacts"]["20"][art_k]["body"] = st_ia_tamper["issue_artifacts"]["20"][art_k]["body"].replace('"L3"', '"L0"', 1)
        state_file.write_text(json.dumps(st_ia_tamper))
        assert "corrupted state log entry" in status(20, pub_pem=ed_pub, ok=False)["error"]
        failures.append("tampered-issue-artifact")

        # Dual conflicting state log (comment + artifact) fails closed
        st_dual = json.loads(saved_ia)
        st_dual["issues"]["20"]["history"].append({
            "id": 777, "body": st_dual["issue_artifacts"]["20"][art_k]["body"],
            "created_at": "2026-12-16T09:00:00Z", "updated_at": "2026-12-16T09:00:00Z",
            "user": {"login": "example-devloop[bot]", "type": "Bot", "id": 9001},
            "performed_via_github_app": {"id": 8001},
        })
        state_file.write_text(json.dumps(st_dual))
        assert "ambiguous state log" in status(20, pub_pem=ed_pub, ok=False)["error"]
        failures.append("dual-state-log-conflict")

        # Silent mode: ZERO comments total on Issue #21!
        st_silent = json.loads(saved_ia)
        st_silent["policy_yaml"] = make_policy("issue_artifact", "silent", "artifact")
        state_file.write_text(json.dumps(st_silent))
        transition(21, {"v": 1, "id": "s0", "revision": 0, "action": "create", "data": {"level": "L3", "required": ["core"], "channels": [], "capabilities": []}}, priv_pem=ed_priv)
        transition(21, {"v": 1, "id": "s1", "revision": 1, "action": "plan", "data": {}}, priv_pem=ed_priv)
        transition(21, {"v": 1, "id": "s2", "revision": 2, "action": "block", "data": {"reason": "decision"}}, priv_pem=ed_priv)
        assert len(json.loads(state_file.read_text())["issues"]["21"]["history"]) == 0
        assert status(21, pub_pem=ed_pub)["state"]["revision"] == 3

        # === Scenario 3: Mid-issue cutover from legacy comment_log -> single_comment ===
        st_cut = {
            "policy_yaml": make_policy("comment_log", "human_only"),
            "issues": {
                "30": {
                    "number": 30, "state": "open", "created_at": "2026-12-16T08:00:00Z",
                    "user": {"login": "admin", "id": 100},
                    "labels": [{"name": "devloop"}], "history": [],
                }
            },
            "issue_artifacts": {},
        }
        state_file.write_text(json.dumps(st_cut))
        transition(30, {"v": 1, "id": "l0", "revision": 0, "action": "create", "data": {"level": "L1", "required": ["l1"], "channels": [], "capabilities": []}}, priv_pem="")
        gen_ed25519(home, "gate")
        profile = dict(Name=repo, Repository=9, Issue=30, Label="devloop",
                       Workspace="workspace", Machine="machine", Agent="agent",
                       Verifier="readonly", CLI=[str(home / "disabled")])
        (work / "profile").write_text(json.dumps(profile))
        phases = {}

        def gates(case, key, expected):
            env = dict(base_env, DEVLOOP_GATE_KEY=str(home / "gate.pem"),
                       DEVLOOP_CANARY="deny", LODY_CANARY="deny", REPO_BOT_TOKEN="deny")
            if case == "private_only":
                env["DEVLOOP_STATE_PRIVATE_KEY"] = rsa_priv
            if key:
                env["DEVLOOP_STATE_PUBLIC_KEY"] = key
            report = work / "report.json"
            report.unlink(missing_ok=True)
            p = subprocess.run(
                [devloop.with_name("devloopd"), "-config", "profile", "-state", "gate.sqlite",
                 "-report", report, "-budget", "20s", "gates"],
                cwd=work, env=env, capture_output=True, text=True, timeout=30)
            assert p.returncode == 3, (case, p.returncode, p.stderr)
            phases[case] = json.loads(report.read_text())["Phase"]
            print(case, phases[case], p.stderr.strip(), flush=True)
            assert phases[case] == expected, (case, expected, phases[case])

        assert status(30, pub_pem="")["state"]["phase"] == "triage"
        gates("legacy", "", "triage")
        legacy_snapshot = state_file.read_text()
        # Switch repository policy to single_comment mid-issue!
        st_cut_now = json.loads(state_file.read_text())
        st_cut_now["policy_yaml"] = make_policy("single_comment", "silent")
        state_file.write_text(json.dumps(st_cut_now))
        transition(30, {"v": 1, "id": "l1", "revision": 1, "action": "ready", "data": {}}, priv_pem=rsa_priv)
        phase = status(30, pub_pem=rsa_pub)["state"]["phase"]
        assert phase == "ready", phase
        gates("signed", rsa_pub, phase)
        gates("restart", str(home / "app-rsa.pub.pem"), phase)
        gates("missing", "", "inspection_required")
        gates("wrong", other_pub, "inspection_required")
        gates("private_only", "", "inspection_required")
        assert "missing DEVLOOP_STATE_PUBLIC_KEY" in run_cmd(
            [devloop, "--repo", repo, "status", "30"], cwd=work,
            env=dict(base_env, DEVLOOP_STATE_PRIVATE_KEY=rsa_priv), ok=False).stdout
        for command in (["scan", "--intake", "30"], ["summary", "30"], ["gate-status", "30"]):
            run_cmd([devloop, "--repo", repo, *command], cwd=work,
                    env=dict(base_env, DEVLOOP_STATE_PUBLIC_KEY=rsa_pub))
        assert json.loads(state_file.read_text())["issues"]["30"]["history"][:1] == st_cut_now["issues"]["30"]["history"]
        config = home / ".config/devloop/config.toml"
        config.parent.mkdir(parents=True, exist_ok=True)
        (config.parent / "state.pem").write_text(rsa_pub)
        config.write_text('[repositories."example/other"]\nstate_public_key = "state.pem"\n')
        gates("other_repo", "", "inspection_required")
        config.write_text('[repositories."Example/Project"]\nstate_public_key = "state.pem"\n')
        assert status(30, pub_pem="")["state"]["phase"] == phase
        gates("config", "", phase)
        gates("env_override", other_pub, "inspection_required")
        run_cmd([devloop, "--repo", repo, "status", "30"], cwd=work,
                env=dict(base_env, DEVLOOP_HOME=str(work)), ok=False)
        (config.parent / "state.pem").unlink()
        gates("missing_file", "", "inspection_required")
        config.write_text("[broken")
        assert "config.toml" in status(30, pub_pem="", ok=False)["error"]
        config.unlink()
        launchd = "not_run"
        if sys.platform == "darwin":
            # No system executable can be resolved through this PATH.
            stub = bin_dir / "launchctl"
            stub.write_text("#!/bin/sh\nexit 0\n")
            stub.chmod(0o700)
            (config.parent / "worker.json").write_text(json.dumps(profile))
            launch_env = dict(HOME=str(home), PATH=str(bin_dir), DEVLOOP_STATE_PUBLIC_KEY=rsa_pub,
                              DEVLOOP_STATE_PRIVATE_KEY=rsa_priv)
            args = [devloop, "daemon", "start",
                    "--devloopd", devloop.with_name("devloopd")]
            for _ in range(2):
                info = json.loads(run_cmd(args, cwd=work, env=launch_env).stdout)
                plist = Path(info["plist"])
                assert plist.is_relative_to(home) and info["driver"] == "launchd"
                launch = plistlib.loads(plist.read_bytes())
                assert launch["WorkingDirectory"] == str(config.parent)
                service = launch["EnvironmentVariables"]
                assert service["DEVLOOP_STATE_PUBLIC_KEY"] == rsa_pub
                assert "DEVLOOP_STATE_PRIVATE_KEY" not in service
                launch_env.pop("DEVLOOP_STATE_PUBLIC_KEY", None)
            launchd = "stub_passed"
        # Replay the original two-comment cutover independently.
        state_file.write_text(legacy_snapshot)
        transition(30, {"v": 1, "id": "l1", "revision": 1, "action": "ready", "data": {}}, priv_pem="")
        before = json.loads(state_file.read_text())
        assert len(before["issues"]["30"]["history"]) == 2
        before["policy_yaml"] = make_policy("single_comment", "silent")
        state_file.write_text(json.dumps(before))
        transition(30, {"v": 1, "id": "l2", "revision": 2, "action": "claim", "data": {"capabilities": []}}, priv_pem=rsa_priv)
        transition(30, {"v": 1, "id": "l3", "revision": 3, "action": "renew", "data": {"generation": 1}}, priv_pem=rsa_priv)
        transition(30, {"v": 1, "id": "l4", "revision": 4, "action": "renew", "data": {"generation": 1}}, priv_pem=rsa_priv)

        st_cut_final = json.loads(state_file.read_text())
        history = st_cut_final["issues"]["30"]["history"]
        assert len(history) == 3 and history[:2] == before["issues"]["30"]["history"]
        st30 = status(30, pub_pem=rsa_pub)
        assert st30["state"]["revision"] == 5 and st30["state"]["phase"] == "in-progress"

        return {
            "protected_branch_keyless_revisions": 3,
            "daemon_phases": phases,
            "launchd_plist": launchd,
            "gh_state_keys_absent": True,
            "single_comment_rsa_revisions": 8,
            "single_comment_total_comments": 2,
            "issue_artifact_ed25519_revisions": 4,
            "issue_artifact_state_comments": 0,
            "issue_artifact_human_notices": 2,
            "silent_mode_total_comments": 0,
            "mid_issue_legacy_cutover_revisions": 5,
            "failure_cases": failures,
        }


def main():
    root = Path(__file__).resolve().parents[1]
    out = root / "artifacts/e2e" / ("statelog-" + secrets.token_hex(5))
    out.mkdir(parents=True)
    devloop = out / "devloop"
    subprocess.run(["go", "build", "-o", devloop, "./cmd/devloop"], cwd=root, check=True)
    daemon = out / "devloopd"
    subprocess.run(["go", "build", "-o", daemon, "./cmd/devloopd"], cwd=root, check=True)
    print(out.name, flush=True)
    start = time.monotonic()

    result = exercise_state_logs(devloop)

    receipt = dict(
        os=platform.platform(),
        live="not_run",
        result="passed",
        elapsed_ms=int((time.monotonic() - start) * 1000),
        state_log=result,
        devloopd_sha256=hashlib.sha256(daemon.read_bytes()).hexdigest(),
        devloop_sha256=hashlib.sha256(devloop.read_bytes()).hexdigest(),
        base=subprocess.check_output(["git", "rev-parse", "HEAD"], cwd=root, text=True).strip(),
    )
    receipt_path = out / "receipt.json"
    receipt_path.write_text(json.dumps(receipt, indent=2) + "\n")
    print(receipt_path)


if __name__ == "__main__":
    main()
