---
status: "accepted"
date: 2026-12-24
decision-makers: owner
---
# Make the pre-add wrapper run golangci-lint with the repository configuration

## Context and Problem Statement

`scripts/go_precheck.py` runs gofmt and golint only (its docstring, lines 2-11), so pre-add misses what `make lint` catches; two CI failures on 2026-12-22 came from that gap. The global pre-add rule requires golangci-lint over the packages of the staged files, with the repository's `.golangci.yml`.

## Decision Drivers

* A silent wrong answer in a gate or tool is worse than a loud one.
* Each fix is small and needs a test seen failing first.
* Fleet records name no host, account or real path.

## Considered Options

* Add a golangci-lint step over the changed files' packages, config from the repository (recommended)
* Replace golint with golangci-lint
* Leave as is and rely on `make lint`

## Decision Outcome

Chosen option: "Add a golangci-lint step over the changed files' packages, config from the repository", because add the step and keep gofmt; golint stays only while the repository's lint config still names it.

Accepted 2026-12-24 by the owner's ruling "Accept and build all 7 (Recommended)"; no row is open.

### State table

| Row | Case | State | Outcome | Test |
| :--- | :--- | :--- | :--- | :--- |
| G1 | changed Go files, golangci-lint present | decided | run `golangci-lint run` over the unique packages of the files; a finding fails the run | test with a stub `golangci-lint` on PATH that exits 1 |
| G2 | golangci-lint absent from PATH | decided | exit nonzero with a message, as gofmt and golint do today | test with an empty PATH entry |
| G3 | no Go files given | decided | exit 0 without running it | test: no arguments |
| G4 | deleted or renamed file in the list | decided | skipped, as the existing per-file loop does | test: missing path |

## Consequences

* Good, because each decided row has one test that fails on the unfixed tool.
* Bad, because an open row waits for the owner and its fix is not built until then.
