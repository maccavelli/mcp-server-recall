#!/usr/bin/env python3
"""Check that the release build stamps release builds and only release builds.

Holds docs/0008-MADR-stamp-tag-builds-as-release-builds-and-fix-checksum-snippet.md:

  * the workflow's `make build-all` line must pass BUILD_KIND=release;
  * `make -n build-all VERSION=v0.0.0-test BUILD_KIND=release` must expand to
    four `go build` invocations all stamping buildinfo.kind=release;
  * plain `make -n build-all VERSION=v1.2.3` must expand to four builds all
    stamping buildinfo.kind=local;
  * where a host can build the binary, the built binary must report the
    stamped version, and its `update --version not-a-tag --check` must fail
    the strict tag policy before any network call.

Usage: scripts/check_release_flags.py [ROOT]

Exits 0 when every check passes, 1 otherwise. Prints one line per check:
`ok   <what was checked>` or `FAIL <why>`.
"""

from __future__ import annotations

import re
import subprocess
import sys
import tempfile
import os
from pathlib import Path

BUILD_LINE = re.compile(r"^\s*make build-all")


def fail(msg: str) -> None:
    print(f"FAIL {msg}", file=sys.stderr)


def ok(msg: str) -> None:
    print(f"ok   {msg}")


def count_lines(text: str, needle: str) -> int:
    return sum(1 for line in text.splitlines() if needle in line)


def check_workflow(root: Path, failures: list[str]) -> str | None:
    workflow = root / ".github" / "workflows" / "ci.yml"
    if not workflow.is_file():
        fail(f"missing {workflow}")
        return None
    lines = [ln for ln in workflow.read_text().splitlines() if BUILD_LINE.match(ln)]
    if len(lines) != 1:
        fail(f"expected exactly one 'make build-all' line in ci.yml, found {len(lines)}")
        return None
    cmd = lines[0].strip()
    if "BUILD_KIND=release" not in cmd:
        fail(f"ci.yml's tag build does not pass BUILD_KIND=release: {cmd}")
        return None
    ok(f"ci.yml's tag build passes BUILD_KIND=release: {cmd}")
    return cmd


def make_expand(root: Path, *args: str) -> tuple[int, str, str]:
    proc = subprocess.run(
        ["make", *args],
        cwd=root,
        capture_output=True,
        text=True,
        check=False,
    )
    return proc.returncode, proc.stdout + proc.stderr, ""


def check_release_stamps(root: Path, failures: list[str]) -> None:
    code, out, _ = make_expand(root, "-n", "build-all", "VERSION=v0.0.0-test", "BUILD_KIND=release")
    if code != 0:
        fail(f"make -n build-all BUILD_KIND=release failed: {out.strip()}")
        failures.append("expansion")
        return
    builds = count_lines(out, "go build")
    rel = count_lines(out, "buildinfo.kind=release")
    loc = count_lines(out, "buildinfo.kind=local")
    if builds == 4 and rel == 4 and loc == 0:
        ok("the workflow's command stamps release on all 4 targets")
    else:
        fail(f"workflow command expands to {builds} builds, {rel} release, {loc} local (want 4, 4, 0)")
        failures.append("stamps")


def check_default_stays_local(root: Path, failures: list[str]) -> None:
    code, out, _ = make_expand(root, "-n", "build-all", "VERSION=v1.2.3")
    if code != 0:
        fail(f"make -n build-all (default) failed: {out.strip()}")
        failures.append("default")
        return
    rel = count_lines(out, "buildinfo.kind=release")
    loc = count_lines(out, "buildinfo.kind=local")
    if rel == 0 and loc == 4:
        ok("a tag-shaped VERSION without BUILD_KIND stays local on all 4 targets")
    else:
        fail(f"default build expands to {rel} release, {loc} local (want 0, 4)")
        failures.append("default")


def check_runtime_probe(root: Path, failures: list[str]) -> None:
    import platform

    system, machine = platform.system(), platform.machine()
    if system == "Linux" and machine == "x86_64":
        target, binary = "linux", "mcp-server-recall-linux-amd64"
    elif system == "Darwin" and machine == "arm64":
        target, binary = "darwin-arm64", "mcp-server-recall-darwin-arm64"
    else:
        print("skip runtime probe: no buildable native target on this host")
        return

    from shutil import which

    if which("go") is None:
        print("skip runtime probe: go not on PATH")
        return

    with tempfile.TemporaryDirectory(prefix="release-flags-") as tmp:
        code, out, _ = make_expand(root, target, "VERSION=v0.0.0-test", "BUILD_KIND=release", f"DIST_DIR={tmp}/dist")
        if code != 0:
            fail(f"could not build {target}: {out.strip()[-400:]}")
            failures.append("probe-build")
            return
        env = {"PATH": "/usr/bin:/bin", "HOME": str(Path(tmp) / "home"), "TMPDIR": tmp}
        Path(env["HOME"]).mkdir(parents=True, exist_ok=True)
        bin_path = str(Path(tmp) / "dist" / binary)

        version = subprocess.run([bin_path, "--version"], capture_output=True, text=True, env=env, check=False)
        version_out = (version.stdout + version.stderr).strip()
        if version_out != "mcp-server-recall version 0.0.0-test":
            fail(f"built binary reports {version_out!r}, want 'mcp-server-recall version 0.0.0-test'")
            failures.append("probe-version")
        else:
            ok("built binary reports the stamped version")

        proc = subprocess.run(
            [bin_path, "update", "--version", "not-a-tag", "--check"],
            capture_output=True,
            text=True,
            env=env,
            check=False,
        )
        combined = proc.stdout + proc.stderr
        if "is not a strict stable tag" in combined and proc.returncode == 1:
            ok(f"built {binary} enforces the strict tag policy offline")
        else:
            fail(f"built binary did not enforce the strict tag policy (exit {proc.returncode}): {combined.strip()[:200]}")
            failures.append("probe")


def main(argv: list[str]) -> int:
    root = Path(argv[0]).resolve() if argv else Path(__file__).resolve().parent.parent
    if not (root / "Makefile").is_file():
        fail(f"{root} does not look like the repository root (no Makefile)")
        return 1

    failures: list[str] = []
    if check_workflow(root, failures) is None:
        return 1
    check_release_stamps(root, failures)
    check_default_stays_local(root, failures)
    check_runtime_probe(root, failures)

    if failures:
        print("release build flags: FAIL", file=sys.stderr)
        return 1
    print("release build flags: pass")
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
