"""Offline end-to-end acceptance for GitHub PR/Issue Artifacts evidence storage."""

import hashlib
import json
import os
from pathlib import Path
import platform
import secrets
import shutil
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
from urllib.parse import parse_qs, unquote, urlsplit

STATE_PATH = Path(os.environ["ART_STATE_FILE"])
HEAD_SHA = os.environ["HEAD_SHA"]
BASE_SHA = os.environ["BASE_SHA"]
MERGE_SHA = os.environ["MERGE_SHA"]
REPO = os.environ["REPO_NAME"]
ACTOR = os.environ.get("FAKE_ACTOR", "worker")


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
    jq = None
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
        elif a == "--jq":
            jq = args[i + 1]
            i += 2
        elif a in ("--paginate", "--slurp"):
            i += 1
        elif a.startswith("-"):
            i += 1
        else:
            endpoint = a
            i += 1
    body = None
    if use_stdin:
        body = json.loads(sys.stdin.read())
    return method, endpoint, fields, body, jq


def main():
    args = sys.argv[1:]
    if not args:
        fail("missing args")
    if args[0] == "pr" and args[1] == "view":
        pr_num = int(args[2])
        st = load_state()
        pr = dict(st["prs"][str(pr_num)])
        pr.setdefault("closingIssuesReferences", [])
        pr.setdefault("reviewDecision", "APPROVED")
        pr.setdefault("mergeStateStatus", "CLEAN")
        pr.setdefault("mergeCommit", {"oid": MERGE_SHA} if pr["state"] == "MERGED" else None)
        pr.setdefault("statusCheckRollup", [
            {"name": "PR checks / test", "status": "COMPLETED", "conclusion": "SUCCESS", "isRequired": True}
        ])
        print(json.dumps(pr))
        return
    if args[0] != "api":
        fail("unsupported gh subcommand: " + " ".join(args))

    method, endpoint, fields, body, jq = parse_api(args[1:])
    st = load_state()

    if endpoint == "user":
        if jq == ".login":
            print(ACTOR)
        else:
            print(json.dumps({"login": ACTOR}))
        return

    if endpoint == "graphql":
        pr_num = None
        for f in fields:
            if f.startswith("number="):
                pr_num = int(f.split("=", 1)[1])
        pr = st["prs"][str(pr_num)]
        resp = {
            "data": {
                "repository": {
                    "pullRequest": {
                        "number": pr_num,
                        "state": pr["state"],
                        "isDraft": pr.get("isDraft", False),
                        "mergeStateStatus": "CLEAN",
                        "headRefName": "feat/demo",
                        "headRefOid": pr["headRefOid"],
                        "baseRefName": pr["baseRefName"],
                        "baseRefOid": pr["baseRefOid"],
                        "mergeCommit": {"oid": MERGE_SHA} if pr["state"] == "MERGED" else None,
                        "commits": {"nodes": [{"commit": {"oid": pr["headRefOid"]}}]},
                        "closingIssuesReferences": {"nodes": []},
                        "files": {"nodes": [{"path": "internal/demo/a.go"}], "pageInfo": {"hasNextPage": False, "endCursor": None}},
                        "reviews": {"nodes": [], "pageInfo": {"hasNextPage": False, "endCursor": None}},
                        "statusCheckRollup": {
                            "contexts": {
                                "nodes": [
                                    {
                                        "__typename": "CheckRun",
                                        "name": "PR checks / test",
                                        "status": "COMPLETED",
                                        "conclusion": "SUCCESS",
                                        "isRequired": True,
                                        "checkSuite": {
                                            "workflowRun": {
                                                "databaseId": 777,
                                                "workflow": {"name": "PR checks", "path": ".github/workflows/pr-checks.yml"},
                                            }
                                        },
                                    }
                                ]
                            }
                        },
                    }
                }
            }
        }
        pull = resp["data"]["repository"]["pullRequest"]
        rollup = pull.pop("statusCheckRollup")
        rollup["contexts"].update(totalCount=1, pageInfo=dict(hasNextPage=False))
        pull["commits"]["nodes"][0]["commit"]["statusCheckRollup"] = rollup
        print(json.dumps([resp] if "--slurp" in args else resp))
        return

    parsed = urlsplit(endpoint)
    path = parsed.path
    qs = parse_qs(parsed.query)

    # Policy contents endpoint
    if path == f"repos/{REPO}/contents/.github/devloop.yml":
        pol = st.get("policy_yaml")
        if pol is None:
            fail("HTTP 404: Not Found")
        print(json.dumps({"content": base64.b64encode(pol.encode()).decode()}))
        return

    # Repo info
    if path == f"repos/{REPO}":
        print(json.dumps({"default_branch": "main"}))
        return

    # Open pulls list (used by related check during create)
    if path == f"repos/{REPO}/pulls" and method == "GET":
        print(json.dumps([[]]))
        return

    # Single PR metadata + files (used by evaluateCandidate)
    m = re.fullmatch(rf"repos/{re.escape(REPO)}/pulls/(\d+)", path)
    if m and method == "GET":
        pr = st["prs"][m.group(1)]
        print(json.dumps({
            "number": int(m.group(1)),
            "state": pr["state"].lower(),
            "changed_files": 1,
            "user": {"login": "worker"},
            "head": {"ref": "feat/demo", "sha": pr["headRefOid"], "repo": {"full_name": REPO}},
            "base": {"ref": pr["baseRefName"], "sha": pr["baseRefOid"], "repo": {"full_name": REPO}},
        }))
        return

    m = re.fullmatch(rf"repos/{re.escape(REPO)}/pulls/(\d+)/files", path)
    if m and method == "GET":
        print(json.dumps([[{"filename": "internal/demo/a.go", "status": "modified"}]]))
        return

    # Issue events (used by labelEvents when checking holds/cutover)
    if re.fullmatch(rf"repos/{re.escape(REPO)}/issues/(\d+)/events", path) and method == "GET":
        print(json.dumps([[]]))
        return

    if path == f"repos/{REPO}/branches/main":
        print(json.dumps(dict(protection=dict(required_status_checks=dict(contexts=["PR checks / test"])))))
        return
    if path == f"repos/{REPO}/rules/branches/main" and "--slurp" in args:
        print(json.dumps([[]]))
        return
    # Branch protection / rules
    if path in (f"repos/{REPO}/rules/branches/main", f"repos/{REPO}/branches/main/protection/required_status_checks"):
        if path.endswith("required_status_checks"):
            print(json.dumps({"contexts": ["PR checks / test"]}))
        else:
            print(json.dumps([]))
        return

    # Collaborator permissions
    m = re.fullmatch(rf"repos/{re.escape(REPO)}/collaborators/([^/]+)/permission", path)
    if m:
        login = unquote(m.group(1))
        perm = "admin" if login == "admin" else "write"
        print(json.dumps({"permission": perm, "user": {"login": login, "type": "User"}}))
        return

    # Git blob (for legacy branch coexistence tests)
    m = re.fullmatch(rf"repos/{re.escape(REPO)}/git/blobs/([0-9a-f]{{40}})", path)
    if m:
        blob = st.get("blobs", {}).get(m.group(1))
        if blob is None:
            fail("HTTP 404: blob not found")
        print(json.dumps({"content": base64.b64encode(blob.encode()).decode()}))
        return

    # Compare commits (for publish/release)
    m = re.fullmatch(rf"repos/{re.escape(REPO)}/compare/([0-9a-f]{{40}})\.\.\.([0-9a-f]{{40}})", path)
    if m:
        print(json.dumps({"status": "identical"}))
        return

    # Releases/tags + commit lookup
    m = re.fullmatch(rf"repos/{re.escape(REPO)}/releases/tags/(.+)", path)
    if m:
        tag = unquote(m.group(1))
        print(json.dumps({"published_at": "2026-12-16T10:00:00Z", "draft": False, "tag_name": tag}))
        return
    m = re.fullmatch(rf"repos/{re.escape(REPO)}/commits/(.+)", path)
    if m:
        print(json.dumps({"sha": MERGE_SHA}))
        return

    # Issue endpoints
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
            now = "2026-12-16T09:30:00Z"
            c = {
                "id": len(iss["history"]) + 1,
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

    m = re.fullmatch(rf"repos/{re.escape(REPO)}/issues/(\d+)/labels", path)
    if m:
        n = m.group(1)
        iss = st["issues"][n]
        if method == "POST":
            existing = {l["name"] for l in iss["labels"]}
            for f in fields:
                if f.startswith("labels[]="):
                    name = f.split("=", 1)[1]
                    if name not in existing:
                        iss["labels"].append({"name": name})
                        existing.add(name)
            save_state(st)
            print(json.dumps(iss["labels"]))
            return

    m = re.fullmatch(rf"repos/{re.escape(REPO)}/issues/(\d+)/labels/(.+)", path)
    if m:
        n = m.group(1)
        name = unquote(m.group(2))
        iss = st["issues"][n]
        iss["labels"] = [l for l in iss["labels"] if l["name"] != name]
        save_state(st)
        print(json.dumps(iss["labels"]))
        return

    # PR Artifacts API
    if os.environ.get("FAIL_ARTIFACTS_FORBIDDEN") == "1" and "/artifacts" in path:
        fail("HTTP 403: Pull request artifacts are not enabled for this repository")

    m = re.fullmatch(rf"repos/{re.escape(REPO)}/pulls/(\d+)/artifacts", path)
    if m and method == "GET":
        pr_num = m.group(1)
        commit_filter = qs.get("commit_oid", ["current"])[0]
        bucket = st["pr_artifacts"].get(pr_num, {})
        items = []
        for art in bucket.values():
            if commit_filter == "all" or art.get("commit_oid") == commit_filter:
                items.append({k: v for k, v in art.items() if k != "versions"})
        print(json.dumps(items))
        return

    m = re.fullmatch(rf"repos/{re.escape(REPO)}/pulls/(\d+)/artifacts/([^/]+)", path)
    if m:
        pr_num, ident = m.group(1), unquote(m.group(2))
        bucket = st["pr_artifacts"].setdefault(pr_num, {})
        if method == "GET":
            if not ident.isdigit() or ident not in bucket:
                fail("HTTP 404: artifact not found")
            art = bucket[ident]
            # Wrap PR artifact GET in {"artifact": ..., "versions": [...]} to exercise unwrapArtifact.
            print(json.dumps({"artifact": {k: v for k, v in art.items() if k != "versions"}, "versions": art.get("versions", [])}))
            return
        if method == "PUT":
            if ident.isdigit():
                fail("HTTP 422: name cannot be purely numeric")
            written_body = body["body"]
            if os.environ.get("CORRUPT_ON_WRITE") == "1":
                written_body = written_body + "\n"
            now = "2026-12-16T09:30:00Z"
            existing_num = None
            for num_k, existing in bucket.items():
                if existing["name"] == ident:
                    existing_num = num_k
                    break
            if existing_num is None:
                st["next_art_num"] = st.get("next_art_num", 0) + 1
                num_val = st["next_art_num"]
                art = {
                    "id": 1000 + num_val,
                    "number": num_val,
                    "name": ident,
                    "type": body["type"],
                    "body": written_body,
                    "commit_oid": body.get("commit_oid"),
                    "created_at": now,
                    "updated_at": now,
                    "versions": [{"version": 1, "created_at": now}],
                }
                bucket[str(num_val)] = art
            else:
                art = bucket[existing_num]
                art["body"] = written_body
                art["commit_oid"] = body.get("commit_oid")
                art["updated_at"] = "2026-12-16T09:35:00Z"
                art.setdefault("versions", []).append({"version": len(art["versions"]) + 1, "created_at": art["updated_at"]})
            st["write_count"] = st.get("write_count", 0) + 1
            save_state(st)
            print(json.dumps({k: v for k, v in art.items() if k != "versions"}))
            return

    # Issue Artifacts API
    m = re.fullmatch(rf"repos/{re.escape(REPO)}/issues/(\d+)/artifacts", path)
    if m:
        issue_num = m.group(1)
        bucket = st["issue_artifacts"].setdefault(issue_num, {})
        if method == "GET":
            items = [{k: v for k, v in art.items() if k != "versions"} for art in bucket.values()]
            print(json.dumps({"artifacts": items}))
            return
        if method == "POST":
            written_body = body["body"]
            if os.environ.get("CORRUPT_ON_WRITE") == "1":
                written_body = written_body + "\n"
            now = "2026-12-16T09:30:00Z"
            st["next_issue_art_num"] = st.get("next_issue_art_num", 0) + 1
            num_val = st["next_issue_art_num"]
            art = {
                "id": 2000 + num_val,
                "number": num_val,
                "name": body["name"],
                "type": body["type"],
                "body": written_body,
                "created_at": now,
                "updated_at": now,
                "versions": [{"version": 1, "created_at": now}],
            }
            bucket[str(num_val)] = art
            st["write_count"] = st.get("write_count", 0) + 1
            save_state(st)
            print(json.dumps({k: v for k, v in art.items() if k != "versions"}))
            return

    m = re.fullmatch(rf"repos/{re.escape(REPO)}/issues/(\d+)/artifacts/(\d+)", path)
    if m and method == "GET":
        issue_num, art_num = m.group(1), m.group(2)
        bucket = st["issue_artifacts"].get(issue_num, {})
        if art_num not in bucket:
            fail("HTTP 404: issue artifact not found")
        art = bucket[art_num]
        print(json.dumps(art))
        return

    fail(f"unhandled endpoint: {method} {endpoint}")


if __name__ == "__main__":
    main()
'''
    path.write_text(script)
    path.chmod(path.stat().st_mode | stat.S_IEXEC)


def sign_scope(priv_pem: Path, scope: dict) -> str:
    msg = b"devloop/gate3/v1\x00" + json.dumps(scope, separators=(",", ":")).encode()
    with tempfile.NamedTemporaryFile(delete=False) as mf, tempfile.NamedTemporaryFile(delete=False) as sf:
        mf.write(msg)
        msg_path, sig_path = Path(mf.name), Path(sf.name)
    try:
        subprocess.run(
            ["openssl", "pkeyutl", "-sign", "-inkey", str(priv_pem), "-rawin", "-in", str(msg_path), "-out", str(sig_path)],
            check=True,
            capture_output=True,
        )
        return sig_path.read_bytes().hex()
    finally:
        msg_path.unlink(missing_ok=True)
        sig_path.unlink(missing_ok=True)


def exercise_artifacts(devloop: Path):
    with tempfile.TemporaryDirectory() as folder:
        home = Path(folder)
        work = home / "noworktree"  # Intentionally NOT a Git repository!
        work.mkdir()
        bin_dir = home / "bin"
        bin_dir.mkdir()
        write_fake_gh(bin_dir / "gh")

        # Generate Ed25519 keypair for Gate 3 session_proof testing.
        priv_pem = home / "gate.pem"
        pub_pem = home / "public.pem"
        subprocess.run(["openssl", "genpkey", "-algorithm", "ED25519", "-out", str(priv_pem)], check=True, capture_output=True)
        subprocess.run(["openssl", "pkey", "-in", str(priv_pem), "-pubout", "-out", str(pub_pem)], check=True, capture_output=True)

        head_sha = "1" * 40
        base_sha = "2" * 40
        merge_sha = "3" * 40
        repo = "example/project"

        artifact_policy_yaml = """version: 1
repository:
  dispatch_label: devloop
  transition_workflow: devloop.yml
  evidence:
    store: artifact
    issue_fallback: none
levels:
  default: L1
  L2:
    match:
      paths: ["internal/**"]
    policy:
      gates:
        gate1: on_plan
        gate2:
          mode: local_cmd
        gate3:
          mode: independent
        gate4:
          approve: auto
          merge: auto_squash
  L3:
    match:
      paths: [".github/devloop.yml"]
    policy:
      gates:
        gate4:
          merge: manual
ci:
  required_workflows:
    - name: "PR checks"
      path: ".github/workflows/pr-checks.yml"
"""

        state_file = home / "state.json"
        initial_state = {
            "policy_yaml": artifact_policy_yaml,
            "issues": {
                "17": {
                    "number": 17,
                    "state": "open",
                    "created_at": "2026-12-16T08:00:00Z",
                    "user": {"login": "admin", "id": 100},
                    "labels": [{"name": "devloop"}],
                    "history": [],
                }
            },
            "prs": {
                "42": {
                    "number": 42,
                    "state": "OPEN",
                    "isDraft": False,
                    "headRefOid": head_sha,
                    "baseRefOid": base_sha,
                    "baseRefName": "main",
                }
            },
            "pr_artifacts": {},
            "issue_artifacts": {},
            "blobs": {},
            "write_count": 0,
        }
        state_file.write_text(json.dumps(initial_state, indent=2))

        env = dict(
            os.environ,
            PATH=str(bin_dir) + os.pathsep + os.environ["PATH"],
            ART_STATE_FILE=str(state_file),
            HEAD_SHA=head_sha,
            BASE_SHA=base_sha,
            MERGE_SHA=merge_sha,
            REPO_NAME=repo,
            GITHUB_REPOSITORY=repo,
            DEFAULT_BRANCH="main",
            DEVLOOP_BOT_LOGIN="example-devloop[bot]",
            DEVLOOP_BOT_ID="9001",
            DEVLOOP_APP_ID="8001",
            DEVLOOP_GATE_PUBLIC_KEY=pub_pem.read_text(),
            ISSUE="17",
            GITHUB_ACTOR="worker",
            FAKE_ACTOR="worker",
        )
        env.pop("DEVLOOP_POLICY_FILE", None)

        def cli(*args, ok=True, extra_env=None):
            e = dict(env, **(extra_env or {}))
            p = run_cmd([str(devloop), "--repo", repo, *args], cwd=work, env=e, ok=ok)
            return json.loads(p.stdout)

        def transition(req, *, actor="worker", ok=True, extra_env=None):
            e = dict(env, GITHUB_ACTOR=actor, FAKE_ACTOR=actor, REQUEST=json.dumps(req), **(extra_env or {}))
            p = run_cmd([str(devloop), "action", "transition"], cwd=work, env=e, ok=ok)
            return json.loads(p.stdout)

        # 1. Create -> Plan -> Ready (Gate 1 Issue Artifact, type=plan) -> Claim
        transition({"v": 1, "id": "ev-0", "revision": 0, "action": "create", "data": {"level": "L2", "required": ["core"], "channels": ["stable"], "capabilities": []}})
        transition({"v": 1, "id": "ev-1", "revision": 1, "action": "plan", "data": {}})

        g1_file = work / "gate1.json"
        g1_file.write_text(json.dumps({
            "issue": 17, "gate": 1, "head": head_sha, "base": base_sha,
            "result": "passed", "time": "2026-12-16T09:00:00Z",
            "environment": "darwin", "execution": "plan-1", "harness": "planning",
        }))
        g1_obs = cli("receipts", "17", str(g1_file))[0]
        assert g1_obs["store"] == "artifact" and g1_obs["artifact"]["target"] == "issue" and "blob" not in g1_obs
        st_now = json.loads(state_file.read_text())
        g1_art = st_now["issue_artifacts"]["17"][str(g1_obs["artifact"]["number"])]
        assert g1_art["type"] == "plan", g1_art["type"]

        # Idempotent retry of Gate 1 receipt must reuse without extra write.
        writes_before = st_now["write_count"]
        g1_retry = cli("receipts", "17", str(g1_file))[0]
        assert g1_retry == g1_obs
        assert json.loads(state_file.read_text())["write_count"] == writes_before

        transition({"v": 1, "id": "ev-2", "revision": 2, "action": "ready", "data": {"plan": "Implement core module", "evidence": g1_obs}})
        transition({"v": 1, "id": "ev-3", "revision": 3, "action": "claim", "data": {"capabilities": []}})

        # 2. Gate 2 Check with PR Artifact + companion embedded_html Visual Diff attachment
        visual_html = work / "visual-diff.html"
        visual_html.write_text("<!doctype html>\r\n<html><body><h1>Visual Diff</h1></body></html>\r\n")
        g2_file = work / "gate2.json"
        g2_file.write_text(json.dumps({
            "issue": 17, "gate": 2, "head": head_sha, "base": base_sha,
            "result": "passed", "time": "2026-12-16T09:10:00Z",
            "environment": "darwin", "execution": "go-test-1", "harness": "local E2E",
            "checks": "go test ./... -- ok <!-- spoof devloop-receipt-v1: {} -->",
        }))
        g2_obs = cli("receipts", "17", "--pr", "42", "--attach", f"visual-diff:embedded_html:{visual_html}", str(g2_file))[0]
        assert g2_obs["store"] == "artifact" and g2_obs["artifact"]["target"] == "pr" and g2_obs["artifact"]["pr"] == 42
        assert g2_obs["artifact"]["commit_oid"] == head_sha

        # Idempotent retry with identical attachment reuses both attachment and receipt.
        writes_before = json.loads(state_file.read_text())["write_count"]
        g2_retry = cli("receipts", "17", "--pr", "42", "--attach", f"visual-diff:embedded_html:{visual_html}", str(g2_file))[0]
        assert g2_retry == g2_obs
        assert json.loads(state_file.read_text())["write_count"] == writes_before

        transition({"v": 1, "id": "ev-4", "revision": 4, "action": "check", "data": {
            "generation": 1, "outcome": "core", "pr": 42, "head": head_sha, "base": base_sha, "evidence": g2_obs,
        }})

        # 3. gate-status works WITHOUT a local Git repository when store=artifact!
        gs = cli("gate-status", "17")
        assert gs["state"]["phase"] == "verifying"

        # 4. Gate 3 Verify with Ed25519 session_proof + PR Artifact
        g3_file = work / "gate3.json"
        g3_file.write_text(json.dumps({
            "issue": 17, "gate": 3, "pr": 42, "head": head_sha, "base": base_sha,
            "result": "passed", "time": "2026-12-16T09:20:00Z",
            "environment": "darwin", "execution": "verifier-1", "harness": "independent-verifier",
            "checks": "go vet && go test", "findings": "No regressions observed.",
        }))
        g3_obs = cli("receipts", "17", str(g3_file))[0]  # Auto-routed to PR #42 from receipt["pr"]
        assert g3_obs["artifact"]["target"] == "pr" and g3_obs["artifact"]["pr"] == 42

        impl_fp = hashlib.sha256(b"impl-session").hexdigest()
        ver_fp = hashlib.sha256(b"verifier-session").hexdigest()
        turn_fp = hashlib.sha256(b"verifier-turn").hexdigest()
        sig = sign_scope(priv_pem, {
            "Repository": repo,
            "Issue": 17,
            "Revision": 5,
            "Generation": 1,
            "PR": 42,
            "Base": base_sha,
            "Head": head_sha,
            "Gate2": g2_obs["sha256"],
            "Gate3": g3_obs["sha256"],
            "Result": "passed",
            "Implementer": impl_fp,
            "Verifier": ver_fp,
            "Turn": turn_fp,
        })
        proof = {"implementer": impl_fp, "verifier": ver_fp, "turn": turn_fp, "signature": sig}

        # --- Failure matrix checks BEFORE confirming Gate 3 ---
        failure_cases = []
        saved_before_g3 = state_file.read_text()

        def expect_reject(case, expected_err, req_obj, *, mutate_state=None, extra=None):
            state_file.write_text(saved_before_g3)
            if mutate_state:
                st_m = json.loads(state_file.read_text())
                mutate_state(st_m)
                state_file.write_text(json.dumps(st_m))
            res = transition(req_obj, ok=False, extra_env=extra)
            assert expected_err in res["error"], (case, expected_err, res)
            failure_cases.append(case)

        valid_g3_req = {"v": 1, "id": "ev-5", "revision": 5, "action": "verify", "data": {
            "generation": 1, "session_proof": proof, "evidence": g3_obs,
        }}

        # F1: Deleted / missing artifact (404)
        def del_g3(st_m):
            del st_m["pr_artifacts"]["42"][str(g3_obs["artifact"]["number"])]
        expect_reject("deleted-artifact", "GitHub request failed", valid_g3_req, mutate_state=del_g3)

        # F2: Edited artifact body (sha256 mismatch)
        def edit_body(st_m):
            st_m["pr_artifacts"]["42"][str(g3_obs["artifact"]["number"])]["body"] += " tampered"
        expect_reject("edited-body-sha256", "receipt mismatch", valid_g3_req, mutate_state=edit_body)

        # F3: Edited artifact timestamps / multiple versions
        def edit_ts(st_m):
            st_m["pr_artifacts"]["42"][str(g3_obs["artifact"]["number"])]["updated_at"] = "2026-12-16T09:59:00Z"
        expect_reject("edited-timestamp", "edited artifact", valid_g3_req, mutate_state=edit_ts)

        def multi_ver(st_m):
            st_m["pr_artifacts"]["42"][str(g3_obs["artifact"]["number"])]["versions"].append({"version": 2})
        expect_reject("multiple-versions", "edited artifact", valid_g3_req, mutate_state=multi_ver)

        # F4: Wrong PR number / commit_oid mismatch
        wrong_pr_obs = json.loads(json.dumps(g3_obs))
        wrong_pr_obs["artifact"]["pr"] = 99
        expect_reject("wrong-pr", "PR artifact required", {
            "v": 1, "id": "ev-5", "revision": 5, "action": "verify", "data": {"generation": 1, "session_proof": proof, "evidence": wrong_pr_obs},
        })

        def wrong_commit(st_m):
            st_m["pr_artifacts"]["42"][str(g3_obs["artifact"]["number"])]["commit_oid"] = "9" * 40
        expect_reject("stale-commit-oid", "stale or wrong artifact scope", valid_g3_req, mutate_state=wrong_commit)

        # F5: Issue artifact submitted for Gate 3 verify
        issue_g3_obs = json.loads(json.dumps(g3_obs))
        issue_g3_obs["artifact"] = {"target": "issue", "number": g1_obs["artifact"]["number"], "name": g1_obs["artifact"]["name"]}
        expect_reject("issue-artifact-for-gate3", "PR artifact required", {
            "v": 1, "id": "ev-5", "revision": 5, "action": "verify", "data": {"generation": 1, "session_proof": proof, "evidence": issue_g3_obs},
        })

        # F6: Legacy blob submitted when store=artifact + issue_fallback=none
        blob_obs = {
            "blob": "4" * 40, "sha256": g3_obs["sha256"], "head": head_sha, "base": base_sha,
            "result": "passed", "time": "2026-12-16T09:20:00Z",
            "environment": "darwin", "execution": "verifier-1", "harness": "independent-verifier",
        }
        expect_reject("legacy-blob-rejected", "unsupported evidence store", {
            "v": 1, "id": "ev-5", "revision": 5, "action": "verify", "data": {"generation": 1, "session_proof": proof, "evidence": blob_obs},
        })

        # F7: Companion HTML visual diff attachment tampered -> gate-status re-verifying Gate 2 fails closed!
        state_file.write_text(saved_before_g3)
        st_att = json.loads(state_file.read_text())
        att_num = next(k for k, v in st_att["pr_artifacts"]["42"].items() if v["type"] == "embedded_html")
        st_att["pr_artifacts"]["42"][att_num]["body"] += "<!-- hacked -->"
        state_file.write_text(json.dumps(st_att))
        res_att = cli("gate-status", "17", ok=False)
        assert "attachment mismatch" in res_att["error"], res_att
        failure_cases.append("tampered-attachment")

        # F8: Name collision with different content on publish -> receipt conflict
        state_file.write_text(saved_before_g3)
        st_col = json.loads(state_file.read_text())
        st_col["pr_artifacts"]["42"][str(g3_obs["artifact"]["number"])]["body"] = "corrupted-collision"
        state_file.write_text(json.dumps(st_col))
        res_col = cli("receipts", "17", str(g3_file), ok=False)
        assert "receipt conflict" in res_col["error"], res_col
        failure_cases.append("receipt-conflict")

        # F9: Server alters bytes on write -> read-after-write check fails closed (changed receipt)
        state_file.write_text(saved_before_g3)
        g3_new = work / "gate3-corrupt.json"
        g3_new.write_text(json.dumps({
            "issue": 17, "gate": 3, "pr": 42, "head": head_sha, "base": base_sha,
            "result": "passed", "time": "2026-12-16T09:21:00Z",
            "environment": "darwin", "execution": "verifier-2", "harness": "independent-verifier",
        }))
        res_corrupt = cli("receipts", "17", str(g3_new), ok=False, extra_env={"CORRUPT_ON_WRITE": "1"})
        assert "changed receipt" in res_corrupt["error"], res_corrupt
        failure_cases.append("read-after-write-changed")

        # F10: Preview API disabled (403)
        state_file.write_text(saved_before_g3)
        res_403 = cli("receipts", "17", str(g3_new), ok=False, extra_env={"FAIL_ARTIFACTS_FORBIDDEN": "1"})
        assert "GitHub request failed" in res_403["error"], res_403
        failure_cases.append("api-forbidden")

        # Restore clean state and complete Gate 3 -> Gate 4 -> Merge -> Publish -> Release!
        state_file.write_text(saved_before_g3)
        transition(valid_g3_req)

        # Gate 4 Approve (PR Artifact) + Merge
        g4_file = work / "gate4.json"
        g4_file.write_text(json.dumps({
            "issue": 17, "gate": 4, "pr": 42, "head": head_sha, "base": base_sha,
            "result": "passed", "time": "2026-12-16T09:25:00Z",
            "environment": "GitHub", "execution": "delivery-1", "harness": "delivery",
        }))
        g4_obs = cli("receipts", "17", str(g4_file))[0]
        transition({"v": 1, "id": "ev-6", "revision": 6, "action": "approve", "data": {"generation": 1, "evidence": g4_obs}})

        st_m = json.loads(state_file.read_text())
        st_m["prs"]["42"]["state"] = "MERGED"
        state_file.write_text(json.dumps(st_m))
        transition({"v": 1, "id": "ev-7", "revision": 7, "action": "merge", "data": {"generation": 1, "commit": merge_sha}})

        # Publish + Release via Issue Artifacts
        pub_file = work / "publish.json"
        pub_file.write_text(json.dumps({
            "issue": 17, "action": "publish", "result": "passed",
            "product": "devloop", "platform": "darwin", "channel": "stable",
            "source": merge_sha, "version": "v1.0.0", "provider": "github",
            "time": "2026-12-16T10:00:00Z", "environment": "GitHub", "execution": "pub-1", "harness": "release",
        }))
        pub_obs = cli("receipts", "17", str(pub_file))[0]
        assert pub_obs["artifact"]["target"] == "issue"
        transition({"v": 1, "id": "ev-8", "revision": 8, "action": "publish", "data": {
            "product": "devloop", "platform": "darwin", "channel": "stable",
            "source": merge_sha, "version": "v1.0.0", "provider": "github", "evidence": pub_obs,
        }}, actor="admin")

        rel_file = work / "release.json"
        rel_file.write_text(json.dumps({
            "issue": 17, "action": "release", "result": "passed",
            "versions": {"stable": "v1.0.0"},
            "time": "2026-12-16T10:05:00Z", "environment": "GitHub", "execution": "rel-1", "harness": "release",
        }))
        rel_obs = cli("receipts", "17", str(rel_file))[0]
        transition({"v": 1, "id": "ev-9", "revision": 9, "action": "release", "data": {
            "versions": {"stable": "v1.0.0"}, "evidence": rel_obs,
        }}, actor="admin")

        final_status = cli("status", "17")
        assert final_status["state"]["phase"] == "released" and final_status["state"]["closed"] is True

        # 5. Cutover coexistence: historical Gate 2 Git blob + Gate 3 PR Artifact after switching to store=artifact
        legacy_g2_raw = json.dumps({
            "issue": 18, "gate": 2, "head": head_sha, "base": base_sha,
            "result": "passed", "time": "2026-12-16T08:10:00Z",
            "environment": "darwin", "execution": "legacy-g2", "harness": "local E2E",
        })
        legacy_blob_sha = hashlib.sha1(f"blob {len(legacy_g2_raw.encode())}\0".encode() + legacy_g2_raw.encode()).hexdigest()
        legacy_sha256 = hashlib.sha256(legacy_g2_raw.encode()).hexdigest()
        legacy_obs = {
            "blob": legacy_blob_sha, "sha256": legacy_sha256, "head": head_sha, "base": base_sha,
            "result": "passed", "time": "2026-12-16T08:10:00Z",
            "environment": "darwin", "execution": "legacy-g2", "harness": "local E2E",
        }
        st_cut = json.loads(state_file.read_text())
        st_cut["blobs"][legacy_blob_sha] = legacy_g2_raw
        st_cut["prs"]["43"] = {
            "number": 43, "state": "OPEN", "isDraft": False,
            "headRefOid": head_sha, "baseRefOid": base_sha, "baseRefName": "main",
        }

        def make_bot_comment(ev):
            raw = json.dumps(ev).replace("-", r"\u002d")
            return {
                "id": ev["revision"] + 1,
                "body": f"@{ev['actor']} · {ev['action']} · revision {ev['revision'] + 1}\n\n<!-- unic-devloop: {raw} -->",
                "created_at": ev["at"], "updated_at": ev["at"],
                "user": {"login": "example-devloop[bot]", "type": "Bot", "id": 9001},
                "performed_via_github_app": {"id": 8001},
            }

        st_cut["issues"]["18"] = {
            "number": 18, "state": "open", "created_at": "2026-12-16T08:00:00Z",
            "user": {"login": "admin", "id": 100},
            "labels": [{"name": "devloop"}, {"name": "status:verifying"}],
            "history": [
                make_bot_comment({"v": 1, "id": "c0", "revision": 0, "action": "create", "actor": "worker", "issue": 18, "at": "2026-12-16T08:01:00Z", "data": {"level": "L2", "required": ["core"], "channels": [], "capabilities": []}}),
                make_bot_comment({"v": 1, "id": "c1", "revision": 1, "action": "ready", "actor": "worker", "issue": 18, "at": "2026-12-16T08:02:00Z", "data": {}}),
                make_bot_comment({"v": 1, "id": "c2", "revision": 2, "action": "claim", "actor": "worker", "issue": 18, "at": "2026-12-16T08:03:00Z", "data": {"capabilities": []}}),
                make_bot_comment({"v": 1, "id": "c3", "revision": 3, "action": "check", "actor": "worker", "issue": 18, "at": "2026-12-16T08:11:00Z", "data": {"generation": 1, "outcome": "core", "pr": 43, "head": head_sha, "base": base_sha, "evidence": legacy_obs}}),
            ],
        }
        state_file.write_text(json.dumps(st_cut))
        # gate-status re-verifies legacy Gate 2 Git blob even under store=artifact!
        gs18 = cli("gate-status", "18")
        assert gs18["state"]["phase"] == "verifying"

        # 6. issue_fallback=branch routes Gate 1 to evidence/<N> while PR gates still use PR Artifacts
        git_remote = home / "remote.git"
        git_work = home / "gitwork"
        git_env = dict(
            env,
            GIT_CONFIG_GLOBAL=os.devnull,
            GIT_CONFIG_NOSYSTEM="1",
            GIT_AUTHOR_NAME="Sample",
            GIT_AUTHOR_EMAIL="sample@example.invalid",
            GIT_COMMITTER_NAME="Sample",
            GIT_COMMITTER_EMAIL="sample@example.invalid",
        )
        subprocess.run(["git", "init", "--bare", "-b", "main", "-q", str(git_remote)], check=True, env=git_env)
        subprocess.run(["git", "init", "-q", "-b", "main", str(git_work)], check=True, env=git_env)
        subprocess.run(["git", "remote", "add", "origin", str(git_remote)], cwd=git_work, check=True, env=git_env)
        (git_work / ".github").mkdir()
        (git_work / ".github/devloop.yml").write_text(
            artifact_policy_yaml.replace("issue_fallback: none", "issue_fallback: branch")
        )
        subprocess.run(["git", "add", ".github/devloop.yml"], cwd=git_work, check=True, env=git_env)
        subprocess.run(["git", "commit", "-qm", "policy"], cwd=git_work, check=True, env=git_env)
        subprocess.run(["git", "push", "-q", "origin", "main"], cwd=git_work, check=True, env=git_env)
        # Use local path suffix matching repo name for origin validation
        repo_remote = home / "example" / "project.git"
        repo_remote.parent.mkdir(parents=True, exist_ok=True)
        shutil.move(str(git_remote), str(repo_remote))
        subprocess.run(["git", "remote", "set-url", "origin", str(repo_remote)], cwd=git_work, check=True, env=git_env)

        fb_g1 = git_work / "g1.json"
        fb_g1.write_text(json.dumps({
            "issue": 19, "gate": 1, "head": head_sha, "base": base_sha,
            "result": "passed", "time": "2026-12-16T09:00:00Z",
            "environment": "darwin", "execution": "plan-fb", "harness": "planning",
        }))
        fb_obs = json.loads(
            run_cmd([str(devloop), "--repo", repo, "receipts", "19", str(fb_g1)], cwd=git_work, env=git_env).stdout
        )[0]
        assert "blob" in fb_obs and fb_obs.get("store") is None
        refs = subprocess.check_output(["git", "ls-remote", str(repo_remote), "refs/heads/evidence/19"], text=True).strip()
        assert "refs/heads/evidence/19" in refs

        return {
            "zero_git_clone_full_lifecycle": "released",
            "gate1_issue_artifact_type": "plan",
            "gate2_pr_artifact_with_html_attachment": True,
            "gate3_session_proof_with_artifact": True,
            "publish_and_release_issue_artifacts": True,
            "legacy_blob_cutover_coexistence": True,
            "issue_fallback_branch": True,
            "failure_cases": failure_cases,
        }


def main():
    root = Path(__file__).resolve().parents[1]
    out = root / "artifacts/e2e" / ("artifacts-" + secrets.token_hex(5))
    out.mkdir(parents=True)
    devloop = out / "devloop"
    subprocess.run(["go", "build", "-o", devloop, "./cmd/devloop"], cwd=root, check=True)
    start = time.monotonic()

    result = exercise_artifacts(devloop)

    receipt = dict(
        os=platform.platform(),
        live="not_run",
        result="passed",
        elapsed_ms=int((time.monotonic() - start) * 1000),
        artifacts=result,
        devloop_sha256=hashlib.sha256(devloop.read_bytes()).hexdigest(),
        base=subprocess.check_output(["git", "rev-parse", "HEAD"], cwd=root, text=True).strip(),
    )
    receipt_path = out / "receipt.json"
    receipt_path.write_text(json.dumps(receipt, indent=2) + "\n")
    print(receipt_path)


if __name__ == "__main__":
    main()
