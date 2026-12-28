#!/usr/bin/env python3
"""Simulate gh only. Use real Git, the Go writer and the Go integration step."""

import base64
import json
import os
import re
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile


def dispatch_request(a):
    if a[:3] != ["api", "-X", "POST"] or not a[3].endswith("/dispatches"):
        return None
    repo = os.environ["GITHUB_REPOSITORY"]
    assert a[3:] == [f"repos/{repo}/actions/workflows/devloop.yml/dispatches", "--input", "-"]
    body = json.load(sys.stdin)
    assert body["return_run_details"] is True and body["ref"] == "main"
    assert body["inputs"]["issue"] == "1"
    return json.loads(body["inputs"]["request"])


def transport(a, req=None):
    repo = os.environ["GITHUB_REPOSITORY"]
    directory = Path(__file__).parent
    state = directory / "issue.json"
    issue = json.loads(state.read_text())

    def save():
        state.write_text(json.dumps(issue))

    base = os.environ["BASE"]
    head = os.environ["HEAD_SHA"]
    bot = dict(login="sample[bot]", id=5, type="Bot")
    branch = "release/desktop-alpha-v1.0.1-build.2"
    if req is None:
        req = dispatch_request(a)
    if req is not None:
        with (directory / "dispatches").open("a") as log:
            print(req["action"], file=log)
        env = dict(os.environ, REQUEST=json.dumps(req), ISSUE="1")

        if (directory / "check-app").exists():
            env["DEVLOOP_CHECK_APP_ID"] = "77"

        def action(name):
            return json.loads(
                subprocess.check_output([env["BINARY"], "action", name], env=env)
            )

        if action("transition")["integrate"]:
            if req["action"] == "approve" and "automatic_token" in req["data"]:
                # Keep the signed state at the boundary between the two Actions steps.
                (directory / "approved.json").write_bytes(state.read_bytes())
                (directory / "approval.json").write_text(env["REQUEST"])
            action("integrate")
        if req["action"] == "ready" and os.getenv("LOSE_READY_DETAILS"):
            return None
        return dict(workflow_run_id=8, html_url=f"https://github.com/{repo}/actions/runs/8")
    if a[:2] == ["run", "watch"]:
        assert a[2] == "8"
        return
    if a[:2] == ["pr", "merge"]:
        (directory / "merge-called").touch()
        assert a[-1] == head
        if "--auto" in a:
            (directory / "alpha").touch(exist_ok=False)
        else:
            assert os.environ["GH_TOKEN"] == "executor"
            (directory / "merged").touch(exist_ok=False)
        return
    if a[:2] == ["pr", "view"]:
        return dict(
            headRefOid=head,
            headRefName=branch,
            baseRefOid=base,
            baseRefName="main",
            body=os.getenv("TEST_PR_BODY", ""),
            reviewDecision="APPROVED",
            isDraft=False,
            isCrossRepository=False,
            closingIssuesReferences=[],
            mergeStateStatus="CLEAN",
            state="MERGED" if (directory / "merged").exists() else "OPEN",
            mergeCommit=dict(oid="d" * 40),
            statusCheckRollup=[
                dict(
                    state="SUCCESS",
                    workflowName="PR checks",
                    detailsUrl=f"https://github.com/{repo}/actions/runs/9/job/1",
                )
            ],
        )
    assert a[0] == "api"
    if a[1] == "graphql":
        if "reviewThreads" in a[5]:
            comment = dict(
                databaseId=22,
                body="<!-- coderabbit-ai-generated:v1 -->\n**Major** @private",
                author=dict(databaseId=136622811),
                originalCommit=dict(oid=head),
                pullRequestReview=dict(
                    state="COMMENTED", submittedAt="2026-12-16T01:00:01Z"
                ),
            )
            thread = dict(
                isResolved=False, isOutdated=False, comments=dict(nodes=[comment])
            )
            pr = dict(
                mergedAt="2026-12-16T01:00:00Z",
                baseRefName="main",
                headRefOid=head,
                reviewThreads=dict(pageInfo=dict(hasNextPage=False), nodes=[thread]),
            )
        else:
            ctx = dict(
                totalCount=1,
                pageInfo=dict(hasNextPage=False),
                nodes=[
                    dict(
                        state=os.getenv("TEST_CHECK", "SUCCESS"),
                        context="build",
                        isRequired=True,
                    )
                ],
            )
            pr = dict(
                headRefOid=head,
                commits=dict(
                    nodes=[
                        dict(
                            commit=dict(oid=head, statusCheckRollup=dict(contexts=ctx))
                        )
                    ]
                ),
            )
        return [dict(data=dict(repository=dict(pullRequest=pr)))]
    branch_file = directory / "branch.json"
    if a[1].startswith(f"repos/{repo}/issues/1/artifacts?"):
        return []
    if a[1].endswith("/rules/branches/devloop-state"):
        return [dict(type=k) for k in ("update","deletion","non_fast_forward")]
    if a[1].endswith("/git/ref/heads/devloop-state"):
        return dict(ref="refs/heads/devloop-state",object=dict(type="commit",sha="b"*40))
    if a[1].endswith("/git/commits/"+"b"*40):
        return dict(sha="b"*40,tree=dict(sha="a"*40))
    if a[1].endswith("/git/trees/"+"a"*40):
        files = [dict(path="1.json",mode="100644",type="blob",sha=json.loads(branch_file.read_text())["sha"])] if branch_file.exists() else []
        return dict(sha="a"*40,truncated=False,tree=files)
    if "/git/blobs/" in a[1] and branch_file.exists() and a[1].endswith(json.loads(branch_file.read_text())["sha"]):
        return json.loads(branch_file.read_text())
    if a[1:4] == ["-X","PUT",f"repos/{repo}/contents/1.json"]:
        import hashlib
        body=json.load(sys.stdin)
        assert body["branch"]=="devloop-state"
        assert body.get("sha")== (json.loads(branch_file.read_text())["sha"] if branch_file.exists() else None)
        branch_file.write_text(json.dumps(dict(sha=hashlib.sha1(body["content"].encode()).hexdigest(),encoding="base64",content=body["content"])))
        return {}
    if a[1] == f"repos/{repo}/actions/variables/DEVLOOP_CHECK_APP_ID":
        return dict(value="77")
    if a[1] == f"repos/{repo}/check-runs":
        assert os.environ["GH_TOKEN"] == "service"
        run = dict(json.load(sys.stdin), id=321, app=dict(id=77))
        (directory / "run.json").write_text(json.dumps(run))
        return run
    if a[1] == f"repos/{repo}/check-runs/321":
        assert os.environ["GH_TOKEN"] == "writer"
        return json.loads((directory / "run.json").read_text())
    if a[1] == "-X":
        path = a[3]
        if path.endswith("/issues"):
            assert "@private" not in a[-3]
            assert not issue
            issue.update(
                number=1,
                created_at="2026-12-16T02:00:00Z",
                user=bot,
                body=a[-3][5:],
                labels=[dict(name="devloop")],
                state="open",
                history=[],
            )
            save()
            return issue
        if path.endswith("/comments"):
            if (directory / "interrupt-merge").exists() and '"action":"merge"' in a[-1]:
                sys.exit(1)
            row = dict(
                body=a[-1][5:],
                user=bot,
                performed_via_github_app=dict(id=6),
                created_at="t",
                updated_at="t",
            )
            issue["history"].append(row)
            save()
            return row
        if a[2] == "DELETE":
            from urllib.parse import unquote

            issue["labels"].remove(dict(name=unquote(path.split("/")[-1])))
        elif path.endswith("/labels"):
            issue["labels"].extend(dict(name=arg.split("=")[1]) for arg in a[5::2])
        else:
            assert a[2] == "PATCH"
            issue["state"] = "closed"
        save()
        return []
    if "--jq" in a:
        return "worker" if a[1] == "user" else base
    path = a[-1]
    if path == f"repos/{repo}":
        return dict(default_branch="main", id=9, full_name=repo)
    if path.startswith(f"repos/{repo}/contents/.devloop/prompts/"):
        role = directory / Path(path).name
        if not role.exists():
            sys.exit("gh: Not Found (HTTP 404)")
        return dict(
            type="file",
            encoding="base64",
            content=base64.b64encode(role.read_bytes()).decode(),
        )
    if (directory / "next.json").exists():
        following = json.loads((directory / "next.json").read_text())
        if "issues?state=open" in path:
            return [[following]]
        if path.endswith("/issues/3"):
            return dict(following, comments=0)
        if "/issues/3/comments?" in path:
            return [[]]
        if "/issues/3/dependencies/blocked_by?" in path:
            return [[dict(number=1, repository_url=following["repository_url"])]]
    if "issues?state=all" in path:
        return [[issue] if issue else []]
    if path == f"repos/{repo}/branches/main":
        return dict(
            protection=dict(
                required_status_checks=dict(
                    contexts=[os.getenv("TEST_REQUIRED", "build")]
                )
            )
        )
    if path.endswith("/rules/branches/main"):
        return [[]]
    if path.endswith("/collaborators/admin/permission"):
        return dict(permission="admin", user=dict(type="User"))
    if path.endswith("/permission"):
        return dict(permission="write", user=dict(type="User"))
    if path.endswith("/issues/1"):
        return dict(issue, comments=len(issue["history"]), repository_url=f"https://api.github.com/repos/{repo}")
    if "/comments?" in path:
        return [issue["history"]]
    if "/reviews?" in path or "/pulls?" in path:
        return [[]]
    if path.endswith("/pulls/2"):
        return dict(
            changed_files=1,
            body=os.getenv("TEST_PR_BODY", ""),
            head=dict(sha=head, ref="change", repo=dict(full_name=repo)),
            base=dict(ref="main"),
            user=dict(login="worker"),
        )
    if "/files?" in path:
        return [[dict(filename=os.getenv("TEST_PATH", "fix.go"), status="modified")]]
    if path.endswith("/branches-where-head"):
        return [dict(name="main")]
    if "/git/trees/" in path:
        blob = subprocess.check_output(
            ["git", "rev-parse", "HEAD:.github/devloop.yml"], text=True
        )
        return dict(truncated=False, tree=[dict(type="blob", sha=blob.strip())])
    if "/git/blobs/" in path:
        raw = subprocess.check_output(["git", "cat-file", "blob", path.split("/")[-1]])
        return dict(content=base64.b64encode(raw).decode())
    if "/actions/runs?" in path:
        return [
            dict(
                workflow_runs=[
                    dict(
                        head_branch=branch,
                        head_sha=head,
                        id=j,
                        path=".github/workflows/" + f + "-checks.yml",
                        status="completed",
                        conclusion="success",
                    )
                    for j, f in enumerate(("pr", "release"), 1)
                ]
            )
        ]
    assert path.endswith("/actions/runs/9"), a
    return dict(
        head_sha=head,
        event="pull_request",
        path=".github/workflows/pr-checks.yml",
        status="completed",
        conclusion="success",
        pull_requests=[dict(number=2, head=dict(sha=head), base=dict(sha=base))],
    )


def exercise(binary, gates=None, *, filename="fix.go", repo="example/project"):
    with tempfile.TemporaryDirectory() as folder:
        home = Path(folder)
        gh = home / "gh"
        if not re.fullmatch(r"[a-zA-Z0-9_-]+/[a-zA-Z0-9_.-]+", repo):
            raise ValueError("invalid test repository")
        shutil.copyfile(__file__, gh)
        gh.chmod(0o700)
        work = home / "source"
        work.mkdir()
        env = dict(
            os.environ,
            PATH=folder + os.pathsep + os.environ["PATH"],
            GITHUB_REPOSITORY=repo,
            GITHUB_ACTOR="worker",
            BINARY=str(binary),
            TEST_PATH=filename,
            DEVLOOP_BOT_LOGIN="sample[bot]",
            DEVLOOP_BOT_ID="5",
            DEVLOOP_APP_ID="6",
            DEFAULT_BRANCH="main",
            GH_TOKEN="writer",
            REPO_BOT_TOKEN="executor",
            GIT_CONFIG_GLOBAL=os.devnull,
            GIT_CONFIG_NOSYSTEM="1",
            CODEX_THREAD_ID="",
            GITHUB_OUTPUT="",
        )

        def git(*args):
            return subprocess.check_output(
                ["git", *args], cwd=work, env=env, text=True
            ).strip()

        def cli(*args, ok=True):
            p = subprocess.run(
                [binary, "--repo", repo, *args]
                if args[0] != "action"
                else [binary, *args],
                cwd=work,
                env=env,
                capture_output=True,
                text=True,
            )
            assert (p.returncode == 0) == ok, (args, p.stdout, p.stderr)
            return json.loads(p.stdout)

        remote = home / (repo + ".git")
        git("init", "-q", "--bare", "-b", "main", remote)
        git("init", "-q", "-b", "main")
        git("config", "user.name", "Sample")
        git("config", "user.email", "sample@example.invalid")
        git("remote", "add", "origin", remote)
        git("commit", "--allow-empty", "-qm", "seed")
        git("push", "-q", "origin", "main")
        env["BASE"] = env["HEAD_SHA"] = git("rev-parse", "HEAD")
        state = home / "issue.json"
        state.write_text(
            json.dumps(
                dict(
                    number=1,
                    title="Export [CSV] $HOME",
                    state="open",
                    created_at="2026-12-16T01:00:00Z",
                    labels=[],
                    history=[],
                )
            )
        )
        if gates:
            return gates(home, work, env, state, git, cli)
        start = ["l1", "start", "1", "--plan", "Test a small fix", "--paths"]
        cli(*start, "go.mod", ok=False)
        assert cli(*start, filename)["revision"] == 3
        # Resume from the signed ready event. The legacy claim relies on
        # ready.paths for resource preflight and must stay in that batch.
        partial = json.loads(state.read_text())
        partial["history"].pop()
        partial["labels"] = [dict(name="devloop"), dict(name="status:ready")]
        state.write_text(json.dumps(partial))
        assert cli(*start, filename)["revision"] == 3
        assert cli(*start, filename)["revision"] == 3
        assert (home / "dispatches").read_text().splitlines() == ["batch", "batch"]
        (work / filename).write_text(
            "Sample\n" if filename == "README.md" else "package sample\n"
        )
        git("add", filename)
        git("commit", "-qm", "fix")
        env["HEAD_SHA"] = git("rev-parse", "HEAD")
        finish = ["l1", "finish", "1", "--pr", "2"]
        cli(*finish, "--test", "false", ok=False)
        assert "2" in cli("status", "1")["state"]["first_failure"]
        assert cli(*finish, "--test", "true")["phase"] == "merged"
        assert cli(*finish)["phase"] == "merged"
        assert json.loads(state.read_text())["state"] == "closed"
        completed = state.read_text()
        following = home / "next.json"
        following.write_text(
            json.dumps(
                dict(
                    number=3,
                    state="open",
                    created_at="2026-12-16T02:00:00Z",
                    labels=[dict(name="devloop")],
                    body="<!-- devloop-dependencies: [1] -->",
                    repository_url="https://api.github.com/repos/example/project",
                    issue_dependencies_summary=dict(total_blocked_by=1),
                )
            )
        )
        assert cli("scan") == [
            dict(number=3, revision=0, actions=["create"], dependencies=[1])
        ]
        data = dict(required=["fix"], channels=[])
        env["ISSUE"] = "3"

        def reject(reason):
            env["REQUEST"] = json.dumps(
                dict(v=1, id="skip", revision=0, action="create", data=data)
            )
            assert reason in cli("action", "transition", ok=False)["error"]

        reject("missing declared dependency")
        data["dependencies"] = [1]
        state.write_text(json.dumps(dict(json.loads(completed), state="open")))
        assert cli("scan") == []
        reject("pending dependency")
        state.write_text(json.dumps(dict(json.loads(completed), history=[])))
        assert cli("scan") == []
        reject("pending dependency")
        following.unlink()
        state.write_text(completed)
        del env["ISSUE"], env["REQUEST"]
        (home / "merged").unlink()
        env.update(
            PR="2",
            RELEASE_HEAD=env["HEAD_SHA"],
            RELEASE_BRANCH="release/desktop-stable-v1.0.1-build.2",
        )
        cli("action", "daily-alpha", ok=False)
        env["RELEASE_BRANCH"] = "release/desktop-alpha-v1.0.1-build.2"
        cli("action", "daily-alpha")
        assert (home / "alpha").exists()
        state.write_text("{}")
        cli("action", "review")
        cli("action", "review")
        assert cli("summary", "1")["phase"] == "triage"
        assert len(json.loads(state.read_text())["history"]) == 1


if __name__ == "__main__":
    value = transport(sys.argv[1:])
    if value is not None:
        print(value if isinstance(value, str) else json.dumps(value))
