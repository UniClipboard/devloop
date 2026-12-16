#!/usr/bin/env python3
"""Recording gh process for the serialized writer and late review scenarios."""

import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile
from urllib.parse import unquote

BOT = 369410763
APP = 6231015
LOGIN = "uniclipboard-devloop[bot]"
REPO = "test/repo"
BASE = "repos/" + REPO
ISSUE = BASE + "/issues/1"
MARKER = "<!-- unic-devloop: "


def comment(body):
    return dict(
        user=dict(type="Bot", login=LOGIN, id=BOT),
        performed_via_github_app=dict(id=APP),
        created_at="t",
        updated_at="t",
        body=body,
    )


def transport(state, args):
    assert args[0] == "api", args
    issue = state["issue"]
    history = issue.get("history", [])
    events = state["events"]
    path = args[-1]
    if args[1] == "graphql":
        assert "number=7" in args
        threads = state["threads"]
        return [
            dict(
                data=dict(
                    repository=dict(
                        pullRequest=dict(
                            state["pr"],
                            reviewThreads=dict(
                                nodes=rows, pageInfo=dict(hasNextPage=i == 0)
                            ),
                        )
                    )
                )
            )
            for i, rows in enumerate([threads[:3], threads[3:]])
        ]
    if args[1] != "-X":
        if path == ISSUE:
            return dict(issue, comments=len(history))
        if path.startswith(ISSUE + "/comments?"):
            return [history]
        if path.startswith(ISSUE + "/events?"):
            state["reads"] += 1
            if state["reads"] == 2 and state.get("replacement"):
                events.append(state["replacement"])
            return [events[:1], events[1:]]
        if path.startswith(BASE + "/issues?"):
            if issue and state.get("hidden"):
                state["hidden"] = False
                return [[]]
            return [[issue] if issue else []]
        if path.startswith(BASE + "/pulls?"):
            return [state.get("pulls", [])]
        if path.startswith(BASE + "/collaborators/"):
            user = path.split("/")[-2]
            permission = {"lead": "admin", "fixture": "admin", "reader": "read"}.get(
                user, "write"
            )
            return dict(permission=permission, user=dict(type="User"))
        raise AssertionError(args)
    method, path = args[2:4]
    fields = [s.split("=", 1) for s in args[5::2]]
    data = dict(fields)
    if path == BASE + "/issues":
        assert (
            method == "POST"
            and not issue
            and data["labels[]"] == "devloop"
            and "@untrusted" not in data["body"]
        )
        state["created"] += 1
        issue.update(
            number=1,
            state="open",
            created_at="2026-12-16T01:00:00Z",
            user=dict(id=BOT),
            history=[],
            body=data["body"],
            labels=[dict(name="devloop")],
        )
        return issue
    if path == ISSUE + "/comments":
        assert method == "POST"
        if state.get("fail_comment"):
            raise InterruptedError
        row = comment(data["body"])
        history.append(row)
        return row
    if path == ISSUE + "/labels":
        assert method == "POST"
        if state.get("fail_add"):
            raise InterruptedError
        for key, name in fields:
            assert key == "labels[]"
            if dict(name=name) not in issue["labels"]:
                issue["labels"].append(dict(name=name))
                events.append(
                    dict(
                        id=len(events) + 1,
                        event="labeled",
                        label=dict(name=name),
                        actor=dict(id=BOT),
                        performed_via_github_app=None,
                    )
                )
        return []
    if path.startswith(ISSUE + "/labels/"):
        assert method == "DELETE"
        name = unquote(path.split("/")[-1])
        if name == state.get("interrupt"):
            raise InterruptedError
        if name == state.get("during_delete"):
            human = state["human"]
            events.extend(
                [
                    dict(human, event="unlabeled", id=99),
                    human,
                    dict(state["latest"], id=101, event="unlabeled"),
                ]
            )
        issue["labels"].remove(dict(name=name))
        return []
    assert path == ISSUE and method == "PATCH" and data == dict(state="closed"), args
    issue.update(data)
    return issue


def run(binary, state, *args, actor="lead", request=None, error=None):
    with tempfile.TemporaryDirectory() as tmp:
        home = Path(tmp)
        (home / "gh").symlink_to(Path(__file__).resolve())
        file = home / "state.json"
        state.update(reads=0, interrupted=False)
        file.write_text(json.dumps(state))
        env = dict(
            PATH=tmp + os.pathsep + os.environ["PATH"],
            GH_TOKEN="fixture",
            GH_HOST="offline.invalid",
            GITHUB_REPOSITORY=REPO,
            GITHUB_ACTOR=actor,
            ISSUE="1",
            PR="7",
            REQUEST=json.dumps(request),
            DEFAULT_BRANCH="main",
            DEVLOOP_BOT_LOGIN=LOGIN,
            DEVLOOP_BOT_ID=str(BOT),
            DEVLOOP_APP_ID=str(APP),
        )
        p = subprocess.run(
            [binary, *args],
            env=env,
            cwd=home,
            text=True,
            capture_output=True,
            timeout=45,
        )
        state.update(json.loads(file.read_text()))
        assert "unexpected" not in state, state.get("unexpected")
        result = json.loads(p.stdout)
        if error:
            assert p.returncode == 1 and error in result["error"], (
                args,
                request,
                error,
                result,
            )
        else:
            assert p.returncode == 0, (args, request, result)
        assert state["interrupted"] == (error == "GitHub request failed"), (
            request,
            result,
        )
        return result


if __name__ == "__main__":
    path = Path("state.json")
    state = json.loads(path.read_text())
    try:
        print(json.dumps(transport(state, sys.argv[1:])))
    except InterruptedError:
        state["interrupted"] = True
        sys.exit(1)
    except Exception as exc:
        state["unexpected"] = str(exc)
        raise
    finally:
        path.write_text(json.dumps(state))
