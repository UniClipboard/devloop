"""Run the remaining pinned DevLoop scenarios across executable boundaries."""

import json
import sys
import shutil
from pathlib import Path

from issue_service import REPO, run

# Record the executable assertions for every file, including the two split suites.
COVERAGE = {
    "authority": ["go-authority-batches", "go-authority"],
    "create": ["create"],
    "delivery": ["delivery"],
    "devloop": ["go-lifecycle"],
    "escalation": ["go-escalation"],
    "followup": ["go-followup"],
    "handoff": ["handoff"],
    "intake": ["intake"],
    "integration": ["go-integration"],
    "metrics": ["metrics"],
    "receipts": ["receipts"],
    "recovery": ["recovery"],
    "workflow": ["go-workflow"],
}


def followup(binary, scripts, check):
    # Keep the original seven rejection fixtures and valid thread constructor.
    source = (scripts / "followup_e2e.py").read_text()
    setup = source[source.index("    sha =") : source.index("    hidden =")]
    fixture = json.loads(
        check(
            sys.executable,
            "-B",
            "-c",
            "import json\ndef inputs():\n"
            + setup
            + "    print(json.dumps(dict(pr=pr,threads=threads,valid=thread())))\ninputs()",
        )
    )
    valid = fixture.pop("valid")
    state = dict(fixture, issue={}, events=[], created=0, hidden=True)

    def collect(error=None):
        result = run(binary, state, "action", "review", error=error)
        if not error:
            assert result == dict(reviewed=[7])

    collect()
    assert len(state["threads"]) == 7 and not state["issue"]
    state["threads"].append(valid)
    state["fail_comment"] = True
    collect("GitHub request failed")
    assert not state["hidden"] and not state["issue"]["history"]
    run(
        binary,
        state,
        "action",
        "transition",
        actor="owner",
        error="reserved",
        request=dict(
            v=1,
            id="other",
            action="create",
            revision=0,
            data=dict(required=["other"], channels=[]),
        ),
    )
    state["fail_comment"] = False
    state["threads"][-1]["isResolved"] = True
    state["fail_add"] = True
    collect("GitHub request failed")
    state["fail_add"] = False
    collect()
    collect()
    result = run(binary, state, "--repo", REPO, "status", "1")
    assert result["state"]["phase"] == "triage" and not any(result["drift"].values())
    state["issue"]["state"] = "closed"
    state["threads"][-1]["isResolved"] = False
    collect()
    assert state["created"] == len(state["issue"]["history"]) == 1
    assert state["issue"]["state"] == "closed"
    return dict(
        ignored=7,
        created=1,
        events=1,
        interrupted=["comment", "label"],
        closed_preserved=state["issue"]["state"] == "closed",
    )


def external(work, binary, check):
    # Planning and CodeQL routing belong to UniClipboard. Only the integration
    # step moves to DevLoop. Preserve the original fake gh and Git fixture.
    path = work / "e2e/release/daily_alpha.py"
    source = path.read_text()
    a = source.index("    merge = (sys.executable")
    b = source.index("    for field, invalid", a)
    source = (
        source[:a]
        + f"""    env.update(GITHUB_REPOSITORY=REPO,PR="42",RELEASE_HEAD=head,RELEASE_BRANCH=branch)
    merge = ({str(binary)!r}, "action", "daily-alpha")

"""
        + source[b:]
    )
    source = (
        source.replace('"concluded failure"', '"daily Alpha checks failed"')
        .replace(
            '"cannot be merged at the checked head"', '"daily Alpha candidate changed"'
        )
        .replace(
            "message in result.stderr", 'message == json.loads(result.stdout)["error"]'
        )
        .replace('"pr", "merge", pr,', '"pr", "merge", "42",')
    )
    path.write_text(source)
    receipt = work / "daily.json"
    check(sys.executable, "-B", path, "--receipt", receipt)
    daily = json.loads(receipt.read_text())
    assert "merge-gate" in daily
    check(
        sys.executable,
        "-B",
        "tools/ci/pr_changes_test.py",
        "WorkflowTriggerMatrixTests.test_devloop_pr_checks_replay",
    )
    return dict(daily=list(daily), pr_checks="passed")


def prepare(scripts, check, original):
    # The pinned Python CLI remains available for differential runs only.
    for file in scripts.glob("*.py"):
        if not file.name.endswith("_e2e.py"):
            file.unlink()
    recovery = scripts / "recovery_e2e.py"
    recovery.write_text(
        recovery.read_text()
        .replace("from devloop import MARKER", "from issue_service import MARKER")
        .replace(
            "from shared import format_rfc3339, utc_now",
            "from datetime import datetime, timezone",
        )
        .replace("format_rfc3339(utc_now())", "datetime.now(timezone.utc).isoformat()")
    )
    for name in ("issue_service.py", "reference_adapter.py"):
        shutil.copy(Path(__file__).with_name(name), scripts / name)
    for name in (
        "devloop",
        "metrics",
        "handoff",
        "authority",
        "integration",
        "workflow",
    ):
        file = scripts / (name + "_e2e.py")
        source = file.read_text()
        source = source.replace(
            "from lifecycle import GATES",
            'GATES = {"ready":1,"check":2,"verify":3,"approve":4}',
        )
        source = source.replace(
            "from lifecycle import ", "from reference_adapter import "
        )
        source = source.replace(
            "from devloop import ", "from reference_adapter import "
        )
        if name == "authority":
            source = (
                source[: source.index("def main():")]
                .replace("from authority import process", "")
                .replace("from unittest.mock import patch", "")
                .replace("labels, read_issue", "labels")
            )
        file.write_text(source)
    script = scripts / "devloop_e2e.py"
    result = json.loads(check(sys.executable, "-B", script))
    assert result == original, (result["rejections"], original["rejections"])
    # Downstream scenarios use these exact histories as test data.
    (scripts / "histories.json").write_text(json.dumps(result))
    script.write_text(
        script.read_text().replace(
            "    main()",
            '    from pathlib import Path\n    print(Path(__file__).with_name("histories.json").read_text())',
        )
    )
    return dict(
        rejected=result["rejections"],
        merge=len(result["merge"]),
        release=len(result["release"]),
    )
