---
status: "proposed"
date: 2026-12-25
associated-madr: "0016-MADR-get-queries-all-namespaces.md"
---

# Implement: Let get query every namespace, including memories

Associated MADR: [0016-MADR-get-queries-all-namespaces.md](0016-MADR-get-queries-all-namespaces.md).

## Goal

On stdio and `/mcp/internal`, make `get` accept `memories` on every mode and
accept `namespace=all` as a cross-namespace read, memories included. On
`/mcp`, keep `get`'s enum and make its handler refuse `memories`. Reserve the
namespace name `all` on every write path. Each behavior is a row of the
MADR's state table; this plan maps each row to one test and one plant.

Do not implement until the owner approves this plan. The MADR is accepted
(S27 is out of scope: no `all` data exists).

## Grounding Reference

Step 1 re-reads every line below at HEAD. Each fact was read at `7e7bfb1` on
2026-12-25.

| Boundary | Where | Fact relied on |
|---|---|---|
| Enum source | [`config.go:120–131`](../../internal/config/config.go#L120), [`217–236`](../../internal/config/config.go#L217) | default list has no `memories`; `AuthorizedNamespaces` appends the dynamic cache names |
| Endpoint lists | [`config.go:133–156`](../../internal/config/config.go#L133) | `/mcp` default `save_to_recall`, `search`, `get`, `list`; `/mcp/internal` adds `recall` and admin tools |
| Endpoint wiring | [`serve.go:198`](../../cmd/mcp-server-recall/serve.go#L198), [`236–258`](../../cmd/mcp-server-recall/serve.go#L236) | reload on namespace events; `/mcp` and `/mcp/internal` build a server per session |
| Registration | [`registration.go:24–68`](../../internal/server/registration.go#L24) `deriveSchema`, `add`; [`70–103`](../../internal/server/registration.go#L70) `registerAll`; [`105–144`](../../internal/server/registration.go#L105) `registerTools`, `ReloadTools`, `RegisterSafeTools`, `RegisterSafeToolsInternal` | `add` derives every enum from `AuthorizedNamespaces()`; nothing tells `get` its endpoint |
| SDK validation | go-sdk v1.6.1 `mcp/server.go:320–327`, `345–353`; mcplib v1.4.1 `hardened.go:101`, `schema/schema.go:57–64` | arguments are validated against the enum server-side; a handler Go error becomes an `IsError` result |
| Get handlers | [`handlers_consolidated.go:68–77`](../../internal/server/handlers_consolidated.go#L68) input; [`190–220`](../../internal/server/handlers_consolidated.go#L190) dispatch; [`246–272`](../../internal/server/handlers_consolidated.go#L246) `namespaceToDomain`; [`274–319`](../../internal/server/handlers_consolidated.go#L274) batch; [`321–358`](../../internal/server/handlers_consolidated.go#L321) attribute; [`360–371`](../../internal/server/handlers_consolidated.go#L360) `handleUpdateInRecall` | memories rejected at 276 and 322; isolation loop at 300–306 |
| Single-key handlers | [`server.go:515–588`](../../internal/server/server.go#L515) `handleRecall`; [`handlers_standards.go:165–198`](../../internal/server/handlers_standards.go#L165); [`handlers_projects.go:161–195`](../../internal/server/handlers_projects.go#L161); [`server.go:699–744`](../../internal/server/server.go#L699) `handleGetSessions` | wrong-domain texts pinned by S2 and S17 |
| Write paths | [`server.go:398–497`](../../internal/server/server.go#L398) `handleSaveToRecall`; [`handlers_ext.go:17–36`](../../internal/server/handlers_ext.go#L17) `handleIngestFiles`; [`server.go:1149–1196`](../../internal/server/server.go#L1149) `handleImportMemories` | every namespace-bearing write reaches `Save`, `SaveBatch`, `ProcessPath`, or `UpdateRecord` |
| Store writes | [`badger.go:847–858`](../../internal/memory/badger.go#L847) `Save`; [`2472–2491`](../../internal/memory/badger.go#L2472) `SaveBatch`; [`1004`](../../internal/memory/badger.go#L1004) `UpdateRecord` ignores `namespace`; [`3241–3345`](../../internal/memory/badger.go#L3241) `ImportJSONL`; [`ingest.go:411–517`](../../internal/memory/ingest.go#L411) `ProcessPath` | directory ingest swallows `SaveBatch` errors at 503–516 |
| Store reads | [`badger.go:1291–1320`](../../internal/memory/badger.go#L1291) `Get`; [`2651–2697`](../../internal/memory/badger.go#L2651) `GetBatch`; [`3723–3779`](../../internal/memory/badger.go#L3723) `GetByAttributes`; [`indexkey.go:170–234`](../../internal/memory/indexkey.go#L170) `forEachIndexKey`, `forEachIndexedRecord` | context checked per index entry only (215–219) |
| Domain list | [`record.go:24–51`](../../internal/memory/record.go#L24) | `AllDomains`, memories first, eleven names |
| Tests to amend | [`registration_schema_test.go:217–246`](../../internal/server/registration_schema_test.go#L217) `checkPreserveConstraints`; [`318–337`](../../internal/server/registration_schema_test.go#L318) `checkReload`; [`handlers_universal_test.go:158–162`](../../internal/server/handlers_universal_test.go#L158), [`179–184`](../../internal/server/handlers_universal_test.go#L179) | memories batch and attribute cases expect errors; the attribute case passes a nil `Query` |
| Docs | [`mcp-tools.md`](../guides/mcp-tools.md) lines 9–30, 55–70, 152–169; [`configuration.md`](../guides/configuration.md) line 90; [`operations-and-security.md`](../guides/operations-and-security.md) lines 76–82, 219–222 | text S34 changes |

## Prerequisites

1. The MADR is `accepted` (S27 ruled out of scope, 2026-12-25: "Greenfield.
   There is no all namespace") and the owner approves this plan with
   `proceed`, `execute the plan`, or `do phase 1`.
2. No new dependency. No change to `AuthorizedNamespaces()`, `recall`,
   `search`, `list`, or `delete`.
3. One phase, one commit, on `main` only with the owner's word for that
   commit. Each pass of the phase is numbered in the execution record.

## Scope

Files and functions this phase changes. Nothing else is edited.

| File | Change |
|---|---|
| `internal/memory/reserved.go` (new) | `ReservedNamespaceAll`, `ErrReservedNamespace`, `ValidateDomainName` |
| `internal/memory/badger.go` | `Save`, `SaveBatch` call `ValidateDomainName` |
| `internal/memory/ingest.go` | `ProcessPath` calls `ValidateDomainName` first |
| `internal/server/registration.go` | `getScope` type; `addNS`; `add` delegates to it; `getEnum`; `registerAll` takes a scope; `registerTools`, `RegisterSafeTools`, `RegisterSafeToolsInternal` pass it |
| `internal/server/handlers_consolidated.go` | `UniversalGetInput` tags; `getHandler`; `handleUniversalGet` wraps new `handleUniversalGetScoped`; `executeBatchGet` and `executeAttributeGet` wrap new `…Scoped` variants; new `getAllByKey`, `attributeQueryEmpty`, `fanOutDomains`, `fanOutAttributeScan`, `errRestrictedMemories`; `handleUpdateInRecall` guard |
| `internal/memory/reserved_namespace_test.go` (new) | S21, S29, S30, S31 tests |
| `internal/server/handlers_get_all_test.go` (new) | S2–S10, S12–S14, S17, S19, S22, S23 tests |
| `internal/server/write_reserved_test.go` (new) | S21 tool-level test |
| `internal/server/registration_schema_test.go` | amended `checkPreserveConstraints`, `checkReload`; new endpoint helper and S1, S11, S16, S18, S28, S32 tests |
| `internal/server/handlers_universal_test.go` | amended memories cases in `TestHandleUniversal_BatchGet` and `TestHandleUniversal_AttributeGet` |
| `docs/guides/mcp-tools.md`, `docs/guides/configuration.md`, `docs/guides/operations-and-security.md` | S34 text |
| this plan | execution record |

Out of scope (MADR rows): start-up handling of existing `all` data (S27), a
cross-domain index (S25), a result limit (S20),
parallel fan-out, top-level `session_id` merging (S15), `search` and `list`
handler defense (S33), a changelog file (S35), mcplib's comment (S37).

## Implementation Steps

1. **Re-ground at HEAD.** Run `git -C <repo> log --oneline -1` and record the
   SHA. Re-read every row of the Grounding Reference and confirm the fact in
   its third column. If a line moved, update the cite in both records. If a
   fact changed, stop: amend the pair and wait for approval.
2. **Write the tests first** (Tests section), in the files named there. Tests
   that use only identifiers present at HEAD (`handleUniversalGet`,
   `executeBatchGet`, `executeAttributeGet`, the handlers, the MCP client)
   are written now and run against the unchanged code with
   `go test ./internal/server/ ./internal/memory/ -run '<the new names>'`;
   record each failure reason in the execution record. A test that fails for
   a fixture reason, or passes, is fixed before Step 3. A test that needs a
   new identifier (`ValidateDomainName`, `ErrReservedNamespace`,
   `handleUniversalGetScoped`, `getScopeRestricted`, `fanOutAttributeScan`,
   `fanOutDomains`) is written in
   the step that adds the identifier, before its code, and its red state is
   the compile failure; no stub is committed.
3. **Reserve `all` in the store.** In `internal/memory/reserved.go`:

   ```go
   // ReservedNamespaceAll is get's every-namespace selector (0016-MADR S21).
   const ReservedNamespaceAll = "all"

   var ErrReservedNamespace = errors.New(`namespace "all" is reserved as the get selector for every namespace`)

   func ValidateDomainName(domain string) error {
       if domain == ReservedNamespaceAll {
           return ErrReservedNamespace
       }
       return nil
   }
   ```

   In `Save`, after `if domain == "" { domain = DomainMemories }` and before
   `ValidateIndexable`, return `nil, err` from `ValidateDomainName(domain)`.
   In `SaveBatch`'s validate-all loop, after the domain default, return
   `0, nil, fmt.Errorf("entry %q: %w", e.Key, err)`. In `ProcessPath`, make
   `ValidateDomainName(domain)` the first statement, returning `0, err`.
4. **Two `get` registrations.** In `registration.go`:
   * `type getScope int` with `getScopeFull` and `getScopeRestricted`.
   * `addNS[In any](rs, srv, safeMap, name, desc string, namespaces []string, handler)`:
     today's `add` body with `namespaces` passed in. `add` computes
     `rs.cfg.AuthorizedNamespaces()` as today and calls `addNS`, so its
     signature and every other tool are unchanged.
   * `getEnum(authorized []string, scope getScope) []string`: `nil` stays
     `nil` (no enum, as today when `cfg` is nil); restricted returns a clone;
     full returns a clone plus `memories` then `all`, each only if absent.
   * `registerAll(srv, safeMap, scope getScope)` registers `get` with
     `addNS(…, getEnum(ns, scope), rs.getHandler(scope))`.
   * `registerTools` and `RegisterSafeToolsInternal` pass `getScopeFull`;
     `RegisterSafeTools` passes `getScopeRestricted`. `ReloadTools` is
     unchanged; it calls `registerTools`.
5. **Scoped dispatch.** In `handlers_consolidated.go`:
   * `getHandler(scope)` returns a closure calling
     `handleUniversalGetScoped(ctx, req, input, scope)`.
     `handleUniversalGet` becomes that call with `getScopeFull`.
   * `handleUniversalGetScoped` keeps the mutual-exclusion and
     required-selector checks first (S10, S9). Then, if restricted and the
     namespace is `memories`, it returns `errRestrictedMemories`
     (`namespace "memories" is not available on this endpoint; use stdio or /mcp/internal`).
     `selectAll` is `scope == getScopeFull && ns == memory.ReservedNamespaceAll`.
     A query goes to `executeAttributeGetScoped`, keys to
     `executeBatchGetScoped`, and a single key with `selectAll` to
     `getAllByKey`. Otherwise the named switch is unchanged (S2, S17), so on
     `/mcp` `all` takes today's lookup.
   * `getAllByKey(ctx, key)`: `rs.store.Get`; an error is an `IsError`
     result `Get error: <err>`; success is `StructuredContent`
     `{summary: "Record '<key>' retrieved from namespace '<domain>'.", data: {key, domain, record}}`.
6. **Batch and attribute.**
   * `executeBatchGetScoped`: keep the empty-namespace error (text
     `batch retrieval requires a namespace`); restricted plus `memories`
     returns `errRestrictedMemories`; keep the empty-keys `IsError`. The
     target domain is none for `selectAll`, `memory.DomainMemories` for
     `memories`, else `namespaceToDomain` with today's invalid-namespace
     error. Call `GetBatch` as today; run the isolation loop only when a
     target domain is set. `executeBatchGet` wraps it with `getScopeFull`.
   * `executeAttributeGetScoped`: the same namespace checks (empty-namespace
     text `attribute retrieval requires a namespace`). For `selectAll`,
     return a Go error when `attributeQueryEmpty(input.Query)` (S8), else
     call `fanOutAttributeScan(ctx, rs.fanOutDomains(), memQuery, rs.store.GetByAttributes)`.
     For a named namespace, `memories` maps to `memory.DomainMemories` and
     the rest to `namespaceToDomain`, then one `GetByAttributes` as today. Any
     error is today's `IsError` result `Attribute get error: <err>`.
     `executeAttributeGet` wraps it with `getScopeFull`.
   * `attributeQueryEmpty(q)`: `len(q.Tags) == 0` and
     `mcplib.StringValue(q.SessionID)`, `SymbolName`, `SourcePath`,
     `Category` all `""`. `TagMatchMode` is ignored.
   * `fanOutDomains()`: `slices.Clone(memory.AllDomains)`, then each
     `rs.cfg.AuthorizedNamespaces()` name not already present, read once per
     call. Nothing is excluded (S28).
   * `fanOutAttributeScan(ctx, domains, q, scan)`: for each domain, return
     `nil, ctx.Err()` if the context is done, then call `scan`; return
     `nil, err` on the first error; `maps.Copy` into one map. Sequential, on
     the calling goroutine (S13, S24).
7. **`update_in_recall` guard.** In `handleUpdateInRecall`, after the
   empty-key check, return an `IsError` result
   `Error: <memory.ErrReservedNamespace>` when the namespace is
   `memory.ReservedNamespaceAll` (S21; the store ignores the namespace).
8. **Schema text.** `UniversalGetInput.Namespace`: `Target domain: an authorized namespace; on stdio and /mcp/internal also 'memories', or 'all' for every namespace.`
   `UniversalGetInput.Query`: `Attribute filters. With namespace 'all', at least one of tags, session_id, symbolname, source_path, category is required.`
9. **Amend existing tests.** `checkPreserveConstraints`: want `get`'s enum
    equal to `getEnum(AuthorizedNamespaces(), getScopeFull)` spelled out
    (authorized, then `memories`, then `all`), and add a loop asserting
    `save_to_recall`, `search`, `list`, `delete`, `update_in_recall` enums
    equal the authorized list. `checkReload`: keep the byte-equal check and
    assert `get`'s enum still ends with `memories`, `all` after
    `ReloadTools`. `TestHandleUniversal_BatchGet`: the memories case now
    expects a nil error and a non-`IsError` result. `TestHandleUniversal_AttributeGet`:
    the memories case gets `Query: &AttributeQuery{Tags: []string{"tag1"}}`
    (a nil `Query` would panic once the rejection is gone) and expects
    success.
10. **Docs (S34).** `mcp-tools.md`: under the endpoint table, a sentence that
    `get` on `/mcp` keeps the authorized enum and refuses `memories`, while
    stdio and `/mcp/internal` accept `memories` and `all`; the memories row's
    Get cell becomes "`recall`, or `get` on stdio and `/mcp/internal`"; the
    `get` section describes `memories`, `all` (key, keys, query; empty query
    refused; no limit), and the miss shapes. `configuration.md` line 90 row:
    `all` is reserved and refused as a write namespace.
    `operations-and-security.md`: add `all` to the write-boundary list at
    219–222, and a bullet at 76–82 that `/mcp`'s `get` refuses `memories`.
    `README.md` and `architecture.md` are unchanged.
11. **Plants** (Plants section), each on a scratch clone, never in the tree.
12. **Gates** (Verification), then pre-add, then the commit with the owner's
    word.

Exit criterion for the phase: no blocker, every decided row has its passing
test, every plant was caught by its row's test, the gates exited 0.

## Tests

One test per decided behavior row. "Fixture" is `newSchemaFixture` unless
stated; records are seeded with `fx.store.Save(ctx, title, key, content, category, tags, domain, 0)`.
A dynamic name is added by writing `.recall-dynamic-namespaces.json` (a JSON
array) into `fx.rs.cfg.AppConfigDir()`.

| Row | File | Test | Asserts |
|---|---|---|---|
| S1, S32 | `registration_schema_test.go` | `TestGetNamespaceEnumPerEndpoint` | subtests `stdio`, `internal`, `mcp`: tools/list `get` enum is authorized+`memories`+`all` on the first two, the authorized list on `mcp`; uses new helper `connectEndpoint(t, fx, register func(*mcp.Server))` |
| S1, S26 | `registration_schema_test.go` | `TestRegisteredToolSchemas/preserve_constraints`, `/reload` (amended) | Step 9 |
| S2 | `handlers_get_all_test.go` | `TestGetMemoriesByKey` | memories record returns its data; a standards key gives `IsError` containing "belongs to the standards domain"; a missing key gives `IsError` containing "memory not found" |
| S3 | `handlers_get_all_test.go` | `TestGetBatchMemories` | keys spanning memories and standards: only the memories key in `entries`, the other in `missing`, no error |
| S4 | `handlers_get_all_test.go` | `TestGetAttributesMemories` | tag query and `query: {}` on `memories` return the memories records only |
| S5 | `handlers_get_all_test.go` | `TestGetAllByKey` | a memories key and a standards key each return `data.record` with the right `domain`; a missing key is `IsError` |
| S6 | `handlers_get_all_test.go` | `TestGetAllByKeys` | keys in three domains all in `entries`; an unknown key in `missing`; a duplicated key yields one entry; an empty key gives `IsError` |
| S7, S20 | `handlers_get_all_test.go` | `TestGetAllByAttributes` | a shared tag seeded in memories, standards, sessions returns all three, `found: 3` |
| S8 | `handlers_get_all_test.go` | `TestGetAllRejectsEmptyQuery` | Go error for `{}`, `tag_match_mode` only, `tags: []`, `session_id: ""`; `tags: [""]` is not rejected |
| S9 | `handlers_get_all_test.go` | `TestGetAllRequiresSelector` | `namespace: all` alone, and with top-level `session_id`, give the "strictly required" error |
| S10 | `handlers_get_all_test.go` | `TestGetRejectsKeyAndKeys` | mutual-exclusion error for `all`, `memories`, `standards` |
| S11 | `registration_schema_test.go` | `TestGetRejectsUnknownNamespace` | `wire`: `IsError` with `validating "arguments"`; `handler`: invalid-namespace error on key, keys, and query paths |
| S12 | `handlers_get_all_test.go` | `TestGetBatchOverLimitIncludesAll` | 17 keys (fixture `MaxBatchSize: 16`) under `all` and `memories` give `IsError` "exceeds maximum" |
| S13 | `handlers_get_all_test.go` | `TestGetAllAttributeCancel` | `between_domains`: `fanOutAttributeScan` with a scan wrapper that cancels after the first domain, a match only in memories, later domains empty; `errors.Is(err, context.Canceled)` and a nil map. `handler_precancelled`: empty store, cancelled context, `IsError` containing "context canceled" |
| S14 | `handlers_get_all_test.go` | `TestGetAllIncludesDynamicNamespace` | a record in dynamic `custom_ns` (cache file) is returned by an `all` tag query |
| S16 | `registration_schema_test.go` | `TestSafeGetRejectsMemories` | `enum`: `/mcp` enum lacks `memories` and `all`; `wire_memories`: `IsError`; `handler_key`, `handler_keys`, `handler_query`: `handleUniversalGetScoped(…, getScopeRestricted)` returns `errRestrictedMemories`; `handler_all_not_selector`: restricted `all` plus a memories key returns the invalid-namespace error and no record |
| S17 | `handlers_get_all_test.go` | `TestGetNamedNamespaceWrongDomain` | a memories key under `standards`, `projects`, `sessions`: each handler's wrong-domain text, and the record content absent from the result |
| S18 | `registration_schema_test.go` | `TestGetRequiresNamespace` | `schema_required` is `["namespace"]`; `wire_omitted` and `wire_empty` are `IsError`; `handler_empty` returns the invalid-namespace error |
| S19 | `handlers_get_all_test.go` | `TestGetAllMissShapes` | `bad_input` Go error; `single_miss` `IsError`; `batch_miss` success with `missing`; `attribute_miss` success with `found: 0`; `cancel` `IsError` |
| S21, S29, S31 | `internal/memory/reserved_namespace_test.go` | `TestSaveRejectsReservedNamespace` | `save`, `save_batch`, `process_path_file`, `process_path_dir` return `ErrReservedNamespace` (`errors.Is`) and store nothing; `case_variant_allowed` stores under `All` |
| S21 | `write_reserved_test.go` | `TestWriteToolsRejectAllNamespace` | handler calls with `all` in the dynamic cache: `save_to_recall`, `ingest_files` (temp dir), `import_records` (file in the export dir), `update_in_recall` each return `IsError` naming the reservation, and no record has domain `all` |
| S22 | `handlers_get_all_test.go` | `TestGetAllResultCarriesDomain` | every `entries` value under `all` (keys and query) has a non-empty `domain` matching the seed |
| S23 | `handlers_get_all_test.go` | `TestGetAllSkipsDeletedRecords` | after `Delete`, the key is not found, `missing`, and absent from an `all` query |
| S28 | `registration_schema_test.go` | `TestConfiguredAllNamespace` | with `all` in the cache: `enum_once`; `save_refused`; `get_is_selector` (a memories key under `all` is found); `fanout_scans_listed_all` (`fanOutDomains()` contains `all`, and `fanOutAttributeScan` with a recording scan visits it) |
| S30 | `internal/memory/reserved_namespace_test.go` | `TestImportRejectsReservedNamespace` | a JSONL file with 101 good lines then one `all` line: `ImportJSONL` returns an error; lines 1–100 (the first full buffer) are stored; line 101 and the `all` line (the final buffer) are not |

New test functions: 24. Amended: two subtests and two
existing tests. Rows S15, S24, S25, S27, S33, S35, S36, S37 have no test by
decision.

## Plants

Each plant is one edit on a scratch clone of the phase's tree. Run the named
test; it must fail for the row's reason. Record the failure line in the
execution record. Never leave a plant in the tree.

| Row | Plant | Must fail |
|---|---|---|
| S1 | `getEnum` full skips appending `all` | `TestGetNamespaceEnumPerEndpoint/stdio` |
| S2 | route `memories` single key to `handleGetSessions` | `TestGetMemoriesByKey` |
| S3 | restore the memories rejection in `executeBatchGetScoped` | `TestGetBatchMemories` |
| S4 | map `memories` through `namespaceToDomain` in the attribute path | `TestGetAttributesMemories` |
| S5 | send `all` single key to `handleGetStandard` | `TestGetAllByKey` |
| S6 | set the target domain for `all` to `standards` | `TestGetAllByKeys` |
| S7 | `fanOutDomains` starts at `AllDomains[1:]` | `TestGetAllByAttributes` |
| S8 | delete the `attributeQueryEmpty` check | `TestGetAllRejectsEmptyQuery` |
| S9 | add `all` to the session no-selector exception | `TestGetAllRequiresSelector` |
| S10 | delete the mutual-exclusion check | `TestGetRejectsKeyAndKeys` |
| S11 | `namespaceToDomain` returns the input for unknown names | `TestGetRejectsUnknownNamespace/handler` |
| S12 | under `all`, loop `store.Get` instead of `GetBatch` | `TestGetBatchOverLimitIncludesAll` |
| S13 | delete the per-domain `ctx.Err()` check | `TestGetAllAttributeCancel` (both subtests) |
| S14 | `fanOutDomains` returns `AllDomains` only | `TestGetAllIncludesDynamicNamespace` |
| S16 | `RegisterSafeTools` passes `getScopeFull` | `TestSafeGetRejectsMemories/enum` |
| S16 | delete the restricted `memories` check in the handler | `TestSafeGetRejectsMemories/handler_key` |
| S17 | route named `standards` single key to `getAllByKey` | `TestGetNamedNamespaceWrongDomain` |
| S18 | tag `Namespace` with `omitempty` | `TestGetRequiresNamespace/schema_required` |
| S19 | `getAllByKey` returns success with `found: 0` on a miss | `TestGetAllMissShapes/single_miss` |
| S21 | delete the `Save` guard | `TestSaveRejectsReservedNamespace/save` |
| S21, S31 | delete the `ProcessPath` guard | `TestSaveRejectsReservedNamespace/process_path_dir` |
| S21 | delete the `handleUpdateInRecall` guard | `TestWriteToolsRejectAllNamespace/update_in_recall` |
| S22 | drop `domain` from `getAllByKey`'s data | `TestGetAllResultCarriesDomain` |
| S23 | `getAllByKey` returns an empty record on a store error | `TestGetAllSkipsDeletedRecords` |
| S26 | `registerTools` passes `getScopeRestricted` | `TestRegisteredToolSchemas/preserve_constraints` |
| S28 | `getEnum` appends `all` without the absent check | `TestConfiguredAllNamespace/enum_once` |
| S29 | `ValidateDomainName` uses `strings.EqualFold` | `TestSaveRejectsReservedNamespace/case_variant_allowed` |
| S30 | delete the `SaveBatch` guard only | `TestImportRejectsReservedNamespace` |
| S32 | `RegisterSafeToolsInternal` passes `getScopeRestricted` | `TestGetNamespaceEnumPerEndpoint/internal` |

## Verification

Commands as the Makefile and `.github/workflows/ci.yml` define them. Capture
each exit code before any filter. Suite-level and `-race` runs go through the
fleet's `pick-host` / `run-on-host` helpers (`available-dev-hosts`), one heavy
run per host at a time.

| Gate | Command | Where |
|---|---|---|
| Format | `gofmt -l cmd internal` prints nothing | macOS, at commit |
| Pre-add | `python3 scripts/go_precheck.py <each changed .go file>` (gofmt, golint allowlist, golangci-lint over the packages) | macOS, before staging |
| Touched packages | `go test ./internal/server/ ./internal/memory/ ./cmd/mcp-server-recall/` | macOS, at commit |
| Vet | `go vet ./...` | Linux, macOS, Windows |
| Tidy | `go mod tidy` leaves `go.mod` and `go.sum` unchanged | Linux, before push |
| Lint | `GOLANGCI_LINT=$(go env GOPATH)/bin/golangci-lint make lint` with golangci-lint v2.15.0 | Linux, before push |
| Full suite (CI `go` job) | `CGO_ENABLED=0 go test ./...` | Linux amd64, before push |
| Full suite (CI `go-native`) | `go build ./...`, `go vet ./...`, `go test ./...` with `CGO_ENABLED=0` | macOS arm64 and native Windows amd64, before push |
| Race | `go test -race -count=1 ./internal/server/ ./internal/memory/` | Linux, before push (no new goroutine or timer test, so no `-count=50` repeat) |
| Records | `make check-records`, `make markdownlint` | macOS, at commit |

## Rollout

1. Owner approves; the phase commit lands on `main` with the owner's word.
2. Before any push: the Linux, macOS, and Windows rows above pass on one
   commit. The push, and any tag or release, each need the owner's word.
3. After the owner installs a build and restarts `serve`: stdio clients see
   the new `get` enum on their next `tools/list` (or after the next
   namespace event); `/mcp` and `/mcp/internal` clients on their next
   session. Spot checks for the owner: `get` on `/mcp/internal` with
   `namespace: all` and a known tag returns records from two or more
   domains; `get` on `/mcp` with `namespace: memories` is refused.
4. No data migration, start-up check, config change, or index rebuild is part
   of this plan (S27: no `all` data exists).

## Rollback

Revert the phase commit and redeploy the previous build. Nothing to undo in
the store: refused writes created nothing and reads changed no data. Clients'
cached `get` schemas return to the authorized enum at their next `tools/list`
or session. Records already written stay.

## Completion Criteria

The MADR is `accepted`; this plan is approved; Steps 1–12 are recorded in
the execution record with pass numbers; every test in the Tests table exists
and passes; every plant was caught; the docs match S34; every Verification
gate exited 0 on the hosts named. Rows S15, S24, S25, S27, S33, S35, S36, S37
were not implemented, by decision.

## Review (2026-12-25)

Checked against the MADR's state table after its missing-case review. The
plan is not executable until S16 and S18–S21 are ruled. Gaps, each to close
in this plan once the rows are ruled:

* Prerequisite 3 calls S16 a recorded consequence. S16 is now open; its
  option (a) adds a registration flag and a `/mcp` test to Scope.
* Step 2's test list omits S2 and S17, whose existing tests do not pin the
  claimed outcomes, and the new rows S22, S23, and S26. Each decided row
  needs its named test; S24 and S25 have none by decision.
* Scope names "the two memories cases" to invert, but S1 also breaks the
  existing `preserve_constraints` check
  ([`registration_schema_test.go:233–245`](../../internal/server/registration_schema_test.go#L233)),
  which pins `get`'s enum to the authorized list. It must be amended, and
  the `reload` subtest extended (S26).
* Step 5 does not say the fan-out checks `ctx.Err()` before each domain.
  Without it, S13 passes vacuously over empty domains. The S13 test must
  seed a later domain and cancel between domains.
* Step 9 plants three rows (S1, S3, S7). S5, S8, and S13 have no plant.
  Add: route `all` single-key through the domain filter (S5 must fail);
  drop the empty-filter check (S8 must fail); drop the per-domain context
  check (S13 must fail).
* The grounding table's store ranges are slightly short at HEAD: `Get`
  ends at `badger.go:1320`, the `GetBatch` limit is `2655–2657`. The facts
  hold.
* The plan is one phase with an exit criterion. The execution record must
  number each pass when the phase runs.

### Rewrite (2026-12-25)

After the owner's rulings on S16 and S18–S21, the plan was rewritten from
the re-grounded MADR. Each gap above is closed: S16's flag is Steps 4–5 and
`TestSafeGetRejectsMemories`; S2, S17, S22, S23, S26 have named tests; the
amended `preserve_constraints` and `reload` subtests and the two
`handlers_universal_test.go` cases are Step 10; the per-domain context check
is Step 6 with a test that fails without it (the earlier review's "seed a
later domain" would not fail without the check, since a later non-empty
domain checks the context itself; the test now seeds only the first domain);
every behavior row has a plant; the cites are corrected. The superseded
steps are not kept: nothing in them was executed.

### Amendment (2026-12-25, S27)

The owner ruled S27 out of scope: "Greenfield. There is no all namespace".
Removed: former Step 9 (`CountDomainKeys`, `warnReservedNamespace` and its
call in `runServe`), the two S27 tests (`TestCountDomainKeys`,
`TestStartupWarnsOnReservedNamespace`), the S27 plant, `serve.go` and
`serve_reserved_test.go` from Scope, and the S27 notes in Prerequisites,
Rollout, and Rollback. Steps 10–13 are now 9–12.

## Execution record

Nothing has run. This file is the proposal only.
