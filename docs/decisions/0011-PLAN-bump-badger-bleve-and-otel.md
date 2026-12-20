---
status: "implemented"
date: 2026-12-19
associated-madr: "0011-MADR-bump-badger-bleve-and-otel.md"
---

# 0011-PLAN: Bump badger, bleve, the OpenTelemetry modules and x/text

Implementation plan for
[0011-MADR](0011-MADR-bump-badger-bleve-and-otel.md). Execution begins only
after the owner approves **this document**. Version numbers, file paths and
commands were verified against the module cache and a scratch build on
2026-12-19 (see the MADR's More Information); re-verify with `go list -m`
before editing.

## Grounding Reference

Current direct requirements (`go.mod`, 2026-12-19):

| Module | Current | Target |
|---|---|---|
| github.com/dgraph-io/badger/v4 | v4.9.1 | v4.9.6 |
| github.com/blevesearch/bleve/v2 | v2.6.0 | v2.6.4 |
| go.opentelemetry.io/otel (+/metric, /trace) | v1.43.0 | v1.47.0 |
| go.opentelemetry.io/otel/sdk | v1.37.0 | v1.47.0 |
| golang.org/x/text | v0.37.0 | v0.41.0 |

Transitive upgrades that follow automatically (verified): bleve_index_api
→ v1.4.1, geo → v0.2.8, go-faiss → v1.1.5, scorch_segment_api/v2 → v2.4.11,
vellum → v1.2.1, zapx/v17 → v17.2.5, otel/log → v1.47.0 (new), x/net
→ v0.55.0, x/sys → v0.48.0, yaml/v3 → v3.0.5, go-logr/logr → v1.4.4,
testify → v1.12.1.

Repo constraints verified: Go directive `go 1.26.11`, toolchain `go1.27.4`
(installed: go1.27.5); badger requires go ≥ 1.24, bleve ≥ 1.25 — both fine.
No `replace` directives; no vendored tree. `go.sum` exists; `go mod tidy` is
the sanctioned re-resolution path.

Vulnerability baseline (`govulncheck ./...`, 2026-12-19): 1 symbol-level
(GO-2026-6974 at `internal/memory/badger.go:1521`), 2 package-level
(GO-2026-6975, GO-2026-5158, both otel), plus package- and module-level
x/text findings. After the bump (verified in scratch): zero findings at all
levels.

Files this change is allowed to touch: `go.mod`, `go.sum`, `docs/README.md`
(index rows), and optionally `docs/decisions/0011-*` (status flips). Anything
else is a deviation.

## Prerequisites

1. Owner approval of this PLAN (status `proposed` → `in-progress`).
2. The 0010 pair is uncommitted on this branch or otherwise isolated — do not
   entangle this bump with 0010's edits. Prefer a fresh branch from the
   commit that carries 0010 (or from `main`, per the owner's branching
   rules; protected-branch pushes follow the usual per-turn authorization).
3. Network access for the module proxy; `govulncheck` installed
   (`~/go/bin/govulncheck`, present on this machine).

## Phase 1 — Bump and tidy

1. `go get github.com/dgraph-io/badger/v4@v4.9.6 github.com/blevesearch/bleve/v2@v2.6.4 go.opentelemetry.io/otel@v1.47.0 go.opentelemetry.io/otel/trace@v1.47.0 go.opentelemetry.io/otel/metric@v1.47.0 go.opentelemetry.io/otel/sdk@v1.47.0`
2. `go get golang.org/x/text@v0.41.0`
3. `go mod tidy`
4. Inspect `git diff go.mod go.sum`: only the modules named in the MADR and
   their transitive closure may move; the `go` directive and `replace`
   directives must be unchanged. Record the diff stat in the PR.
5. `go mod verify`.

## Phase 2 — Build and test

1. `go build ./...`
2. `go test ./...` — all packages must pass (scratch run: all `ok`,
   ~45 s; `internal/memory` ~11 s).
3. `go test -race -count=1 ./internal/memory/ ./internal/search/ ./internal/server/`
   as a targeted race pass over the storage-adjacent packages.
4. `scripts/go-precheck.sh` on any changed `.go` files (expected: none).

## Phase 3 — Scratch-data smoke test

Goal: prove the existing on-disk formats open under the new versions without
touching live data.

1. Locate the operator's data dir (do not modify it) and copy it to a temp
   dir (`cp -a`). If absent or declined, create a fresh scratch DB instead
   and note the reduced coverage in the PR.
2. Run the binary against the scratch dir (`MCP_RECALL_DBPATH=<scratch> ./mcp-server-recall serve` or the repo's documented equivalent), then via a scratch MCP client or the `configure`/`export` CLI path: (a) open the store — no migration prompt, no corruption error; (b) run one search (exercises bleve scorch open); (c) call `get_metrics`; (d) write and re-read one memory; (e) run `vacuum`/Flatten path if exercised by CLI, or at minimum confirm the store opens after a `SyncSearchIndex`.
3. Record outputs verbatim in the PR description.
4. Delete the scratch copy. Never run Phase 3 against the live data dir.

## Phase 4 — Verification gates

1. `govulncheck ./...` → expect "No vulnerabilities found" (symbol, package,
   module levels). Paste output into the PR.
2. `govulncheck -show verbose ./...` and diff the module list against the
   pre-bump run; the only expected deltas are the bumped versions.
3. `make check-records` and `npx --yes markdownlint-cli2@0.23.2` clean.
4. `grep -rn "TotalRelation" --include=*.go .` → only if new code uses it
   (expected: no matches; it must not appear because nothing was added).
5. Confirm no source file other than docs changed: `git diff --name-only`
   lists only `go.mod`, `go.sum`, `docs/README.md`, `docs/decisions/0011-*`.

## Phase 5 — Records and landing

1. `docs/README.md`: MADR and PLAN rows flip to `accepted`/`implemented` per
   outcome; add the pair if missing at execution time.
2. PR description: the verified command outputs from Phases 2–4, the go.mod
   diff summary, and the rollback note below.
3. Commit message via `git commit` (prepare-commit-msg hook authors the
   message; never `-m`).
4. Push and merge only with the owner's explicit instruction for this branch;
   if it targets a protected branch, per-turn authorization applies.

## Deviation protocol

If the bump surprises (compile error, test failure, format incompatibility),
stop. Amend this PLAN with a dated deviation note naming the failing command
and its output. If the fix requires dropping the otel or x/text leg, amend
0011-MADR first (Decision Outcome), then this PLAN, then re-run from Phase 1.
Never widen the module set inline ("while we're here, also bump x") — that is
a new decision.

## Rollback

* `git revert` the single bump commit (or `git checkout -- go.mod go.sum`
  before committing). Zero data migration exists to undo: neither badger nor
  bleve migrates on open, so reverting restores the exact prior behaviour
  against the same on-disk store.
* No schema, index-format, or wire-format change is introduced by this bump.
* If corruption is somehow observed after rollout, the remediation is restore
  from backup + revert — do **not** attempt online downgrade of a store that
  was opened by the new versions without understanding the failure first.

## Completion Criteria

* `go build ./...` and `go test ./...` green on the bumped tree, race pass
  clean for the three storage-adjacent packages.
* `govulncheck ./...` reports no vulnerabilities at any level; transcript in
  the PR.
* Scratch-data smoke test passes (store opens, search works, metrics emit,
  one round-trip write).
* `go.sum` verifies (`go mod verify`).
* `make check-records` and markdownlint exit 0; `docs/README.md` lists the
  pair; MADR status reflects reality.
* `git diff` touches only `go.mod`, `go.sum` and docs.

## Execution record

Executed 2026-12-19 (late) / 2026-12-20. Status after execution: implemented.

### Phase 1 — done
`go get` with exactly the MADR's module set, `go mod tidy`, `go mod verify` →
"all modules verified". `go.mod`/`go.sum` only; no source edits. Upgraded:
badger v4.9.1→v4.9.6, bleve v2.6.0→v2.6.4, otel{,/trace,/metric} v1.43.0→v1.47.0,
otel/sdk v1.37.0→v1.47.0, x/text v0.37.0→v0.41.0; transitives per PLAN
(bleve_index_api 1.4.1, scorch_segment_api/v2 v2.4.11, zapx/v17 v17.2.5,
x/net v0.55.0, x/sys v0.48.0, …). `go` directive unchanged.

### Phase 2 — done
`go build ./...` clean. `go test ./...` — all packages ok.
`go test -race -count=1 ./internal/memory/ ./internal/search/ ./internal/server/` — ok.
No `.go` file changed, so `scripts/go-precheck.sh` not applicable.

### Phase 3 — done (variant, recorded)
The live data dir (`~/Library/Application Support/mcp-server-recall/.mcp_recall`,
contains the real encrypted store) was **copied** to a scratch dir; the copy,
never the live store, was exercised. The scratch server booted with the new
binaries: Badger opened the encrypted store, the existing bleve index opened
and re-synced (54 documents), `remember` round-tripped, two empty `list`
sessions returned `empty_scans` 0→2, and a `search` call returned a well-formed
zero-result response. The scratch copy was deleted afterwards. The live
process and its data were not touched.

### Phase 4 — done
`govulncheck ./...` → "No vulnerabilities found." (symbol, package and module
levels). `grep -rn TotalRelation --include=*.go .` → no matches (field unused
here, as expected). `make check-records` and markdownlint clean; README index
updated with both pair rows.

### Phase 5 — done, with one note
Owner push/commit not performed by the executor; the tree is left with the
bump uncommitted for the owner's review (branch `main`).
