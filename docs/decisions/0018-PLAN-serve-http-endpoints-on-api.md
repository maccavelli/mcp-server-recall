---
status: "proposed"
date: 2026-12-25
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
   `RegisterSafeTools` reads `APIAllowMemories()` once: true selects
   `scopeFull` for every tool (A25); false selects `scopePublic`.
4. **Enums.** Under `scopePublic`, the namespace list passed to `add`/`addNS`
   is `AuthorizedNamespaces()` without `memories` (A17–A19). `get` under
   `scopePublic` keeps 0016's restricted enum minus `memories`.
5. **Guard.** Add `rs.publicMemoriesRefused(scope endpointScope) bool`
   (true when scope is public and the live switch is false). Call it in
   `get` (all three paths; replaces the `scope == getScopeRestricted` checks),
   `search` (namespace `memories`), `list` (`memories`, `categories`),
   `update_in_recall` (named `memories`, or `store.Get(key)` returns a record
   whose `Domain` is `memories`), `ingest_files` (namespace empty or
   `memories`). Each returns `errRestrictedMemories` as a Go error, as S16 did.
   On `scopePublic` with the switch false, `recall`, `remember`, `forget`,
   `export_records` and `import_records` refuse the same way (A24).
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
| A27 | `registration_schema_test.go` | `TestSafeGetRejectsMemories` | renamed scope constants; green under switch false |
| A28 | `registration_schema_test.go` | `TestSafeToolsReadPerSession` | change the config's list between two `RegisterSafeTools` calls; the second server lists the new set, the first keeps the old |
| A29 | `api_memories_test.go` | `TestAPIMemoriesSwitchReload/off_applies_next_call`, `/on_applies_next_session` | flip between calls on one server; flip between two server builds |
| A31 | `serve_api_test.go` | `TestAPIMux/startup_log_names_paths` | captured `slog` output holds both paths |
| A32 | docs gate | Verification step 6 | no live `/mcp` path |
| A33 | docs gate | Verification step 6 | `CHANGELOG.md` entry names `/api`, `MCP_REC_URL`, `apiallowmemories`, `safeToolsInternal` |
| A34 | `config_template_test.go` | `TestConfigTemplateAPIAllowMemories` | the formatted template parses as YAML; `apiallowmemories` is `false`; the internal list's key is `safeToolsInternal` |
| A36 | `serve_test.go` | existing `TestNetworkInfoFunc` | unchanged, green |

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
| A15 | add `v.RegisterAlias("safetools_internal", "safeToolsInternal")` | default list expected |
| A16 | default the switch to `true` | `true` read |
| A17 | remove the guard from the batch path | memory returned |
| A18 | remove the search guard | memory returned |
| A19 | guard `memories` but not `categories` | categories returned |
| A20 | check the named namespace only | memory record changed |
| A21 | guard `memories` but not the empty default | store count grew |
| A22, A23 | none (existing code); the tests pin current behaviour | n/a |
| A24 | drop the guard from `export_records` | export file written |
| A25 | keep `scopePublic` when the switch is true | enum lacks `memories` |
| A26 | apply the guard on `scopeFull` | internal refused |
| A28 | cache the safe map at start-up | second server lists the old set |
| A29 | read the switch once at registration for the guard | next call still served |
| A31 | drop `paths` from the log line | not found |
| A32 | leave one `/mcp` in `client-integration.md` | docs gate FAIL line |
| A33 | remove `MCP_REC_URL` from the CHANGELOG entry | docs gate FAIL line |
| A34 | omit the key from the template; separately, keep `safetools_internal` | key missing; key spelling |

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

Not started.
