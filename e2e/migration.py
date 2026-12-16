"""Replay the pinned UniClipboard acceptance inputs offline against the Go binary."""

import argparse
import json
import os
from pathlib import Path
import subprocess
import tempfile
import time
import hashlib

if not __debug__:
    raise RuntimeError("Assertions required")
parser = argparse.ArgumentParser()
parser.add_argument("reference", type=Path)
parser.add_argument("--stage", type=int, default=2, choices=range(2, 7))
args = parser.parse_args()
rev = "b88fbbad0c1233f2ecf07f98252745630ab0c85b"
root = Path(__file__).resolve().parents[1]
out = root / "artifacts/e2e" / f"migration-{time.time_ns()}"
out.mkdir(parents=True)
binary = out / "devloop"
subprocess.run(["go", "build", "-o", binary, "./cmd/devloop"], cwd=root, check=True)
receipt = dict(
    stage=args.stage,
    reference=rev,
    live="not_run",
    passed=False,
    binary_sha256=hashlib.sha256(binary.read_bytes()).hexdigest(),
    comparisons=0,
    scenarios=[],
)
print(out / "receipt.json", flush=True)
start = time.monotonic()


def check(*argv):
    return subprocess.check_output(argv, cwd=work, env=env, text=True)


def scenario(name):
    check("python3", "-B", scripts / (name + "_e2e.py"))
    receipt["scenarios"].append(name)


def compare(issues, *commands):
    path = work / "issues.json"
    path.write_text(json.dumps(issues))
    for cmd in commands:
        results = []
        for exe in ("./original", "./devloop"):
            p = subprocess.run(
                [exe, "--fixture", path, *cmd.split()],
                cwd=work,
                env=env,
                capture_output=True,
                text=True,
            )
            results.append((p.returncode, json.loads(p.stdout), p.stderr))
        assert results[0] == results[1], (cmd, results)
        receipt["comparisons"] += 1


try:
    with tempfile.TemporaryDirectory() as tmp:
        work = Path(tmp)
        scripts = work / "tools/issuebus"
        env = dict(
            os.environ,
            GIT_CONFIG_GLOBAL=os.devnull,
            GIT_CONFIG_NOSYSTEM="1",
            GH_HOST="offline.invalid",
            CODEX_HOME=str(work),
            CODEX_THREAD_ID="",
            GH_TOKEN="fixture",
            GITHUB_OUTPUT="",
            DEVLOOP_CUTOVER="",
            PYTHONPATH="",
            PYTHONOPTIMIZE="",
        )
        archive = subprocess.check_output(
            [
                "git",
                "--no-replace-objects",
                "-C",
                args.reference,
                "archive",
                rev,
                "tools/issuebus",
                "devloop",
                *(
                    [
                        "tools/ci",
                        "tools/release",
                        "release/products.toml",
                        "e2e/release/daily_alpha.py",
                    ]
                    if args.stage >= 6
                    else []
                ),
            ]
        )
        subprocess.run(["tar", "xf", "-"], input=archive, cwd=work, check=True)
        (work / "devloop").rename(work / "original")
        (work / "devloop").write_bytes(binary.read_bytes())
        (work / "devloop").chmod(0o755)
        check("git", "init", "-q", "-b", "main")
        check("git", "add", ".")
        check(
            "git",
            "-c",
            "user.name=Fixture",
            "-c",
            "user.email=test@example.invalid",
            "commit",
            "-qm",
            "fixture",
        )
        original, fixtures = json.loads(
            check(
                "python3",
                "-B",
                "-c",
                """
import sys,json,subprocess
sys.path.insert(0,"tools/issuebus")
from recovery_e2e import fixture
data=json.loads(subprocess.check_output(["python3","-B","tools/issuebus/devloop_e2e.py"]))
print(json.dumps([data,[fixture(events[:n]) for events in (data["merge"], data["release"]) for n in range(1,len(events)+1)]]))
""",
            )
        )
        for issue in fixtures:
            compare([issue], "status 1")
        compare([fixtures[-1]], "summary 1", "next 1", "reconcile 1")
        for change in (dict(updated_at="edited"), dict(performed_via_github_app=None)):
            issue = json.loads(json.dumps(fixtures[0]))
            issue["history"][0].update(change)
            compare([issue], "status 1")
        if args.stage >= 3:
            compare([fixtures[0]], "scan")
        if args.stage >= 6:
            import upstream
            from authority import exercise as writer_scenarios

            inventory = {
                p.name.removesuffix("_e2e.py") for p in scripts.glob("*_e2e.py")
            }
            assert inventory == upstream.COVERAGE.keys(), (
                inventory ^ upstream.COVERAGE.keys()
            )
            receipt["lifecycle"] = upstream.prepare(scripts, check, original)
            check("git", "add", "-A", "tools/issuebus")
            receipt["scenarios"].append("go-lifecycle")
            scenario("create")
            receipt["followup"] = upstream.followup(binary, scripts, check)
            receipt["scenarios"].append("go-followup")
            receipt["authority"] = writer_scenarios(binary)
            receipt["scenarios"].append("go-authority")
        if args.stage >= 3:
            scenario("intake")
            scenario("recovery")
            from recover import recover

            with tempfile.TemporaryDirectory() as folder:
                recover(binary, Path(folder))
            receipt["scenarios"].append("automatic-unblock")
        if args.stage >= 4:
            if args.stage < 6:
                (scripts / "reference_adapter.py").write_bytes(
                    (root / "e2e/reference_adapter.py").read_bytes()
                )
            for name in (
                ("metrics", "receipts")
                if args.stage >= 6
                else ("metrics", "receipts", "workflow")
            ):
                path = scripts / (name + "_e2e.py")
                path.write_text(
                    path.read_text()
                    .replace(
                        "from metrics import budget, report",
                        "from reference_adapter import budget, report",
                    )
                    .replace(
                        "from receipts import publish",
                        "from reference_adapter import publish",
                    )
                    .replace(
                        'GITHUB_REPOSITORY="test/repo",',
                        'GITHUB_REPOSITORY="test/repo", DEVLOOP_BOT_LOGIN="uniclipboard-devloop[bot]", DEVLOOP_BOT_ID="369410763", DEVLOOP_APP_ID="6231015",',
                    )
                )
                scenario(name)
        if args.stage >= 5:
            from delivery import exercise

            assert "Gate 3" in check(binary, "request", "verify", "--help")
            assert "merge automatically" in check(binary, "l1", "finish", "--help")
            exercise(binary)
            receipt["scenarios"].extend(["l1", "daily-alpha", "late-review"])
            scenario("handoff")
            env.update(
                DEVLOOP_APP_ID="6231015",
                DEVLOOP_BOT_ID="369410763",
                DEVLOOP_BOT_LOGIN="uniclipboard-devloop[bot]",
                DEFAULT_BRANCH="main",
            )
            # The remaining writer scenarios use the standalone issue service.
            authority = scripts / "authority_e2e.py"
            authority.write_text(
                authority.read_text()
                .replace(
                    'sys.executable, "-B", root / "authority.py"',
                    f'{str(binary)!r}, "action", "transition"',
                )
                .replace(
                    'GITHUB_REPOSITORY="test/repo",',
                    'GITHUB_REPOSITORY="test/repo", DEVLOOP_BOT_LOGIN="uniclipboard-devloop[bot]", DEVLOOP_BOT_ID="369410763", DEVLOOP_APP_ID="6231015", DEVLOOP_CUTOVER="2026-12-15T16:49:25Z",',
                )
            )
            check(
                "python3",
                "-B",
                "-c",
                "import sys,tempfile;sys.path.insert(0,'tools/issuebus');import authority_e2e as a; t=tempfile.TemporaryDirectory(); a.batches(a.Path(t.name))",
            )
            receipt["scenarios"].append("go-authority-batches")
            for name in ("escalation", "workflow", "integration"):
                script = scripts / (name + "_e2e.py")
                source = script.read_text()
                if name == "workflow" and args.stage >= 6:
                    source = source.replace(
                        'GITHUB_REPOSITORY="test/repo",',
                        'GITHUB_REPOSITORY="test/repo", DEVLOOP_BOT_LOGIN="uniclipboard-devloop[bot]", DEVLOOP_BOT_ID="369410763", DEVLOOP_APP_ID="6231015",',
                    )
                for old, sub in [
                    ('sys.executable, "-B", CLI', repr(str(binary))),
                    (
                        'sys.executable, "-B", root / "tools/issuebus/authority.py"',
                        f'{str(binary)!r}, "action","transition"',
                    ),
                    (
                        'sys.executable, "-B", here / "authority.py"',
                        f'{str(binary)!r}, "action","transition"',
                    ),
                    (
                        'sys.executable, "-B", here / "integration.py"',
                        f'{str(binary)!r}, "action","integrate"',
                    ),
                ]:
                    source = source.replace(old, sub)
                script.write_text(source)
                check("python3", "-B", script)
                receipt["scenarios"].append("go-" + name)
        if args.stage >= 6:
            from multirepo import exercise as multi

            (scripts / "pr_adapter.py").write_bytes(
                (root / "e2e/pr_adapter.py").read_bytes()
            )
            delivery = scripts / "delivery_e2e.py"
            delivery.write_text(
                delivery.read_text().replace(
                    "from delivery import validate_pr, publication",
                    "from pr_adapter import validate_pr, publication",
                )
            )
            scenario("delivery")
            receipt["external"] = upstream.external(work, binary, check)
            for required in upstream.COVERAGE.values():
                assert set(required) <= set(receipt["scenarios"]), required
            receipt["coverage"] = upstream.COVERAGE

            daemon = out / "devloopd"
            subprocess.run(
                ["go", "build", "-o", daemon, "./cmd/devloopd"], cwd=root, check=True
            )
            receipt["multi_repository"] = multi(daemon, root / "e2e/fake-lody")
            receipt["daemon_sha256"] = hashlib.sha256(daemon.read_bytes()).hexdigest()
            receipt["scenarios"].append("multi-repository")
        receipt["passed"] = True
finally:
    receipt["elapsed_ms"] = round(1000 * (time.monotonic() - start))
    (out / "receipt.json").write_text(json.dumps(receipt, indent=2) + "\n")
