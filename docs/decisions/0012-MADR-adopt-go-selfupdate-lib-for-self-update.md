---
status: "accepted"
date: 2026-12-20
decision-makers: maccavelli
consulted: maccavelli
informed: maccavelli
---

# 0012-MADR: Adopt go-selfupdate-lib for the self-update path, retiring mcplib/selfupdate and the hand-rolled update command

## Context and Problem Statement

Recall has a self-update mechanism built from two layers that should not
coexist anymore:

1. `github.com/maccavelli/mcplib/selfupdate` — the mechanics (GitHub release
   discovery, asset selection, SHA-256 verification, locked in-place
   replacement, exit codes). mcplib is being retired as a module; its
   go-sdk-adjacent surface moves to `go-mcp-lib` (this repo's server side is
   planned to follow 0016-MADR's migration), and its self-update surface has
   already moved out.
2. `cmd/mcp-server-recall/update.go` — a hand-rolled ~110-line cobra command
   (`newUpdateCmd`, `defaultUpdater`, `newUpdater` seam, `buildKind`,
   `skipConfigAnnotation` handling in `root.go`), plus ~210 lines of tests
   (`update_test.go`), plus build stamping (`main.RawVersion` / `RawBuildKind`
   in `cmd/mcp-server-recall/version.go`) wired through
   `Makefile` (all four `-X main.RawVersion=… -X main.RawBuildKind=…` lines),
   `.github/workflows/ci.yml`, and the assertion script
   `scripts/check_release_flags.sh`.

There is now an upstream, maintained replacement for **both** layers:
`github.com/maccavelli/go-selfupdate-lib` (current release v1.27.0, commit
`3bc0f45a663c5b2b0a476de0c707054725a09640`). Its `selfupdate` subpackage is a
re-home of `mcplib/selfupdate` with identical API and fixes (their
0002-MADR); its `selfupdate/cli` subpackage is a canonical `update` command
consumed by the fleet (e.g. `prepare-commit-msg`, which runs it via
`cli.Command(ctx, args[1:], name, buildIdentity(), newUpdateUpdater,
cli.StdioOptions())` — verified in that repository's `main.go` and
`update.go`). Its `buildinfo` subpackage owns the release-stamp decision
(`version`/`kind` linker symbols, `KindRelease` only when the stamp is
`release` **and** the version matches `^v\d+\.\d+\.\d+(-[a-z0-9.]+)?$`).

The release pipeline has the same shape of debt: recall's `publish` job calls
`maccavelli/mcplib/.github/workflows/publish-selfupdate-release.yml@8d4d89ff…`
— a workflow inside the module being retired — and passes `bridge-release:
false`, an input the replacement workflow does not accept. The replacement
(`maccavelli/go-selfupdate-lib/.github/workflows/publish-selfupdate-release.yml`
@`3bc0f45…`, verified present in the module repository) is the fleet standard.

Audience/behaviour constraints that shape the fix:

* The tagged-release flow must keep working: tag push → ci.yml builds four
  binaries → release workflow stages + publishes; Linux amd64 `--version`
  output is checked against the tag by the workflow (`awk '{print $NF}'`).
* `recall update` must never touch stdout when not built for a pipe
  (protocol purity) — all chatter goes to stderr; `--json` is opt-in.
* The command must not initialise Viper/fsnotify/the datastore merely to
  answer an update query (existing annotation machinery exists for this).
* Exit codes are contractual today: `0` up-to-date/installed/declined,
  `10` update available under `--check`, `1` error. `README.md` documents
  `--check` exit 10 and the `--version` flag; `scripts/check_release_flags.sh`
  enforces the stamp behaviour end to end, including a runtime probe.

Nothing about the MCP server, the wire protocol, the datastore, or any
consumer-visible tool schema changes in this record.

## Decision Drivers

* One self-update implementation per fleet, upstream, instead of a per-repo
  re-derivation that drifts (recall has not received the ~40 fixes the
  re-homed module carries: Windows rename-retry, integrity-checked `--version`,
  EOF-means-decline at the prompt, installer-returns-unapplied-is-an-error,
  typed nil rejection, asset-selection tightening, HTTPS-only redirects,
  event ordering, error naming and single-line summarisation).
* Recall's copy of the flags/updater wiring (`update.go`) is the largest
  remaining `mcplib/selfupdate` call site; the import cannot stay after
  mcplib's removal path (0016-MADR) completes.
* The canonical `cli.Command`/`StdioOptions` contract gives recall
  `--dry-run`, `--json` and `--channel` for free, and deletes the bespoke
  `FlagSet` duplication (`--yes/-y`, `--check`, `--force` are defined there
  already).
* Release stamping must be enforceable, not aspirational: keep the existing
  `check_release_flags.sh` discipline, but point it at the library's symbols.
* Recall's `go` floor is `1.26.11`; `go-selfupdate-lib` v1.27.0 requires
  `go >= 1.26.12` and recommends toolchain `go1.27.5` (as do its own docs and
  the fleet's 0020-MADR). Bumping the directive is mandatory, not optional.
* Risk of regression to existing users: moderate but bounded — exit codes are
  preserved by the library contract; output wording changes (documented).

## Considered Options

1. **Do nothing / keep mcplib/selfupdate + local command wiring.**
2. **Swap the import only** — `mcplib/selfupdate` → `go-selfupdate-lib/selfupdate`;
   keep recall's `update.go`, own DebugRelay, `RawVersion`/`RawBuildKind` stamps.
3. **Full canonical adoption (chosen)** — import swap **and** replace the
   hand-rolled command with `selfupdate/cli.Command`, stamp through
   `buildinfo.version`/`buildinfo.kind`, point CI's publish job at the new
   reusable workflow, drop `bridge-release`, keep the flag/exit-code contract.
4. **Vendor the library into recall** — fork-in-tree; rejected: defeats the
   fleet-consolidation point and forfeits upstream fixes.

## Decision Outcome

Chosen option: **Option 3 — full canonical adoption.**

Concretely:

1. **Modules.** `go get github.com/maccavelli/go-selfupdate-lib@v1.27.0`; bump
   `go 1.26.11 → 1.26.12` and `toolchain go1.27.4 → go1.27.5`; `go mod tidy`.
   `github.com/maccavelli/mcplib` leaves the module graph only via the
   parallel 0016-track removal — this record removes `mcplib/selfupdate`
   usage from `update.go`/`main.go`/`update_test.go` only.
2. **Delete the bespoke command.** Remove `cmd/mcp-server-recall/update.go`'s
   `newUpdateCmd`, `defaultUpdater`, `updatePlatforms` construction, and
   `buildKind()`; keep one shared `buildUpdater()` (equivalent of
   prepare-commit-msg's `newUpdateUpdater`) used by the registered command.
3. **Wire the canonical command.** `main.go` (or a thin `update_cmd.go`):
   intercept `recall update …` **before** `RootCmd.Execute()` exactly as
   `prepare-commit-msg` does (`args[0] == "update"`), call
   `cli.Command(ctx, args[1:], "mcp-server-recall", buildinfo.Identity(),
   buildUpdater, updateStreams())`, `os.Exit` its return. `update` leaves the
   cobra tree entirely — it no longer needs `skipConfigAnnotation` for update
   (the annotation remains for any other pre-existing exempt command if any
   survives).
4. **Streams.** `updateStreams()` = `cli.StdioOptions()` with
   `Stdout` routed to recall's real stdout (`RealStdout`) so `--json` output
   lands on the JSON channel while everything else stays on stderr; `Stderr`
   is `os.Stderr`. This preserves "update never writes the protocol stream".
5. **Version stamping.** Makefile and `.github/workflows/ci.yml` stamp
   `-X github.com/maccavelli/go-selfupdate-lib/buildinfo.version=<TAG>` and
   `-X github.com/maccavelli/go-selfupdate-lib/buildinfo.kind=<BUILD_KIND>`
   instead of `main.RawVersion`/`main.RawBuildKind`. `version.go` keeps
   `Version` for the many call sites (`RootCmd.Version`, `Cfg`, server banner)
   but derives it from `buildinfo.Identity().Current()` (trimming the leading
   `v`), so there is exactly one source of truth and `--version`'s last token
   stays the bare version the CI awk-check expects.
6. **Release pipeline.** `ci.yml` `publish` job: switch to
   `maccavelli/go-selfupdate-lib/.github/workflows/publish-selfupdate-release.yml@3bc0f45a663c5b2b0a476de0c707054725a09640 # v1.27.0`,
   drop `bridge-release: false`.
7. **Repoint `scripts/check_release_flags.py`** (produced by 0013) at the two
   `buildinfo` symbols instead of `main.RawBuildKind` (one substitution plus
   the probe's expected-refusal wording, taken from the library source at
   implementation time — not guessed). The shell-to-Python port of the gate
   is 0013's scope; this record only retargets whichever form exists when it
   executes (`.sh` if 0013 has not landed, `.py` otherwise).
8. **Tests.** `update_test.go` is rewritten against the new seam
   (`buildUpdater` replaced by a test hook, mirroring
   `newUpdateUpdater` in prepare-commit-msg): assert exit 0/10/1 for
   success/available/error; `--check` writes nothing to Stdout; on
   `--check` with an update, exit 10; update path never constructs Viper
   (`Cfg` stays nil). The 100%-network-free property of the suite is kept.
9. **Docs.** README's update section (flags list grows `--dry-run`,
   `--json`, `--channel`; `--check` semantics unchanged), 0008-MADR cross-ref
   stays valid (release-stamp contract preserved, symbols changed).

### State table

| State / input | Outcome | Pinned by |
|---|---|---|
| `recall update --check` on release binary, update available | exit 10; nothing installed; stderr summary | `TestUpdateCheckExit10` |
| `recall update --check`, up to date | exit 0 | same file |
| `recall update --check` on local build | exit 1; refused (not a release) | `check_release_flags.sh` runtime probe, retooled for the new stamps |
| `check_release_flags` in CI | passes on this tree, fails on a planted bad stamp | `check_release_flags.sh`; CI step runs it on every push |
| `recall update` on release binary, user says no | exit 0; nothing installed | unit test with scripted confirmer |
| `recall update`, download succeeds | exit 0; binary replaced; exit code matches `ExitCode` | unit test with fake updater |
| `recall update --json` | exactly one JSON object on stdout; human text on stderr | `TestUpdateJSONPurity` |
| `recall update --version v2.1.1` (downgrade) | honours StrictVersionPolicy; allowed for release stamps | unit test |
| `recall update` interrupted (SIGINT/SIGTERM) | exits with library's signal path; release lock released | library contract; manual smoke |
| `recall update` in release CI | next tag exercises publish workflow end-to-end | next release is the gate; noted in release checklist |
| `--help` output | cli library Help text; no config init | `TestUpdateDoesNotInitializeConfig` (rewritten) |
| plain `recall update` makes no network call in tests | updater is injected | existing seam pattern preserved |
| non-update commands | unchanged; `Execute()` still handles everything else as today | existing test suite |

Open rows: exact refusal wording for the local-build probe (read from the
library source at implementation time — the script asserts behaviour, not the
old string). Nothing else open; if review finds one, status stays `proposed`.

## Consequences

* Good, because recall stops linking the retired module; the fleet has one
  self-update implementation to audit, sign, and fix.
* Good, because ~350 lines of bespoke update machinery (command wiring,
  flag parsing, stamper plumbing, duplicated tests) are deleted, not moved.
* Good, because recall gains `--json`, `--dry-run` and `--channel` for free,
  which is what scripted rollouts wanted anyway.
* Good, because the release-stamp contract stops depending on recall-local
  `main.RawVersion` and moves to the library's documented `buildinfo` rule
  (release requires the `release` kind and a `vX.Y.Z` tag).
* Good, because exit codes 0/10/1 are unchanged — scripts keep working.
* Neutral, because `buildinfo` stamps replace `main.RawVersion`: one
  Makefile line, two CI/script symbol references to update.
* Neutral, because `recall update` no longer lexes through cobra: `-h` and
  `--help` output changes shape; flags themselves are a superset.
* Bad, because the first tag after this change is the first real test of the
  new publish workflow — rollback is a one-line revert of the `uses:` pin.
* Bad, because `mcplib` remains in the module until the
  server-side migration lands; `go mod graph` still shows it. This record
  only removes the self-update half of the dependency.
* Bad, because the EOF-at-prompt behaviour change (error → decline, exit 0)
  is visible to interactive users who fat-finger Ctrl-D; acceptable, it is
  the upstream-specified semantics.

## Confirmation

* `go build ./... && go vet ./...`
* `go test ./...` green; suite includes the rewritten `update_test.go` cases
  named in the state table.
* `sh scripts/check_release_flags.sh` passes against a scratch build
  (and fails deliberately when a stamp is planted wrong).
* `go mod graph | grep -c mcplib/selfupdate` is 0.
* `grep -rn "mcplib" --include='*.go' .` shows only the server-side imports
  (registration, handlers, util, serve/server wiring), none for selfupdate.
* `govulncheck ./...` still clean.
* Next tag pushes the workflow; its run is the end-to-end check — attach the
  run URL to the release checklist.

## Pros and Cons of the Options

### Option 1 — Status quo (mcplib/selfupdate + local command)

* Good, because zero change.
* Bad, because it permanently pins recall to a module whose functionality has
  moved; every upstream fix lands elsewhere; fleet consistency is lost.

### Option 2 — Import swap only

* Good, because it is a one-line import change with identical behaviour.
* Bad, because it keeps the bespoke command, duplicated flag wiring, and the
  `RawVersion` stamp trio — i.e., keeps every defect the library fixed, just
  behind a new module path.
* Bad, because `cli.Command` already exists, is tested upstream, and is what
  the sibling consumer uses; carrying a second implementation invites drift.

### Option 3 — Canonical adoption (chosen)

* Good, because one code path, upstream-fixed, with the fleet's flags and
  `--json` contract for free.
* Good, because stamp truth moves into `buildinfo`, matching the workflow
  and the check script — one definition of "is this a release".
* Neutral, because cobra is bypassed for this one command; help text is
  library-owned.
* Bad, because the stamp-symbol change touches Makefile, CI and the
  release-flag probe — three files that must change together; a partial
  merge breaks the tag gate.

### Option 4 — Vendor (copy) the library into recall

* Good, because no new module dependency.
* Bad, because it forks the release-critical path, which is exactly what the
  fleet centralised to avoid; rejected outright.

## More Information

* Behaviour reference: `docs/guides/migrating-from-mcplib-selfupdate.md` in
  `go-selfupdate-lib` — behaviour table applied in step 6 above.
* Fleet precedent: `prepare-commit-msg` (module `…/go-core-lib` lineage);
  its `main.go` wires `cli.Command(...)` behind the `update` subcommand and
  its `update.go` builds the updater via a swappable seam; recall mirrors it.
* 0016-MADR (fleet adoption of go-mcp-lib) is unaffected; its server-side
  scope is separate and remains pending.
* `mcplib` git SHA pinned in workflow today: `8d4d89ff34ff79c1ed65f223cc3d83b3ec0550aa`
  (v1.4.1). Replacement pin: `3bc0f45a663c5b2b0a476de0c707054725a09640` (v1.27.0,
  peeled).
* Exit-code contract (`0/10/1`) is preserved by `selfupdate.ExitCode`;
  `README.md` and `check_release_flags.sh` continue to describe it accurately
  after the swap.
* The rewrite of the repo's tooling shell scripts (including
  `check_release_flags.sh` and `go-precheck.sh`) in Python is tracked as
  0013-MADR/0013-PLAN; this record only re-points the check at the new
  stamp symbols.
* Not in scope: touching the MCP server stack, the stdio pipeline, or any
  user-facing flag default.
* 2026-12-20: the owner ruled explicitly for Option 3 (full canonical
  adoption) and approved this record and its PLAN for execution. Option 3 is
  the decision, not a preference among equals.
