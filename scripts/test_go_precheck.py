#!/usr/bin/env python3
"""Tests for go_precheck.py: 0015-MADR rows G1 to G4, each on stub tools.

Run: python3 -B -m unittest scripts/test_go_precheck.py
The stubs stand in for gofmt, golint and golangci-lint on a PATH that holds
only them, so no test depends on the tools installed on the host.
"""

from __future__ import annotations

import contextlib
import io
import os
import stat
import sys
import tempfile
import unittest
from pathlib import Path
from unittest import mock

sys.path.insert(0, str(Path(__file__).resolve().parent))
import go_precheck  # noqa: E402

STUB = """#!{python}
import os, sys
log = os.environ.get("STUB_LOG")
if log:
    with open(log, "a") as fh:
        fh.write("{name} " + " ".join(sys.argv[1:]) + "\\n")
sys.exit(int(os.environ.get("STUB_RC_{upper}", "0")))
"""


class PrecheckCase(unittest.TestCase):
    def setUp(self) -> None:
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.tmp = Path(tmp.name)
        self.bin = self.tmp / "bin"
        self.bin.mkdir()
        self.root = self.tmp / "repo"
        (self.root / "pkg" / "a").mkdir(parents=True)
        (self.root / "pkg" / "b").mkdir(parents=True)
        (self.root / ".golangci.yml").write_text("version: \"2\"\n")
        for rel in ("pkg/a/x.go", "pkg/a/y.go", "pkg/b/z.go"):
            (self.root / rel).write_text("package p\n")
        self.log = self.tmp / "calls.log"

    def stub(self, name: str) -> None:
        path = self.bin / name
        path.write_text(STUB.format(python=sys.executable, name=name, upper=name.replace("-", "_").upper()))
        path.chmod(path.stat().st_mode | stat.S_IEXEC)

    def run_main(self, args: list[str], tools: tuple[str, ...] = ("gofmt", "golint", "golangci-lint"),
                 rc: dict[str, int] | None = None) -> tuple[int, str, list[str]]:
        for tool in tools:
            self.stub(tool)
        env = {"PATH": str(self.bin), "STUB_LOG": str(self.log)}
        env.update({f"STUB_RC_{k.replace('-', '_').upper()}": str(v) for k, v in (rc or {}).items()})
        err = io.StringIO()
        with mock.patch.dict(os.environ, env), contextlib.redirect_stderr(err):
            code = go_precheck.main(args, root=self.root)
        calls = self.log.read_text().splitlines() if self.log.exists() else []
        return code, err.getvalue(), calls

    def lint_calls(self, calls: list[str]) -> list[str]:
        return [c for c in calls if c.startswith("golangci-lint ")]


class TestGolangciLint(PrecheckCase):
    def test_g1_runs_over_the_unique_packages_with_the_repository_config(self) -> None:
        files = [str(self.root / "pkg/a/x.go"), str(self.root / "pkg/a/y.go"), str(self.root / "pkg/b/z.go")]
        code, err, calls = self.run_main(files)
        self.assertEqual(code, 0, err)
        lint = self.lint_calls(calls)
        self.assertEqual(len(lint), 1, calls)
        self.assertEqual(lint[0],
                         f"golangci-lint run -c {self.root / '.golangci.yml'} ./pkg/a ./pkg/b")

    def test_g1_a_finding_fails_the_run(self) -> None:
        code, err, calls = self.run_main([str(self.root / "pkg/a/x.go")], rc={"golangci-lint": 1})
        self.assertEqual(code, 1, err)
        self.assertIn("golangci-lint found issues", err)
        self.assertEqual(len(self.lint_calls(calls)), 1)

    def test_g2_a_missing_golangci_lint_fails_with_a_message(self) -> None:
        code, err, _ = self.run_main([str(self.root / "pkg/a/x.go")], tools=("gofmt", "golint"))
        self.assertEqual(code, 1, err)
        self.assertIn("golangci-lint not found on PATH", err)

    def test_g3_no_go_files_exits_zero_without_running_it(self) -> None:
        code, err, calls = self.run_main(["README.md", "notes.txt"])
        self.assertEqual(code, 0, err)
        self.assertEqual(calls, [])

    def test_g4_a_deleted_file_is_skipped(self) -> None:
        gone = str(self.root / "pkg/a/gone.go")
        code, err, calls = self.run_main([gone, str(self.root / "pkg/b/z.go")])
        self.assertEqual(code, 0, err)
        self.assertEqual(self.lint_calls(calls)[0].split()[-1], "./pkg/b")
        self.assertNotIn("./pkg/a", self.lint_calls(calls)[0])

    def test_g4_only_deleted_files_run_no_linter(self) -> None:
        code, err, calls = self.run_main([str(self.root / "pkg/a/gone.go")])
        self.assertEqual(code, 0, err)
        self.assertEqual(self.lint_calls(calls), [])


if __name__ == "__main__":
    unittest.main()
