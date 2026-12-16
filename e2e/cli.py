"""Run the compiled CLI in an isolated repository with a recording gh."""

import argparse
import hashlib
import json
import os
from pathlib import Path
import platform
import secrets
import subprocess
import tempfile
import time

if not __debug__:
    raise RuntimeError("Assertions required")
parser = argparse.ArgumentParser()
parser.add_argument(
    "--reference",
    type=Path,
    help="Local UniClipboard Git repository for pinned offline acceptance",
)
args = parser.parse_args()
root = Path(__file__).resolve().parents[1]
out = root / "artifacts/e2e" / ("cli-" + secrets.token_hex(5))
out.mkdir(parents=True)
binary = out / "devloop"
subprocess.run(["go", "build", "-o", binary, "./cmd/devloop"], cwd=root, check=True)
start = time.monotonic()
with tempfile.TemporaryDirectory() as directory:
    work = Path(directory)
    subprocess.run(["git", "init", "-q", str(work)], check=True)
    gh = work / "gh"
    gh.write_text("""#!/usr/bin/env python3
import json, os, sys
with open("calls", "a") as log:
    print(json.dumps(sys.argv[1:]), file=log)
if sys.argv[1] == "repo":
    print("sample/second")
    sys.exit()
assert sys.argv[1:4] == ["api", "--method", "POST"]
mode = os.getenv("RESPONSE")
if sys.argv[4].endswith("/labels"):
    assert sys.argv[4:] == ["repos/sample/first/issues/7/labels", "-f", "labels[]=devloop-dispatch"]
    if mode == "label-lost":
        sys.exit(1)
    labels = ["devloop", "status:triage", "bug"]
    if mode != "label-missing":
        labels.append("devloop-dispatch")
    print(json.dumps([{"name":name} for name in labels]))
    sys.exit()
assert sys.argv[5:] == ["--input", "-"]
payload = json.load(sys.stdin)
with open("posts", "a") as log:
    print(json.dumps(payload), file=log)
if mode == "lost":
    sys.exit(1)
repo = sys.argv[4].removeprefix("repos/").removesuffix("/issues")
labels = [] if mode == "missing" else payload["labels"]
print(json.dumps({"number":7,"html_url":f"https://github.com/{repo}/issues/7",
                  "labels":[{"name":name} for name in labels]}))
""")
    gh.chmod(0o700)

    def run(*args, ok=True, mode=""):
        p = subprocess.run(
            [binary, *args],
            cwd=work,
            capture_output=True,
            text=True,
            env=dict(
                os.environ,
                PATH=directory + os.pathsep + os.environ["PATH"],
                RESPONSE=mode,
            ),
        )
        assert (p.returncode == 0) == ok, (args, p)
        if "--help" in args:
            return p.stdout
        result = json.loads(p.stdout)
        if not ok:
            assert result["error"]
        return result

    assert "issue" in run("--help")
    assert "create" in run("issue", "--help")
    assert "--dry-run" in run("issue", "create", "--help")
    assert run("doctor")["tools"]["gh"]
    agents = work / "AGENTS.md"
    assert run("init")["changed"]
    block = agents.read_bytes()
    assert b"devloop --help" in block
    agents.write_bytes(
        b"# Local\r\n\r\n" + block.replace(b"devloop --help", b"stale") + b"footer\n"
    )
    agents.chmod(0o640)
    assert run("init")["changed"]
    assert agents.read_bytes() == b"# Local\r\n\r\n" + block + b"footer\n"
    assert agents.stat().st_mode & 0o777 == 0o640
    assert not run("init")["changed"]
    for broken in (block + block, block.splitlines()[0] + b"\n"):
        agents.write_bytes(broken)
        run("init", ok=False)
        assert agents.read_bytes() == broken
    agents.unlink()
    agents.symlink_to(gh)
    run("init", ok=False)
    agents.unlink()
    agents.write_bytes(b"local")
    run("init")
    assert agents.read_bytes().startswith(b"local\n\n")
    assert not run("init")["changed"]

    draft = work / "draft.json"
    template = run("issue", "create", "--template")
    issue = dict(
        template,
        type="bug",
        title=" Café ",
        context="Desktop",
        expected="Ready",
        actual="Timeout",
        reproduction="Open\nWait",
        acceptance=[" Keep $HOME literal "],
    )
    submit = ["--repo", "sample/first", "create", draft]
    for invalid in (
        {"type": "other"},
        {"title": "a\nb"},
        {"actual": ""},
        {"labels": []},
        {"context": None},
        {"acceptance": ["a\nb"]},
        {"title": "a" * 257},
        {"scope": "a" * 65536},
    ):
        draft.write_text(json.dumps(issue | invalid))
        run(*submit, ok=False)
    for kind in ("documentation", "enhancement"):
        draft.write_text(json.dumps(dict(issue, type=kind, reproduction="", actual="")))
        assert run("create", draft, "--dry-run")["labels"][-1] == kind
    draft.write_text(json.dumps(issue))
    run("create", draft, "--template", ok=False)
    run("--repo", "bad", "create", draft, ok=False)
    run("--fixture", draft, "create", draft, ok=False)
    preview = run("issue", "create", draft, "--dry-run")
    assert preview["title"] == "Café" and "- [ ] Keep $HOME literal" in preview["body"]
    assert preview["labels"] == ["devloop", "status:triage", "bug"]
    planned = run("issue", "create", "--dispatch", draft, "--dry-run")
    assert planned == dict(preview, labels=preview["labels"] + ["devloop-dispatch"])
    run(*submit, "--dispatch", "--dispatch", ok=False)
    run("create", "--template", "--dispatch", ok=False)
    assert not (work / "calls").exists()
    assert run(*submit)["url"] == "https://github.com/sample/first/issues/7"
    assert (
        run("issue", "create", draft)["url"]
        == "https://github.com/sample/second/issues/7"
    )
    assert "#7" in run(*submit, ok=False, mode="missing")["error"]
    assert "unconfirmed" in run(*submit, ok=False, mode="lost")["error"]
    assert [json.loads(x) for x in (work / "posts").read_text().splitlines()] == [
        preview
    ] * 4
    assert len((work / "calls").read_text().splitlines()) == 5
    dispatch = [*submit, "--dispatch"]
    assert run(*dispatch)["labels"] == sorted(planned["labels"])
    for mode in ("label-missing", "label-lost"):
        error = run(*dispatch, ok=False, mode=mode)["error"]
        assert "#7" in error and "do not recreate" in error
    for mode in ("missing", "lost"):
        run(*dispatch, ok=False, mode=mode)
    calls = (work / "calls").read_text().splitlines()[5:]
    endpoint = "repos/sample/first/issues"
    assert [json.loads(line)[3] for line in calls] == [
        endpoint,
        endpoint + "/7/labels",
    ] * 3 + [endpoint] * 2
    posts = (work / "posts").read_text().splitlines()
    assert [json.loads(line) for line in posts] == [preview] * 9

reference = None
if args.reference:
    revision = "b88fbbad0c1233f2ecf07f98252745630ab0c85b"
    with tempfile.TemporaryDirectory() as directory:
        work = Path(directory)
        scripts = work / "tools/issuebus"
        scripts.mkdir(parents=True)
        for name in ("issue-template.json", "create_e2e.py"):
            (scripts / name).write_bytes(
                subprocess.check_output(
                    [
                        "git",
                        "--no-replace-objects",
                        "-C",
                        args.reference,
                        "show",
                        f"{revision}:tools/issuebus/{name}",
                    ]
                )
            )
        (work / "devloop").symlink_to(binary)
        output = subprocess.check_output(
            ["python3", "-B", scripts / "create_e2e.py"],
            cwd=work,
            env={k: v for k, v in os.environ.items() if k != "PYTHONOPTIMIZE"},
        )
        reference = dict(revision=revision, create=json.loads(output))

receipt = dict(
    reference=reference,
    os=platform.platform(),
    live="not_run",
    source_sha256={
        p.name: hashlib.sha256(p.read_bytes()).hexdigest()
        for p in sorted(root.glob("cmd/devloop/*.go"))
    },
    result="passed",
    transport="fake-gh",
    elapsed_ms=int((time.monotonic() - start) * 1000),
    scenarios=[
        "help",
        "doctor",
        "init",
        "validation",
        "preview",
        "explicit-repo",
        "discovered-repo",
        "missing-labels",
        "lost-response",
        "dispatch-preview",
        "dispatch-after-create",
        "dispatch-unconfirmed",
        "skip-dispatch-on-create-error",
    ],
    posts=len(posts),
    label_posts=3,
    retries=0,
    binary_sha256=hashlib.sha256(binary.read_bytes()).hexdigest(),
    fixture_sha256=hashlib.sha256(Path(__file__).read_bytes()).hexdigest(),
    base=subprocess.check_output(
        ["git", "rev-parse", "HEAD"], cwd=root, text=True
    ).strip(),
)
(out / "receipt.json").write_text(json.dumps(receipt, indent=2) + "\n")
print(out / "receipt.json")
