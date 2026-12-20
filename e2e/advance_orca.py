"""Local-only marker chat transport for advance.py. Never create a checkout."""

import json
import subprocess
from pathlib import Path


def chat(args, tree, settings):
    def call(*cmd):
        result = subprocess.run(
            [settings["cli"], *cmd, "--environment", "local", "--json"],
            capture_output=True,
        )
        envelope = json.loads(result.stdout)
        assert envelope["ok"]
        return envelope["result"]

    op = args[1]
    binding = Path("chat")
    if op == "launch":
        assert not binding.exists()
        d = call(
            "agent",
            "launch",
            "--agent",
            "codex",
            "--surface",
            "chat",
            "--worktree",
            "identity:" + settings["identity"],
        )
        assert (
            d["worktreeId"] == settings["tree"] and d["outcome"]["kind"] == "structured"
        )
        binding.write_text(d["outcome"]["sessionId"])
        d["worktreeId"] = tree["id"]
        return d
    if op == "list":
        if not binding.exists():
            return dict(agents=[], truncated=False)
        d = call("agent", "list", "--worktree", "identity:" + settings["identity"])
        assert not d["truncated"]
        agents = [a for a in d["agents"] if a["orcaSessionId"] == binding.read_text()]
        for a in agents:
            assert a["worktreeId"] == settings["tree"]
            a["worktreeId"] = tree["id"]
        return dict(agents=agents, truncated=False)
    sid = binding.read_text()
    if op == "wait":
        return call("agent", "wait", args[2], "--timeout", "2")
    assert args[2] == "orca_session_id:" + sid
    if op == "read":
        d = call("agent", "read", args[2], "--limit", "2")
        if d["limited"]:
            Path("truncated").touch()
        if d.get("state") == "done":
            Path("done").write_text(str(len(Path("sends").read_text().splitlines())))
        return d
    assert op == "send" and (
        args[3].startswith("Visibility test only.")
        or args[3].startswith("Synthetic exercise only.")
    )
    with Path("sends").open("a") as f:
        print(args[3], file=f)
    return call("agent", "send", args[2], args[3])
