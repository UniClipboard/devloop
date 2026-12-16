"""Verify npm packaging, offline installation and sibling binary execution."""

import hashlib
import json
import os
from pathlib import Path
import platform
import secrets
import shutil
import signal
import socket
import subprocess
import tarfile
import tempfile
import time
import urllib.request

if not __debug__:
    raise RuntimeError("Assertions required")

ROOT = Path(__file__).resolve().parents[1]
TARGETS = [
    ("darwin", "arm64", "darwin", "arm64", ""),
    ("darwin", "amd64", "darwin", "x64", ""),
    ("linux", "arm64", "linux", "arm64", ""),
    ("linux", "amd64", "linux", "x64", ""),
    ("windows", "arm64", "win32", "arm64", ".exe"),
    ("windows", "amd64", "win32", "x64", ".exe"),
]


def host_target():
    sys_map = {"Darwin": "darwin", "Linux": "linux", "Windows": "win32"}
    arch_map = {
        "arm64": "arm64",
        "aarch64": "arm64",
        "x86_64": "x64",
        "AMD64": "x64",
    }
    npm_os = sys_map.get(platform.system())
    npm_cpu = arch_map.get(platform.machine())
    for goos, goarch, tos, tcpu, ext in TARGETS:
        if tos == npm_os and tcpu == npm_cpu:
            return goos, goarch, tos, tcpu, ext
    raise RuntimeError(f"Unsupported test host: {platform.system()}/{platform.machine()}")


def sha256_file(path: Path) -> str:
    return hashlib.sha256(path.read_bytes()).hexdigest()


def run_cmd(cmd, cwd=ROOT, env=None, check=True):
    proc = subprocess.run(
        cmd,
        cwd=cwd,
        env=env,
        capture_output=True,
        text=True,
    )
    if check and proc.returncode != 0:
        raise AssertionError(
            f"Command failed ({proc.returncode}): {cmd}\nSTDOUT:\n{proc.stdout}\nSTDERR:\n{proc.stderr}"
        )
    return proc


def free_port() -> int:
    with socket.socket(socket.AF_INET, socket.SOCK_STREAM) as s:
        s.bind(("127.0.0.1", 0))
        return s.getsockname()[1]


def npm_cmd() -> str:
    return "npm.cmd" if os.name == "nt" else "npm"


def main():
    start = time.monotonic()
    out = ROOT / "artifacts/e2e" / ("npm-" + secrets.token_hex(5))
    out.mkdir(parents=True)

    host_goos, host_goarch, host_npm_os, host_npm_cpu, host_ext = host_target()
    host_pkg_dir_name = f"devloop-{host_npm_os}-{host_npm_cpu}"
    host_pkg_name = f"@uniclipboard/{host_pkg_dir_name}"
    scenarios = {}

    # 1. Unit tests for launcher platform resolution and failure modes.
    run_cmd(["node", "--test", "npm/scripts/launcher.test.mjs"])
    scenarios["launcher_unit_tests"] = "passed"

    with tempfile.TemporaryDirectory() as tmpdir:
        tmp = Path(tmpdir)
        dist = tmp / "dist"
        dist.mkdir()

        # Build real host binaries; create non-empty stubs for the other 5 targets.
        for goos, goarch, _, _, ext in TARGETS:
            for tool in ("devloop", "devloopd"):
                dest = dist / f"{tool}-{goos}-{goarch}{ext}"
                if goos == host_goos and goarch == host_goarch:
                    run_cmd(
                        ["go", "build", "-trimpath", "-o", str(dest), f"./cmd/{tool}"],
                        env=dict(os.environ, CGO_ENABLED="0"),
                    )
                else:
                    dest.write_bytes(f"synthetic-{tool}-{goos}-{goarch}\n".encode())

        checksum_lines = []
        for path in sorted(dist.iterdir()):
            checksum_lines.append(f"{sha256_file(path)}  {path.name}")
        checksum_file = dist / "SHA256SUMS"
        checksum_file.write_text("\n".join(checksum_lines) + "\n", encoding="utf-8")

        # 2. Failure cases for stage.mjs.
        bad_stage = tmp / "bad-stage"
        p = run_cmd(
            [
                "node",
                "npm/scripts/stage.mjs",
                "--version",
                "v0.1.0",
                "--dist",
                str(dist),
                "--out",
                str(bad_stage),
            ],
            check=False,
        )
        assert p.returncode != 0 and "Invalid npm semver" in p.stderr, p
        scenarios["reject_invalid_semver"] = "passed"

        # Corrupted SHA256SUMS must fail when --verify-checksums is set.
        bad_dist = tmp / "bad-dist"
        shutil.copytree(dist, bad_dist)
        bad_sums = bad_dist / "SHA256SUMS"
        raw_sums = bad_sums.read_text(encoding="utf-8")
        flipped = ("1" if raw_sums[0] == "0" else "0") + raw_sums[1:]
        bad_sums.write_text(flipped, encoding="utf-8")
        p = run_cmd(
            [
                "node",
                "npm/scripts/stage.mjs",
                "--version",
                "0.1.0-test.1",
                "--dist",
                str(bad_dist),
                "--out",
                str(bad_stage),
                "--verify-checksums",
            ],
            check=False,
        )
        assert p.returncode != 0 and "Checksum mismatch" in p.stderr, p
        scenarios["reject_bad_checksum"] = "passed"

        # Missing binary must fail.
        missing_dist = tmp / "missing-dist"
        shutil.copytree(dist, missing_dist)
        (missing_dist / f"devloopd-{host_goos}-{host_goarch}{host_ext}").unlink()
        p = run_cmd(
            [
                "node",
                "npm/scripts/stage.mjs",
                "--version",
                "0.1.0-test.1",
                "--dist",
                str(missing_dist),
                "--out",
                str(bad_stage),
            ],
            check=False,
        )
        assert p.returncode != 0 and "Missing release binary" in p.stderr, p
        scenarios["reject_missing_binary"] = "passed"

        # 3. Stage all 6 platform packages + main package with checksum verification.
        version = "0.1.0-test.1"
        stage_dir = tmp / "stage"
        stage_proc = run_cmd(
            [
                "node",
                "npm/scripts/stage.mjs",
                "--version",
                version,
                "--dist",
                str(dist),
                "--out",
                str(stage_dir),
                "--verify-checksums",
                "--commit",
                "0000000000000000000000000000000000000000",
            ]
        )
        manifest = json.loads(stage_proc.stdout)
        assert manifest["version"] == version
        assert manifest["verified_checksums"] is True
        assert len(manifest["platform_packages"]) == 6
        assert manifest["main_package"]["name"] == "@uniclipboard/devloop"

        main_dir = stage_dir / manifest["main_package"]["dir"]
        main_pkg = json.loads((main_dir / "package.json").read_text(encoding="utf-8"))
        assert "scripts" not in main_pkg, main_pkg
        assert main_pkg["publishConfig"]["access"] == "public"
        assert len(main_pkg["optionalDependencies"]) == 6
        for opt_ver in main_pkg["optionalDependencies"].values():
            assert opt_ver == version

        for plat_entry in manifest["platform_packages"]:
            plat_dir = stage_dir / plat_entry["dir"]
            plat_pkg = json.loads((plat_dir / "package.json").read_text(encoding="utf-8"))
            assert "scripts" not in plat_pkg
            assert "libc" not in plat_pkg
            assert plat_pkg["preferUnplugged"] is True
            assert plat_pkg["publishConfig"]["access"] == "public"
            assert (plat_dir / "LICENSE").is_file()
        scenarios["stage_all_targets_and_manifests"] = "passed"

        # 4. publish.mjs failure checks: non-executable Unix binary & incomplete targets.
        if os.name != "nt":
            broken_stage = tmp / "broken-stage"
            shutil.copytree(stage_dir, broken_stage)
            non_exec = broken_stage / "packages" / host_pkg_dir_name / "bin" / "devloop"
            non_exec.chmod(0o644)
            p = run_cmd(
                [
                    "node",
                    "npm/scripts/publish.mjs",
                    "--stage",
                    str(broken_stage),
                    "--dry-run",
                ],
                check=False,
            )
            assert p.returncode != 0 and "not executable" in p.stderr, p
            scenarios["reject_non_executable_binary"] = "passed"

        partial_stage = tmp / "partial-stage"
        run_cmd(
            [
                "node",
                "npm/scripts/stage.mjs",
                "--version",
                version,
                "--dist",
                str(dist),
                "--out",
                str(partial_stage),
                "--targets",
                f"{host_npm_os}-{host_npm_cpu}",
            ]
        )
        p = run_cmd(
            [
                "node",
                "npm/scripts/publish.mjs",
                "--stage",
                str(partial_stage),
                "--dry-run",
            ],
            check=False,
        )
        assert p.returncode != 0 and "expected 6 staged platform packages" in p.stderr, p
        scenarios["reject_incomplete_publish"] = "passed"

        # 5. publish.mjs --dry-run verifies order (platform packages first, main last) and dist-tag.
        dry_receipt_path = out / "dry-run-publish.json"
        run_cmd(
            [
                "node",
                "npm/scripts/publish.mjs",
                "--stage",
                str(stage_dir),
                "--dry-run",
                "--receipt",
                str(dry_receipt_path),
            ]
        )
        dry_receipt = json.loads(dry_receipt_path.read_text(encoding="utf-8"))
        assert dry_receipt["tag"] == "next", dry_receipt
        assert dry_receipt["dry_run"] is True
        assert len(dry_receipt["packages"]) == 7
        assert dry_receipt["packages"][-1]["name"] == "@uniclipboard/devloop"
        assert all(pkg["status"] == "dry_run_ok" for pkg in dry_receipt["packages"])
        scenarios["publish_dry_run_order"] = "passed"

        # 6. Pack tarballs for host platform package and main package.
        tarballs_dir = tmp / "tarballs"
        tarballs_dir.mkdir()
        host_plat_dir = stage_dir / "packages" / host_pkg_dir_name

        def pack_dir(pkg_dir: Path) -> Path:
            proc = run_cmd(
                [npm_cmd(), "pack", "--pack-destination", str(tarballs_dir), "--json"],
                cwd=pkg_dir,
            )
            info = json.loads(proc.stdout)
            return tarballs_dir / info[0]["filename"]

        host_tgz = pack_dir(host_plat_dir)
        main_tgz = pack_dir(main_dir)

        if os.name != "nt":
            with tarfile.open(host_tgz, "r:gz") as tf:
                modes = {m.name: m.mode for m in tf.getmembers()}
                assert modes["package/bin/devloop"] & 0o111, modes
                assert modes["package/bin/devloopd"] & 0o111, modes
        scenarios["tarball_permissions"] = "passed"

        # 7. Offline install with --ignore-scripts (proves zero postinstall dependency).
        install_root = tmp / "installed"
        install_root.mkdir()
        (install_root / "package.json").write_text('{"private":true}\n', encoding="utf-8")
        # Install main with --omit=optional first and install the host tarball alongside it
        # so npm never attempts network lookups for the other 5 platform optionalDependencies.
        run_cmd(
            [
                npm_cmd(),
                "install",
                "--ignore-scripts",
                "--offline",
                "--omit=optional",
                "--no-audit",
                "--no-fund",
                str(host_tgz),
                str(main_tgz),
            ],
            cwd=install_root,
        )

        bin_suffix = ".cmd" if os.name == "nt" else ""
        installed_devloop = install_root / "node_modules" / ".bin" / f"devloop{bin_suffix}"
        installed_devloopd = install_root / "node_modules" / ".bin" / f"devloopd{bin_suffix}"
        assert installed_devloop.exists(), installed_devloop
        assert installed_devloopd.exists(), installed_devloopd

        help_out = run_cmd([str(installed_devloop), "--help"]).stdout
        assert "devloop" in help_out and "daemon" in help_out, help_out

        doctor = json.loads(run_cmd([str(installed_devloop), "doctor"]).stdout)
        assert doctor["go"], doctor

        template = json.loads(
            run_cmd([str(installed_devloop), "issue", "create", "--template"]).stdout
        )
        assert "title" in template and "acceptance" in template, template

        devloopd_help = run_cmd([str(installed_devloopd), "-h"])
        # Go's flag.Usage writes to stderr and exits 0 for -h.
        assert "max-parallel" in (devloopd_help.stdout + devloopd_help.stderr)
        scenarios["offline_install_and_cli_execution"] = "passed"

        # 8. Verify sibling devloop <-> devloopd discovery and SIGTERM shutdown through wrapper.
        home_dir = tmp / "devloop-home"
        home_dir.mkdir()
        port = free_port()
        listen = f"127.0.0.1:{port}"
        child = subprocess.Popen(
            [
                str(installed_devloop),
                "start",
                "--home",
                str(home_dir),
                "--ui-only",
                "--listen",
                listen,
                "--auth",
                "dev-otp",
            ],
            stdout=subprocess.PIPE,
            stderr=subprocess.PIPE,
            text=True,
        )
        healthy = False
        try:
            deadline = time.monotonic() + 10.0
            while time.monotonic() < deadline:
                if child.poll() is not None:
                    break
                try:
                    with urllib.request.urlopen(
                        f"http://{listen}/api/v1/health", timeout=0.5
                    ) as resp:
                        if resp.status == 200:
                            healthy = True
                            break
                except Exception:
                    time.sleep(0.1)
            assert healthy, (
                f"UI server via npm-installed devloop did not become healthy.\n"
                f"rc={child.poll()} stderr={child.stderr.read() if child.poll() is not None else ''}"
            )
            child.send_signal(signal.SIGTERM)
            stdout_data, stderr_data = child.communicate(timeout=10)
            assert child.returncode == 0, (child.returncode, stdout_data, stderr_data)
            start_result = json.loads(stdout_data)
            assert start_result.get("ok") is True and start_result.get("stopped") is True, start_result
        finally:
            if child.poll() is None:
                child.kill()
                child.wait(timeout=5)
        scenarios["sibling_discovery_and_graceful_shutdown"] = "passed"

        # 9. Missing platform package gives actionable error and nonzero exit code.
        no_opt_root = tmp / "no-opt"
        no_opt_root.mkdir()
        (no_opt_root / "package.json").write_text('{"private":true}\n', encoding="utf-8")
        run_cmd(
            [
                npm_cmd(),
                "install",
                "--ignore-scripts",
                "--offline",
                "--omit=optional",
                "--no-audit",
                "--no-fund",
                str(main_tgz),
            ],
            cwd=no_opt_root,
        )
        no_opt_bin = no_opt_root / "node_modules" / ".bin" / f"devloop{bin_suffix}"
        p = run_cmd([str(no_opt_bin), "--help"], check=False)
        assert p.returncode != 0 and f"Missing platform package {host_pkg_name}" in p.stderr, p
        scenarios["missing_platform_package_error"] = "passed"

        host_plat_entry = next(
            e for e in manifest["platform_packages"] if e["name"] == host_pkg_name
        )
        commit = run_cmd(["git", "rev-parse", "HEAD"]).stdout.strip()
        receipt = {
            "ok": True,
            "commit": commit,
            "os": platform.system(),
            "arch": platform.machine(),
            "host_package": host_pkg_name,
            "node_version": run_cmd(["node", "-v"]).stdout.strip(),
            "npm_version": run_cmd([npm_cmd(), "-v"]).stdout.strip(),
            "go_version": run_cmd(["go", "version"]).stdout.strip(),
            "staged_version": version,
            "host_binaries": host_plat_entry["binaries"],
            "scenarios": scenarios,
            "elapsed_seconds": round(time.monotonic() - start, 3),
        }
        receipt_path = out / "receipt.json"
        receipt_path.write_text(json.dumps(receipt, indent=2) + "\n", encoding="utf-8")
        print(receipt_path)


if __name__ == "__main__":
    main()
