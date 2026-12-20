---
status: "accepted"
date: 2026-12-20
decision-makers: maccavelli
consulted: maccavelli
informed: maccavelli
---

# 0013-MADR: Rewrite the repository's tooling shell scripts in Python

## Context and Problem Statement

Two tooling scripts in `scripts/` are shell; everything else the repository
runs for quality gates is already Python:

| Script | Lines | Interpreter | Invoked by | Purpose |
|---|---|---|---|---|
| `scripts/check_release_flags.sh` | 97 | POSIX sh | CI `Release build flags` step (`.github/workflows/ci.yml`, with `shellcheck`) on every push | Gates the tag build: the workflow's `make build-all` line must pass `BUILD_KIND=release`, the four stamp builds must stamp the release build kind, the local default must stay `local`, and a built binary's `update --check` must refuse |
| `scripts/go-precheck.sh` | 55 | bash | The agent pre-commit flow; referenced by `CLAUDE.md` ("Before staging, run `scripts/go-precheck.sh` on the changed Go files") | Per-file `gofmt -l` and `golint`, with a two-entry allowlist for the known-acceptable findings |

Both are correct today, but both are the kind of shell that is expensive to
maintain and risky to modify:

* `check_release_flags.sh` mixes `sed`/`grep` pipelines for parsing a
  workflow file, shell-arithmetic booleans, and a runtime probe that
  builds a binary — quoting and word-splitting are doing load-bearing work.
* `go-precheck.sh` implements an allowlist with `grep -vE` over free text,
  and its exit contract (`0` pass, `1` findings, `2` usage error) is fine but
  implicit.
* The repository's other automation (`scripts/check_records.py`) is plain,
  readable, stdlib-only Python that the whole team already reads and the
  gates already trust. The two shell scripts are the outliers.

The installer is explicitly **out of scope**: `scripts/install.sh` and
`scripts/install_test.sh` are release artifacts (checksum-verified public
installer), a different risk category with their own review surface; the
owner excluded them.

## Decision Drivers

* Uniform tooling language: one interpreter to target, one test story, one
  style, across `scripts/` (excluding the install path).
* Fidelity over cleverness: the rewrite preserves observable behaviour —
  same arguments, same exit codes, same output shape — with the two
  deliberate deltas called out below, so CI and muscle memory do not change.
* Reviewability: the release-flags check is a safety gate for the tag
  pipeline; a readable port with named functions beats a longer shell file.
* No new dependencies: stdlib Python 3 only, like `check_records.py`.
* CI already runs on `ubuntu-24.04`, which ships `python3`; local dev machines
  have it (used daily for `make check-records`).

## Considered Options

1. **Keep both as shell; rewrite only opportunistically.**
2. **Rewrite both in Python as a pair, preserving CLI contracts** (chosen).
3. **Rewrite `check_release_flags.sh` only**; leave `go-precheck.sh` for a
   later day.
4. **Convert the gates to Go** (a `cmd/gategen`-style tool) — a new
   first-party binary for two scripts is overkill and would need its own
   release consideration.

## Decision Outcome

Chosen option: **Option 2 — rewrite both in Python, preserving behaviour.**

Concretely:

1. **`scripts/check_release_flags.py`** replaces `scripts/check_release_flags.sh`.
   Same checks, same order, same pass/fail semantics:
   * workflow defines `make build-all` on one line and that line passes
     `BUILD_KIND=release`;
   * `make -n build-all VERSION=x BUILD_KIND=release` expands to four builds
     all stamping the release build kind;
   * `make -n build-all` (no BUILD_KIND) expands to four local stamps;
   * the runtime probe builds the host-native binary into a temp dir and
     runs `update --check`, expecting the refusal of a non-release build.
   The script keeps the `[ROOT]` optional argument (default: repo root
   derived from `__file__`), prints one line per check (`ok …` /
   `FAIL <what>`), exits `0` on success, `1` otherwise. The stamp symbol
   whatever symbols the script checks at the time of the port — 0013 lands
   before 0012, so that is the pre-0012 `main.RawBuildKind`; 0012 re-points
   the ported script to `buildinfo.kind` afterwards. The refusal string stays
   the current one until then; 0012 updates it.
2. **`scripts/go_precheck.py`** replaces `scripts/go-precheck.sh`. Same
   interface: file paths as argv, non-Go arguments ignored, `gofmt -l` over
   the files, `golint` over each existing file, the same two-entry allowlist
   (`internal/config/dirs.go` ConfigDir stutter; `internal/memory/badger.go`
   MemoryStore stutter) matched by regex on the same lines of output, same
   exit codes (`0` pass, `1` findings, `2` usage error), same behaviour when
   `golint` is absent (fails with the same message class as today).
3. **Deletions and references.** The `.sh` files are removed. CI's
   `Release build flags` step invokes `python3 scripts/check_release_flags.py`
   and drops `shellcheck` for this script; `CLAUDE.md`'s reference to
   `scripts/go-precheck.sh` is updated to `scripts/go_precheck.py`.
   `install.sh` / `install_test.sh` are untouched.
4. **No behaviour changes beyond the port.** Bugs found during the port are
   recorded as deviations (and, if any require a decision, escalated before
   being folded in), never silently "fixed".

### State table

| State / input | Outcome | Pinned by |
|---|---|---|
| `check_release_flags.py` on a conforming tree | exit 0; four `ok` lines | CI gate, every push |
| planted `make build-all` line without `BUILD_KIND=release` | `FAIL` line, exit 1 | PLAN Phase 3, planted-defect check |
| planted local-stays-release misbuild (or vice versa) | `FAIL`, exit 1 | PLAN Phase 3 |
| host without a buildable target for the probe | probe skipped, other checks still gate; exit reflects them | code inspection + run on this host |
| `go_precheck.py` on clean staged files | exit 0 | run on this repo before commit |
| planted unformatted file | exit 1, lists the file | PLAN Phase 2 |
| `golint` finding outside the allowlist | exit 1, finding printed | PLAN Phase 2 |
| `golint` findings inside the allowlist | exit 0 | existing baseline |
| `golint` not installed | exit 1 with a message naming golint, as the shell script does today | PLAN Phase 2 |
| `install.sh` / `install_test.sh` | untouched by this change | `git diff --stat` excludes them |

Open rows: none beyond the two deliberate deltas: the refusal wording in the
runtime probe (taken from the library source, pinned in the PLAN) and the
file rename `go-precheck.sh` → `go_precheck.py` (underscore, for module-path
sanity), both stated above.

## Consequences

* Good, because the two gates become reviewable, testable Python with named
  functions instead of `sed | grep` pipelines embedded in pipelines.
* Good, because one scripting language remains in `scripts/`, matching
  `check_records.py`; no `shellcheck` dependency for this repo's Python path.
* Good, because failure modes stay loud (non-zero exit, named step), which is
  what the pre-commit gate and CI rely on.
* Neutral, because `go_precheck.py` replaces `go-precheck.sh` by name with a
  hyphenless filename; `CLAUDE.md` and agent instructions are updated in the
  same change.
* Neutral, because CI needs `python3` (already present on `ubuntu-24.04` and
  on every dev host that runs the make targets).
* Bad, because a rewrite is never free: the proof is the planted-failure
  gates in the PLAN, not optimism.
* Bad, because the first weeks carry two names in flight in anyone's muscle
  memory (`go-precheck.sh`); mitigated by the CLAUDE.md update and by
  removing the shell file so stale invocations fail loudly with "no such file".

## Confirmation

* `python3 scripts/check_release_flags.py` exits 0 on this tree.
* Both scripts' failure modes are demonstrated once, against planted defects,
  and the outputs recorded in the PLAN execution record.
* `go test ./...` unaffected; `python3 scripts/check_records.py --check-all`
  and markdownlint clean; `make` targets that referenced the shell scripts
  (none — `make check-records` uses python already) unchanged.
* `git diff --stat` shows exactly the two deletions, two additions, the CI
  step edit and the doc/reference updates — nothing else.

## Pros and Cons of the Options

### Option 1 — Keep as shell

* Good, because zero work and zero risk of porting bugs.
* Bad, because the next person to touch either script fights quoting again;
  the release gate stays the least maintainable file in the repo.

### Option 2 — Port both to Python (chosen)

* Good, because it removes a whole language from the tooling surface while
  preserving behaviour, and makes the release gate testable like the other
  record tooling.
* Bad, because it is real work with real regression risk — mitigated by the
  planted-defect gates and golden-output comparison during the port.

### Option 3 — Port only the release gate

* Good, because the riskier gate gets the better tooling first.
* Bad, because it leaves the split-tooling state in place; the stated goal is
  that tooling is one language.

### Option 4 — Port to Go

* Good, because one language across the whole repo.
* Bad, because these gates gain nothing from a compiled binary, the build
  cost lands in every invocation context (including CI), and the repo's
  working scripting language is already Python.

## More Information

* 0012-PLAN (which lands after this pair) re-points the release gate at the
  new `buildinfo` stamps inside the Python port; this pair ships the
  behaviour-preserving port first.
* `0008-MADR` introduced `check_release_flags.sh`; it stays as the historical
  record, unedited.
* `CLAUDE.md` references `go-precheck.sh`; it is updated in the same change
  to `go_precheck.py`.
* `install.sh`, `install_test.sh`: out of scope by owner decision; a future
  pair may consider them, but mixing a network-facing installer into a
  gate-port is not that pair's job.
