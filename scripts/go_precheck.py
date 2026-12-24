#!/usr/bin/env python3
"""Per-file gofmt + golint gate, then golangci-lint, for changed Go files.

Usage: go_precheck.py <file.go> [...]

Invoked by the agent pre-commit flow with the staged .go paths; behaviour
matches the previous scripts/go-precheck.sh:

  * Non-Go arguments are ignored; no Go files means exit 0.
  * gofmt -l over the given files; any output fails the run.
  * golint runs per existing file; its findings are filtered through a
    two-entry allowlist for the known-acceptable stutter findings
    (config.ConfigDir, memory.MemoryStore). Anything else fails.
  * golangci-lint run -c .golangci.yml over the unique packages of the
    existing files (0015-MADR G1 to G4); absent from PATH fails.

Exit codes: 0 clean, 1 findings, 2 usage error.
"""

from __future__ import annotations

import re
import shutil
import subprocess
import sys
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent

ALLOWED = (
    re.compile(r"internal/config/dirs\.go:.*func name will be used as config\.ConfigDir"),
    re.compile(r"internal/memory/badger\.go:.*type name will be used as memory\.MemoryStore"),
)


def eprint(msg: str) -> None:
    print(msg, file=sys.stderr)


def package_dirs(files: list[str], root: Path) -> list[str]:
    """The unique package directories of the existing files, as ./dir paths
    relative to root, in the order first seen. A missing file is skipped."""
    seen: list[str] = []
    for path in files:
        p = Path(path)
        if not p.is_file():
            continue
        parent = p.resolve().parent
        try:
            rel = "./" + parent.relative_to(root.resolve()).as_posix()
        except ValueError:
            rel = str(parent)
        if rel not in seen:
            seen.append(rel)
    return seen


def main(argv: list[str], root: Path = ROOT) -> int:
    if not argv:
        eprint(f"usage: {sys.argv[0]} <file.go> [...]")
        return 2

    files = [f for f in argv if f.endswith(".go")]
    if not files:
        return 0

    if shutil.which("gofmt") is None:
        eprint("gofmt not found on PATH")
        return 1
    if shutil.which("golint") is None:
        eprint("golint not found on PATH")
        return 1
    if shutil.which("golangci-lint") is None:
        eprint("golangci-lint not found on PATH")
        return 1

    gofmt = subprocess.run(
        ["gofmt", "-l", *files], capture_output=True, text=True, check=False
    ).stdout.strip()
    if gofmt:
        eprint("gofmt found unformatted files:")
        eprint(gofmt)
        return 1

    findings: list[str] = []
    for path in files:
        try:
            with open(path):
                pass
        except OSError:
            continue
        out = subprocess.run(
            ["golint", path], capture_output=True, text=True, check=False
        ).stdout
        findings.extend(line for line in out.splitlines() if line.strip())

    findings = [f for f in findings if not any(rx.search(f) for rx in ALLOWED)]
    if findings:
        eprint("golint found issues:")
        for line in findings:
            eprint(line)
        return 1

    packages = package_dirs(files, root)
    if packages:
        lint = subprocess.run(
            ["golangci-lint", "run", "-c", str(root / ".golangci.yml"), *packages],
            cwd=root, capture_output=True, text=True, check=False,
        )
        if lint.returncode != 0:
            eprint("golangci-lint found issues:")
            eprint((lint.stdout + lint.stderr).strip())
            return 1
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
