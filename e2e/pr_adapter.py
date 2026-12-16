#!/usr/bin/env python3
"""Drive the Go transition writer with the upstream delivery scenario's PR facts."""

import base64
import hashlib
import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile


def api(args, fixture):
    if args[0] == "pr":
        return fixture["pr"]
    if args[1] == "graphql":
        return fixture["graph"]
    if args[1] == "-X":
        if args[3].endswith("/comments"):
            return dict(
                body=args[-1][5:],
                user=dict(login="uniclipboard-devloop[bot]", type="Bot", id=369410763),
                performed_via_github_app=dict(id=6231015),
                created_at="t",
                updated_at="t",
            )
        return []
    path = args[-1]
    if path.endswith("/permission"):
        return dict(permission="admin", user=dict(type="User"))
    if path.endswith("/issues/1"):
        return dict(
            number=1,
            state="open",
            labels=[dict(name="devloop")],
            comments=len(fixture["history"]),
        )
    if "/comments?" in path:
        return [fixture["history"]]
    if "/git/blobs/" in path:
        return dict(content=fixture["blob"])
    if "/pulls?" in path:
        return [fixture.get("opened", [])]
    if "/files?" in path:
        return [[dict(filename="fix.go", status="modified")]]
    if "/pulls/" in path:
        return dict(
            head=dict(
                sha=fixture["head"], ref="topic", repo=dict(full_name="test/repo")
            ),
            base=dict(ref="main"),
            changed_files=1,
        )
    if path.endswith("/rules/branches/main"):
        return fixture["rules"]
    if path.endswith("/branches/main"):
        return fixture["branch"]
    return fixture[path]


def transition(repo, action, candidate, data, facts):
    from devloop_e2e import evidence
    from recovery_e2e import fixture

    head = candidate["head"]
    history = []

    def add(op, **content):
        j = len(history)
        history.append(
            dict(
                issue=1,
                v=1,
                id=str(j),
                action=op,
                revision=j,
                actor="worker",
                at="2026-12-16T01:00:00Z",
                data=content,
            )
        )

    add("create", required=["app"], channels=["release"] if action == "publish" else [])
    add("ready")
    add("claim")
    add(
        "check",
        pr=candidate["pr"],
        outcome="app",
        head=head,
        base=candidate["base"],
        generation=1,
        evidence=dict(evidence(head), base=candidate["base"]),
    )
    add("verify", generation=1, evidence=evidence(head))
    add(
        "approve",
        generation=1,
        evidence=evidence(head),
        skips=candidate.get("skips", {}),
    )
    add("merge", generation=1, commit=data["commit"])
    if action == "publish":
        add(
            "publish",
            channel="release",
            platform="fixture",
            product="test",
            source=head,
            version=data["version"],
            provider="github",
            evidence=evidence(head),
        )
    if action == "requeue":
        history = history[:5]
        add("requeue", generation=1)
    index = next(i for i, e in enumerate(history) if e["action"] == action)
    request = {
        k: v for k, v in history[index].items() if k not in ("issue", "actor", "at")
    }
    d = request["data"]
    if action == "merge" and "skips" in data:
        d["skips"] = data["skips"]
    if "evidence" in d:
        o = d["evidence"]
        raw = json.dumps(
            dict(
                o,
                issue=1,
                gate=index - 1,
                action=action,
                **{k: v for k, v in d.items() if k not in o and k != "evidence"},
            )
        ).encode()
        o["sha256"] = hashlib.sha256(raw).hexdigest()
        facts["blob"] = base64.b64encode(raw).decode()
    facts.update(head=head, history=fixture(history[:index])["history"])
    binary = Path(__file__).resolve().parents[2] / "devloop"
    with tempfile.TemporaryDirectory() as folder:
        work = Path(folder)
        (work / "fixture").write_text(json.dumps(facts))
        gh = work / "gh"
        gh.write_bytes(Path(__file__).read_bytes())
        gh.chmod(0o700)
        env = dict(
            os.environ,
            PATH=folder + os.pathsep + os.environ["PATH"],
            GITHUB_ACTOR="worker",
            GITHUB_REPOSITORY=repo,
            ISSUE="1",
            REQUEST=json.dumps(request),
            GITHUB_OUTPUT="",
        )
        p = subprocess.run(
            [binary, "action", "transition"],
            cwd=work,
            env=env,
            text=True,
            capture_output=True,
        )
        if p.returncode:
            error = json.loads(p.stdout)["error"]
            assert error != "GitHub request failed", error
            raise ValueError(error)


def validate_pr(repo, n, candidate, action, data, read, list_open=None):
    fields = "state,mergeCommit,reviewDecision,baseRefName,baseRefOid,headRefOid,statusCheckRollup,isDraft,mergeStateStatus"
    facts = dict(
        pr=json.loads(read("pr", "view", str(candidate["pr"]), "--json", fields))
    )
    if action == "requeue":
        facts["opened"] = list_open("pulls")
        facts["graph"] = json.loads(
            read("api", "graphql", "closedByPullRequestsReferences", "number=1")
        )
    elif action in ("approve", "merge"):
        facts["graph"] = json.loads(
            read(
                "api",
                "graphql",
                "--paginate",
                "--slurp",
                "number=" + str(candidate["pr"]),
            )
        )
        if candidate["pr"] == 3243:
            facts["rules"] = json.loads(
                read("api", "repos/test/repo/rules/branches/main")
            )
            facts["branch"] = json.loads(read("api", "repos/test/repo/branches/main"))
    transition(repo, action, candidate, data, facts)


def publication(repo, state, entry, read):
    commit = state["prs"]["app"]["commit"]
    paths = [
        "compare/" + commit + "..." + entry["source"],
        "releases/tags/" + entry["version"],
        "commits/" + entry["version"],
    ]
    facts = {
        "repos/" + repo + "/" + path: json.loads(
            read("api", path if path.startswith("/") else "/" + path)
        )
        for path in paths
    }
    transition(
        repo,
        "publish",
        dict(head=entry["source"], base="c" * 40, pr=1),
        dict(entry, commit=commit),
        facts,
    )


if __name__ == "__main__":
    print(json.dumps(api(sys.argv[1:], json.loads(Path("fixture").read_text()))))
