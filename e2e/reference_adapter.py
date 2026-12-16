"""Connect upstream Python scenario calls to the compiled public CLI."""

import json
from pathlib import Path
import subprocess
import tempfile

binary = Path(__file__).resolve().parents[2] / "devloop"


def invoke(*args):
    p = subprocess.run([binary, *args], capture_output=True, text=True)
    result = json.loads(p.stdout)
    if p.returncode:
        raise ValueError(result["error"])
    return result


def publish(repo, n, files):
    return invoke("--repo", repo, "receipts", str(n), *files)


def measure(cmd, issue, files):
    with tempfile.TemporaryDirectory() as folder:
        path = Path(folder) / "snapshot"
        path.write_text(json.dumps([issue]))
        return invoke(
            "--fixture",
            path,
            cmd,
            "1",
            *[arg for f in files or [] for arg in ("--usage-log", f)],
        )


def budget(start, usage_files=None, end=None):
    return measure(
        "budget", dict(number=1, created_at=start, closed_at=end), usage_files
    )


def report(history, usage_files=None):
    from recovery_e2e import fixture

    return measure("metrics", fixture(history), usage_files)


def inspect(issue):
    with tempfile.TemporaryDirectory() as folder:
        path = Path(folder) / "history.json"
        path.write_text(json.dumps([issue]))
        return invoke("--fixture", path, "status", "1")


def replay(events):
    from recovery_e2e import fixture

    if not events:
        return dict(phase=None, revision=0, closed=False)
    return inspect(fixture(events))["state"]


def transition(events, request):
    from recovery_e2e import fixture
    from issue_service import run, BOT

    if not events or request["id"] != events[-1]["id"]:
        return replay([*events, request])
    # The lifecycle scenario resends each accepted operation. Exercise the
    # writer's real request-ID lookup, including closed and blocked issues.
    issue = fixture(events)
    current = replay(events)
    issue["labels"].extend(dict(name=name) for name in current["labels"])
    if current["closed"]:
        issue["state"] = "closed"
    labels = [
        dict(event="labeled", actor=dict(id=BOT), id=i + 1, label=dict(name=name))
        for i, name in enumerate(current["labels"])
        if name.startswith("blocked:")
    ]
    state = dict(issue=issue, events=labels)
    payload = {k: v for k, v in request.items() if k not in ("actor", "at")}
    run(binary, state, "action", "transition", actor=request["actor"], request=payload)
    assert state["issue"] == issue
    return inspect(state["issue"])["state"]


def labels(issue):
    return {label["name"] for label in issue["labels"]}


def events_for(issue):
    # Decode test inputs only. Go validates the actual comment identities.
    from issue_service import MARKER

    return [json.loads(row["body"].split(MARKER)[1][:-4]) for row in issue["history"]]
