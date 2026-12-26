---
status: "accepted"
date: 2026-12-26
decision-makers: owner
---

# Serve the HTTP endpoints on /api and /api/internal, with a memories switch

## Context and Problem Statement

The owner asked, verbatim: "Yes /mcp is confusing. How hard would it be to
change it to /api and expose all tools through it, limited by the safetools
config list".

`serve` starts one loopback HTTP server with two Streamable HTTP routes
([`serve.go:236–275`](../../cmd/mcp-server-recall/serve.go#L236)):

* `/mcp` builds a server per HTTP session and registers the tools named in
  `safeTools` through `RegisterSafeTools`
  ([`serve.go:238–245`](../../cmd/mcp-server-recall/serve.go#L238),
  [`registration.go:175–184`](../../internal/server/registration.go#L175)).
* `/mcp/internal` does the same with `safeToolsInternal` through
  `RegisterSafeToolsInternal`
  ([`serve.go:247–254`](../../cmd/mcp-server-recall/serve.go#L247),
  [`registration.go:186–195`](../../internal/server/registration.go#L186)).
* Both routes sit behind `localhostMiddleware` and `auditMiddleware`; only
  `/mcp`'s audit layer feeds the dashboard's HTTP client registry
  ([`serve.go:256–258`](../../cmd/mcp-server-recall/serve.go#L256)). The
  listener binds `127.0.0.1` on `MCP_ENDPOINT_API_PORT`, else 47669
  ([`serve.go:179–184`](../../cmd/mcp-server-recall/serve.go#L179),
  [`config.go:304–313`](../../internal/config/config.go#L304)).
* The `export`, `import` and `prune` CLI commands are clients of the internal
  route: they take `MCP_REC_URL`, else `http://localhost:<port>/mcp`, and
  append `/internal`
  ([`config.go:315–322`](../../internal/config/config.go#L315);
  [`export.go:34`](../../cmd/mcp-server-recall/export.go#L34),
  [`import.go:34`](../../cmd/mcp-server-recall/import.go#L34),
  [`prune.go:42`](../../cmd/mcp-server-recall/prune.go#L42)).
* Fleet servers, magictools among them, reach the public route through
  `MCP_REC_URL`. `mcplib` v1.4.1's `RecallClient` uses that URL verbatim
  (`recall_client.go:48–51`, `:116`).

**"Expose all tools, limited by safeTools" already holds for registration.**
`registerAll` is the only place tools are registered
([`registration.go:117–154`](../../internal/server/registration.go#L117)).
Each of its fifteen tools goes through `add` or `addNS`, which skip a name
that is not in the endpoint's map
([`registration.go:77–79`, `96–98`](../../internal/server/registration.go#L77)).
The `if safeMap == nil || safeMap[...]` guards around `search`, `list`, `get`,
`delete` and `update_in_recall` repeat that check. No tool is reserved for
stdio, so any of the fifteen names placed in `safeTools` is served on the
public route today. Two gaps sit beside that:

1. `get_internal_logs` is registered by `mcplib.RegisterDiagnosticTool`
   outside the map check
   ([`registration.go:124–128`](../../internal/server/registration.go#L124)),
   so every endpoint serves it whatever the list says
   ([`client-integration.md:128–129`](../guides/client-integration.md)).
   It cannot be removed by `safeTools`.
2. A name in the list that matches no tool is ignored without a log.

A third gap concerns the internal list. The struct field is tagged
`mapstructure:"safeToolsInternal"`
([`config.go:56`](../../internal/config/config.go#L56)), which viper reads
from the key `safetoolsinternal`. The configure template writes the key
`safetools_internal`
([`config_template.go:34`](../../cmd/mcp-server-recall/config_template.go#L34)),
and [`configuration.md:93`](../guides/configuration.md) documents it. No alias
exists in `internal/config`. Read from the code (not probed), an owner's edit to
`safetools_internal` has no effect and the default list always applies.

**Memories on the public route.** 0016's S16 restricts only `get` on `/mcp`
([0016-MADR-get-queries-all-namespaces.md](0016-MADR-get-queries-all-namespaces.md),
S16, S32; [`handlers_consolidated.go:192–220`](../../internal/server/handlers_consolidated.go#L192)).
Its S33 left `search` and `list` out of scope, guarded only by their enum.
That enum is `AuthorizedNamespaces()`, which merges the dynamic-namespace cache
([`config.go:217–236`](../../internal/config/config.go#L217)). The store writes
that cache from every domain with a non-zero count, memories included
([`badger.go:399–426`](../../internal/memory/badger.go#L399)). So once a store
holds a memory, `search` and `list` on `/mcp` advertise and serve
`namespace=memories`: `handleUniversalSearch` and `handleUniversalList` have
memories branches
([`handlers_consolidated.go:113–119`](../../internal/server/handlers_consolidated.go#L113),
[`154–161`](../../internal/server/handlers_consolidated.go#L154)), and `list`
with `namespace=categories` reads memory categories
([`server.go:993–1004`](../../internal/server/server.go#L993)).
`update_in_recall`'s store call ignores its namespace
([`badger.go:1007–1020`](../../internal/memory/badger.go#L1007)), so it can
edit a memory record by key under any namespace. `ingest_files` defaults an
empty namespace to memories
([`handlers_ext.go:25–28`](../../internal/server/handlers_ext.go#L25)).

The owner ruled on 2026-12-25:

1. The `/mcp` path: "Cut over at once". Only `/api` is served; `/mcp` stops
   working at upgrade.
2. `/mcp/internal`: "Rename to /api/internal (Recommended)". The two-door model
   stays: `/api` limited by `safeTools`, `/api/internal` by
   `safeToolsInternal`.
3. Memories: "Config switch, default off (Recommended)".

This record reads ruling 1 as applying to the internal door too: no alias for
`/mcp/internal` either. The owner chose a cut-over for the public door, and an
alias kept only on the admin door would leave the CLI's old base URL working
while every fleet client's failed, which hides the change from the operator
who runs both.

## Decision Drivers

* The owner's three rulings of 2026-12-25 (Context).
* One door per audience, named for what it is: `/api` for clients,
  `/api/internal` for local administration.
* `safeTools` is the single control of what `/api` serves.
* `/api` is not a memories reader unless the owner turns that on, and the
  switch holds at the handler, not only in the published enum.
* No silent rewrite of anyone's configuration; the operator updates
  `MCP_REC_URL` by hand, told by a release note.
* No new dependency, transport, or authentication model.

## Considered Options

* Rename both routes with no alias, and gate memories on `/api` behind `apiallowmemories`.
* Rename both routes and keep `/mcp` and `/mcp/internal` as aliases for a release.
* Keep the `/mcp` paths and add only the memories switch.

## Decision Outcome

Chosen option: "Rename both routes with no alias, and gate memories on
`/api` behind `apiallowmemories`", because it is what the owner ruled (cut-over,
rename, switch), and the switch closes the S33 exposure on the same change.

`serve` registers exactly two routes: `/api` (the `safeTools` set) and
`/api/internal` (the `safeToolsInternal` set), each behind the localhost guard
and the audit middleware in today's order. `ResolveRecallURL`'s default
becomes `http://localhost:<port>/api`; the CLI still appends `/internal`.

A new boolean setting, YAML key `apiallowmemories` (struct tag
`apiAllowMemories`), defaults to `false`. It applies to `/api` only.

* **False.** Every tool on `/api` that takes a namespace refuses `memories` in
  its handler, and the `/api` enums of `search`, `list` and `get` drop
  `memories` even when the dynamic cache lists it. `get` keeps 0016's
  restricted variant (no `all` selector). `list` also refuses its
  memories-only pseudo-namespace `categories`. `update_in_recall` refuses a key
  whose stored record is in the memories domain, whatever namespace it names,
  and `ingest_files` refuses an empty namespace (which means memories).
* **True.** `/api` treats memories exactly as stdio does: `get` is registered
  in its full variant (enum plus `memories` and `all`, `all` the every-domain
  selector), and the other namespace-taking tools accept memories.

With the switch false, the tools that act on memories or the whole store
without a namespace argument (`recall`, `remember`, `forget`,
`export_records`, `import_records`) also refuse on `/api`, even when
`safeTools` lists them (A24).

*(Amended 2026-12-26, ruling R1, A39.)* `prune_records` is never served on
`/api`, whatever `safeTools` and the switch say; stdio and `/api/internal`
serve it.

stdio and `/api/internal` ignore the switch and stay full, as 0016 S32 decided.
0016's S16 restriction becomes the switch's `false` state; its S33 is closed.

### State table

| ID | Input or state | Resolution | Verification |
|---|---|---|---|
| A1 | HTTP `POST /api` (initialize, then calls) | **Decided (owner ruling 1 and 2).** Served by the `safeTools` server built per session by `RegisterSafeTools` | `TestAPIMux/api_serves_safe_tools` |
| A2 | HTTP `POST /api/internal` | **Decided (owner ruling 2).** Served by the `safeToolsInternal` server built by `RegisterSafeToolsInternal` | `TestAPIMux/internal_serves_internal_tools` |
| A3 | A request to `/mcp` or `/mcp/internal` after the upgrade | **Decided (owner ruling 1; this record's reading for the internal door):** not served, no alias, no redirect. **Response decided (owner, 2026-12-25: "410 Gone with a hint (Recommended)").** Both old paths return `410 Gone` with the body `recall moved to /api and /api/internal; update MCP_REC_URL`, behind the localhost guard; no tool is served. One `Warn` per old path per process | `TestAPIMux/old_paths_gone` (status and body on both paths; one log line per path after two hits each) |
| A4 | Any other path: `/`, `/api/`, `/api/internal/`, `/apix`, `/api/other` | Decided: Go `ServeMux` default 404 (`404 page not found`). Patterns are exact (no trailing slash), as today | `TestAPIMux/unregistered_paths_404` |
| A5 | A non-loopback peer on `/api` or `/api/internal` | Decided: `localhostMiddleware` wraps both routes and returns 403, as today; it runs before the audit layer | `TestAPIMux/non_loopback_403` (both paths) |
| A6 | Audit middleware and the dashboard client list | Decided: `/api` audit feeds `httpClients` (dashboard), `/api/internal` audit has no registry, as today | `TestAPIMux/audit_registry` (initialize on `/api` registers the client; on `/api/internal` it does not) |
| A7 | Bind address and port | Decided: unchanged, `127.0.0.1`, `MCP_ENDPOINT_API_PORT` else 47669 | existing `TestStartStreamableHTTPAPI` |
| A8 | CLI base URL (`export`, `import`, `prune`) | Decided: `ResolveRecallURL` default is `http://localhost:<port>/api`; the CLI appends `/internal`; `MCP_REC_URL` stays a base URL that the CLI appends `/internal` to | `TestResolveRecallURL` (default ends `/api`; override kept verbatim) |
| A9 | CLI run with a stale `MCP_REC_URL` whose path is `/mcp` | **Decided (owner, 2026-12-25: "Print a hint (Recommended)").** When the connection fails and the `MCP_REC_URL` path is `/mcp`, the CLI error adds one line: `MCP_REC_URL ends in /mcp; recall now serves /api`. The URL is not rewritten | `TestCLIStaleRecallURLHint` (`/mcp` gets the line; `/api` and an unset value do not) |
| A10 | Any of the fifteen `registerAll` tools named in `safeTools` | Decided (fact): registered on `/api`; none is reserved for stdio; no registration change is needed. *(Amended 2026-12-26, owner ruling R1, row A39.)* Except `prune_records`, which `/api` never registers: fourteen of the fifteen are served when named | `TestSafeToolsServesEveryTool` (all fifteen named; `tools/list` on `/api` returns each of the fourteen, and not `prune_records`, R1) |
| A11 | `get_internal_logs` and the `safeTools` list | **Decided (owner, 2026-12-25: "Always on").** `get_internal_logs` stays registered on every endpoint outside the lists, as today; `safeTools` controls the fifteen `registerAll` tools only. The docs state the exception | `TestDiagnosticToolAlwaysServed` (on `/api` with the default list, with an empty list, and on `/api/internal`) |
| A12 | A name in `safeTools` or `safeToolsInternal` that matches no tool | **Decided (owner, 2026-12-25: "Warn once per name (Recommended)").** `RegisterSafeTools` and `RegisterSafeToolsInternal` log one `Warn` per distinct unknown name per process (`unknown tool in safeTools` or `safeToolsInternal`, with the name); the name is otherwise ignored. A reload edit is caught on the next session. `get_internal_logs` counts as known | `TestUnknownSafeToolWarnsOnce` (two sessions, one log line; a second unknown name adds one more; known names log nothing) |
| A13 | `safetools: []` | Decided (code): `/api` initializes and serves none of the fifteen tools; `get_internal_logs` is still served (A11); the existing registration log line reports count 0 | `TestSafeToolsEmptyList` |
| A14 | `safetools` key absent | Decided (code): viper default, `save_to_recall`, `search`, `get`, `list` ([`config.go:134–139`](../../internal/config/config.go#L134)) | `TestSafeToolsDefault` |
| A15 | The `safetools_internal` YAML key, which the struct does not read | **Decided (owner, 2026-12-25: "Rename the template key").** The template and the docs spell the key `safeToolsInternal`; no alias, no dual-spelling read. Consequence: a `recall.yaml` that still says `safetools_internal` keeps the default internal list, with no log; the CHANGELOG entry (A33) tells users to rename the key | `TestSafeToolsInternalYAMLKey` (`safeToolsInternal` in a config file is honoured; `safetools_internal` is not, and the default list is returned) |
| A16 | `apiallowmemories` absent, or `false` | **Decided (owner ruling 3).** Default `false`; key `apiallowmemories`, tag `apiAllowMemories`, accessor `APIAllowMemories()` | `TestAPIAllowMemoriesDefault` |
| A17 | Switch false: `get` with `namespace=memories` (key, keys, query), and `namespace=all` | Decided: 0016 S16 behaviour, carried: refused on every path; `all` is an ordinary name, never the selector; the `/api` enum omits `memories` even when the dynamic cache lists it | `TestAPIMemoriesOff/get_key`, `/get_keys`, `/get_query`, `/get_all_not_selector`, `/get_enum_dynamic_cache` |
| A18 | Switch false: `search` with `namespace=memories` | Decided: refused in the handler before any scan; enum omits `memories` | `TestAPIMemoriesOff/search`, `/search_enum_dynamic_cache` |
| A19 | Switch false: `list` with `namespace=memories` (both output formats) or `namespace=categories` | Decided: refused in the handler; enum omits `memories` | `TestAPIMemoriesOff/list_keys`, `/list_aggregations`, `/list_categories` |
| A20 | Switch false: `update_in_recall` with `namespace=memories`, or with any namespace and a key whose record is in the memories domain | Decided: refused before the store write. The handler reads the record's domain first, because the store ignores the namespace. A missing key keeps today's store error | `TestAPIMemoriesOff/update_named`, `/update_cross_namespace_key` (record unchanged after the call) |
| A21 | Switch false: `ingest_files` with `namespace` empty or `memories` | Decided: refused before `ProcessPath` | `TestAPIMemoriesOff/ingest_default`, `/ingest_named` |
| A22 | `save_to_recall` with `namespace=memories`, either switch value | Decided (fact): already refused on every endpoint ([`server.go:439–445`](../../internal/server/server.go#L439)); the switch does not change it | `TestAPIMemoriesSwitch/save_to_recall_refused` (both values) |
| A23 | `delete` with `namespace=memories`, either switch value | Decided (fact): already refused on every endpoint ([`handlers_consolidated.go:253–254`](../../internal/server/handlers_consolidated.go#L253)); unchanged | `TestAPIMemoriesSwitch/delete_refused` (both values) |
| A24 | Tools with no namespace argument that read or write memories or the whole store (`recall`, `remember`, `forget`, `export_records`, `import_records`) named in `safeTools` | **Decided (owner, 2026-12-25: "The memories switch governs them (Recommended)").** With the switch false, each refuses on `/api` with `errRestrictedMemories`, even when listed; naming one in `safeTools` while the switch is false logs one `Warn` per name per process. With it true they behave as on stdio. stdio and `/api/internal` are unaffected | `TestAPIMemoriesOff/memories_only_tools` (one subtest per tool, store unchanged), `TestAPIMemoriesOn/memories_only_tools` |
| A25 | Switch true | Decided: `/api` matches stdio for memories. `get` is registered in the full variant (enum plus `memories` and `all`; `all` fans out over every domain including memories). `search`, `list`, `update_in_recall`, `ingest_files` accept memories | `TestAPIMemoriesOn/get_full_enum`, `/get_key`, `/get_all_selector`, `/search`, `/list`, `/update`, `/ingest` |
| A26 | `/api/internal` and stdio | Decided (ruling 2; 0016 S32): the switch does not apply; both stay full | `TestAPIMemoriesSwitchIgnoredOffAPI` (switch false; internal and stdio `get` read memories) |
| A27 | 0016's S16, S32 and S33 | Decided: S16's restriction becomes the switch's `false` state; S32 holds (restriction follows the registration call), with the public call now reading the switch; S33 is closed by A18 and A19. 0016 gets a dated note naming this record; its rows are not rewritten. *(Amended 2026-12-26, owner ruling D1: "Delete the test".)* Its `dynamic_memories` subtest asserted that the public enum lists `memories` once the dynamic cache does, which A17 reverses; it is deleted as superseded by A17's `get_enum_dynamic_cache` and the handler refusals of A17 and A29 | `TestSafeGetRejectsMemories` kept green under switch false, ~~whole~~ less its deleted `dynamic_memories` subtest (D1); record review |
| A28 | `safeTools` edited while serving | Decided (code): viper's watcher refreshes the state ([`config.go:181–197`](../../internal/config/config.go#L181)); `RegisterSafeTools` runs per new HTTP session, so the next session gets the new list and open sessions keep theirs. No `ReloadTools` call is involved | `TestSafeToolsReadPerSession` |
| A29 | `apiallowmemories` edited while serving | Decided: the handler guard reads the live value on every call, so turning it off applies to the next call in open sessions too. `get`'s variant and the enums are chosen when the session is built, so turning it on applies from the next session. *(Note 2026-12-26, owner ruling D2: "Guard reads the live switch (Recommended)".)* This holds only because `/api` always registers its public scope, with the guard in place, whatever the switch says at session build; the build-time value picks `get`'s variant and the enums only (A25). The decision is unchanged; the paired plan's Steps 3 to 5 are restated to match | `TestAPIMemoriesSwitchReload/off_applies_next_call`, `/on_applies_next_session` |
| A30 | A config reload during an in-flight call | Out of scope: 0016 S36 holds; an in-flight call keeps the handler and value it started with | none |
| A31 | Logs | Decided: the `starting Streamable HTTP API` line gains `paths` (`/api`, `/api/internal`); the two registration lines name `/api` and `/api/internal` instead of "secondary" and "local"; the refusal error reads `namespace "memories" is not available on /api (apiallowmemories is false); use stdio or /api/internal`; refusals are not logged separately | `TestAPIMemoriesOff/*` assert the error text; `TestAPIMux/startup_log_names_paths` |
| A32 | Docs | Decided: every live `/mcp` mention moves to `/api`: [`README.md`](../../README.md) (endpoint table), [`client-integration.md`](../guides/client-integration.md) (Streamable HTTP, CLI connectivity, `MCP_REC_URL`), [`configuration.md`](../guides/configuration.md) (`safetools`, `safetools_internal`, new `apiallowmemories` row, `MCP_REC_URL`), [`getting-started.md`](../guides/getting-started.md), [`mcp-tools.md`](../guides/mcp-tools.md) (endpoint columns, memories row, `get` sections), [`operations-and-security.md`](../guides/operations-and-security.md), [`cli-reference.md`](../guides/cli-reference.md), [`repository-assessment.md`](../guides/repository-assessment.md). Code comments and the `UniversalGetInput.Namespace` schema text follow. Records other than 0016's note are history and are not edited | PLAN docs gate: no live `/mcp` path outside `docs/decisions/`; `make markdownlint` |
| A33 | CHANGELOG and the release note | **Decided (owner, 2026-12-25: "New CHANGELOG.md + release body (Recommended)").** A new `CHANGELOG.md` with an "Unreleased, breaking" entry: the cut-over, the exact `MCP_REC_URL` change, the `410` on the old paths, `apiallowmemories` and its default, and a line telling users to rename `safetools_internal` to `safeToolsInternal` (A15). The owner pastes the same text into the GitHub release body at tag time | docs gate: the entry names `/api`, `MCP_REC_URL`, `apiallowmemories` and `safeToolsInternal` |
| A34 | Configure template | Decided: `FullConfigTemplate` gains `apiallowmemories: false` with a comment, and its `safetools` comments name `/api` and `/api/internal`. Existing `recall.yaml` files are not rewritten; a missing key reads as `false` | `TestConfigTemplateAPIAllowMemories` (template parses; key present and false) |
| A35 | Downstream clients | Decided: magictools' commented template lines move in its own pair (magictools `0061-MADR-point-recall-templates-at-api.md`); each host's live `MCP_REC_URL` is an operator step (PLAN, Rollout); `mcplib` needs no change (it takes the URL verbatim) | magictools pair; operator checklist |
| A36 | Dashboard network view | Decided: unchanged; it reports the port and HTTP clients, not a path ([`serve.go:418–428`](../../cmd/mcp-server-recall/serve.go#L418)) | existing `TestNetworkInfoFunc` |
| A37 | Writes that cross domains by key on `/api` (`save_to_recall` reusing a key held by a memory; per-domain key checks in `delete`) | Out of scope: write-side, pre-existing, not changed by the rename or the switch; follow-up | none |
| A38 | Rolling back the binary | Decided: the earlier binary serves `/mcp` again and ignores `apiallowmemories`; the operator restores `MCP_REC_URL` | PLAN, Rollback |
| A39 | `prune_records` on `/api`, either switch value, listed in `safeTools` or not | **Decided (owner, 2026-12-26, ruling R1: "Never on /api").** `prune_records` is served only on stdio and `/api/internal`; `RegisterSafeTools` never registers it, whatever `safeTools` says. Naming it in `safeTools` logs one `Warn` per process, in A12's shape (`warnOnce` with `tool` and `endpoint`, [`registration.go:228`](../../internal/server/registration.go#L228), line 222 before this row): message `tool in safeTools is never served on /api`, `tool=prune_records endpoint=/api`; the name is not reported as unknown (A12). `/api/internal` keeps it under `safeToolsInternal` | `TestPruneRecordsNeverOnAPI` (listed: absent from `/api`'s `tools/list` with the switch false and true; present on `/api/internal`; one log line after two sessions; no `unknown tool` line; not listed: no line) |
| A40 | Switch false: `update_in_recall` on `/api` whose `new_key` names an existing memories record | **Decided (owner, 2026-12-26, ruling R2: "Check the target too (Recommended)").** Refused with `errRestrictedMemories` before the store write, whatever namespace and source key the call names. Finding (read from the code, pinned by the test): a rename cannot cross into memories. Badger holds one flat keyspace ([`badger.go:1018`](../../internal/memory/badger.go#L1018)); `UpdateRecord` refuses any `new_key` that exists, in any domain, with `target key %q already exists` ([`badger.go:1038–1046`](../../internal/memory/badger.go#L1038)); and it keeps the source record's domain ([`badger.go:1054`](../../internal/memory/badger.go#L1054)). So no rename overwrites a memory or moves a record into memories. Before this row, the call on `/api` returned the store's collision error naming the key; the guard returns the `/api` refusal instead. Either reply shows that the key exists; the row does not hide existence. With the switch true, or on stdio and `/api/internal`, the store's collision error stands | `TestAPIMemoriesOff/update_rename_onto_memory` (refusal text; both records unchanged; on the full scope the same call gets the store's `already exists` error and changes nothing) |

### Ruled rows (2026-12-25)

The owner ruled every open row on 2026-12-25; the table above records each
outcome. The options as put to the owner are kept below, each marked with
the ruling. No row is open.

* **A3, the response on `/mcp` and `/mcp/internal`.**
  (a) Recommended: register both old paths to a handler that returns `410 Gone`
  with the body `recall serves /api and /api/internal since <version>; update
  MCP_REC_URL`, behind the localhost guard, and log one `Warn` per old path per
  process. Cost: one small handler and a sync.Once per path; not an alias, no
  tool is served. Test `TestAPIMux/old_paths_gone` (status, body, one log line
  after two hits).
  (b) Nothing registered: the mux default 404. Cost: none in code; a stale
  client sees a bare 404 and the server logs nothing. Test
  `TestAPIMux/old_paths_404`.
  (c) A 404 handler on the old paths that logs every hit at `Warn`. Cost: a log
  line per retry from each stale client (magictools retries every 1 to 30 s).
  Test `TestAPIMux/old_paths_404_logged`. **Ruled (a).**
* **A9, the CLI with a stale `MCP_REC_URL`.**
  (a) Recommended: when the connection fails and `MCP_REC_URL`'s path is
  `/mcp`, the CLI error adds one line: `MCP_REC_URL ends in /mcp; recall now
  serves /api`. Cost: one check in the shared connect path. Test
  `TestCLIStaleRecallURLHint`.
  (b) No hint; the release note carries it. Cost: none; the user sees today's
  "server is not running" message. Test: none new (A8 covers the default).
  (c) The CLI rewrites a trailing `/mcp` to `/api`. Cost: a client-side alias,
  against ruling 1. Test `TestCLIRewritesLegacyPath`. **Ruled (a).**
* **A11, `get_internal_logs`.**
  (a) Recommended: gate it on the endpoint's list like every other tool (stdio
  keeps it; `safeToolsInternal` already lists it; the default `safeTools` does
  not, so the default `/api` stops serving it). Cost: a behaviour change for
  `/api` clients that read logs; one guard around `RegisterDiagnosticTool`.
  Test `TestDiagnosticToolFollowsList` (absent from `/api` by default; present
  when listed; present on internal).
  (b) Gate it, and add it to the default `safeTools`. Cost: the default `/api`
  is unchanged, but owners with an explicit `safetools` list lose it unless
  they add it. Test `TestDiagnosticToolFollowsList` with the new default.
  (c) Keep it always registered and document the exception. Cost: `safeTools`
  is not the whole control. Test `TestDiagnosticToolAlwaysServed`.
  **Ruled (c)** (not the recommendation).
* **A12, unknown names in a tool list.**
  (a) Recommended: log one `Warn` per distinct unknown name per process
  (`unknown tool in safeTools`, with the list and the name), from
  `RegisterSafeTools` and `RegisterSafeToolsInternal`, so a reload edit is
  caught on the next session. Cost: a known-name set beside `registerAll`
  and a `sync.Map` of warned names. Test `TestUnknownSafeToolWarnsOnce`.
  (b) Ignore silently, as today. Cost: a typo leaves a tool unserved with no
  sign. Test `TestUnknownSafeToolIgnored`.
  (c) Refuse to start `serve`. Cost: a typo takes the server down, and a reload
  edit cannot be refused after start. Test `TestUnknownSafeToolFailsServe`.
  **Ruled (a).**
* **A15, the `safetools_internal` key.**
  (a) Recommended: read both spellings: register `safetools_internal` as an
  alias of `safeToolsInternal` in `internal/config`, so the documented and
  templated key works and existing files are not touched. Cost: one alias and a
  rule for both present (the template key wins, logged). Test
  `TestSafeToolsInternalYAMLKey` (template key honoured; camel key honoured;
  both present).
  (b) Change the template and docs to `safetoolsinternal`. Cost: existing
  files keep a dead key until the owner edits them. Test
  `TestSafeToolsInternalYAMLKey` (new key only).
  (c) Leave it; follow-up record. Cost: `/api/internal` is not limited by the
  owner's list, against ruling 2. Test: none. **Ruled (b)** (not the
  recommendation); the consequence is in the A15 row.
* **A24, namespace-less memories and whole-store tools on `/api`.**
  (a) Recommended: the switch governs them. With it false, `recall`,
  `remember` and `forget` refuse on `/api`, and `export_records` and
  `import_records` refuse on `/api` (they move the whole store, memories
  included); naming one in `safeTools` while the switch is false logs one
  `Warn`. Cost: five more guarded handlers. Test
  `TestAPIMemoriesOff/memories_only_tools` (one subtest per tool) and
  `TestAPIMemoriesOn/memories_only_tools`.
  (b) `safeTools` governs them: naming one is the owner's opt-in, and the
  switch covers namespace-taking tools only (0016 S32's reading for `recall`).
  Cost: the switch does not mean "no memories on /api". Test
  `TestSafeToolsRecallReadsMemories`.
  (c) Never serve them on `/api`, whatever the list and the switch; skip with a
  `Warn`. Cost: against "expose all tools". Test
  `TestAPINeverServesMemoriesTools`. **Ruled (a).**
* **A33, CHANGELOG and release note.**
  (a) Recommended: add `CHANGELOG.md` (none exists, 0016 S35) with an
  "Unreleased, breaking" entry naming the cut-over, the exact `MCP_REC_URL`
  change, the switch and its default; the owner pastes the same text into the
  GitHub release body at tag time. Cost: a new file to keep. Test: docs gate
  checks the entry names `/api`, `MCP_REC_URL` and `apiallowmemories`.
  (b) No changelog: a "Breaking change" section in `client-integration.md`
  plus the release body. Cost: the note lives in a guide. Test: the same docs
  gate on the guide.
  (c) The commit message only, as 0016 S35. Cost: users learn of the cut-over
  from a failed connection. Test: none. **Ruled (a).**

### Amendments (2026-12-26)

Phase 1, pass 1 stopped on two conflicts between this record and its plan,
found before any code was written. The owner ruled both on 2026-12-26:

* **D1, "Delete the test".** 0016's `TestSafeGetRejectsMemories/dynamic_memories`
  required the `/api` `get` enum to list `memories` once the dynamic cache
  did; A17 drops `memories` from that enum while the switch is false. The
  subtest is deleted as superseded by A17's own tests. A27's outcome and
  verification are amended in the table.
* **D2, "Guard reads the live switch (Recommended)".** The plan as written
  registered the full scope on `/api` when the switch was true at session
  build, so turning the switch off would never reach an open session, against
  A29. `/api` now always registers its public scope, whose guard reads the
  live switch on every call; the build-time value picks only `get`'s variant
  and the enums. No decided row changes; A29 carries a note.

The code review of phase 1, pass 1 returned FIX REQUIRED with one Critical
finding and one open question. The owner ruled both on 2026-12-26:

* **R1, "Never on /api".** With the switch false, `/api`'s `prune_records`
  could still vacuum memories (`namespace` `memories` or `all`): it had no
  handler guard, and no row covered it, so the claim that `/api` refuses
  memories while the switch is false did not hold for it. `prune_records` is
  now served only on stdio and `/api/internal`; naming it in `safeTools` logs
  one warning. Row A39 is added; A10's outcome is amended (fourteen of the
  fifteen are served on `/api` when named).
* **R2, "Check the target too (Recommended)".** `update_in_recall` on `/api`
  checked only the source record's domain. The rename target is now checked
  too; row A40 records the ruling and the finding that a rename cannot cross
  into memories in the store as it is.

### Confirmation

Compliance is the tests named in the decided rows, each seen to fail on its
plant in the paired plan, the docs gate in the plan finding no live `/mcp`
path, and the operator checklist completed per host. The paired plan is
[0018-PLAN-serve-http-endpoints-on-api.md](0018-PLAN-serve-http-endpoints-on-api.md).

## Consequences

* Good, because the paths say what they are, and the public door is limited
  by `safeTools` plus one memories switch.
* Good, because `search`, `list`, `update_in_recall` and `ingest_files` stop
  serving memories on the public door by default (S33 closed).
* Bad, because every client that names `/mcp` breaks at upgrade: each fleet
  server's `MCP_REC_URL`, any shell that exports it for the CLI, and any MCP
  client configured by hand. There is no grace period (ruling 1).
* Bad, because `update_in_recall` on `/api` gains a store read before each
  write while the switch is false.
* Neutral, because `/api` and the full endpoints publish different enums
  while the switch is false, as 0016 already noted for `get`.
* Bad, because `get_internal_logs` stays outside `safeTools` (A11), so the
  list is not the whole control of `/api`.
* Bad, because `prune_records` cannot be served on `/api` even by an owner
  who lists it (A39); a client that needs it uses `/api/internal`.
* Bad, because a `recall.yaml` that spells the key `safetools_internal`
  silently keeps the default internal list until its owner renames the key
  (A15); only the CHANGELOG says so.
* Neutral, because the switch is read per call for refusals and per session
  for schemas, so turning it on needs a new session (A29).

## Pros and Cons of the Options

### Rename both routes with no alias, and gate memories on `/api` behind `apiallowmemories`

* Good, because it is the owner's ruling, and one release ends the old names.
* Good, because the memories rule sits in handlers, where a stale enum cannot
  bypass it.
* Bad, because the cut-over needs a coordinated manual edit on every host.

### Rename both routes and keep `/mcp` and `/mcp/internal` as aliases for a release

* Good, because nothing breaks at upgrade.
* Bad, because the owner ruled "Cut over at once"; an alias also needs a
  removal release and a second note.

### Keep the `/mcp` paths and add only the memories switch

* Good, because no client changes.
* Bad, because the owner called `/mcp` confusing and asked for `/api`.

## More Information

Read at `9d47aa6` on 2026-12-25. No live server, binary or configuration file
was used; the viper key behaviour in A15 is read from the code and pinned by
that row's test. Accepted 2026-12-25: rulings 1 to 3, then A3, A9, A11, A12, A15, A24 and A33
ruled the same day, quoted in the table. `mcplib` v1.4.1 was read from the module cache. Related:
[0016-MADR-get-queries-all-namespaces.md](0016-MADR-get-queries-all-namespaces.md)
(S16, S32, S33, S36),
[0014-MADR-explicit-empty-required-in-derived-tool-schemas.md](0014-MADR-explicit-empty-required-in-derived-tool-schemas.md)
(schema `required`, unchanged here).
