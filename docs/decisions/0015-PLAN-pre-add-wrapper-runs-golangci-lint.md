---
status: "implemented"
date: 2026-12-24
associated-madr: "0015-MADR-pre-add-wrapper-runs-golangci-lint.md"
---
# Implement: Make the pre-add wrapper run golangci-lint with the repository configuration

Associated MADR: [0015-MADR-pre-add-wrapper-runs-golangci-lint.md](0015-MADR-pre-add-wrapper-runs-golangci-lint.md)

## Grounding Reference

The MADR above. Its cited lines are re-read at HEAD as step 1 before anything is built.

## Prerequisites

* The owner accepts the MADR, rules its open rows, and approves this plan.
* The owner says `proceed` or `do phase 1`.

## Goal

Land the decided rows of the MADR's state table, each with a test seen failing first. Open rows wait for the owner's ruling.

## Scope

Only the tool and its tests named in the MADR, and this repository's records index. Nothing else changes.

## Implementation Steps

1. Re-ground `scripts/go_precheck.py` at HEAD.
2. Add tests first (stubbed tool on PATH), red.
3. Add the step.
4. Plant: remove the call in a scratch copy and see G1 fail.

Exit criterion: no blocker, every decided row tested, plants caught.

## Verification

* The script's Python tests exit 0.
* `python3 scripts/check_records.py --check-all` exits 0.

## Rollback

One commit per phase after the pre-add checks; revert the commit to roll back. No release or tag is involved.

## Completion Criteria

No blocker, every decided row tested, every plant caught, the repository's own gates exit 0, and each open row ruled and built or struck.

## Execution record

Pass 1, 2026-12-24 (owner: "Accept and build all 7 (Recommended)"; MADR accepted, no row open).

* Step 1, re-ground: `scripts/go_precheck.py` ran gofmt and golint only, as the MADR says; the repository's `make lint` uses `.golangci.yml`. The repository had no tests for the script.
* Step 2, red: `scripts/test_go_precheck.py` (stub gofmt, golint and golangci-lint on a PATH holding only them) covers G1 (packages, config, finding), G2, G3, G4 (skipped file, only-deleted). Before the fix, 5 of 6 tests errored (`main()` took no `root`).
* Step 3, fix: after gofmt and golint pass, `golangci-lint run -c <root>/.golangci.yml` runs once over the unique `./dir` packages of the existing files; absence from PATH exits 1 with "golangci-lint not found on PATH"; only-missing files run nothing. After: `python3 -B -m unittest scripts/test_go_precheck.py` ran 6 tests, OK; the script on a real file of this repository exited 0.
* Step 4, plants on a scratch copy of `scripts/`, each caught: step removed (3 tests fail), finding ignored, duplicate packages, config flag dropped, absence unchecked (G2), missing file not skipped (G4, 2 tests).
* Not done: golint stays; the MADR keeps it while the pre-add flow names it. The new test file is not wired into CI or the Makefile; the verification command is run by hand.
