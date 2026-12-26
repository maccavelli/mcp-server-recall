---
status: "implemented"
date: 2026-12-26
associated-madr: "0018-MADR-serve-http-endpoints-on-api.md"
---

# Implement: Serve the HTTP endpoints on /api and /api/internal, with a memories switch

Associated MADR: [0018-MADR-serve-http-endpoints-on-api.md](0018-MADR-serve-http-endpoints-on-api.md)

## Goal

Serve recall's two Streamable HTTP routes at `/api` and `/api/internal` with no
alias for `/mcp` and `/mcp/internal`; add `apiallowmemories` (default `false`)
so `/api` serves memories only when the owner turns it on; move docs, the
template, and the CLI default with the paths; publish a release note telling
users to update `MCP_REC_URL`.

The MADR's open rows were ruled on 2026-12-25 (A3, A9, A11, A12, A15, A24,
A33); the steps below carry each ruling. The plan waits for the owner's
approval and `proceed`.

## Grounding Reference

Read at `9d47aa6` (2026-12-25). Step 1 re-reads each at HEAD.

| Fact | Where | What it says |
|---|---|---|
| Route wiring | [`serve.go:236–275`](../../cmd/mcp-server-recall/serve.go#L236) | two `mux.Handle` calls at 257–258; listener `127.0.0.1:<port>` |
| Guards | [`serve.go:277–308`](../../cmd/mcp-server-recall/serve.go#L277) | `auditMiddleware`, `localhostMiddleware` |
| Port | [`serve.go:179–184`](../../cmd/mcp-server-recall/serve.go#L179), [`config.go:304–313`](../../internal/config/config.go#L304) | `MCP_ENDPOINT_API_PORT` else 47669 |
| CLI URL | [`config.go:315–322`](../../internal/config/config.go#L315); `export.go:34`, `import.go:34`, `prune.go:42` | default `…/mcp`, CLI appends `/internal` |
| Registration | [`registration.go:40–195`](../../internal/server/registration.go#L40) | `getScope`, `add`, `addNS`, `registerAll`, `RegisterSafeTools`, `RegisterSafeToolsInternal`; diagnostic tool at 124–128 |
| S16 refusal | [`handlers_consolidated.go:192–220`](../../internal/server/handlers_consolidated.go#L192), `337–339`, `452–454` | `errRestrictedMemories` on key, batch, attribute |
| Memories branches | `handlers_consolidated.go:113–119`, `154–161`; `server.go:993–1004` | `search`, `list`, `categories` |
| Namespace-blind update | `handlers_consolidated.go:507–545`; `badger.go:1007–1020` | store looks up by key only |
| Ingest default | `handlers_ext.go:25–28` | empty namespace means memories |
| Tool lists | [`config.go:133–156`](../../internal/config/config.go#L133), `:55–56`, `:331–345` | defaults, tags, accessors |
| Template | [`config_template.go:27–47`](../../cmd/mcp-server-recall/config_template.go#L27) | `safetools`, `safetools_internal` |
| Tests to extend | `serve_test.go`, `serve_extra_test.go`, `audit_middleware_test.go`, `registration_schema_test.go`, `config_extra_test.go` | |
| Gates | [`Makefile`](../../Makefile), [`ci.yml`](../../.github/workflows/ci.yml) | see Verification |

## Prerequisites

* The MADR is `accepted` (2026-12-25, no open row); this plan is approved,
  and the owner says `proceed`.
* The magictools pair `0061-MADR-point-recall-templates-at-api.md` /
  `0061-PLAN-point-recall-templates-at-api.md` is written (it lands after
  this release; see Rollout).
* Another session's uncommitted `0017` drafts and README rows are not part of
  this change: stage by path, never `git add -A`.

## Scope

Files changed:

* `cmd/mcp-server-recall/serve.go`: extract `newAPIMux(mcpServer *server.MCPRecallServer) *http.ServeMux`
  from `startStreamableHTTPAPI`; routes `/api`, `/api/internal`; A3's
  `410 Gone` handler for `/mcp` and `/mcp/internal` (A3); startup log `paths`.
* `cmd/mcp-server-recall/export.go`, `import.go`, `prune.go`: A9's hint, in one shared helper.
* `cmd/mcp-server-recall/config_template.go`: `apiallowmemories: false`;
  comments; the internal list's key renamed to `safeToolsInternal` (A15).
* `internal/config/config.go`: field `APIAllowMemories bool
  mapstructure:"apiAllowMemories"`, default `false`, accessor
  `APIAllowMemories()`; `ResolveRecallURL` default `/api`.
* `internal/server/registration.go`: replace `getScope` with an endpoint scope
  (`scopeFull`, `scopePublic`); `RegisterSafeTools` picks `get`'s variant from
  the switch at session build; enums on `scopePublic` drop `memories` while
  the switch is false; A12's warn-once; A24's warn on a listed
  memories tool; registration log text. `get_internal_logs` stays outside the
  map (A11).
* `internal/server/handlers_consolidated.go`: `errRestrictedMemories` text; a
  `publicMemoriesGuard` used by `get`, `search`, `list`, `update_in_recall`
  on `scopePublic`, reading `rs.cfg.APIAllowMemories()` per call;
  `UniversalGetInput.Namespace` schema text.
* `internal/server/handlers_ext.go`: the guard on `ingest_files`.
* `internal/server/server.go`: A24's guards on `recall`, `remember`,
  `forget`, `export_records`, `import_records` (A24).
* Tests: `cmd/mcp-server-recall/serve_api_test.go` (new),
  `audit_middleware_test.go` (paths), `internal/server/api_memories_test.go`
  (new), `registration_schema_test.go`, `internal/config/config_extra_test.go`,
  a template test beside `config_template.go`.
* Docs: the A32 list; new `CHANGELOG.md` (A33).
* `docs/decisions/0016-MADR-get-queries-all-namespaces.md`: turn its dated
  note into the final supersession note when this MADR is accepted.
* `docs/README.md`: this pair's rows.

Out of scope: A30, A37; other fleet repositories (their `MCP_REC_URL` is the
operator step); `mcplib`.

## Implementation Steps

### Phase 1: routes, switch, guards, docs

1. **Re-ground.** Re-read every line in Grounding Reference and the MADR's
   cites at HEAD. A moved cite is corrected in both records with the date; a
   changed fact stops the phase (deviation).
2. **Config.** Add `APIAllowMemories` with default `false` and its accessor.
   Change `ResolveRecallURL`'s default to `http://localhost:%d/api` and its
   comment. No alias for `safetools_internal` (A15).
3. **Endpoint scope.** In `registration.go`, replace `getScope` with
   `endpointScope` (`scopeFull` for stdio and `/api/internal`, `scopePublic`
   for `/api`). `registerAll(srv, safeMap, scope)` passes it on.
   ~~`RegisterSafeTools` reads `APIAllowMemories()` once: true selects
   `scopeFull` for every tool (A25); false selects `scopePublic`.~~
   *(Restated 2026-12-26, deviation D2.)* `RegisterSafeTools` always
   registers on `scopePublic`, so the Step 5 guard is in every `/api`
   session. `registerAll` reads `APIAllowMemories()` once per session build,
   only to choose `get`'s variant and the enums:
   `full := scope == scopeFull || APIAllowMemories()` (A25).
4. **Enums.** ~~Under `scopePublic`, the namespace list passed to `add`/`addNS`
   is `AuthorizedNamespaces()` without `memories` (A17–A19). `get` under
   `scopePublic` keeps 0016's restricted enum minus `memories`.~~
   *(Restated 2026-12-26, D2.)* While `full` is false, every tool's namespace
   enum is `AuthorizedNamespaces()` without `memories` (A17–A19) and `get`
   keeps 0016's restricted variant (no `memories`, no `all`). While `full` is
   true, the enums are `AuthorizedNamespaces()` and `get` is the full variant
   (`memories` and `all` appended) (A25).
5. **Guard.** Add `rs.publicMemoriesRefused(scope endpointScope) bool`
   (true when scope is public and the live switch is false). Call it in
   `get` (all three paths; replaces the `scope == getScopeRestricted` checks),
   `search` (namespace `memories`), `list` (`memories`, `categories`),
   `update_in_recall` (named `memories`, or `store.Get(key)` returns a record
   whose `Domain` is `memories`), `ingest_files` (namespace empty or
   `memories`). Each returns `errRestrictedMemories` as a Go error, as S16 did.
   On `scopePublic` with the switch false, `recall`, `remember`, `forget`,
   `export_records` and `import_records` refuse the same way (A24).
   *(Restated 2026-12-26, D2.)* Because `/api` is always `scopePublic`, the
   guard reads the live switch on every call in every `/api` session (A29).
   In `get`, `all` is the every-namespace selector unless the guard refuses
   (`selectAll := !refused && namespace == "all"`), so `/api` with the switch
   true serves `all` as stdio does. The non-`get` guards are one generic
   wrapper, `guardMemories`, around each handler (`searchHandler`,
   `listHandler`, `updateHandler`, `ingestHandler`, `publicMemoriesOnly`);
   on `scopeFull` it returns the handler unchanged.
6. **Error text.** `errRestrictedMemories` becomes
   `namespace "memories" is not available on /api (apiallowmemories is false); use stdio or /api/internal`.
7. **Unknown and listed names.** Keep `RegisterDiagnosticTool` outside the
   map (A11). Add a known-name set (the fifteen plus `get_internal_logs`)
   and a `sync.Map` of warned names; `RegisterSafeTools` and
   `RegisterSafeToolsInternal` log one `Warn` per distinct unknown name (A12)
   and, while the switch is false, one `Warn` per listed A24 tool.
8. **Routes.** Extract `newAPIMux`. Register `/api` (localhost → audit with
   `httpClients` → public handler) and `/api/internal` (localhost → audit with
   nil registry → internal handler). Register `/mcp` and `/mcp/internal`
   (localhost → `goneHandler`): `410 Gone`, body
   `recall moved to /api and /api/internal; update MCP_REC_URL`, and one
   `Warn` per path per process through a `sync.Once` each (A3). Startup log line adds `"paths", []string{"/api", "/api/internal"}`.
   Registration log lines name `/api` and `/api/internal`.
9. **CLI.** One helper used by `export`, `import`, `prune`: on a failed
   connection, if the `MCP_REC_URL` path is `/mcp`, append the line
   `MCP_REC_URL ends in /mcp; recall now serves /api` to the error (A9).
10. **Template.** Add, after `safetools_internal`:
    `# Allow the memories namespace on /api (stdio and /api/internal always allow it)`
    and `apiallowmemories: false`; update the two list comments to name
    `/api` and `/api/internal`; rename the key `safetools_internal` to
    `safeToolsInternal` (A15).
11. **Comments and schema text.** `registration.go` scope comments;
    `handlers_consolidated.go` `UniversalGetInput.Namespace`:
    `Target domain: an authorized namespace; on stdio and /api/internal (and /api when apiallowmemories is true) also 'memories', or 'all' for every namespace.`
12. **Docs.** The A32 list, plus `configuration.md`'s new `apiallowmemories`
    row and `MCP_REC_URL` row (`Base /api URL; the CLI appends /internal`).
    `configuration.md` row 93 and every guide spell the key
    `safeToolsInternal` and say `get_internal_logs` is always served (A11).
    New `CHANGELOG.md` (A33) whose "Unreleased, breaking" entry is the text
    below; the owner pastes it into the release body at tag time:

    ```text
    Breaking: recall's HTTP endpoints moved. /mcp is now /api and
    /mcp/internal is now /api/internal; the old paths are no longer served.
    Update every MCP_REC_URL from http://localhost:47669/mcp to
    http://localhost:47669/api (keep your port if you changed it), then restart
    the processes that read it. New setting apiallowmemories (default false):
    /api refuses the memories namespace unless it is true. Rename the
    recall.yaml key safetools_internal to safeToolsInternal: the old
    spelling is not read and the default internal list applies.
    ```

13. **0016 note.** Replace the "Proposed" note added to 0016 with the final
    dated supersession note (text in Rollout).
14. **Index.** Update this pair's rows in `docs/README.md` (status only).

### Phase 1, pass 2: review fixes (added 2026-12-26)

The pass 1 review returned FIX REQUIRED. The owner ruled R1 and R2
(MADR Amendments, rows A39 and A40); the other two items are test-only.

1. **Re-ground.** Re-read `registration.go` (`registerAll`, `listMap`,
   `RegisterSafeTools`), `handlers_consolidated.go` (`updateHandler`),
   `badger.go:1007–1115` (`UpdateRecord`), the three CLI connect paths and
   `serve_api_test.go`'s `non_loopback_403` at the pass 1 tree.
2. **R1, A39.** `registerAll` registers `prune_records` only on
   `scopeFull`. `RegisterSafeTools` logs, through `warnOnce`, one
   `tool in safeTools is never served on /api` with `tool=prune_records
   endpoint=/api` when the list names it. `listMap` is unchanged: the name is
   known.
3. **R2, A40.** `updateHandler`'s guard also refuses when `new_key` is set,
   differs from `key`, and `store.Get(new_key)` returns a memories record.
4. **Docs.** `mcp-tools.md` (endpoint table, switch paragraph, the reload
   paragraph at lines 46–48), `configuration.md` (`safetools` and
   `apiallowmemories` rows), `CHANGELOG.md` (one bullet each for A39 and A40).
5. **Tests.** The rows below marked pass 2: A39, A40, the amended A10, A9's
   per-command tests, and A3's old paths in `non_loopback_403`.

## Tests

One per decided row. Rows ruled later add theirs from the MADR's chosen
option. New test files are named in Scope.

| Row | File | Test | Asserts |
|---|---|---|---|
| A1 | `serve_api_test.go` | `TestAPIMux/api_serves_safe_tools` | initialize and `tools/list` on `/api` over `httptest`; names equal the configured `safeTools` plus `get_internal_logs` |
| A2 | `serve_api_test.go` | `TestAPIMux/internal_serves_internal_tools` | same on `/api/internal` with `safeToolsInternal` |
| A3 | `serve_api_test.go` | `TestAPIMux/old_paths_gone` | `/mcp` and `/mcp/internal`: 410, body text; two hits each give one `Warn` per path |
| A4 | `serve_api_test.go` | `TestAPIMux/unregistered_paths_404` | `/`, `/api/`, `/api/internal/`, `/apix`, `/api/other` return 404 |
| A5 | `serve_api_test.go` | `TestAPIMux/non_loopback_403` | `RemoteAddr` `192.0.2.1:1` on both paths gives 403 |
| A6 | `serve_api_test.go` | `TestAPIMux/audit_registry` | initialize on `/api` adds a client to the registry; on `/api/internal` it does not |
| A7 | `serve_extra_test.go` | existing `TestStartStreamableHTTPAPI` | unchanged, green |
| A8 | `config_extra_test.go` | `TestResolveRecallURL` | default ends `/api`; an override is returned verbatim |
| A9 | `cmd/mcp-server-recall/cli_url_test.go` | `TestCLIStaleRecallURLHint` | `/mcp` path gets the hint line; `/api` and unset do not |
| A10 | `registration_schema_test.go` | `TestSafeToolsServesEveryTool` | all fifteen names in `safeTools`; each is listed on the public server |
| A11 | `registration_schema_test.go` | `TestDiagnosticToolAlwaysServed` | `get_internal_logs` listed on the public server with the default list and an empty list, and on the internal server |
| A12 | `registration_schema_test.go` | `TestUnknownSafeToolWarnsOnce` | two sessions with one unknown name: one `Warn`; a second unknown name: one more; known names: none |
| A13 | `registration_schema_test.go` | `TestSafeToolsEmptyList` | empty list; none of the fifteen listed; `get_internal_logs` listed |
| A15 | `config_extra_test.go` | `TestSafeToolsInternalYAMLKey` | a config file with `safeToolsInternal: [get]` gives `[get]`; one with `safetools_internal: [get]` gives the default list |
| A14 | `config_extra_test.go` | `TestSafeToolsDefault` | no config file: the four defaults |
| A16 | `config_extra_test.go` | `TestAPIAllowMemoriesDefault` | no key: `false`; key `true`: `true` |
| A17 | `api_memories_test.go` | `TestAPIMemoriesOff/get_key`, `/get_keys`, `/get_query`, `/get_all_not_selector`, `/get_enum_dynamic_cache` | refusal text (step 6); `all` is looked up as a name; enum lacks `memories` with a memories record in the dynamic cache |
| A18 | `api_memories_test.go` | `TestAPIMemoriesOff/search`, `/search_enum_dynamic_cache` | refusal; enum lacks `memories`; no memory content in the result |
| A19 | `api_memories_test.go` | `TestAPIMemoriesOff/list_keys`, `/list_aggregations`, `/list_categories` | refusal on each |
| A20 | `api_memories_test.go` | `TestAPIMemoriesOff/update_named`, `/update_cross_namespace_key` | refusal; the memory record's content and key are unchanged after the call |
| A21 | `api_memories_test.go` | `TestAPIMemoriesOff/ingest_default`, `/ingest_named` | refusal; store count unchanged |
| A22 | `api_memories_test.go` | `TestAPIMemoriesSwitch/save_to_recall_refused` | both switch values: existing refusal text |
| A23 | `api_memories_test.go` | `TestAPIMemoriesSwitch/delete_refused` | both switch values: existing refusal text |
| A24 | `api_memories_test.go` | `TestAPIMemoriesOff/memories_only_tools`, `TestAPIMemoriesOn/memories_only_tools` | off: each of the five refuses with the step 6 text and the store is unchanged; listing one logs one `Warn`; on: each runs |
| A25 | `api_memories_test.go` | `TestAPIMemoriesOn/get_full_enum`, `/get_key`, `/get_all_selector`, `/search`, `/list`, `/update`, `/ingest` | enum has `memories` and `all`; each call reaches memories |
| A26 | `api_memories_test.go` | `TestAPIMemoriesSwitchIgnoredOffAPI` | switch false; stdio and internal `get` read a memory |
| A27 | `registration_schema_test.go` | `TestSafeGetRejectsMemories` | renamed scope constants; green under switch false. *(Amended 2026-12-26, D1.)* Its `dynamic_memories` subtest and helper `testSafeGetDynamicMemories` (`registration_schema_test.go:236–270` at `f923f9c`) are deleted as superseded by A17 |
| A28 | `registration_schema_test.go` | `TestSafeToolsReadPerSession` | change the config's list between two `RegisterSafeTools` calls; the second server lists the new set, the first keeps the old |
| A29 | `api_memories_test.go` | `TestAPIMemoriesSwitchReload/off_applies_next_call`, `/on_applies_next_session` | flip between calls on one server; flip between two server builds |
| A31 | `serve_api_test.go` | `TestAPIMux/startup_log_names_paths` | captured `slog` output holds both paths |
| A32 | docs gate | Verification step 6 | no live `/mcp` path |
| A33 | docs gate | Verification step 6 | `CHANGELOG.md` entry names `/api`, `MCP_REC_URL`, `apiallowmemories`, `safeToolsInternal` |
| A34 | `config_template_test.go` | `TestConfigTemplateAPIAllowMemories` | the formatted template parses as YAML; `apiallowmemories` is `false`; the internal list's key is `safeToolsInternal` |
| A36 | `serve_test.go` | existing `TestNetworkInfoFunc` | unchanged, green |
| A3 | `serve_api_test.go` | `TestAPIMux/non_loopback_403` *(pass 2)* | `/mcp` and `/mcp/internal` from `192.0.2.1` give 403: the 410 sits behind the localhost guard |
| A9 | `cmd/mcp-server-recall/cli_url_test.go` | `TestCLIStaleURLHintExport`, `TestCLIStaleURLHintImport`, `TestCLIStaleURLHintPrune` *(pass 2)* | each command against an `httptest` server whose `/mcp/internal` returns 410, with `MCP_REC_URL` at its `/mcp`: the error carries the hint line |
| A10 | `registration_schema_test.go` | `TestSafeToolsServesEveryTool` *(amended pass 2, R1)* | all fifteen listed: the fourteen are served, `prune_records` is not |
| A39 | `registration_schema_test.go` | `TestPruneRecordsNeverOnAPI` *(pass 2)* | listed: absent on `/api` with the switch false and true, present on `/api/internal`; one Warn after two sessions, no `unknown tool` line; unlisted: no Warn |
| A40 | `api_memories_test.go` | `TestAPIMemoriesOff/update_rename_onto_memory` *(pass 2)* | `/api` rename of a standards record onto a memory key: refusal text, both records unchanged; the full-scope handler gets the store's `already exists` error and changes nothing |

`audit_middleware_test.go` request paths change from `/mcp` to `/api`; the
middleware does not read the path, so its assertions do not change.

## Plants

Each plant is made in a scratch clone of the phase's tree, never in the
working tree. The named test must fail; the failure line is pasted into the
execution record.

| Row | Plant | Expected failure |
|---|---|---|
| A1, A2 | swap the two handlers in `newAPIMux` | tool lists differ |
| A3 | register `/mcp` to the public handler; separately, drop the `sync.Once` | 410 expected; two log lines for one path |
| A4 | register `/api/` (trailing slash) | `/api/other` not 404 |
| A5 | drop `localhostMiddleware` from `/api/internal` | 403 expected |
| A6 | pass `httpClients` to the internal audit layer | registry grew |
| A8 | leave `ResolveRecallURL` at `/mcp` | suffix mismatch |
| A9 | match the path `/mcp/` only | no hint for `/mcp` |
| A10 | skip `update_in_recall` in `registerAll` under a non-nil map | missing tool |
| A11 | gate `RegisterDiagnosticTool` on the map | `get_internal_logs` missing on `/api` |
| A12 | warn on every registration, not once | two log lines |
| A13 | treat an empty map as nil | tools listed |
| A14 | *(added 2026-12-26)* drop `list` from the default `safeTools` | four defaults expected |
| A15 | ~~add `v.RegisterAlias("safetools_internal", "safeToolsInternal")`~~ *(restated 2026-12-26: inert in viper v1.21, which does not remap a file key through an alias in that direction)* add `v.RegisterAlias("safeToolsInternal", "safetools_internal")`, so the field reads the old spelling | default list expected |
| A16 | default the switch to `true` | `true` read |
| A17 | remove the guard from the batch path | memory returned |
| A17 | *(added 2026-12-26)* treat `all` as the selector on the batch path whatever the switch | record returned for `all` |
| A18 | remove the search guard | memory returned |
| A19 | guard `memories` but not `categories` | categories returned |
| A20 | check the named namespace only *(anchor restated pass 2: remove the source-key `isMemoriesRecord` check)* | memory record changed |
| A21 | guard `memories` but not the empty default | store count grew |
| A22, A23 | ~~none (existing code); the tests pin current behaviour~~ | ~~n/a~~ |
| A22 | *(added 2026-12-26, owner direction)* remove the `save_to_recall` memories refusal | memories record stored |
| A23 | *(added 2026-12-26, owner direction)* remove the `delete` memories refusal | memory deleted |
| A24 | drop the guard from `export_records` | export file written |
| A25 | ~~keep `scopePublic` when the switch is true~~ *(restated 2026-12-26, D2)* choose the restricted enum regardless of the switch (`full := scope == scopeFull`) | enum lacks `memories` |
| A25 | *(added 2026-12-26)* the guard ignores the switch (`publicMemoriesRefused` returns `scope == scopePublic`) | memories refused with the switch true |
| A26 | apply the guard on `scopeFull` | internal refused |
| A28 | cache the safe map at start-up | second server lists the old set |
| A29 | read the switch once at registration for the guard (in `guardMemories` and in `getHandler`) | next call still served |
| A31 | drop `paths` from the log line | not found |
| A32 | leave one `/mcp` in `client-integration.md` | docs gate FAIL line |
| A33 | remove `MCP_REC_URL` from the CHANGELOG entry | docs gate FAIL line |
| A34 | omit the key from the template; separately, keep `safetools_internal` | key missing; key spelling |
| A3 | *(pass 2)* `/mcp` and `/mcp/internal` take `goneHandler` without `localhostMiddleware` | 403 expected on the old paths |
| A9 | *(pass 2)* remove the `withStaleURLHint` call from `export.go`; separately from `import.go`; separately from `prune.go` | that command's hint missing |
| A39 | *(pass 2)* register `prune_records` on `/api` (drop the `scopeFull` condition) | `prune_records` listed on `/api` |
| A39 | *(pass 2)* drop the never-served warning | no Warn line |
| A39 | *(pass 2, delta review)* warn only while the switch is false | no Warn line with the switch true |
| A40 | *(pass 2)* check the source key only | store collision error instead of the refusal |

## Verification

All on this Mac unless named; heavy runs go through
`~/.agents/skills/available-dev-hosts/scripts/run-on-host` (or `run-heavy`
on the session host), one at a time per host.

1. `gofmt -l` on the changed Go files, then `python3 scripts/go_precheck.py`
   (the pre-add wrapper; gofmt and golangci-lint with `.golangci.yml` over the
   touched packages).
2. `go vet ./...`.
3. `go test ./cmd/mcp-server-recall ./internal/server ./internal/config`
   (single packages, session host).
4. `CGO_ENABLED=0 go test ./...` via `run-on-host` (heavy), as ci.yml's
   linux/amd64 job.
5. `go test -race ./internal/server ./cmd/mcp-server-recall` via
   `run-on-host --race`. No new goroutine or timer is added, so no
   `-count=50` repeat is required; A12's `sync.Map` and A3's `sync.Once`
   are exercised under `-race` here.
6. Docs gate: a Python stdlib check (committed as
   `scripts/check_api_paths.py` in the same change) that fails on a `/mcp` or
   `/mcp/internal` path in any tracked `*.md` outside `docs/decisions/`, and in
   any non-test `*.go` other than the A3 and A9 old-path code, and that
   checks the A33 CHANGELOG entry. It is seen to fail on the A32 and A33
   plants first.
7. `make check-records` and `make markdownlint`.
8. `go mod tidy`, then `git diff --exit-code go.mod go.sum`.
9. Before any push (owner's word): the ci.yml matrix by hand: linux/amd64
   (steps 1–8 plus the POSIX installer test), linux/arm64, darwin/arm64 and
   windows/amd64 (`go build ./...`, `go vet ./...`, `go test ./...`), each via
   `run-on-host` on a host of that OS.

## Rollout

1. Land and release recall (tag by the owner's word). The release body
   carries the note from step 12.
2. **Operator step, per host, at the recall upgrade.** Change every
   `MCP_REC_URL` value from `http://localhost:47669/mcp` to
   `http://localhost:47669/api` (same port if overridden):
   * magictools `servers.yaml`: `servers[].env.MCP_REC_URL` in each sub-server
     entry that sets it;
   * the magictools service's own environment, key `MCP_REC_URL` (launchd
     `EnvironmentVariables`, systemd `Environment=`, Windows task
     `--service-env MCP_REC_URL=`): the definition is rendered from the
     installing shell's `MCP_REC_URL`, so export the new value and run
     `mcp-server-magictools service reinstall` in that shell;
   * any shell profile or MCP client config that exports `MCP_REC_URL` for the
     recall CLI;
   then restart magictools so its sub-servers reconnect.
3. Spot check: `prune` through the CLI reaches `/api/internal`; magictools'
   recall client logs `Streamable HTTP connection established` with an `/api`
   URL.
4. magictools pair 0061 lands after the tag (its templates must not name a
   path no released recall serves).
5. 0016 final note (step 13):
   *(2026-MM-DD, 0018)* `/mcp` and `/mcp/internal` are now `/api` and
   `/api/internal` (0018-MADR-serve-http-endpoints-on-api.md). S16's
   restriction is now the `apiallowmemories: false` state and covers
   `search`, `list`, `update_in_recall` and `ingest_files` as well; with the
   switch true, `/api` is a full endpoint. S33 is closed. S32 holds.

## Rollback

Revert the phase commit, or reinstall the previous release. The earlier binary
serves `/mcp` and `/mcp/internal` and ignores `apiallowmemories`. The operator
sets each `MCP_REC_URL` back to `…/mcp` (the Rollout list, reversed). A
`recall.yaml` that gained `apiallowmemories` needs no edit; the old binary
ignores the key.

## Completion Criteria

* The MADR is `accepted` with no open row.
* No blocker in review; every decided row's test exists and passes; every
  plant was seen to fail its test (execution record, per pass).
* Verification 1–8 exit 0 on this Mac; step 9 before any push.
* Docs gate clean; 0016's final note in place; README rows updated.
* The operator step is recorded as done per host by the owner.

## Execution record

### Phase 1, pass 1, 2026-12-25

The owner approved this plan on 2026-12-25 ("Approve; build recall 0018 now
(Recommended)"). Pass 1 stopped after Step 1 on two record defects (D1 and
D2 below), found by reading the plan against the tree before any code was
written. No source, test, or doc file was changed; nothing is staged or
committed; no gate or plant was run.

**Step 1, re-ground.** HEAD is `f923f9c`. `git log` shows only this pair's
commit since `9d47aa6`, so no cited code moved. Every Grounding Reference row
and every MADR cite was re-read at HEAD and holds: `serve.go:236–275`,
`238–245`, `247–254`, `256–258`, `179–184`, `277–308`, `418–428`;
`registration.go:40–195`, `77–79`, `96–98`, `117–154`, `124–128`, `175–184`,
`186–195`; `handlers_consolidated.go:113–119`, `154–161`, `192–220`,
`253–254`, `337–339`, `452–454`, `507–545`; `handlers_ext.go:25–28`;
`server.go:439–445`, `993–1004`; `badger.go:399–426`, `1007–1020`;
`config.go:55–56`, `133–156`, `181–197`, `217–236`, `304–322`, `331–345`;
`config_template.go:27–47`; `export.go:34`, `import.go:34`, `prune.go:42`;
`client-integration.md:128–129`; `configuration.md:93`; mcplib v1.4.1
`recall_client.go:48–51` and `:116`. The A32 file list matches every live
`/mcp` path in tracked Markdown outside `docs/decisions/`. Two viper facts
were probed on a scratch clone, never the tree: `safetools: []` in a config
file reads as an empty list (A13), and `safetools_internal:` is not read, so
the default internal list applies (A15).

**D1 (2026-12-25), open: an existing 0016 test contradicts A17.**
`TestSafeGetRejectsMemories/dynamic_memories`
(`registration_schema_test.go:240–270`) first asserts that the public `get`
enum lists `memories` once the dynamic-namespace cache does
(`registration_schema_test.go:247–249`, a `Fatalf`), then that wire calls
return the `errRestrictedMemories` text (`:265`). A17 decides the opposite:
the `/api` enum omits `memories` even when the cache lists it, so the
premise fails, and the SDK enum rejects the wire calls (`validating
"arguments"`) before the handler. A27 says `TestSafeGetRejectsMemories` stays
green under switch false; no implementation of A17 keeps this subtest green
as written. The plan's Tests table does not list it as amended. Resolutions,
recommended first:

1. Restate the subtest to A17's outcome: with `memories` in the cache, the
   `/api` enum omits it; key, keys and query wire calls are `IsError` with
   the SDK enum rejection and no record content. The handler refusal text
   stays pinned by `handler_key`, `handler_keys`, `handler_query`, and by
   A29's `off_applies_next_call`, whose session enum still lists `memories`.
   Amend A27 and the A27 Tests row. Cost: one subtest rewritten, two record
   lines.
2. Delete the subtest as superseded by A17's `get_enum_dynamic_cache` and
   A29. Cost: a test removed; its wire assertions are not carried.
3. Drop A17's enum clause (and A18's), so `/api` keeps `memories` in the
   enum when the cache lists it and only the handler refuses. Cost: reverses
   a decided row; the subtest stays as written.

**D2 (2026-12-25), open: Step 3 contradicts A29.** Step 3 has
`RegisterSafeTools` pick `scopeFull` for every tool when the switch is true
at session build; Step 5's guard fires only on `scopePublic`. A session built
with the switch true therefore never refuses, so turning the switch off would
not apply to the next call in that session, which A29 decides and
`TestAPIMemoriesSwitchReload/off_applies_next_call` asserts. The A29 plant
("read the switch once at registration for the guard") is Step 3's design.
Resolutions, recommended first:

1. `RegisterSafeTools` always registers `/api` handlers on `scopePublic`, so
   the guard reads the live switch on every call (A29), and reads
   `APIAllowMemories()` once at session build only to choose `get`'s variant
   and the enums (A25: full enum, and `all` as the selector while the live
   switch is true). Strike Step 3's "true selects `scopeFull`" and restate
   Steps 3 to 5. Cost: plan wording; no MADR decision changes.
2. Keep Step 3 as written and amend A29: turning the switch off applies from
   the next session only. Cost: changes a decided row; open sessions keep
   serving memories after the owner turns it off.
3. Keep Step 3 as written and close every open `/api` session when the
   switch turns off. Cost: a new session-tracking mechanism outside Scope.

**Also noted, no stop.** A22 and A23 have no plant by the plan ("pin current
behaviour"). Their tests could only go red on a compile failure (the switch
accessor is new). Unless the owner says otherwise, the next pass adds one
plant each on a scratch clone (remove the `save_to_recall` memories refusal;
remove the `delete` memories refusal), so each test is seen to fail.

**Exit criterion: not met.** The phase waits on the owner's rulings on D1
and D2.

### Phase 1, pass 1 (continued, 2026-12-26)

**Deviation D1 (2026-12-26), resolved.** Owner ruling: "Delete the test".
`TestSafeGetRejectsMemories/dynamic_memories` and its helper
`testSafeGetDynamicMemories` (`registration_schema_test.go:233` and
`236–270` at `f923f9c`) are deleted as superseded by A17's
`get_enum_dynamic_cache` and the handler refusals of A17 and A29. The
MADR's A27 row is amended and its Amendments section records the ruling; the
A27 Tests row above is amended. No other assertion was loosened. No file was
added to the phase's scope.

**Deviation D2 (2026-12-26), resolved.** Owner ruling: "Guard reads the live
switch (Recommended)". Steps 3 to 5 are struck and restated above: `/api`
always registers `scopePublic`, the guard reads the live switch on every call,
and the session-build value picks only `get`'s variant and the enums
(`full := scope == scopeFull || APIAllowMemories()`). The A25 plant is
restated to match. The MADR's A29 row carries a note; no decided row changed.
No file was added to the phase's scope.

**Plants added or corrected (2026-12-26).** Added, beyond the table as
approved: A22 and A23 (as the pass 1 stop entry proposed and the owner
directed), A14 (its test pins unchanged behaviour and had no plant), a second
A17 plant (`all` as the selector on the batch path, which the
`get_all_not_selector` subtest pins and no other plant broke), and a second
A25 plant (the guard ignores the switch, which the `TestAPIMemoriesOn`
search, list, update, ingest and memories-only subtests pin). Corrected after
the first run: the A9 entry left `strings` unused, so the package failed to
compile (rewritten to keep the import); the A15 entry as written,
`RegisterAlias("safetools_internal", "safeToolsInternal")`, is inert in viper
v1.21 (nothing failed), so it is restated in the reverse direction, which
makes the field read the old spelling. Each is marked in the Plants table.

**Step 1, re-ground.** HEAD is still `f923f9c`; pass 1's re-ground holds.

**Steps 2 to 14, built.**

* Config (Step 2): `APIAllowMemories` field, default `false`, accessor;
  `ResolveRecallURL` default `http://localhost:%d/api`.
* Scope, enums, guard (Steps 3 to 5, as restated): `endpointScope` with
  `scopeFull` and `scopePublic`; `registerAll` computes `full` once and the
  enum list once (`endpointNamespaces`); `publicMemoriesRefused` and the
  generic `guardMemories` in `handlers_consolidated.go`, with `searchHandler`,
  `listHandler`, `updateHandler`, `ingestHandler` (in `handlers_ext.go`) and
  `publicMemoriesOnly` (in `server.go`) for A24. `get`'s three paths each call
  `publicMemoriesRefused`. `list`'s pseudo-namespace is a constant,
  `nsCategories`, declared in `handlers_consolidated.go` (in Scope) rather than
  `constants.go` (not in Scope).
* Error text (Step 6) as written.
* Warn-once (Step 7): a per-server `sync.Map`, `warned`, on
  `MCPRecallServer` (`server.go`); serve builds one server, so once per
  server is once per process. Unknown names log
  `unknown tool in safeTools` or `unknown tool in safeToolsInternal` with
  `tool=<name> endpoint=<path>`; a listed A24 tool while the switch is false
  logs `memories tool listed in safeTools refuses on /api while
  apiallowmemories is false` with the same fields. `registeredTools` is the
  one list of the fifteen, reused by `ReloadTools`.
* Routes (Step 8): `newAPIMux` in `serve.go`; `goneHandler` with one
  `sync.Once` per old path; the startup line adds `paths`; the registration
  lines read `safeTools registered on /api` and
  `safeToolsInternal registered on /api/internal`.
* CLI (Step 9): `withStaleURLHint` and `staleURLHint` in `export.go` (no new
  file), used by `export`, `import` and `prune`; the local variable `url` is
  renamed `endpoint` in all three so the `net/url` import is not shadowed.
* Template (Step 10), schema text (Step 11), docs (Step 12), 0016 note
  (Step 13) as written. The `CHANGELOG.md` entry carries the Step 12 text in
  a `text` fence (markdownlint MD034 rejects its bare URLs as prose), then
  four bullets on the 410, the CLI hint, the A24 refusals and the unknown-name
  warning.
* Docs gate (Verification 6): `scripts/check_api_paths.py`. It scans the
  Markdown and non-test Go files git tracks or would add. It exempts
  `docs/decisions/`, `CHANGELOG.md`, Go lines marked `0018:old-path` (the
  `/mcp` loop in `newAPIMux` and the A9 hint), and the go-sdk import path
  `github.com/modelcontextprotocol/go-sdk/mcp`, which its first run reported
  seven times.
* Index (Step 14): this pair's PLAN row.

**Tests.** 17 new or extended test functions, 53 leaf cases. The red stage
compiled the new tests against shims that kept the old behaviour: the
accessor returned `false`, `newAPIMux` kept the `/mcp` routes,
`withStaleURLHint` returned its argument, and `listHandler` was unguarded.

* Red first, 9 functions: `TestResolveRecallURL` (A8,
  `default recall URL = "http://localhost:47669/mcp"`),
  `TestAPIAllowMemoriesDefault` (A16 `true`), `TestAPIMemoriesOff` (11 of 15
  cases), `TestAPIMemoriesOn` (3 of 8), `TestAPIMemoriesSwitchReload` (both),
  `TestUnknownSafeToolWarnsOnce`, `TestAPIMux` (6 of 7),
  `TestCLIStaleRecallURLHint` (2 of 4) and
  `TestConfigTemplateAPIAllowMemories`. 28 leaf cases failed, each for its
  row's reason.
* Plant-proven, 8 functions that pin behaviour the shim already had:
  `TestSafeToolsInternalYAMLKey` (A15), `TestSafeToolsDefault` (A14),
  `TestAPIMemoriesSwitch` (A22, A23), `TestAPIMemoriesSwitchIgnoredOffAPI`
  (A26), `TestSafeToolsServesEveryTool` (A10), `TestDiagnosticToolAlwaysServed`
  (A11), `TestSafeToolsEmptyList` (A13) and `TestSafeToolsReadPerSession`
  (A28).
* Cases that were green at the red stage inside a red function are
  plant-proven too: A16 `absent` (A16 plant), A4 (A4 plant), A17 `get_key`,
  `get_keys` and `get_query` (A29 plant), `get_all_not_selector` (A17
  batch-selector plant), and A25 `search`, `list`, `update`, `ingest` and
  `memories_only_tools` (A25 guard plant, its failing cases listed on a
  scratch copy). The two negative A9 cases (`new_path`, `unset`) have no plant
  of their own; they guard the hint's absence inside a function that was red
  first.

Session-host runs after the build: `go test -count=1` on `./internal/config`,
`./internal/server` and `./cmd/mcp-server-recall`, each `ok` once the A6 test
built its registry before the mux (the mux captures the registry pointer at
build time).

A1 and A2 build a real server (`NewMCPRecallServer`) on an isolated home with
`MCP_TELEMETRY_UDP_PORTS=none`, so no telemetry listener binds; A29 and the
other switch tests swap `rs.cfg` for a config read from a rewritten
`recall.yaml`, the state a reload produces, since handlers read `rs.cfg` per
call.

**Plants.** go-shared `scripts/plant.py` (`6597b8c`) through `run-heavy` on
this Mac, one scratch clone per plant. First run: `plants: 33 run, 29
caught, 4 not caught` (A9 compile failure and A15 inert, both entry defects
above; A23 and A26 failed only other tests of the same row, which were added
to the entries: `TestHandleUniversal_Delete` for A23, and for A26 the 0016
stdio and full-scope `get` tests, 17 of them, enumerated on a scratch copy).
Rerun of the four corrected entries: `plants: 4 run, 4 caught, 0 not
caught`. The added A17 batch-selector plant: `plants: 1 run, 1 caught`.
Total 34 of 34 caught. The judgement line, first failure among the listed
tests, per plant:

| Row | Plant | First failure line |
|---|---|---|
| A1, A2 | swap the two handlers | `A1 /api tools = [delete get get_internal_logs], want [get_internal_logs list search]` |
| A3 | `/mcp` to the public handler | `A3 /mcp: status 415 ... want 410 with the move hint` |
| A3 | drop the `sync.Once` | `A3 /mcp after two hits: 2 Warn lines, want 1` |
| A4 | register `/api/` | `A4 /api/: status 415 ... want the mux 404` |
| A5 | no localhost guard on `/api/internal` | `A5 /api/internal from 192.0.2.1: status 415, want 403` |
| A6 | `httpClients` on the internal audit layer | `A6 initialize on /api/internal registered map[...:internal-audit-probe], want no client` |
| A8 | default left at `/mcp` | `A8 default recall URL = "http://localhost:47669/mcp", want "http://localhost:47669/api"` |
| A9 | match `/mcp/` only (rerun) | `A9 old_path: hint present = false, want true` |
| A10 | skip `update_in_recall` under a map | first line `unknown tool "update_in_recall"` (A20 case); want `A10 /api with all fifteen listed: update_in_recall missing` found |
| A11 | diagnostic tool gated on the map | `A11 api_default_list: get_internal_logs missing from tools/list [get list save_to_recall search]` |
| A12 | warn every time | first line `A24 warn for listed recall: 2 log lines`; want `A12 bogus_one after two sessions: 2 log lines` found |
| A13 | empty map as nil | `A13 safetools: []: /api tools = [delete export_records ... update_in_recall], want only get_internal_logs` |
| A14 | drop `list` from the default | `A14 SafeTools() with no key = [save_to_recall search get], want [save_to_recall search get list]` |
| A15 | reverse alias (rerun) | `A15 safeToolsInternal: [get] read as [recall export_records ...], want [get]`; want `A15 safetools_internal` found |
| A16 | default `true` | `A16 no key: APIAllowMemories() = true, want false` |
| A17 | no batch-path guard | `A17 batch path: want errRestrictedMemories and no result, got err=<nil>` |
| A17 | `all` selector on the batch path | `A17 all keys on /api: want the invalid-namespace error and no record, got err=<nil>` |
| A18 | no search guard | `A18 search: want IsError with "namespace \"memories\" is not available on /api ..."` |
| A19 | `categories` unguarded | `A19 list categories: want errRestrictedMemories and no result, got err=<nil>` |
| A20 | named namespace only | `A20 update by key under standards: want IsError ... got ... Successfully updated record "mem-api"` |
| A21 | empty default unguarded | `A21 ingest default: want IsError ... generated 1 memory clips` |
| A22 | no `save_to_recall` refusal | `A22 save_to_recall memories, switch false: want the existing refusal, got IsError=false ... saved to memories` |
| A23 | no `delete` refusal (rerun) | `A23 delete memories, switch false: want the existing refusal, got IsError=false ... Deleted session 'mem-api'.` |
| A24 | `export_records` unguarded | `A24 export_records: want IsError ... got IsError=false Successfully exported 1 records` |
| A25 | restricted enum whatever the switch | first line `A17 get key: ... validating "arguments"`; want `A25 /api get enum with the switch true` found |
| A25 | guard ignores the switch | `A25 get memories key: want the record, got IsError=true namespace "memories" is not available on /api ...` |
| A26 | guard on `scopeFull` (rerun) | `A26 stdio get memories, switch false: want the record, got IsError=true ...` |
| A28 | list cached at the first session | first line `A12 bogus_two: 0 log lines, want 1`; want `A28 session after the edit` found |
| A29 | switch read once at registration | first line `A17 get key: want IsError ... got IsError=false ... content-mem-api`; want `A29 next call after turning the switch off` found |
| A31 | no `paths` in the log line | `A31 startup log does not name both paths` |
| A32 | one `/mcp` left in `client-integration.md` | `FAIL docs/guides/client-integration.md:124: old HTTP path: http://127.0.0.1:47669/mcp` |
| A33 | `MCP_REC_URL` removed from the entry | `FAIL CHANGELOG.md: the breaking entry does not name MCP_REC_URL` |
| A34 | key omitted from the template | `A34 template has no apiallowmemories key` |
| A34 | `safetools_internal` kept | `A34 template has no safeToolsInternal key`; want `still spells the internal list's key safetools_internal` found |

**Gates.**

* Pre-add: `python3 scripts/go_precheck.py` over the 17 changed Go files:
  first run exit 1 (`unused` var `namespaceTools` in a new test), removed;
  second run exit 0.
* `go mod tidy -diff` exit 0; `python3 scripts/check_records.py --check-all`
  exit 0; `npx --yes markdownlint-cli2@0.23.2` exit 0 (61 files, 0 issues);
  `python3 scripts/check_api_paths.py` exit 0 (`0 problem(s)`).
* darwin, `run-heavy` on this Mac: gofmt clean, `go build ./...`,
  `go vet ./...`, `CGO_ENABLED=0 go test -count=1 ./...` (9 packages `ok`),
  `make lint` (`0 issues.`), docs gate; status 0.
* Linux, `run-on-host --host <linux-host> --with-git`: gofmt clean,
  `go mod tidy -diff`, `go vet ./...`, `CGO_ENABLED=0 go test -count=1 ./...`
  (9 packages `ok`), `make lint` (`0 issues.`), installer (`sh -n`, last line,
  `shellcheck -s sh`, `install_test.sh` `52 passed, 0 failed`),
  `check_release_flags.py` (`release build flags: pass`), docs gate; remote
  status 0.
* Windows, `run-on-host --host <windows-host> --with-git`: `go build ./...`,
  `go vet ./...`, `go test -count=1 ./...` (8 packages `ok`), docs gate;
  remote status 0.
* Race, Verification 5: `run-on-host --host <linux-host> --race --with-git --`
  `go test -race -count=1 ./internal/server ./cmd/mcp-server-recall`
  `./internal/config`: 3 packages `ok`, no race report; remote status 0.

Not done here: Verification 9's pre-push matrix (owner's word), the Rollout
operator step, and staging or committing (the owner stages from the list).

**Exit criterion: met.** No blocker; every decided row has its test and it
passes on darwin, Linux and Windows; 34 of 34 plants caught. The plan's status
is `implemented`; Completion Criteria's operator step and Verification 9
remain the owner's, before and at release.

### Phase 1, pass 2 (2026-12-26)

The code review of pass 1 returned FIX REQUIRED: one Critical
(`prune_records` on `/api` could vacuum memories with the switch false; no
guard, no row), one open question (an `update_in_recall` rename onto a memory
key), and two test-only gaps (A9 had no per-command test; A3's 410 was not
tested behind the localhost guard). The owner ruled the first two on
2026-12-26: R1 "Never on /api" and R2 "Check the target too (Recommended)".
Both are recorded as rows A39 and A40 in the MADR, with A10 amended for R1,
before any code; the steps are "Phase 1, pass 2" above.

**Step 1, re-ground.** The pass 1 tree (HEAD `f923f9c` plus pass 1's
uncommitted work). `registerAll` registered `prune_records` through `addNS`
on every scope with `rs.handleContextVacuum`, which dispatches `memories` to
`VacuumMemories` (`server.go:189–191`); `listMap` warns at
`registration.go:222`; `updateHandler` checked the named namespace and the
source key only.

**R2 finding: a rename cannot cross into memories.** Read from the code and
pinned by the A40 test: Badger holds one flat keyspace
(`badger.go:1018`, `txn.Get([]byte(key))`); `UpdateRecord` refuses any
existing `new_key`, in any domain, with `target key %q already exists`
(`badger.go:1038–1046`), inside the same transaction as the write; and it
copies the source record's domain (`badger.go:1054`). So no rename overwrites
a memory or moves a record into memories. The red run of the A40 subtest
showed the pre-fix reply on `/api`: `Failed to update record: target key
"mem-api" already exists`, records unchanged. The guard now answers with
`errRestrictedMemories` instead; both replies show that the key exists.

**Built.**

* R1 (A39): `registerAll` registers `prune_records` (constant
  `neverOnAPITool`) only on `scopeFull`. `RegisterSafeTools` logs, through
  `warnOnce` with key `never:prune_records`, `tool in safeTools is never
  served on /api` with `tool=prune_records endpoint=/api` when the list names
  it, whatever the switch. `listMap` is unchanged, so the name is not
  reported as unknown.
* R2 (A40): `updateHandler`'s guard also refuses when `new_key` differs from
  `key` and names a memories record; both key checks go through a new helper,
  `isMemoriesRecord`.
* Docs: `mcp-tools.md` (endpoint table `Never`, the exposure paragraph, the
  switch paragraph, and the reload paragraph, which now says why turning the
  switch off reaches open sessions), `configuration.md` (`safetools` and
  `apiallowmemories` rows), `CHANGELOG.md` (two bullets).
* Tests: `TestPruneRecordsNeverOnAPI` (new, A39);
  `TestSafeToolsServesEveryTool` amended (A10: the fourteen served,
  `prune_records` not); `TestAPIMemoriesOff/update_rename_onto_memory` (new,
  A40); `TestCLIStaleURLHintExport`, `TestCLIStaleURLHintImport`,
  `TestCLIStaleURLHintPrune` (new, A9: each command against an `httptest`
  server whose `/mcp/internal` returns 410, with `MCP_REC_URL` at its `/mcp`;
  each asserts the hint line and that a request reached `/mcp/internal`; each
  waits out the command's 10 s connect timeout); `TestAPIMux/non_loopback_403`
  extended with `/mcp` and `/mcp/internal` (A3).

**Red first.** `go test -count=1 -run` over the three server tests before the
fix: exit 1, each for its row's reason:
`A10 /api with all fifteen listed: prune_records served, want it never on /api (A39)`;
`A39 /api with prune_records listed, switch false: tools = [get get_internal_logs prune_records], want no prune_records`
(and the same for switch true);
`A39 never-served warning after two sessions: 0 log lines, want 1`;
`A40 rename onto a memory key: want IsError with "namespace \"memories\" is not available on /api ..." and no "already exists", got IsError=true Failed to update record: target key "mem-api" already exists`.
The A40 subtest's full-scope assertions (the store's collision error, records
unchanged) passed at the red stage, as the finding predicts. The A9
per-command tests and the A3 extension pin behaviour pass 1 already built, so
they are plant-proven only.

**Plants.** go-shared `scripts/plant.py` (`6597b8c`) through `run-heavy` on
this Mac, one scratch clone per plant, over pass 1's 34 plants (re-run because
the pass 2 code and tests touch the same files) and seven new ones, 41 in
all. Pass 1's A20 entry was restated first: its anchor was the guard body this
pass refactored, so it now removes the `isMemoriesRecord(ctx, in.Key)` check.
First run: `plants: 41 run, 39 caught, 2 not caught`. Both were judged "a
failure is not the row's": the A9 `/mcp/`-only plant also failed the new
`TestCLIStaleURLHintExport`, and the A12 warn-every-time plant also failed the
new `TestPruneRecordsNeverOnAPI`, neither of which the entries listed. Each
plant was caught; the entries gained those tests and were re-run (below). New
plants, first failure line:

| Row | Plant | First failure line |
|---|---|---|
| A3 | old paths without the localhost guard | `A5 /mcp from 192.0.2.1: status 410, want 403` |
| A9 | no hint call in `export.go` | `A9 export against a stale MCP_REC_URL: want the hint line "MCP_REC_URL ends in /mcp; recall now serves /api", got failed to connect to recall server after 10s ...` |
| A9 | no hint call in `import.go` | `A9 import against a stale MCP_REC_URL: want the hint line ...` |
| A9 | no hint call in `prune.go` | `A9 prune against a stale MCP_REC_URL: want the hint line ...` |
| A39 | `prune_records` registered on `/api` | first line `A10 /api with all fifteen listed: prune_records served ...`; want `A39 /api with prune_records listed` found |
| A39 | never-served warning dropped | `A39 never-served warning after two sessions: 0 log lines, want 1` |
| A40 | rename source checked only | `A40 rename onto a memory key: want IsError with "namespace \"memories\" is not available on /api ..."` |
| A20 | restated: source-key check removed | `A20 update by key under standards: want IsError with "namespace \"memories\" is not available on /api ..."` |

Rerun of the two corrected entries (A9 with the three per-command tests
added; A12 with `TestPruneRecordsNeverOnAPI` added): `plants: 2 run, 2
caught, 0 not caught`. A9: first line `A9 export against a stale
MCP_REC_URL: want the hint line ...`, want `A9 old_path: hint present = false`
found; A12: first line `A24 warn for listed recall: 2 log lines after two
sessions, want 1`, want `A12 bogus_one after two sessions: 2 log lines` found.
Total 41 of 41 caught.

**Gates.**

* Pre-add: `python3 scripts/go_precheck.py` over the 17 changed Go files:
  exit 0, no output.
* `go mod tidy -diff` exit 0; `python3 scripts/check_records.py --check-all`
  exit 0; `npx --yes markdownlint-cli2@0.23.2` exit 0 (61 files, 0 issues);
  `python3 scripts/check_api_paths.py` exit 0 (`0 problem(s)`).
* darwin, `run-heavy` on this Mac: gofmt clean, `go build ./...`,
  `go vet ./...`, `CGO_ENABLED=0 go test -count=1 ./...` (9 packages `ok`),
  `make lint` (`0 issues.`), docs gate; status 0.
* Linux, `run-on-host --host <linux-host> --with-git`: gofmt clean,
  `go mod tidy -diff`, `go vet ./...`, `CGO_ENABLED=0 go test -count=1 ./...`
  (9 packages `ok`), `make lint` (`0 issues.`), installer (`sh -n`, last line,
  `shellcheck -s sh`, `install_test.sh` `52 passed, 0 failed`),
  `check_release_flags.py` (`release build flags: pass`), docs gate; remote
  status 0.
* Windows, `run-on-host --host <windows-host> --with-git`: `go build ./...`,
  `go vet ./...`, `go test -count=1 ./...` (8 packages `ok`), docs gate;
  remote status 0.

Not done here: a `-race` re-run (pass 2 adds no goroutine or timer of its
own; the brief's gates do not include one), Verification 9's pre-push
matrix (owner's word), the Rollout operator step, and staging or committing.

**Delta review fix (2026-12-26).** The delta review approved with one
Important gap: `TestPruneRecordsNeverOnAPI` ran both switch values on one
fixture, so `warnOnce` let only the first warning through and a version that
warned only while the switch was false would have passed. Each switch value
now has its own fixture (its own `warnOnce` state), two sessions, and exactly
one warning line. New plant, warn only while the switch is false: `CAUGHT`,
`A39 never-served warning, switch true, after two sessions: 0 log lines, want 1`.
The A39 drop-the-warning plant was re-run against the new message: `CAUGHT`,
`A39 never-served warning, switch false, after two sessions: 0 log lines, want 1`
(`plants: 2 run, 2 caught`). `go test -count=1 ./internal/server` `ok`; the
pre-add wrapper, `check_records.py --check-all` and markdownlint exit 0.
Total 42 of 42 plants caught.

**Follow-ups (not in this pass).**

* A `cliConnectTimeout` package variable for the CLI's 10 s connect timeout
  (`export.go`, `import.go`, `prune.go`), so the A9 per-command tests can
  shorten it instead of waiting 10 s each.
* A20's narrow window, pre-existing since pass 1: `/api`'s source-key domain
  check (`store.Get`) and `UpdateRecord` run in separate transactions, so a
  record could change domain between them. The fix belongs in the store (the
  domain check inside `UpdateRecord`'s transaction), not in the handler.

**Exit criterion: met.** No blocker; every decided row, A39 and A40
included, has its test and it passes on darwin, Linux and Windows; 42 of 42
plants caught. The plan's status returns to `implemented`.
