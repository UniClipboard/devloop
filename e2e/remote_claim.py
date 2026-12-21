"""Run ownership requests through the real CLI and App with isolated gh and SSH."""

from datetime import datetime, timedelta
import hashlib
import json
from pathlib import Path
import subprocess
import tempfile

import delivery
from issue_service import MARKER


def exercise(home, work, env, state, git, cli):
    env.update(HOME=str(home), DEVLOOP_HOME=str(home), DEVLOOP_CAPABILITIES="")
    env.pop("DEVLOOP_POLICY_FILE", None)
    ssh = home / "ssh"
    ssh.write_text("""#!/usr/bin/env python3
import json, os, sys
assert sys.argv[-2] == "fixture"
assert len(sys.stdin.buffer.readlines()) == 2
print(json.dumps(dict(state=os.getenv("NODE", "ready"), os="windows",
                      arch="amd64", tags=["fixture-tool"], resources={})))
""")
    ssh.chmod(0o700)
    subprocess.run([env["BINARY"], "policy", "init"], cwd=work, env=env, check=True)
    policy = work / ".github/devloop.yml"
    policy.write_text(
        policy.read_text().replace("go, bun", "go, fixture-tool")
        + """
verification:
  profiles:
    - id: windows
      match_paths: ["src/**/*_windows.go"]
      requires: [win32]
    - id: tool
      match_paths: ["tool"]
      requires: [fixture-tool]
"""
    )
    git("add", ".github")
    git("commit", "-qm", "policy")
    head = git("rev-parse", "HEAD")
    common = Path(
        git("rev-parse", "--path-format=absolute", "--git-common-dir")
    ).resolve()
    inventory = home / "resources.toml"

    def grant(mode="verify", year=2099):
        inventory.write_text(
            '[nodes.lab]\ntransport="ssh"\nhost="fixture"\n'
            f'repositories=[{{path="{common}",host="fixture",mode="{mode}",'
            f"expires={year}-01-01T00:00:00Z}}]\n"
        )

    caps = ["git", "gh", "go", "win32"]
    paths = ["src/ui/native_windows.go"]
    checks = {}
    request = home / "request.json"

    def send(action, revision, reject=None, **data):
        req = dict(
            v=1, id=f"test-{revision}", action=action, revision=revision, data=data
        )
        request.write_text(json.dumps(req))
        before = state.read_bytes()
        result = cli("request", "1", request, "--wait", ok=not reject)
        if reject:
            assert before == state.read_bytes() and reject in result["error"], result
            return result["error"]
        assert result["status"] == "confirmed", result
        return result["status"]

    initial = state.read_bytes()
    send("create", 0, required=["app"], channels=[], capabilities=caps)
    send("ready", 1)
    ready = state.read_bytes()
    grant()
    assert cli("status", "1")["missing_capabilities"] == ["win32"]
    assert "claim" not in cli("next", "1")
    checks["claim"] = send("claim", 2, paths=paths, capabilities=caps)
    status = cli("status", "1")["state"]
    assert status["owner"] == "worker" and status["generation"] == 1
    assert sorted(status["capabilities"]) == sorted(caps)
    claimed = state.read_bytes()
    state.write_bytes(ready)
    assert not cli("status", "1", "--paths", *paths)["missing_capabilities"]
    assert "claim" in cli("next", "1", "--paths", *paths)
    env["DEVLOOP_POLICY_FILE"] = str(policy)
    checks["policy-override"] = send(
        "claim", 2, "trusted default branch", paths=paths, capabilities=caps
    )
    del env["DEVLOOP_POLICY_FILE"]
    checks["unmatched"] = send(
        "claim", 2, "local capability", paths=["x"], capabilities=caps
    )
    checks["missing-path"] = send("claim", 2, "data.paths", capabilities=caps)
    checks["local-tool"] = send(
        "claim",
        2,
        "local capability",
        paths=paths + ["tool"],
        capabilities=caps + ["fixture-tool"],
    )
    for case in ("unauthorized", "expired", "run-only", "busy", "unavailable"):
        grant(
            "run" if case == "run-only" else "verify",
            2000 if case == "expired" else 2099,
        )
        if case == "unauthorized":
            inventory.write_text(inventory.read_text().split("repositories")[0])
        env["NODE"] = case if case in ("busy", "unavailable") else "ready"
        checks[case] = send("claim", 2, "preflight", paths=paths, capabilities=caps)
        assert "claim" not in cli("next", "1", "--paths", *paths)
    del env["NODE"]
    grant()
    env["DEVLOOP_HOME"] = str(work)
    checks["isolated-home"] = send(
        "claim", 2, "local capability", paths=paths, capabilities=caps
    )
    env["DEVLOOP_HOME"] = str(home)

    def app_reject(action, revision, reason, **data):
        before = state.read_bytes()
        req = dict(
            v=1, id=f"reject-{revision}", action=action, revision=revision, data=data
        )
        env.update(REQUEST=json.dumps(req), ISSUE="1")
        result = cli("action", "transition", ok=False)
        del env["REQUEST"], env["ISSUE"]
        assert reason in result["error"] and before == state.read_bytes(), result
        return result["error"]

    checks["app-missing-capability"] = app_reject(
        "claim",
        2,
        "required capability unavailable",
        paths=paths,
        capabilities=caps[:-1],
    )
    state.write_bytes(claimed)
    blob = git("rev-parse", "HEAD:.github/devloop.yml")
    send("handoff", 3, head=head, blob=blob, generation=1)
    assert "resume" in cli("next", "1", "--paths", *paths)
    checks["resume"] = send("resume", 4, head=head, paths=paths, capabilities=caps)

    def age():
        issue = json.loads(state.read_text())
        for row in issue["history"]:
            event = json.loads(row["body"].split(MARKER)[1][:-4])
            at = datetime.fromisoformat(event["at"].replace("Z", "+00:00"))
            event["at"] = (at - timedelta(hours=1)).isoformat()
            row["body"] = MARKER + json.dumps(event) + " -->"
        state.write_text(json.dumps(issue))

    age()
    send("warn", 5, generation=2)
    env["GITHUB_ACTOR"] = "other"
    checks["grace"] = app_reject(
        "takeover", 6, "grace active", generation=2, paths=paths, capabilities=caps
    )
    age()
    assert "takeover" in cli("next", "1", "--paths", *paths)
    checks["takeover"] = send(
        "takeover", 6, generation=2, paths=paths, capabilities=caps
    )
    status = cli("status", "1")["state"]
    assert status["owner"] == "other" and status["generation"] == 3
    state.write_bytes(initial)
    send("create", 0, required=["app"], channels=[], capabilities=caps[:-1])
    send("ready", 1)
    checks["generic"] = send("claim", 2, paths=["src/main.go"], capabilities=caps[:-1])
    state.write_bytes(initial)
    inventory.unlink()
    send("create", 0, required=["app"], channels=[], capabilities=caps[:-1])
    send("ready", 1)
    assert "claim" in cli("next", "1")
    checks["local"] = send("claim", 2, capabilities=caps[:-1])
    return checks


if __name__ == "__main__":
    out = Path("artifacts/e2e")
    out.mkdir(parents=True, exist_ok=True)
    run = Path(tempfile.mkdtemp(dir=out)).resolve()
    binary = run / "devloop"
    subprocess.run(["go", "build", "-o", binary, "./cmd/devloop"], check=True)
    checks = delivery.exercise(binary, gates=exercise)
    receipt = dict(
        binary_sha256=hashlib.sha256(binary.read_bytes()).hexdigest(),
        checks=checks,
        result="passed",
    )
    (run / "receipt.json").write_text(json.dumps(receipt, indent=2) + "\n")
    print(run / "receipt.json")
