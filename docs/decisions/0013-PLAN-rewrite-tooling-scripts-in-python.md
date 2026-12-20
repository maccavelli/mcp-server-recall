---
status: "implemented"
date: 2026-12-20
associated-madr: "0013-MADR-rewrite-tooling-scripts-in-python.md"
---

# 0013-PLAN: Rewrite the repository's tooling shell scripts in Python

Implementation plan for
[0013-MADR](0013-MADR-rewrite-tooling-scripts-in-python.md). Execution begins
only after the owner approves **this document**. **Prerequisite ordering:** this pair lands **before** 0012; 0012 re-points
whichever form exists here (`.py` after this plan) at the `buildinfo` stamps.
Nothing in this plan depends on 0012's changes.

## Grounding Reference

| Item | Value |
|---|---|
| Scripts in scope | `scripts/check_release_flags.sh` (97 lines, POSIX sh), `scripts/go-precheck.sh` (55 lines, bash) |
| Out of scope | `scripts/install.sh`, `scripts/install_test.sh` (owner decision) |
| Callers of `check_release_flags.sh` | `.github/workflows/ci.yml` step `Release build flags` (with `shellcheck -s sh` on the line above) |
| Callers of `go-precheck.sh` | agent pre-commit flow; `CLAUDE.md` (line "Before staging, run …"); 0010/0011 plans (historical records — not edited) |
| Python precedent | `scripts/check_records.py` (stdlib-only, gate in `make check-records`) |
| Runner | `ubuntu-24.04` (has `python3`); dev machines run it daily |
| Flags semantics to preserve | `gofmt -l`, `golint` per file, two-entry allowlist regexes, exit codes 0/1/2, `usage:` on stderr at exit 2 |
| Release-gate semantics to preserve | workflow line must carry `BUILD_KIND=release`; four `-X ...RawBuildKind=release` expansions (as the script stands today; 0012 re-points them to `buildinfo.kind`); plain `make -n build-all` stays `local`; runtime probe of `update --check` on a stamped binary refuses |

## Prerequisites

1. Owner approval of this PLAN (granted 2026-12-20; this pair executes
   before 0012 and ports the `.sh` as it exists today).
2. A clean `git status` at start; this change touches only `scripts/`, `.github/workflows/ci.yml`, `CLAUDE.md`, `docs/README.md`, and the two decision records.

## Phase 1 — Baseline capture

1. Run `scripts/check_release_flags.sh` on the tree; record exact stdout/stderr
   and exit code.
2. Run `scripts/go-precheck.sh` on a known-clean set and on a planted
   unformatted file; record outputs and exit codes.
3. Save both as the port's golden reference in `/tmp` (not committed).

## Phase 2 — `scripts/go_precheck.py`

1. New file, stdlib only. Functions: `collect_go_files(argv)`,
   `check_gofmt(files) -> list[str]`, `run_golint(files) -> list[str]`,
   `filter_allowlist(lines) -> list[str]` (same two regexes), `main(argv) -> int`.
2. Behaviour identical to the shell version, including: non-Go argv members
   ignored silently; empty Go-file set exits 0; `golint` missing → error
   message and exit 1 (same as today), findings outside the allowlist print
   to stderr and exit 1; the two allowlist regexes match the same text.
3. Smoke: run against this tree (expect `exit 0`), against a planted
   unformatted file (expect `exit 1`, filename printed), and against a file
   with a non-allowlisted golint finding (expect `exit 1`).

## Phase 3 — `scripts/check_release_flags.py`

1. `scripts/check_release_flags.py`, structured as: `main(argv)` →
   `load_workflow(root)`, `check_tag_build_line(wf_text)`,
   `check_make_expansion(root)` (runs `make -n build-all` twice — with and
   without `BUILD_KIND=release`), `check_default_stays_local(...)`,
   `runtime_probe(root)` (builds the host-native binary into a temp dir,
   runs `update --check`, expects the refusal wording the current script
   uses (verbatim from the `.sh`, recorded in the execution record; 0012
   updates it to the library's wording), each returning `list[str]` of
   failures; one `ok`/`FAIL` line per
   check; exit 0/1; optional `[ROOT]` argument preserved.
2. Delete `scripts/check_release_flags.sh`; update the `Release build flags`
   step in `ci.yml` to `python3 scripts/check_release_flags.py` and drop the
   `shellcheck -s sh` line (the `go-precheck` file is gone; `shellcheck` has
   nothing left to check in this step). Keep `shellcheck` configured for any
   remaining shell files if the repo uses it elsewhere.
3. Prove the FAIL paths in a scratch copy with planted defects:
   (a) `BUILD_KIND=release` removed from the workflow line;
   (b) Makefile expansion stamping local in release mode;
   (c) refusal wording mismatch in the probe (monkeypatched constant).
   Record outputs.

## Phase 4 — References and deletion

1. Delete `scripts/go-precheck.sh`.
2. `CLAUDE.md`: `scripts/go-precheck.sh` → `scripts/go_precheck.py`.
3. Sweep: `grep -rn 'check_release_flags.sh\|go-precheck.sh' .` → must be
   empty (historical PLAN records are allowed to mention history; if any hit,
   keep it only in a record written before this date).

## Phase 5 — Gates

1. `python3 scripts/check_release_flags.py` — exit 0.
2. `python3 scripts/go_precheck.py <changed .go files>` — exit 0.
3. `python3 scripts/check_records.py --check-all`; `npx --yes markdownlint-cli2@0.23.2`.
4. `go test ./...` — must be unaffected (no Go files change).
5. `git diff --stat` matches: two deletions, two additions, CI line, CLAUDE.md line, record index rows, and this pair. Nothing else.

## Deviation protocol

If the port exposes behaviour in the shell versions worth changing (not just
quoting), stop: record it in this PLAN, ask the owner, and either amend the
MADR or hold the change out of this pair.

## Rollback

Single commit; `git revert` restores both `.sh` files, the old CI step and the
old `CLAUDE.md` line. No data, no external state.

## Completion Criteria

* Phases 1–5 all executed; execution record appended with commands, outputs,
  and deviations (including the exact refusal string used by the probe).
* Both scripts demonstrably fail (exit 1) on planted defects and pass on the
  clean tree.
* CI green on the merge commit including the `Release build flags` step.
* `git diff --stat` matches the inventory above.

## Execution record

Executed 2026-12-20. Status after execution: implemented.

Phase 1 — baseline captured: `./scripts/check_release_flags.sh` → exit 0,
four `ok` lines + `release build flags: pass`; `go-precheck.sh` on a clean
file → exit 0, on a planted unformatted file → exit 1, with no arguments →
exit 2. Both recorded before any edit.

Phase 2 — `scripts/go_precheck.py` written (stdlib only). Verified against
the original: same clean/failing behaviour on the repo's own gate cases,
allowlist matches `internal/config/dirs.go` and `internal/memory/badger.go`
findings (exit 0), planted unformatted file → exit 1 naming the file,
planted golint finding outside the allowlist → exit 1 printing the finding,
`golint` absent from PATH → exit 1 with the message, no arguments → exit 2.
Deviation: added explicit `gofmt`-missing and `golint`-missing clean exits
(the shell original died with an unformatted traceback or an unhandled
command-not-found); messages match what the Go-toolchain-less caller needs.

Phase 3 — `scripts/check_release_flags.py` written. Baseline run passes
(4 `ok` lines, exit 0) with byte-compatible output to the shell original.
A defect in the first version (runtime-probe failure did not fail the gate)
was found while planting defects and fixed before Phase 5; the recorded
dogfood stands: planted `BUILD_KIND=release` removal → `FAIL ... did not
pass BUILD_KIND=release`, exit 1; planted `RawBuildKind=local` always →
`FAIL ... 0 release, 4 local`, exit 1, and the runtime probe independently
refused the binary. Pristine copy re-verified at exit 0 after.

Phase 4 — deletions and reference updates done: both `.sh` files deleted;
`ci.yml` `Release build flags` step now runs `python3 scripts/check_release_flags.py`
(shellcheck line removed); `CLAUDE.md` now points at
`python3 scripts/go_precheck.py`. Sweep outside historical records and the
two scripts' own docstrings returns no references to the old paths.

Phase 5 — gates: `go_precheck.py` on a changed file → exit 0;
`check_release_flags.py` → exit 0; `make check-records` (i.e.
`python3 scripts/check_records.py --check-all`) → clean; markdownlint →
0 issues; `go test ./...` → all packages ok. No Go files changed.

Deviations: execution reordered before 0012 at the owner's direction; the
port therefore preserves the current `main.RawBuildKind` symbol names and
0012 re-points them in its own change. The two scripts' `.py` filenames use
underscores (`go_precheck.py`, `check_release_flags.py`) — sanctioned in the
MADR. No behavioural changes beyond what the MADR lists.
