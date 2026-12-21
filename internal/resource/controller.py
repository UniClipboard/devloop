#!/usr/bin/env python3
"""Discover private hosts and run isolated commands or verification profiles."""

import argparse
import concurrent.futures
from datetime import datetime, timezone
import hashlib
import json
import math
import os
from pathlib import Path
import re
import select
import shutil
import subprocess
import sys
import tarfile
import tempfile
import tomllib

TOOLS = Path(__file__).resolve().parent
KINDS = (
    "utm",
    "parallels",
    "virtualbox",
    "android-device",
    "android-emulator",
    "ios-device",
    "ios-simulator",
)
LABEL = re.compile(r"[A-Za-z][A-Za-z0-9_-]{0,31}")


def git(*args):
    return subprocess.check_output(["git", *args])


SCOPE = {
    "verify": "Full candidate tree of tracked regular files, including unchanged files and any tracked secrets. Excludes local edits, untracked files (including ignored files), Git metadata and history. Links and submodules unsupported.",
    "run": "Full working tree of tracked regular files, including unchanged files, any tracked secrets and current edits. Excludes deletions, untracked files (including ignored files), Git metadata and history. Links and submodules unsupported.",
}


def valid_grant(grant):
    if isinstance(grant, str):
        return Path(grant).is_absolute()
    return (
        isinstance(grant, dict)
        and grant.keys() == {"path", "host", "mode", "expires"}
        and isinstance(grant["path"], str)
        and Path(grant["path"]).is_absolute()
        and isinstance(grant["host"], str)
        and isinstance(grant["mode"], str)
        and grant["mode"] in SCOPE
        and isinstance(grant["expires"], datetime)
        and grant["expires"].tzinfo is not None
    )


def authorization(node, common, mode, includes=False):
    if node["transport"] == "local":
        return "local", None
    reason = "unauthorized"
    for grant in node.get("repositories", []):
        if isinstance(grant, str):
            if grant == common:
                return "authorized", None
        elif grant["path"] == common:
            if grant["host"] != node["host"] or grant["mode"] != mode or includes:
                if reason != "expired":
                    reason = "scope_mismatch"
            elif grant["expires"] <= datetime.now(timezone.utc):
                reason = "expired"
            else:
                return "authorized", grant["expires"].isoformat()
    return reason, None


def recheck(args, name, node):
    current = inventory(args.config).get(name)
    if current != {k: v for k, v in node.items() if k != "python"}:
        sys.exit(f"{name}: inventory changed, repeat preflight")
    status, _ = authorization(
        current, args.common, args.action, getattr(args, "include", [])
    )
    if status not in ("authorized", "local"):
        sys.exit(f"{name}: {status}")


def inventory(path):
    if not path.exists():
        sys.exit("Run devloop resource init first")
    data = tomllib.loads(path.read_text())
    nodes = data.get("nodes")
    if set(data) != {"nodes"} or not isinstance(nodes, dict) or not nodes:
        sys.exit("Expected [nodes.NAME] in resources.toml")
    for name, node in nodes.items():
        if not LABEL.fullmatch(name) or not isinstance(node, dict):
            sys.exit("Invalid node")
        host = node.get("host")
        transport = node.get("transport")
        limit = node.setdefault("max_load", None)
        if (
            node.keys()
            - {"transport", "host", "max_load", "computer_use", "repositories"}
            or not isinstance(node.get("repositories", []), list)
            or not all(valid_grant(r) for r in node.get("repositories", []))
            or not isinstance(node.get("computer_use", False), bool)
            or transport not in ("local", "ssh")
            or (transport == "local" and "host" in node)
            or (
                transport == "ssh"
                and (
                    not isinstance(host, str)
                    or not re.fullmatch(r"[A-Za-z0-9][A-Za-z0-9._-]*", host)
                )
            )
            or (
                limit is not None
                and (
                    type(limit) not in (float, int)
                    or not math.isfinite(limit)
                    or limit <= 0
                )
            )
        ):
            sys.exit(f"Invalid settings for {name}")
    return nodes


def packet(node, **job):
    source = (TOOLS / "worker.py").read_text()
    return (
        json.dumps(source)
        + "\n"
        + json.dumps(dict(limit=node["max_load"], **job))
        + "\n"
    ).encode()


def worker(node, python):
    # Both cmd.exe and POSIX shells accept this short bootstrap. The script,
    # job and optional archive travel over binary stdin, outside shell parsing.
    bootstrap = "import sys,json;exec(json.loads(sys.stdin.buffer.readline()))"
    if node["transport"] == "local":
        return [sys.executable, "-I", "-c", bootstrap]
    return [
        "ssh",
        "-T",
        "-oBatchMode=yes",
        "-oStrictHostKeyChecking=yes",
        "-oConnectTimeout=5",
        "-oServerAliveInterval=10",
        "-oServerAliveCountMax=2",
        node["host"],
        f'{python} -I -c "{bootstrap}"',
    ]


def probe(node, kind):
    for python in ("python3", "python"):
        try:
            raw = subprocess.check_output(
                worker(node, python),
                input=packet(node, kind=kind),
                timeout=25 if kind else 10,
                stderr=subprocess.DEVNULL,
            )
            info = json.loads(raw)
            node["python"] = python
            return info
        except subprocess.CalledProcessError as error:
            if error.returncode == 255 or node["transport"] == "local":
                break
        except (OSError, subprocess.TimeoutExpired, ValueError):
            break
    return {"state": "unavailable"}


def snapshot(stream, includes):
    paths = set(git("ls-files", "-z").split(b"\0")[:-1])
    for path in includes:
        extra = git(
            "--literal-pathspecs",
            "ls-files",
            "--others",
            "--exclude-standard",
            "-z",
            "--",
            path,
        )
        if not extra:
            sys.exit("--include requires non-ignored untracked files")
        paths.update(extra.split(b"\0")[:-1])
    with tarfile.open(fileobj=stream, mode="w") as archive:
        for raw in sorted(paths):
            path = Path(os.fsdecode(raw))
            if path.resolve() != Path.cwd() / path:
                sys.exit("Source links are unsupported")
            if path.exists():
                if not path.is_file():
                    sys.exit("Expected regular source files")
                archive.add(path, recursive=False)
    stream.seek(0)
    return hashlib.file_digest(stream, "sha256").hexdigest()


def dispatch(node, job, stream, out):
    stream.seek(0)
    with subprocess.Popen(
        worker(node, node["python"]), stdin=subprocess.PIPE, stdout=subprocess.PIPE
    ) as process:
        try:
            with process.stdin:
                process.stdin.write(packet(node, **job))
                shutil.copyfileobj(stream, process.stdin)
        except BrokenPipeError:
            # A busy worker may decline before consuming the source.
            pass
        reply = process.stdout.readline().rstrip(b"\r\n")
        if reply == b"declined" and process.wait() == 0:
            return None
        if reply != b"ready":
            sys.exit("Worker handshake failed")
        if out:
            out.mkdir(mode=0o700, parents=True)
            with tarfile.open(fileobj=process.stdout, mode="r|") as archive:
                archive.extractall(out, filter="data")
            # Drain the final tar block before waiting on the SSH pipe.
            while process.stdout.read(65536):
                pass
        else:
            while chunk := process.stdout.read1(65536):
                sys.stdout.buffer.write(chunk)
                sys.stdout.buffer.flush()
        return process.wait()


def reserve(name, node):
    if not node or not node.get("computer_use"):
        sys.exit("Computer Use is not authorized for this node")
    info = probe(node, None)
    if info["state"] != "ready" or info["os"] != "windows":
        sys.exit("An idle Windows host is required")
    with subprocess.Popen(
        worker(node, node["python"]), stdin=subprocess.PIPE, stdout=subprocess.PIPE
    ) as session:
        with session.stdin:
            session.stdin.write(packet(node, reserve=True))
            session.stdin.flush()
            if session.stdout.readline().strip() != b"reserved":
                sys.exit("Reservation declined")
            print(
                f"Reserved {name} for Windows Computer Use. Press Enter to release.",
                flush=True,
            )
            # The controller runs on Unix. A closed SSH channel invalidates the lock.
            readable, _, _ = select.select([sys.stdin, session.stdout], [], [])
            if session.stdout in readable:
                sys.exit("Reservation lost")
        return session.wait()


def committed_snapshot(path, head):
    # Stream actual tree blobs, independent of checkout edits and export filters.
    entries = git("ls-tree", "-rz", head).split(b"\0")[:-1]
    with path.open("xb") as stream, tarfile.open(fileobj=stream, mode="w") as archive:
        with subprocess.Popen(
            ["git", "cat-file", "--batch"],
            stdin=subprocess.PIPE,
            stdout=subprocess.PIPE,
        ) as cat:
            with cat.stdin:
                for entry in entries:
                    meta, name = entry.split(b"\t", 1)
                    mode, kind, oid = meta.split()
                    if mode not in (b"100644", b"100755") or kind != b"blob":
                        raise ValueError("Unsupported tree member")
                    cat.stdin.write(oid + b"\n")
                    cat.stdin.flush()
                    actual, blob, size = cat.stdout.readline().split()
                    if actual != oid or blob != kind:
                        raise ValueError("Unexpected Git object")
                    info = tarfile.TarInfo(os.fsdecode(name))
                    info.size, info.mode = int(size), int(mode, 8) & 0o777
                    archive.addfile(info, cat.stdout)
                    if cat.stdout.read(1) != b"\n":
                        raise ValueError("Incomplete Git object")
            if cat.wait():
                raise ValueError("Cannot read Git objects")
    with path.open("rb") as stream:
        return hashlib.file_digest(stream, "sha256").hexdigest()


def placement(state, requirements):
    if state["state"] != "ready":
        return None
    tags, env = [], {}
    for cap in requirements:
        if cap in ("darwin", "linux", "win32", "windows"):
            if state["os"] != ("windows" if cap == "win32" else cap):
                return None
        elif cap in KINDS:
            if "DEVLOOP_RESOURCE_ALIAS" in env:
                return None
            alias = next(
                (
                    k
                    for k, r in state["resources"].items()
                    if r["ready"] and r["kind"] == cap
                ),
                None,
            )
            if not alias:
                return None
            env.update(DEVLOOP_RESOURCE_ALIAS=alias, DEVLOOP_RESOURCE_KIND=cap)
        elif cap in state["tags"]:
            tags.append(cap)
        else:
            return None
    return dict(tags=tags, env=env, gui=None, platform=[state["os"], state["arch"]])


def matrix(args, nodes, states, profiles):
    hosts = sorted(states, key=lambda n: states[n].get("ratio", math.inf))
    choices = {}
    report = []
    for profile in profiles:
        options = {}
        details = {}
        for name in hosts:
            job = placement(states[name], profile["requires"])
            if args.action != "match":
                node = nodes[name]
                auth, expires = authorization(node, args.common, args.mode)
                reason = states[name]["state"]
                if (
                    args.action == "preflight"
                    and job is not None
                    and auth == "local"
                    and set(args.remote_required).intersection(profile["requires"])
                ):
                    job = None
                    reason = "remote_required"
                if reason == "ready" and job is None:
                    reason = "capability_missing"
                if auth not in ("authorized", "local"):
                    job = None
                    if reason == "ready":
                        reason = auth
                details[name] = dict(
                    transport=node["transport"],
                    state=states[name]["state"],
                    authorization=auth,
                    expires=expires,
                    computer_use_authorized=node.get("computer_use", False),
                    scope_id=hashlib.sha256(
                        json.dumps(
                            [
                                args.common,
                                name,
                                node.get("host"),
                                args.mode,
                                SCOPE[args.mode],
                            ]
                        ).encode()
                    ).hexdigest(),
                    reason=reason,
                )
            if job is not None:
                job["env"]["DEVLOOP_RESOURCE_NODE"] = name
                options[name] = job
        choices[profile["id"]] = options
        if args.action != "match":
            report.append(
                dict(
                    id=profile["id"],
                    gates=profile["applies_to"],
                    requires=profile["requires"],
                    nodes=details,
                )
            )
            if not options:
                print(
                    profile["id"],
                    {n: d["reason"] for n, d in details.items()},
                    file=sys.stderr,
                )
    if args.action == "preflight":
        result = dict(
            mode=args.mode,
            scope=SCOPE[args.mode],
            profiles=report,
            ready=all(choices.values()),
        )
        if not args.claim or not result["ready"]:
            print(json.dumps(result), file=sys.stderr if args.claim else sys.stdout)
        return 0 if result["ready"] else 75
    if args.action == "match":
        return 0 if all(choices.values()) else 75

    commands = json.loads(args.commands.read_text())
    if (
        not isinstance(commands, dict)
        or commands.keys() != choices.keys()
        or any(
            not isinstance(cmd, list)
            or not cmd
            or not all(isinstance(s, str) and "\0" not in s for s in cmd)
            or not cmd[0]
            for cmd in commands.values()
        )
    ):
        sys.exit("Supply one argument vector per profile: " + ", ".join(choices))
    args.out.mkdir(mode=0o700, parents=True)
    results = {}
    with tempfile.TemporaryDirectory() as directory:
        source = Path(directory) / "source.tar"
        digest = committed_snapshot(source, args.head)

        def execute(profile, name):
            job = choices[profile][name]
            job.update(argv=commands[profile], collect=True, digest=digest)
            try:
                with source.open("rb") as stream:
                    recheck(args, name, nodes[name])
                    code = dispatch(nodes[name], job, stream, args.out / profile)
            except (
                OSError,
                ValueError,
                tarfile.TarError,
                subprocess.SubprocessError,
                SystemExit,
            ):
                return {"result": "error"}
            if code is None:
                return {"result": "unavailable"}
            return {"result": "passed" if code == 0 else "failed", "exit": code}

        # One job per host per round. Prefer the most constrained profiles.
        pending = sorted(choices, key=lambda key: len(choices[key]))
        with concurrent.futures.ThreadPoolExecutor(max_workers=8) as executor:
            while pending:
                busy, running = set(), {}
                for key in pending[:]:
                    if not choices[key]:
                        results[key] = {"result": "unavailable"}
                    else:
                        name = next((n for n in choices[key] if n not in busy), None)
                        if name is None:
                            continue
                        busy.add(name)
                        running[key] = executor.submit(execute, key, name)
                    pending.remove(key)
                for key, future in running.items():
                    results[key] = future.result()
    receipt = dict(
        base=args.base,
        head=args.head,
        gate=args.gate,
        source_sha256=digest,
        profiles=results,
    )
    text = json.dumps(receipt, sort_keys=True)
    (args.out / "receipt.json").write_text(text + "\n")
    print(text)
    outcomes = {entry["result"] for entry in results.values()}
    if outcomes & {"failed", "error"}:
        return 1
    return 75 if "unavailable" in outcomes else 0


def main():
    parser = argparse.ArgumentParser(prog="devloop resource", description=__doc__)
    sub = parser.add_subparsers(dest="action", required=True)
    sub.add_parser("init", help="create a shared local inventory")
    listing = sub.add_parser("list", help="probe declared hosts")
    listing.add_argument("--json", action="store_true")
    hold = sub.add_parser(
        "reserve", help="hold a Windows host for an authorized Computer Use session"
    )
    hold.add_argument("--node", required=True)
    run = sub.add_parser("run", help="select an idle host and execute a command")
    run.add_argument("--node")
    run.add_argument("--os", "--platform", choices=["darwin", "linux", "windows"])
    run.add_argument("--arch")
    run.add_argument("--tag", action="append", default=[])
    run.add_argument("--kind", choices=KINDS)
    run.add_argument("--resource")
    run.add_argument("--include", action="append", default=[])
    run.add_argument("--out", type=Path)
    gui = run.add_mutually_exclusive_group()
    gui.add_argument("--gui", dest="gui", action="store_true", default=None)
    gui.add_argument("--headless", dest="gui", action="store_false")
    run.add_argument("argv", nargs=argparse.REMAINDER)
    verify = sub.add_parser(
        "verify", help="run matched verification profiles on separate hosts"
    )
    for field in ("base", "head", "gate"):
        verify.add_argument("--" + field, required=True)
    verify.add_argument("--commands", type=Path, required=True)
    verify.add_argument("--out", type=Path, required=True)
    check = sub.add_parser(
        "preflight",
        help="check Gate 2 and 3 before claim: --base SHA [--node NAME] [--mode verify|run] -- PATH...",
    )
    check.add_argument("--node")
    check.add_argument("--mode", choices=SCOPE, default="verify")
    check.add_argument("--claim", action="store_true")
    check.add_argument(
        "--remote-required", action="append", default=[], help=argparse.SUPPRESS
    )
    if os.environ.get("DEVLOOP_RESOURCE_PLAN"):
        sub.add_parser(
            "match", help="check dispatcher placement without executing jobs"
        )
    args = parser.parse_args()
    if args.action in ("verify", "match", "preflight"):
        profiles = json.loads(os.environ.get("DEVLOOP_RESOURCE_PLAN") or "null")
        if profiles == [] and args.action == "preflight" and not args.claim:
            print(json.dumps(dict(status="not_applicable", mode=args.mode, profiles=[])))
            return 0
        if not profiles:
            parser.error("No verification plan")
        if args.action == "verify":
            args.mode = "verify"
            args.out = args.out.absolute()
            args.commands = args.commands.absolute()
    if args.action == "run" and args.out:
        args.out = args.out.absolute()
    config = Path(os.environ["DEVLOOP_HOME"]) / "resources.toml"
    if args.action == "init":
        config.parent.mkdir(mode=0o700, parents=True, exist_ok=True)
        if not config.exists():
            with config.open("x") as f:
                os.fchmod(f.fileno(), 0o600)
                f.write((TOOLS / "example.toml").read_text())
        print(config.resolve())
        return 0
    nodes = inventory(config)
    if args.action == "reserve":
        return reserve(args.node, nodes.get(args.node))
    if getattr(args, "node", None):
        if args.node not in nodes:
            sys.exit("Unknown node")
        nodes = {args.node: nodes[args.node]}
    if args.action in ("run", "verify", "preflight"):
        os.chdir(os.fsdecode(git("rev-parse", "--show-toplevel").rstrip(b"\n")))
        common = Path(
            os.fsdecode(git("rev-parse", "--git-common-dir").rstrip(b"\n"))
        ).resolve()
        args.common = str(common)
        args.config = config
    if args.action == "run":
        if args.argv[:1] == ["--"]:
            args.argv.pop(0)
        if not args.argv:
            parser.error("Expected -- COMMAND [ARG ...]")
        if args.out and args.out.exists():
            parser.error("--out must be a new directory")
        for name, node in list(nodes.items()):
            auth, _ = authorization(node, args.common, "run", args.include)
            if auth not in ("authorized", "local"):
                print(f"{name}: {auth} for run source transfer", file=sys.stderr)
                del nodes[name]
        if not nodes:
            return 75
        kind = args.kind
        if args.resource:
            category = next(
                (k for k in KINDS if args.resource.startswith(k + "-")), None
            )
            if not category or (kind and category != kind):
                parser.error("Use the resource alias from devloop resource list")
            kind = category
    elif args.action in ("match", "verify", "preflight"):
        kind = sorted({cap for p in profiles for cap in p["requires"] if cap in KINDS})
    else:
        kind = "all"
    with concurrent.futures.ThreadPoolExecutor(max_workers=8) as executor:
        states = dict(
            zip(nodes, executor.map(lambda n: probe(n, kind), nodes.values()))
        )
    if args.action == "list":
        return show(nodes, states, args.json)
    if args.action in ("match", "verify", "preflight"):
        return matrix(args, nodes, states, profiles)
    return schedule(args, nodes, states)


def show(nodes, states, as_json):
    for name, node in nodes.items():
        info = states[name]
        info.update(
            transport=node["transport"],
            computer_use_authorized=node.get("computer_use", False),
        )
        if not as_json:
            load = "?"
            if "load1" in info:
                load = f"load1/cores={info['load1']:.2f}/{info['cores']}"
            elif "ratio" in info:
                load = f"cpu={info['ratio']:.1%} cores={info['cores']}"
            print(
                name,
                info["transport"],
                info["state"],
                info.get("os", "?"),
                info.get("arch", "?"),
                ("gui" if info.get("gui") else "headless") if "gui" in info else "?",
                load,
                "tags=" + ",".join(info.get("tags", [])),
                "computer-use=authorized"
                if info["computer_use_authorized"]
                else "computer-use=off",
            )
            for alias, r in info.get("resources", {}).items():
                print(
                    "  ",
                    alias,
                    r["name"],
                    r["state"],
                    "ready" if r["ready"] else "unavailable",
                )
            for provider, result in info.get("checks", {}).items():
                if result != "ok":
                    print("  ", provider, result)
    if as_json:
        print(json.dumps(states, indent=2))
    return 0


def schedule(args, nodes, states):
    digest = None
    declined = set()
    with tempfile.TemporaryFile() as stream:
        for name in sorted(states, key=lambda n: states[n].get("ratio", math.inf)):
            state = states[name]
            if (
                state["state"] != "ready"
                or (args.gui is not None and args.gui != state["gui"])
                or not set(args.tag) <= set(state["tags"])
                or (args.os and args.os != state["os"])
                or (args.arch and args.arch != state["arch"])
            ):
                continue
            node = nodes[name]
            env = {"DEVLOOP_RESOURCE_NODE": name}
            if args.kind or args.resource:
                alias = next(
                    (
                        k
                        for k, r in state["resources"].items()
                        if r["ready"] and (not args.resource or k == args.resource)
                    ),
                    None,
                )
                if not alias:
                    continue
                env.update(
                    DEVLOOP_RESOURCE_ALIAS=alias,
                    DEVLOOP_RESOURCE_KIND=state["resources"][alias]["kind"],
                )
            if digest is None:
                digest = snapshot(stream, args.include)
            recheck(args, name, node)
            print(f"Trying {name}", file=sys.stderr)
            result = dispatch(
                node,
                dict(
                    digest=digest,
                    env=env,
                    gui=args.gui,
                    tags=args.tag,
                    argv=args.argv,
                    collect=bool(args.out),
                    platform=[state["os"], state["arch"]],
                ),
                stream,
                args.out,
            )
            if result is not None:
                return result
            declined.add(name)
    for name, state in states.items():
        reason = state["state"]
        if reason == "ready":
            reason = "declined" if name in declined else "capability_missing"
        print(f"{name}: {reason}", file=sys.stderr)
    return 75


if __name__ == "__main__":
    try:
        sys.exit(main())
    except (OSError, ValueError, tarfile.TarError, subprocess.SubprocessError) as error:
        sys.exit(f"Resource operation failed ({type(error).__name__})")
