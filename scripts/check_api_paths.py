#!/usr/bin/env python3
"""Docs gate for 0018-MADR-serve-http-endpoints-on-api.md (rows A32 and A33).

Fails on a live use of the HTTP paths served before 0018 (``/mcp`` and
``/mcp/internal``):

* in any Markdown file git tracks or would add, outside ``docs/decisions/``
  (records are history) and ``CHANGELOG.md`` (the release note names the old
  paths on purpose);
* in any non-test Go file, except a line marked ``0018:old-path`` (the 410
  handler and the CLI hint, which name the old path by design).

It also checks that ``CHANGELOG.md`` has an "Unreleased, breaking" entry that
names ``/api``, ``MCP_REC_URL``, ``apiallowmemories`` and ``safeToolsInternal``.

Every problem is printed as a FAIL line; the exit status is 1 when there is
one, else 0. Run from anywhere inside the repository:

    python3 scripts/check_api_paths.py
"""

from __future__ import annotations

import re
import subprocess
import sys
from pathlib import Path

# "/mcp" as a path: not followed by a word character, a hyphen, or a dot that
# starts an extension, so /mcp-server-recall, /mcp.json and
# /mcp-configuration are not hits; and not the go-sdk import path
# github.com/modelcontextprotocol/go-sdk/mcp.
OLD_PATH = re.compile(r"(?<!go-sdk)/mcp(?![\w-]|\.\w)")
MARKER = "0018:old-path"
EXEMPT_MARKDOWN = {"CHANGELOG.md"}
EXEMPT_MARKDOWN_DIRS = ("docs/decisions/",)
CHANGELOG = "CHANGELOG.md"
CHANGELOG_HEADING = "## Unreleased, breaking"
CHANGELOG_TERMS = ("/api", "MCP_REC_URL", "apiallowmemories", "safeToolsInternal")


def repo_root() -> Path:
    out = subprocess.run(["git", "rev-parse", "--show-toplevel"], capture_output=True, text=True, check=True)
    return Path(out.stdout.strip())


def candidate_files(root: Path) -> list[str]:
    """Tracked files plus untracked files git would add, as repository paths."""
    out = subprocess.run(
        ["git", "ls-files", "--cached", "--others", "--exclude-standard"],
        cwd=root, capture_output=True, text=True, check=True,
    )
    return sorted({line for line in out.stdout.splitlines() if line})


def markdown_in_scope(path: str) -> bool:
    return (path.endswith(".md") and path not in EXEMPT_MARKDOWN
            and not path.startswith(EXEMPT_MARKDOWN_DIRS))


def go_in_scope(path: str) -> bool:
    return path.endswith(".go") and not path.endswith("_test.go")


def old_path_hits(root: Path, path: str, honour_marker: bool) -> list[str]:
    """FAIL lines for each line of path that uses an old path."""
    file = root / path
    if not file.is_file():
        return []
    hits = []
    for number, line in enumerate(file.read_text(encoding="utf-8").splitlines(), 1):
        if not OLD_PATH.search(line):
            continue
        if honour_marker and MARKER in line:
            continue
        hits.append(f"FAIL {path}:{number}: old HTTP path: {line.strip()}")
    return hits


def changelog_entry(text: str) -> str | None:
    """The body of the Unreleased, breaking entry, or None."""
    lines = text.splitlines()
    try:
        start = lines.index(CHANGELOG_HEADING) + 1
    except ValueError:
        return None
    body = []
    for line in lines[start:]:
        if line.startswith("## "):
            break
        body.append(line)
    return "\n".join(body)


def changelog_problems(root: Path) -> list[str]:
    file = root / CHANGELOG
    if not file.is_file():
        return [f"FAIL {CHANGELOG}: missing"]
    entry = changelog_entry(file.read_text(encoding="utf-8"))
    if entry is None:
        return [f"FAIL {CHANGELOG}: no {CHANGELOG_HEADING!r} entry"]
    return [f"FAIL {CHANGELOG}: the breaking entry does not name {term}" for term in CHANGELOG_TERMS
            if term not in entry]


def main() -> int:
    root = repo_root()
    problems: list[str] = []
    for path in candidate_files(root):
        if markdown_in_scope(path):
            problems += old_path_hits(root, path, honour_marker=False)
        elif go_in_scope(path):
            problems += old_path_hits(root, path, honour_marker=True)
    problems += changelog_problems(root)
    for line in problems:
        print(line)
    print(f"check_api_paths: {len(problems)} problem(s)")
    return 1 if problems else 0


if __name__ == "__main__":
    sys.exit(main())
