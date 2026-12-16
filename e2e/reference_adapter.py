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
