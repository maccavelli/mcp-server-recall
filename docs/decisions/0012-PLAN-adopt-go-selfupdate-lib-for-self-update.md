---
status: "accepted"
date: 2026-12-20
associated-madr: "0012-MADR-adopt-go-selfupdate-lib-for-self-update.md"
---

# 0012-PLAN: Adopt go-selfupdate-lib for the self-update path

Implementation plan for
[0012-MADR](0012-MADR-adopt-go-selfupdate-lib-for-self-update.md). Execution
begins only after the owner approves **this document**. Line numbers and
commands below were verified on 2026-12-20; re-verify with `grep -n` before
each phase and treat drift as a deviation under the protocol at the end.

## Grounding Reference

Current state, verified at `07be560` (main, CI green):

| Fact | Value |
|---|---|
| `go.mod` | `go 1.26.11`, `toolchain go1.27.4` |
| `selfupdate` importer files | `cmd/mcp-server-recall/update.go` (command def + `defaultUpdater`), `cmd/mcp-server-recall/update_test.go`, `cmd/mcp-server-recall/main.go` (`selfupdate.ExitCode`) |
| Bespoke command | `update.go` `newUpdateCmd`, ~110 lines; flags `--check`, `--yes/-y`, `--force`, `--version` |
| Stamps | `Makefile` lines 42–60 stamp `main.RawVersion` + `main.RawBuildKind`; `version.go` holds `RawVersion`/`RawBuildKind`/`Version` |
| `--version` consumers | `root.go` (`RootCmd.Version = Version`), `serve.go` (log + server record), CI check `awk '{print $NF}'` |
| Release-flags gate | `scripts/check_release_flags.sh` (POSIX sh): validates the Makefile stamp expansion, local-vs-release default, and a live `--check` probe; invoked by `ci.yml` (`Release build flags` step, line ~112, with `shellcheck`) |
| Publish job | `ci.yml` line ~345: `uses: maccavelli/mcplib/.github/workflows/publish-selfupdate-release.yml@8d4d89ff… # mcplib v1.4.1`, `with: bridge-release: false` |
| Target module | `github.com/maccavelli/go-selfupdate-lib` v1.27.0; `selfupdate`, `selfupdate/cli`, `buildinfo` packages — API names verified in the module cache |
| Fleet reference | `prepare-commit-msg` consumes `cli.Command(...)` with a `newUpdateUpdater` seam and `buildinfo.Identity` |
| mcplib remainder | server-side imports (`server.go`, `registration.go`, `handlers_*.go`, `internal/util/mcp_helpers.go`) — out of scope by 0012-MADR |

Target end state: `recall update` handled by `cli.Command` before cobra sees
it; `buildinfo` stamps; the release-flags gate (re-pointed at the new symbols; the Python port is 0013's job); mcplib/selfupdate
absent from the module graph; `mcplib` otherwise untouched.

## Prerequisites

1. Owner approval of the PLAN (status flips to in-progress).
2. Baseline green: `go test ./...` on this tree (known good at 07be560).
3. The owner has authority to push a tag later; this PLAN does not push a tag.
4. Network access for `go get` (module proxy).

## Phase 1 — Toolchain and dependencies

1. `go get github.com/maccavelli/go-selfupdate-lib@v1.27.0`
2. Bump `go 1.26.11` → `go 1.26.12`; `toolchain go1.27.4` → `toolchain go1.27.5`.
3. `go mod tidy` — confirm the mcplib/selfupdate line disappears from
   `go.sum` after Phase 2 (it may linger until then; fine).
4. `go build ./...` (expect failure only in the files Phase 2 rewrites).

## Phase 2 — Replace the hand-rolled update path

1. Replace `cmd/mcp-server-recall/update.go` with a new file
   `update_cmd.go` (delete `update.go`) wiring the canonical command the way
   `prepare-commit-msg` does:
   - `buildUpdater` (module-level func variable, test seam) building
     `selfupdate.New(...)` with `NewGitHubSource{Owner:"maccavelli", Name:"mcp-server-recall"}`,
     `UserAgent: "mcp-server-recall/" + buildinfo.Identity().Current()`,
     `NewExactAssetSelector(updatePlatforms)` (keep the four platforms and
     the frozen profile), `NewStrictVersionPolicy`, `NewStandaloneInstaller`,
     `selfupdate.DiscardReporter()` / `NonInteractiveConfirmer()` — the cli
     layer supplies the interactive pair on a TTY.
   - `runUpdate(ctx, args []string) int`
     calling `cli.Command(ctx, args, "mcp-server-recall", buildinfo.Identity(), buildUpdater, updateStreams())`.
   - `updateStreams()` = `cli.StdioOptions()` with `Stdout: RealStdout`
     (JSON lands on the real stdout; the protocol stdout stays consumed by
     the server path), `Stderr: os.Stderr`.
2. Root dispatch in `Execute()` (`root.go`): before `RootCmd.Execute()`,
     if `len(os.Args) > 1 && os.Args[1] == "update"`, return
     `runUpdate(context.Background(), os.Args[2:])`. Delete the
     `skipConfigAnnotation` lookup for update if it becomes unused; the
     annotation itself stays for any other command using it (check: only
     update used it — then remove it entirely and its test, noting the
     removal in the commit).
3. `main.go`: replace `selfupdate.ExitCode(selfupdate.Result{}, err)` with
   plain `os.Exit(1)` on error (the exit-code contract now lives in
   `cli.Command`'s own `os.Exit`); the error path there can never evaluate a
   selfupdate error anymore.
4. `main.go` / `root.go`: `Version` now derives from
   `buildinfo.Identity().Current()` (trim leading `v`), preserving the exact
   `--version` output format `mcp-server-recall version X.Y.Z`.

## Phase 3 — Stamps and release plumbing

1. `version.go`: delete `RawVersion`/`RawBuildKind`; derive `Version` from
   `buildinfo.Identity().Current()` (trim leading `v`). Keep the constant
   name so call sites (`Serve`, RootCmd, server config) are untouched.
2. `Makefile`: all four `build-*`/`build`/`windows-amd64` ldflags become
   `-X github.com/maccavelli/go-selfupdate-lib/buildinfo.version=$(VERSION) -X github.com/maccavelli/go-selfupdate-lib/buildinfo.kind=$(BUILD_KIND)`.
3. `ci.yml`: the `go` job's `make build-all VERSION="$TAG" BUILD_KIND=release`
   line is unchanged (it only passes variables) — but verify the built
   binary's `--version` output against `"$TAG"` at the existing step that
   prints `go version -m` (no format change required as long as `--version`
   output keeps `… version X.Y.Z` with the tag in the last field).
4. Repoint the release-flags gate at the new stamp symbols: the workflow
   grep stays; `main.RawBuildKind=release` becomes `buildinfo.kind=release`
   (and the `-X …` greps match the new `-X` target); the runtime probe's
   expected refusal text is updated to the go-selfupdate-lib message (read
   from the module source at implementation time). If 0013 has already landed,
   this edits `scripts/check_release_flags.py`; otherwise it edits
   `scripts/check_release_flags.sh`, which 0013 then ports verbatim in
   behaviour. No structural rewrite here — that is 0013's scope.
5. `ci.yml` publish job: switch `uses:` to
   `maccavelli/go-selfupdate-lib/.github/workflows/publish-selfupdate-release.yml@3bc0f45a663c5b2b0a476de0c707054725a09640 # v1.27.0`;
   delete the `bridge-release: false` line.
6. `docs/guides/` reference sweep: any mention of `mcplib/selfupdate` or the
   old stamp names is updated; README's `update` section gains the new flags
   (`--json`, `--dry-run`, `--channel`) and stays accurate about exit codes.

## Phase 4 — Tests

`cmd/mcp-server-recall/update_test.go` is rewritten against the new seam:

* `TestUpdateDoesNotInitializeConfig` — invoke the `update` dispatch; assert
  `Cfg == nil` afterwards (annotation no longer involved).
* `TestUpdateCheckExit10` — fake updater reports update available; assert
  exit 10 and that no install happened.
* `TestUpdateCheckUpToDateExit0`, `TestUpdateErrorExit1`.
* `TestUpdateJSONStdoutPurity` — `--json --check`: exactly one JSON object on
  the stdout writer passed in, nothing on the human stderr writer.
* `TestUpdateDeclinesOnEOF` — stdin at EOF → treated as decline, exit 0.
* `TestUpdateVersionRollback` — `--version v1.0.0` reaches the updater request
  verbatim as `TargetVersion`.
* `TestUpdateStdoutUntouchedWhenUpdating` — default (non-JSON) run leaves the
  real stdout untouched; everything on stderr.

All tests inject the updater; no network. `go test ./...` and
`go test -race ./cmd/...` must pass.

## Phase 5 — Gates and docs

1. The release-flags gate passes locally (`sh scripts/check_release_flags.sh`, or `python3 scripts/check_release_flags.py` if 0013 has landed); its `FAIL` path proven by a planted bad stamp in a scratch copy.
2. `python3 scripts/check_records.py --check-all` and `make markdownlint`.
3. `grep -rn "mcplib/selfupdate" --include='*.go' .` → empty;
   `go list -m all | grep mcplib` shows only the server-side module path
   (root), unchanged.
4. `git diff --stat` reviewed; README's update section matches reality
   (flags listed, exit codes, install examples still valid).
5. MADR 0012 flips to `accepted` when the owner approves this PLAN; PLAN
   flips to `implemented` at the end of Phase 6.

## Phase 6 — Live smoke (owner-supervised)

The `update --check` path is a GitHub API call. Run once, locally, against the
real release service, with the built binary, when the owner is ready:
`./mcp-server-recall update --check; echo $?` — expect exit 0/10 with a sane
message. No install is performed. (Owner may defer this; CI's next tag is the
true end-to-end proof.)

## Deviation protocol

Any drift from the 0012-MADR decision (different wiring, different symbols,
keeping `RawVersion` “just in case”, keeping the cobra command) stops the
phase; the MADR is amended first (or the plan is), then the code follows.
Silently strengthening scope (e.g. touching the MCP server migration) is a
deviation even if it looks trivial.

## Rollback

* Any phase before Phase 6: revert the phase's commits; `go mod` returns to
  the mcplib/selfupdate state; CI release gate reverts with the same revert.
* After a tag cut from this work: fix-forward via a new patch tag; do not move
  or re-create tags. The publish workflow pin is the only external dependency
  and it is one line to revert.
* The Python script is additive-then-destructive within one commit; if its
  behavior regresses, restoring the `.sh` from the same commit is trivial,
  but the expected failure mode is "check fails loudly", never "check passes
  wrongly" — verify the `FAIL` path explicitly (step 3).

## Completion Criteria

* `go build ./...`, `go vet ./...`, `go test ./...` green; race pass on
  `cmd/...`.
* `go list -m all | grep -c mcplib/selfupdate` → 0;
  `grep -rn "mcplib/selfupdate" .` → nothing.
* The release-flags gate exits 0; its FAIL path demonstrated in the
  execution record.
* CI green on the merge commit, including the rewritten release-flags step.
* Docs and README consistent; 0012 artefacts marked implemented/accepted in
  the same change.
* Execution record appended with dates, outputs, and any deviations.
