---
status: "implemented"
date: 2026-12-22
associated-madr: "0014-MADR-explicit-empty-required-in-derived-tool-schemas.md"
---

# 0014-PLAN: Make derived tool requirements explicit and batch timestamps optional

Associated MADR:
[0014-MADR-explicit-empty-required-in-derived-tool-schemas.md](0014-MADR-explicit-empty-required-in-derived-tool-schemas.md).

## Goal

Make Recall's published unconditional requirements agree with the handlers and
storage. Both documented `remember` modes must work without synthetic fields.
At fixed ordered namespace inputs, reloading the same tools must publish the
same schemas.

## Grounding Reference

| Boundary | Evidence to recheck |
|---|---|
| Root schema | [`registration.go:18–47`](../../internal/server/registration.go#L18) registers via `add`. mcplib v1.4.1 `schema/schema.go:27–70` returns a fresh reflected map or an open-object fallback. Invopop v0.14.0 omits an empty `Required` slice. |
| Registration and reload | [`registration.go:50–123`](../../internal/server/registration.go#L50) enumerates the 15 derived tools, plus the mcplib diagnostic. [`config.go:218–235`](../../internal/config/config.go#L218) supplies the ordered namespace list. |
| Batch item | [`handlers_structs.go:138–148`](../../internal/server/handlers_structs.go#L138) uses `memory.BatchEntry`; [`badger.go:2449–2462`](../../internal/memory/badger.go#L2449) tags both timestamps as required by reflection; [`SaveBatch`](../../internal/memory/badger.go#L2527) treats zero timestamps as absent. |
| Documented and actual handler contract | [`mcp-tools.md`](../guides/mcp-tools.md#remember) has a timestamp-free batch. [`server.go:311–352`](../../internal/server/server.go#L311) selects the mode after input validation. The SDK v1.6.1 validates before decoding and invoking the handler; [`server_test.go:248–270`](../../internal/server/server_test.go#L248) bypasses the SDK. |
| Proxy | `mcp-server-magictools` `4893ba3`: `internal/client/sync_save_helpers.go:73–147` skips promotion on key presence; `internal/handler/proxy_service.go:57–122,214–235` checks root presence then validates the compiled schema. `align_tools_helpers.go:195–217,257–264` renders the resolved schema in full mode. |
| Baseline and isolation evidence | The MADR's scratch matrix at Recall `418ac47` distinguishes absent root, root-only, and combined changes. Root-only still rejects the documented batch in both SDK and pinned proxy compiler. A separate scratch test ran magictools repair and sanitization on the root shape. Neither probe exercised live proxy dispatch. |

## Prerequisites

1. The MADR is accepted and the owner explicitly approves this PLAN for
   execution. Review any drift from the grounding references before writing Go
   files. The already-drafted pair and `docs/README.md` index are in scope;
   preserve unrelated work.
2. Source scope: `internal/server/registration.go`, the two `BatchEntry` tags in
   `internal/memory/badger.go`, and a new
   `internal/server/registration_schema_test.go`. The handler, `Record`, JSONL,
   diagnostics, proxy, dependencies, namespace collection and deployment are
   out of scope. The guide's existing examples are the target, not something
   to rewrite to pass a test.

## Phase 1 — Re-ground and establish independent failing checks

1. Re-read each Grounding Reference at HEAD, including pinned dependency
   versions and the relevant magictools source. Record any drift; if a relied-on
   fact or the planned behavior changes, amend the pair and re-approve before
   continuing.
2. Prepare the S1 and S8 wire assertions from Phase 2. In a scratch copy or
   Go overlay, run the assertions against HEAD without loosening their expected
   final result. S1 must fail because `remember` has no root `required`.
   S8 must fail for missing `created_at` and `updated_at`, not a fixture error.
   Capture the original `get`, `remember`, and diagnostic schemas and their
   constraints.
3. Run the same checks with each edit independently removed in scratch: with
   timestamp tags only, S1 still fails; with the root fix only, S8 still fails.
   With both edits, both pass. Record exact outputs and the tested revisions.
   If separately exercising the magictools compiler, use its pinned version
   and the wire schema; label it a compiler check, not full proxy validation.

Exit criterion: no cited assumptions contradicted; both failures isolated and
observed before changing the production tree. Do not count the review's scratch
probes as durable regression tests.

## Phase 2 — Implement the two schema changes and the regression tests

1. Add `deriveSchema[In]` in `registration.go`. Run `mcpschema.Derive[In]`
   with the original `namespaces...`. On a non-nil `map[string]any`, insert
   `[]any{}` only when `required` is absent. Leave present keys, nested data,
   fallback openness, and unexpected non-map or nil-map results unchanged.
   Use the wrapper at the sole `WithSchemaDerival` in `add`; do not route
   `get_internal_logs` through it.
2. In the `BatchEntry` declaration only, make the tags
   `json:"created_at,omitzero"` and `json:"updated_at,omitzero"`. Leave the
   two `time.Time` types and all associated storage and JSONL code unchanged.
3. Add the following cases in `internal/server/registration_schema_test.go`.
   Construct an SDK server and a bare `MCPRecallServer`, then use the real
   `registerTools` and `mcp.NewInMemoryTransports`. `NewMCPRecallServer` and
   `createTestServer` start telemetry and are not the fixture. Use a bounded
   context, clean up both sessions, and run sequentially if using `t.Setenv`
   or `t.Chdir`. Isolate configuration from the host, including the working
   directory, the platform's user-config location and relevant Recall env vars.
   Assert a non-empty controlled namespace enum; do not rely on operator config.
   Use temporary Badger for call cases, with a positive `MaxBatchSize`. Do not
   start listeners, use an installed proxy, or write to a live store.

   | MADR row and test | Concrete assertion |
   |---|---|
   | S1 `TestRegisteredToolSchemas/optional_roots` | Collect `tools/list` through the SDK client, following pagination. Check the 16-name primary inventory against the MADR. For the six all-optional derived tools, a decoded raw root key exists and its JSON value is `[]`, not `null`. Also exercise a synthetic zero-property object. |
   | S2 `TestRegisteredToolSchemas/preserve_constraints` | Pin all nine non-empty root arrays from the inventory. Verify `get` against unwrapped derivation with the same fixed namespace list, including exact `namespace` enum and the rest of the schema. |
   | S3 `TestRegisteredToolSchemas/batch_item` | Resolve the `entries.items` reference in the emitted schema. Require exactly `key` and `value`; verify `created_at` and `updated_at` remain strings with `format: date-time` and the batch item remains closed to unknown properties. |
   | S4 `TestDerivedSchemaFallback` | A deliberately panicking `JSONSchema() *jsonschema.Schema` hook (invopop) exercises the mcplib recovery path; expect an open object with explicit `required: []`. |
   | S5 `TestRegisteredToolSchemas/reload` | After `ReloadTools` on the fixture, list again through the same client. Compare marshaled input schemas by tool name for the same ordered namespace inputs, not list position. |
   | S6 `TestRegisteredToolSchemas/diagnostic` | `get_internal_logs` appears; it still has no `required`; verify its `session_id` and `max_lines` default. |
   | S7 `TestRememberMCP/single` | Through `tools/call`, send only `key` and `value`, assert structured `action: created`, read back the key and verify value/domain. |
   | S8 `TestRememberMCP/batch_omitted_times`, `batch_partial_times` | Send only `entries`. Check stored count and read back `memories` records. With both timestamps missing, neither stored time is zero. With either timestamp supplied alone, preserve it and default the other. |
   | S9 `TestRememberMCP/batch_explicit_times`, `batch_update` | Send both explicit timestamps for a fresh key, then update the same key with different times. Assert the stored creation time is original and the new update time is honored. |
   | S10 `TestRememberMCP/empty_entries_with_single` | Send `entries: []` with valid single fields; verify single success and its stored record. |
   | S11 `TestRememberMCP/missing_single_fields` | Test `{}`, only `key`, only `value`, and `entries: []` alone; assert the handler's missing-fields error. |
   | S12 `TestRememberMCP/mixed_modes` | A valid non-empty batch with either top-level `key` or `value` produces the mixed-mode tool error and no write. |
   | S13 `TestRememberMCP/invalid_structure` | Through direct Recall MCP, test a wrong field type, `entries: null`, unknown properties, and missing nested `key` or `value`. Assert rejection at the anticipated property; do not confuse proxy stripping with direct SDK behavior. |
   | S14 `TestRememberMCP/invalid_batch_values` | Assert typed rejection of an invalid timestamp string and handler errors for blank item keys/values. For failed writes, use a fresh key and check it is absent. |
   | S15 `TestBatchEntryTimestampJSON` | Marshal the `BatchEntry` directly and distinguish omitted timestamp keys for zero values from the same keys with the expected non-zero JSON timestamps. |

4. Run the focused tests below. In scratch, fault the relevant fixture or
   code for each new assertion, grouping failures when one fault exercises
   several invariants. For example, emit a nil slice, clobber `get.required`,
   reinstate the timestamp tags, drop a nested key constraint, or change the
   fixed input before the reload comparison. Record the expected failure and
   its actual output. Keep those faults out of the worktree.

```bash
go test ./internal/server -run 'TestRegisteredToolSchemas|TestDerivedSchemaFallback|TestRememberMCP|TestBatchEntryTimestampJSON' -count=1 -v
go test ./internal/memory -run 'TestSaveBatch|TestExportImportRoundTrip|TestMemoryStore_(ExportJSONL|ImportJSONL)' -count=1 -v
```

Exit criterion: the focused tests pass, the deliberate faults are detected,
and all decided state rows have observed results with no blockers.

## Phase 3 — Verification gates

1. Run `python3 scripts/go_precheck.py` on the three changed Go files. Run
   `make check-records`, `make markdownlint`, and `go vet ./...`.
2. Follow the `available-dev-hosts` skill for `go test ./...`. Record the host
   role/OS, the exact command, and actual outcomes. Do not confuse a partial
   run with full-suite verification.
3. Review the diff against the scope and confirm that the only wire changes
   are missing root declarations and the two removed item requirements.
   Record numbered passes and any deviations. Do not stage, commit, or
   deploy without the applicable approvals.

Exit criterion: all gates pass and no unapproved changes remain. The live
rollout is a separate verification boundary, not a source completion gate.

## Rollout

With separate approval, replace the test instance's Recall binary and restart
its process or reconnect the stdio client to the new binary before syncing.
A targeted `sync_servers` can reuse an existing connection
(`mcp-server-magictools` `4893ba3`, `internal/client/sync_manager.go:202–259`),
so syncing alone is not proof that it is using the new binary. Sync only the
configured Recall server (`names: "recall"` if named `recall`); require sync
success. For its `remember` URN, run `align_tools` with `full_schema: true`
and verify both root `required: []` and item `required: ["key", "value"]`.
An omitted compact summary is not proof. With proxy validation still enabled,
call single and batch modes against a disposable database using new keys and
without supplying the unwanted fields. Check stored results and the mixed-mode
handler error. No live run was authorized by this plan review.

## Rollback

Revert the derivation wrapper, the two `BatchEntry` tags, and their new tests.
No data or config migration. If deployed, reinstall the prior binary, restart,
and re-sync; expect the prior schema defects to return. Rollback does not
undo writes made during a smoke test, so do not run it against a live store.

## Completion Criteria

* Both independent failures were reproduced; the production patch passes the
  wire regression checks, storage regressions, and code and documentation gates.
* Every decided MADR state maps to evidence. Any deviation is documented and
  approved. Report the live smoke as separately verified or explicitly not run.

## Execution record

Executed 2026-12-22; host selection and machine transit paths are not recorded here.

Pass 1 (review, pre-approval, scratch overlays only): probed HEAD and two
fault-injected copies through an in-memory MCP client and Badger in a temp
dir. Found two independent defects: the missing root `required`, and nested
`BatchEntry.created_at`/`updated_at` required by reflection although
`SaveBatch` supplies them when zero. Recorded in the MADR's reproduction
table. No worktree source file was changed in that pass.

Pass 2 (red-first implementation, 2026-12-22): wrote
`internal/server/registration_schema_test.go` before touching production
code, with both production hunks reverted in the worktree.

- Red 1 — both fixes reverted: `TestRegisteredToolSchemas/optional_roots`,
  `batch_item`, `TestDerivedSchemaFallback`, `TestRememberMCP/batch_omitted_times`,
  `/batch_partial_times`, `/mixed_modes`, and `TestBatchEntryTimestampJSON`
  all failed, each for the expected cause (missing root `required`;
  `required: [key, value, created_at, updated_at]`; missing fallback `required`;
  SDK rejection of the batch payload; zero timestamps serialized as zero
  time). The five other rows of the table passed and stayed green throughout.
- Red 2 — only the root fix applied: `batch_item`, `batch_omitted_times`,
  `batch_partial_times`, `mixed_modes`, and `TestBatchEntryTimestampJSON`
  still failed for the nested-requirement cause; everything else passed.
- Green — timestamp `omitzero` applied: the full focused set and the memory
  regressions (`TestSaveBatch`, `TestExportImportRoundTrip`,
  `TestMemoryStore_ExportJSONL`, `TestMemoryStore_ImportJSONL`) passed;
  `go test ./internal/server` also passed in full.

The test file avoids referencing the wrapper by name so the red state
compiles and fails on behaviour, not on a missing symbol. ~~Synthetic
zero-property coverage described in the earlier draft is provided indirectly
by the telemetry-only pair (`get_metrics`, `reload_cache`) in
`optional_roots`.~~ Superseded by the 2026-12-22 deviation below: that claim
was wrong, because `get_metrics` and `reload_cache` each have a `session_id`
property.

Gates:

- `go test ./internal/server -run 'TestRegisteredToolSchemas|TestDerivedSchemaFallback|TestRememberMCP|TestBatchEntryTimestampJSON' -count=1 -v` — pass.
- `go test ./internal/memory -run 'TestSaveBatch|TestExportImportRoundTrip|TestMemoryStore_ExportJSONL|TestMemoryStore_ImportJSONL' -count=1` — pass.
- `go test ./...` via `run-on-host --need any` — pass on `<windows-host>` (windows/amd64) before the red-first rework, and again on `<linux-host>` (linux/amd64) after it.
- `python3 scripts/go_precheck.py internal/server/registration.go internal/server/registration_schema_test.go internal/memory/badger.go` — pass.
- `go vet ./...` and `gofmt` — clean.
- `make check-records`, `make markdownlint` — pass (rerun at completion).

Not run: live rollout, install, registry re-sync, and `call_proxy` smoke test.
That remains a separate owner decision. Commits were not created.

Deviation (2026-12-22, owner ruling "Plant the nine, then push"): Phase 2
step 4 required each new assertion to be seen failing under a deliberate fault.
Passes 1 and 2 showed red only for S1, S3, S4, S8, S12 and S15 (by reverting
the two fixes). Nine rows (S2, S5, S6, S7, S9, S10, S11, S13, S14) were never
seen to fail, and the S1 synthetic zero-property case was dropped without a
deviation entry, with an incorrect claim of indirect coverage (see the struck
text above). Resolution: Pass 3 plants one fault per row in scratch copies and
adds the zero-property test. No assertion was loosened or removed.

Pass 3 (2026-12-22): each fault was applied to a `git archive HEAD` copy under
the scratch evidence directory, never to the worktree. Command shape:
`go test ./internal/server -run <row> -count=1`. First failure line per row:

| Row | Fault | First failure |
| --- | --- | --- |
| S2 `preserve_constraints` | wrapper overwrites every root `required` with `[]` | `save_to_recall required = [], want [server_id project_id outcome state_data]` |
| S5 `reload` | each derivation adds an `x_call` counter property | `tool remember schema changed across reload with unchanged config` |
| S6 `diagnostic` | `get_internal_logs` registered through `add` (wrapper) | `get_internal_logs must not have a root required key, got []` |
| S7 `single` | single-mode guard inverted (`!hasKey \|\| hasValue`) | `unexpected error result: Error: key and value are required for single-record remember` |
| S9 `batch_explicit_times` | `SaveBatch` ignores supplied `created_at` for new keys | `created_at = <now>, want 2019-01-02 03:04:05 +0000 UTC` |
| S9 `batch_update` | `SaveBatch` takes `created_at` from the entry on update | `created_at changed on update: was 2020-02-03 04:05:06 +0000 UTC, now 2010-01-01 00:00:00 +0000 UTC` |
| S10 `empty_entries_with_single` | `hasEntries` true for an empty non-nil slice | `unexpected error: cannot provide both single and batch fields` |
| S11 `missing_single_fields` | missing-fields error text changed | `key_only`: `unexpected error text: Error: missing fields` |
| S13 `invalid_structure` | `entries` schema type nullable and handler treats all-absent input as a no-op success | `null_entries`: `expected structural rejection, got null` |
| S14 `invalid_batch_values` | blank item-key check removed from the handler | `blank_key: expected error, got ... "stored":1 ...` |

Findings. Faults masked by a second layer, so the test stayed green: making
`entries` nullable in the schema alone, and dropping `key` from the nested
required set with the blank-key check removed. In both cases the handler or
store still rejects the input, so the S13 assertion (reject) holds through
either layer; S13 was seen to fail only once both layers were faulted. The S2
PLAN table text says `get` is compared against an unwrapped derivation; the
test pins the enum and the nine required arrays directly instead. That
difference predates this pass and is not changed here.

S1 zero-property case: added `TestDerivedSchemaZeroProperty` in
`internal/server/registration_schema_test.go`. It registers an empty input
struct through the real `add` and asserts `required: []`. With the root fix
reverted in a scratch copy it failed (`zero-property schema lacks top-level
required`); in the tree it passes.

Gates for Pass 3: focused tests and the repository gates are listed below.

Host suites (2026-12-22, on the final tree including `TestDerivedSchemaZeroProperty`; command `go test ./...`,
matching the Makefile's `test` target, which uses no `-race`):

- `<windows-host>` (windows/amd64, native, via `run-on-host --need windows --no-wsl`): exit 0; 9 packages ok, 0 FAIL,
  1 with no test files (`internal/lifecycle`).
- `<macos-host>` (darwin/arm64, via `run-heavy`): exit 0; 9 packages ok, 0 FAIL.

**Deviation, 2026-12-22 (after the push): CI's tidy check failed.** CI run on `5964649`, job "Go (linux/amd64;
build on tag)", step "Go mod tidy is clean": `go mod tidy` moved `github.com/invopop/jsonschema v0.14.0` from `// indirect`
to direct, because `internal/server/registration_schema_test.go` imports it for `TestDerivedSchemaFallback's` panicking
`JSONSchema()` hook. No new module: the same version was already in the graph through mcplib (the MADR's context cites
it). The local gates above never ran `go mod tidy`, so they missed it. Fix: `go mod tidy` (one line of `go.mod`, the
`// indirect` dropped; `go.sum` unchanged). The darwin job was cancelled with no step run (no macOS runner was assigned), not by a failure; it runs again
with the fix.

**Deviation, 2026-12-22 (second CI failure, after the push of `eca0761`): CI lint failed on gocognit.** CI run 51205029331, job
"Go (linux/amd64; build on tag)", step "Lint" (`make lint`, `golangci-lint run -c .golangci.yml ./...`, exit 2):
`internal/server/registration_schema_test.go:154` `TestRegisteredToolSchemas` cognitive complexity 90 and `:475`
`TestRememberMCP` cognitive complexity 123, against `gocognit` `min-complexity: 50` in `.golangci.yml`. Both functions nested every
subtest body as a closure, and gocognit counts nested closures into the parent. Resolution, within the 0014 scope (test code only,
no `//nolint`, `.golangci.yml` unchanged): each subtest body became a named top-level helper (`checkOptionalRoots`,
`checkPreserveConstraints` with `namespaceEnum`, `checkBatchItem`, `checkDiagnostic`, `checkReload`; `rememberSingle`,
`rememberBatchOmittedTimes`, `rememberBatchPartialTimes`, `rememberBatchExplicitTimes`, `rememberBatchUpdate`,
`rememberEmptyEntriesWithSingle`, `rememberMissingSingleFields`, `rememberMixedModes`, `rememberInvalidStructure`,
`rememberInvalidBatchValues`) and the parent only calls `t.Run(name, helper)`. Every subtest name and assertion is unchanged; the
S1 to S15 rows still map to the same names. After: every function is below gocognit 15 (largest `checkBatchItem` 14,
`rememberMixedModes` 13), measured with a scratch config at `min-complexity: 10`.

Why the earlier local gates missed it: `scripts/go_precheck.py` runs only `gofmt -l` and `golint` over the staged `.go` files (read
at HEAD; it never invokes `golangci-lint`, so `gocognit`, `gocyclo`, `gosec`, `staticcheck` and the other linters in
`.golangci.yml` were not applied). The earlier passes also never ran `make lint` over the tree. `make lint` is the only gate that applies
the repository linter set, and it covers test files (`run.tests: true`). Gate set to run before any push of this repository:
`make lint`, `go vet ./...`, `gofmt -l cmd internal`, `GOTOOLCHAIN=local go mod tidy` with `go.mod`/`go.sum` unchanged,
`CGO_ENABLED=0 go test ./...`, `python3 scripts/check_release_flags.py`, `sh -n` and `shellcheck -s sh scripts/install.sh`,
`sh scripts/install_test.sh`, `make check-records`, `make markdownlint`.

Evidence (2026-12-22, working tree on top of `eca0761`, uncommitted):

- Subtest list of `go test ./internal/server -run 'TestRegisteredToolSchemas|TestRememberMCP|TestDerivedSchemaFallback|TestDerivedSchemaZeroProperty|TestBatchEntryTimestampJSON' -count=1 -v`: 31 `---` lines before and after, `diff` of the sorted lists empty, 31 PASS, 0 FAIL.
- Plants re-run on scratch copies of HEAD with the refactored test file, each exit 1 (caught): S2 `TestRegisteredToolSchemas/preserve_constraints` (`save_to_recall required = [], want [...]`); S9b `TestRememberMCP/batch_update` (`created_at changed on update`); S13 with both layers faulted (`S13b`) `TestRememberMCP/invalid_structure/null_entries`.
- `make lint` exit 0 ("0 issues"; before: exit 1, the two gocognit findings); `go vet ./...` exit 0; `gofmt -l cmd internal` exit 0, no output; `GOTOOLCHAIN=local go mod tidy` exit 0 and `git status --porcelain go.mod go.sum` empty; `python3 scripts/check_release_flags.py` exit 0; `sh -n` and `shellcheck -s sh scripts/install.sh` exit 0; `sh scripts/install_test.sh` exit 0; `make check-records` exit 0; `make markdownlint` exit 0.
- `CGO_ENABLED=0 go test ./...` on `<linux-host>` (linux/amd64, bare, via `run-on-host --need linux --no-wsl`): exit 0, 9 packages ok.
- Order note: the test refactor was written before this entry; the entry records it with its evidence in the same uncommitted change.
