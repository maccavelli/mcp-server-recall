---
status: "accepted"
date: 2026-12-25
decision-makers: owner
---

# Let get query every namespace, including memories

## Context and Problem Statement

`get` is the precision reader: one key, a batch of keys, or an attribute
query. Callers cannot use it to read every namespace, and memories is the
namespace the tool is built to skip.

Three independent gates produce that result.

1. **The published enum omits memories.** `add` passes
   [`AuthorizedNamespaces()`](../../internal/config/config.go#L217) into schema
   derivation ([`registration.go:48–51`](../../internal/server/registration.go#L48)).
   The default list is the structured domains and does not include `memories`
   ([`config.go:120–131`](../../internal/config/config.go#L120)). `mcplib`
   v1.4.1 `schema.Derive` writes that list onto any top-level `namespace`
   property (`schema/schema.go:57–64`).
   [`TestRegisteredToolSchemas/preserve_constraints`](../../internal/server/registration_schema_test.go#L168)
   pins `get`'s enum to that list exactly, through the helper
   `checkPreserveConstraints` (assertion at
   [`registration_schema_test.go:233–245`](../../internal/server/registration_schema_test.go#L233)).
   The struct tag on
   [`UniversalGetInput.Namespace`](../../internal/server/handlers_consolidated.go#L72)
   names `memories`, but the injected enum replaces that prose ~~for clients
   that validate the published schema~~ *(struck 2026-12-25: the enum is
   enforced by the server, not by the client. `mcplib.HardenedAddTool`
   registers through `mcp.AddTool` (`hardened.go:101`), and go-sdk v1.6.1
   validates every call's arguments against the resolved input schema before
   the handler runs (`mcp/server.go:320–327`, `applySchema`). An argument
   outside the enum returns an `IsError` result whose text starts
   `validating "arguments"`, for every client.)*
   [0014-MADR-explicit-empty-required-in-derived-tool-schemas.md](0014-MADR-explicit-empty-required-in-derived-tool-schemas.md)
   records the same SDK behavior. ~~This record does not re-run that probe.~~
   *(struck 2026-12-25: the SDK source above was read for this record.)*
2. **Batch and attribute gets reject memories in the handler.** Exact-key
   `namespace=memories` already calls `handleRecall`
   ([`handlers_consolidated.go:207–208`](../../internal/server/handlers_consolidated.go#L207)),
   but only a direct handler call reaches it: the enum stops the MCP call
   first. `executeBatchGet` returns an error for an empty namespace or `memories`
   ([`handlers_consolidated.go:275–277`](../../internal/server/handlers_consolidated.go#L275)).
   `executeAttributeGet` does the same
   ([`handlers_consolidated.go:322–323`](../../internal/server/handlers_consolidated.go#L322)).
   The `query` tag says the filters are not applicable to memories
   ([`handlers_consolidated.go:76`](../../internal/server/handlers_consolidated.go#L76)).
   The store does not share that ban: `GetByAttributes` requires a non-empty
   domain and scans that domain's time index
   ([`badger.go:3723–3730`](../../internal/memory/badger.go#L3723)), and
   [`TestGetByAttributesAndTTLHorizon`](../../internal/memory/memory_extra_test.go#L142)
   already queries `DomainMemories` (line 171).
3. **There is no cross-namespace selector.** `namespaceToDomain("all")` is
   empty unless `all` is an authorized name
   ([`handlers_consolidated.go:246–272`](../../internal/server/handlers_consolidated.go#L246)),
   so `get` with `namespace=all` fails: on the wire the enum rejects it, and a
   direct handler call returns an invalid-namespace error. Keys are global Badger keys
   ([`badger.go:1291–1320`](../../internal/memory/badger.go#L1291),
   [`GetBatch`](../../internal/memory/badger.go#L2651)), then the handler
   drops records whose `Domain` is not the requested one
   ([`handlers_consolidated.go:300–306`](../../internal/server/handlers_consolidated.go#L300)).
   A caller who does not know the domain cannot ask once and be told.

[`AllDomains`](../../internal/memory/record.go#L39) lists eleven storage
domains and starts with `memories`. Authorized namespaces add the dynamic
names in `.recall-dynamic-namespaces.json` on top of the configured list
([`config.go:217–236`](../../internal/config/config.go#L217)); the store
writes that file from its per-domain counters
([`badger.go:399–426`](../../internal/memory/badger.go#L399)). The guide's
matrix sends memories reads to `recall`, not `get`
([`mcp-tools.md`](../guides/mcp-tools.md), "Storage namespaces").

The tool sets differ by endpoint. stdio registers every tool
([`registration.go:105–109`](../../internal/server/registration.go#L105)).
`/mcp` builds a server per HTTP session from `safeTools`, default
`save_to_recall`, `search`, `get`, `list`
([`config.go:133–139`](../../internal/config/config.go#L133);
[`serve.go:238–245`](../../cmd/mcp-server-recall/serve.go#L238)).
`/mcp/internal` uses `safeToolsInternal`, which already holds both `recall` and
`get` ([`config.go:141–156`](../../internal/config/config.go#L141);
[`serve.go:247–258`](../../cmd/mcp-server-recall/serve.go#L247)). Both HTTP
registrations call the same `registerAll` with a non-nil tool map
([`registration.go:124–144`](../../internal/server/registration.go#L124)), so
today nothing tells the `get` handler which endpoint it serves. Letting `get`
return memories everywhere would make `/mcp`, where `recall` is deliberately
absent, a memories reader. The owner ruled on that (S16).

Nothing reserves the name `all`. Writes accept any domain that passes the NUL
check ([`indexkey.go:55–74`](../../internal/memory/indexkey.go#L55)), called
from `Save` ([`badger.go:850–858`](../../internal/memory/badger.go#L850)) and
`SaveBatch` ([`badger.go:2480–2491`](../../internal/memory/badger.go#L2480)).
`ingest_files` passes its `namespace` argument to the store unchecked
([`handlers_ext.go:25–30`](../../internal/server/handlers_ext.go#L25)), and
`import_records` keeps each line's `domain`
([`badger.go:3269–3312`](../../internal/memory/badger.go#L3269)). A domain named
`all` could therefore be written today. ~~It can therefore already exist in a
store.~~ *(2026-12-25, S27: the owner states that no install has one;
"Greenfield. There is no all namespace".)* `prune_records` treats `all` as
a selector already ([`server.go:218`](../../internal/server/server.go#L218)).

## Decision Drivers

* One `get` call must be able to address every stored namespace, and that
  set must include memories.
* Exact-key behavior for a named namespace must stay as it is, including
  the memories path through `handleRecall`.
* `memories` stays out of `AuthorizedNamespaces()`. Putting it there would
  change the enum of every tool that has a `namespace` field.
* An unbounded scan of every domain is not the default for `namespace=all`.
* No new dependency, index, or write path.
* *(added 2026-12-25, S16)* The default `/mcp` endpoint does not become a
  memories reader.

## Considered Options

* Accept `all` and `memories` on `get` only, and fan attribute queries for `all` across every stored domain.
* Lift the memories ban and leave cross-namespace lookup unsupported.
* Add `memories` and `all` to `AuthorizedNamespaces()`.
* Leave `get` as it is and keep memories reads on `recall`.

## Decision Outcome

Chosen option: "Accept `all` and `memories` on `get` only, and fan attribute queries for `all` across every stored domain", because that is the request, the store already scans memories, and the other tools' namespace enums stay on the authorized list.

`namespace=all` is a selector, not a stored domain. The fan-out set is
`AllDomains` in that order, then any `AuthorizedNamespaces()` name not
already present. ~~It does not include `all`,~~ *(struck 2026-12-25: a name
`all` in the authorized list is not dropped. After S21 such a domain holds
only records written before the reservation (S27), the fan-out should read
them like any stored domain, and scanning an empty prefix costs one seek.
See S28.)* It does not include list pseudo-namespaces such as `categories`.

A single key or a batch under `all` uses the existing key lookup and does
not filter by domain. An attribute query under `all` calls
`GetByAttributes` once per fan-out domain, in order, on the calling
goroutine, checks the context before each domain, and merges by key. A
store error or a cancelled context fails the call; a partial map is not
returned as success. An attribute query with no filter (S8) is rejected
when the namespace is `all`. The same empty query on one named domain,
including memories, keeps today's whole-domain scan.

~~The `get` schema enum is the authorized list, then `memories` if absent,
then `all`. Other tools keep the authorized list alone.~~ *(amended
2026-12-25, S16 ruling)* On stdio and `/mcp/internal`, the `get` schema enum
is the authorized list, then `memories` if absent, then `all` if absent. On
`/mcp`, `get` keeps today's enum (the authorized list) and its handler runs
in a restricted mode: it rejects `memories` on every path and never treats
`all` as the selector. Other tools keep the authorized list alone.

~~`recall`, `search`, `list`, `delete`, and `save_to_recall` are
unchanged.~~ *(amended 2026-12-25, S21 ruling)* `recall`, `search`, `list`,
and `delete` are unchanged. Every write path that accepts a namespace
refuses the name `all`: the store's `Save`, `SaveBatch`, and `ProcessPath`
(covering `save_to_recall`, `remember`, `ingest_files`, `import_records`, and
the CLI `import`), and the `update_in_recall` handler, whose store call
ignores its namespace argument
([`badger.go:1004`](../../internal/memory/badger.go#L1004)).

### State table

| ID | Input or state | Resolution | Verification |
|---|---|---|---|
| S1 | `get` schema derivation on stdio and `/mcp/internal` | Decided: enum is `AuthorizedNamespaces()` in order, then `memories` if absent, then `all` if absent. Other tools' enums stay the authorized list | `TestGetNamespaceEnumPerEndpoint` (`stdio` and `internal` subtests) |
| S2 | `namespace=memories` and a key, full endpoints | Decided: existing `handleRecall` path. A memories record returns its data; a key in another domain is an `IsError` result naming that domain ("belongs to the … domain"); a missing key is an `IsError` result ("memory not found") | ~~existing `TestHandleUniversal_Get` memories case, left green~~ *(2026-12-25: that case asserts only a non-nil result)* `TestGetMemoriesByKey`, asserting all three outcomes |
| S3 | `namespace=memories` and `keys`, full endpoints | Decided: batch result; only `memories` records count as found; other domains are missing; the namespace itself is not an error | `TestGetBatchMemories` |
| S4 | `namespace=memories` and a query, including an empty filter set, full endpoints | Decided: scan `DomainMemories`; empty filters return every memory, as other single domains do today | `TestGetAttributesMemories` |
| S5 | `namespace=all` and a key, full endpoints | Decided: return the stored record for any domain, including memories. Payload `data` is `{key, domain, record}`. A missing key is an `IsError` result (S19) | `TestGetAllByKey` |
| S6 | `namespace=all` and `keys`, full endpoints | Decided: `GetBatch` with no domain filter; every found record is returned; misses are listed under `missing`. Duplicate keys collapse to one entry; an empty key is a store error, as today | `TestGetAllByKeys` |
| S7 | `namespace=all` and a query with at least one filter, full endpoints | Decided: sequential fan-out over the set above, memories included, dynamic authorized names included, merge by key; a scan error fails the call; no truncation (S20) | `TestGetAllByAttributes`, asserting matches from three domains including memories |
| S8 | `namespace=all` and a query with no filter | Decided: reject before any scan with a Go error. No filter means `tags` empty or absent, `session_id` absent or `""`, and `symbolname`, `source_path`, `category` all `""`. `tag_match_mode` alone does not count. `tags: [""]` is a filter (length one) | `TestGetAllRejectsEmptyQuery` (`{}`, `tag_match_mode` only, `tags: []`, `session_id: ""`) |
| S9 | `namespace=all` with no key, keys, or query | Decided: existing "key, keys array, or query strictly required" error. The session no-selector exception does not apply | `TestGetAllRequiresSelector` |
| S10 | Both `key` and `keys` set, any namespace including `all` and `memories` | Decided: existing mutual-exclusion error, checked first | `TestGetRejectsKeyAndKeys` |
| S11 | Unknown namespace | Decided: on the wire the SDK enum check returns an `IsError` result before the handler; a direct handler call returns the existing invalid-namespace error on the path taken (single, batch, or attribute) | `TestGetRejectsUnknownNamespace` (`wire` and `handler` subtests) |
| S12 | Batch larger than `maxBatchSize`, including `all` and `memories` | Decided: existing `GetBatch` limit error ([`badger.go:2655–2657`](../../internal/memory/badger.go#L2655)) as an `IsError` result | `TestGetBatchOverLimitIncludesAll` |
| S13 | Context cancelled during an `all` attribute fan-out | Decided: the fan-out checks `ctx.Err()` before each domain, because `forEachIndexedRecord` checks only per index entry ([`indexkey.go:215–219`](../../internal/memory/indexkey.go#L215)) and an empty domain never looks. The cancellation is an `IsError` result (S19); no partial map | `TestGetAllAttributeCancel`: `between_domains` (match only in memories, cancel after the first domain, later domains empty) and `handler_precancelled` (empty store). Both return success, and fail, if the per-domain check is removed |
| S14 | Dynamic authorized namespace absent from `AllDomains` | Decided: included in the `all` fan-out and readable by attribute query | `TestGetAllIncludesDynamicNamespace` |
| S15 | List pseudo-namespaces, top-level `session_id` without a query, `search`, `list`, `delete`, `recall` | Out of scope: not domains, or not this tool. Top-level `session_id` remains ignored by attribute get, as it is today. *(2026-12-25: `save_to_recall` moved to S21)* | no new test; existing delete and search tests stay green |
| S16 | `get` on the default `/mcp` endpoint | **Decided (owner, 2026-12-25: "Default endpoint keeps the old enum (Recommended)").** `RegisterSafeTools` registers `get` with today's enum (the authorized list) and a restricted handler. The restricted handler rejects `memories` on the key, batch, and attribute paths with a Go error, closing the handler-level exact-key path to `handleRecall` there, and treats `all` as an ordinary name (today's lookup), never as the selector. stdio and `/mcp/internal` are the full endpoints (S32) | `TestSafeGetRejectsMemories` (`enum`, `wire_memories`, `handler_key`, `handler_keys`, `handler_query`, `handler_all_not_selector`) |
| S17 | Named-namespace exact key, including a key that exists in another domain | Decided: keep the current handler and domain check. `all` is the only mode that skips the domain filter. The wrong-domain result is an `IsError` naming the record's domain and does not carry its content | existing get tests; S5 covers the skip. `TestGetNamedNamespaceWrongDomain`: a memories key under `standards`, `projects`, and `sessions`, asserting each handler's text and that the content is absent |
| S18 | `get` with `namespace` omitted or empty | **Decided (owner, 2026-12-25: "Keep it required (Recommended)").** `namespace` stays required; 0014's pinned `required: ["namespace"]` is unchanged. Omitted fails the SDK's required check; `""` fails the enum on the wire and the handler's invalid-namespace check | `TestGetRequiresNamespace` (`schema_required`, `wire_omitted`, `wire_empty`, `handler_empty`) |
| S19 | Result shape when nothing matches, and for validation, store, scan, or cancel errors | **Decided (owner, 2026-12-25: "Keep today's split (Recommended)").** Bad input (S8–S11, S16 rejections) fails the call: a Go error from the handler. A single-key miss, a store error, or a cancel is an `IsError` result. A batch miss is listed under `missing`. An attribute miss returns `found: 0`. On the wire the SDK turns a handler's Go error into an `IsError` result too (go-sdk v1.6.1 `mcp/server.go:345–353`); the split is visible at the handler | `TestGetAllMissShapes` (handler level, one subtest per shape) |
| S20 | Result size, limits, and paging for an `all` attribute query | **Decided (owner, 2026-12-25: "No limit, as today (Recommended)").** No limit, paging, or truncation, as single-namespace `get` today. The larger reach is recorded under Consequences | S7 asserts every match from three domains, untruncated |
| S21 | A write that names the namespace `all` | **Decided (owner, 2026-12-25: "Reserve the name at write time").** The store refuses domain `all` with `memory.ErrReservedNamespace` in `Save` (after the empty-to-memories default), in `SaveBatch`'s validate-all-first loop, and at the top of `ProcessPath` before any file is read. `handleUpdateInRecall` refuses `namespace=all` before calling the store. `remember` and `forget` are memories-only and unaffected. Existing data is S27 | `TestSaveRejectsReservedNamespace` (`save`, `save_batch`, `process_path_file`, `process_path_dir`); `TestWriteToolsRejectAllNamespace` (`save_to_recall`, `ingest_files`, `import_records`, `update_in_recall`) |
| S22 | One key in several namespaces, and result order | Decided (fact): keys are global Badger keys, so one key is one record in one domain. `all` results are a map keyed by record key; every entry carries `domain` (`Record.Domain`, never empty after `migrateRecord`). No order is promised beyond the JSON object | `TestGetAllResultCarriesDomain` |
| S23 | Deleted, orphaned, corrupted, or aged-but-unpruned records under `all` | Decided (implied by the store): a deleted key is missing or not found; orphaned or undecodable index targets are skipped by the scan ([`indexkey.go:225–228`](../../internal/memory/indexkey.go#L225)); a corrupted batch entry is reported missing ([`badger.go:2683–2694`](../../internal/memory/badger.go#L2683)); a corrupted single key is a store error. Records past a prune age but not yet pruned are returned, since `Record` has no expiry field | `TestGetAllSkipsDeletedRecords` |
| S24 | Writes concurrent with an `all` attribute fan-out | Decided (implied): each domain is read in its own `db.View` snapshot; there is no cross-domain snapshot. Merge by key means no record appears twice; a record written during the fan-out may or may not appear. The fan-out set is read once per call | recorded; no deterministic test without a scan hook |
| S25 | `all` attribute query on a large store | Out of scope: no index and no benchmark. Cost is a scan of every domain's time index with one record load per entry, sequential, bounded only by the context; recorded under Consequences | none |
| S26 | `get` schema after `ReloadTools`, and 0014's explicit `required` | Decided: `required` stays `["namespace"]` (S18). `ReloadTools` re-runs `registerTools`, so stdio's `get` keeps `memories` and `all`; `/mcp` and `/mcp/internal` re-derive per HTTP session, each with its own variant. Reload triggers are unchanged: a namespace event ([`serve.go:198`](../../cmd/mcp-server-recall/serve.go#L198)), not a YAML edit | amended `TestRegisteredToolSchemas` `preserve_constraints` and `reload` subtests |
| S27 | Existing stored records whose domain is `all` (written before S21) | **Out of scope (owner, 2026-12-25: "Greenfield. There is no all namespace").** No existing install has a domain named `all`, so there is no start-up count, warning, or migration. S21's write-time reservation keeps it that way from now on | none |
| S28 | `all` listed in `authorizednamespaces` YAML or in the dynamic cache | Decided: `AuthorizedNamespaces()` is not filtered (driver). On full endpoints `get`'s enum lists `all` once and `all` is the selector, and the fan-out scans a listed `all` domain like any other. Other tools may advertise it, and any write naming it is refused (S21). `delete` with `namespace=all` keeps today's `handleDeleteSessions` path, unchanged (no `all` data exists, S27) | `TestConfiguredAllNamespace` (`enum_once`, `save_refused`, `get_is_selector`, `fanout_scans_listed_all`) |
| S29 | Case and spacing variants such as `All`, `ALL`, or `all` with a leading space | Decided: the reservation is the exact string `all`, as every namespace match in the code is exact (`namespaceToDomain`, `slices.Contains`). Variants are ordinary names | `TestSaveRejectsReservedNamespace/case_variant_allowed` |
| S30 | `import_records` or CLI `import` of a JSONL file holding a record with domain `all` | Decided (0006-MADR precedent for a rejected entry): `SaveBatch` rejects the whole 100-line buffer holding it before writing any of it; earlier buffers stay stored; `handleImportMemories` returns its existing "Catastrophic error during import … N records succeeded" `IsError` result ([`server.go:1179–1185`](../../internal/server/server.go#L1179)) | `TestImportRejectsReservedNamespace` |
| S31 | `ingest_files` on a directory with `namespace=all` | Decided: directory mode logs `SaveBatch` errors and returns success ([`ingest.go:503–516`](../../internal/memory/ingest.go#L503)), so the store-level guard alone would report "0 clips" as success. The `ProcessPath` entry guard (S21) returns the error before the walk starts | `TestSaveRejectsReservedNamespace/process_path_dir` |
| S32 | Which endpoints are full, and an owner-edited `safetools` list | Decided: restriction follows the registration call, not the list. `RegisterSafeTools` (`/mcp`) is restricted; `registerTools` (stdio) and `RegisterSafeToolsInternal` (`/mcp/internal`, which already serves `recall`) are full. Adding `recall` to `safetools` exposes memories through `recall`; `get` on `/mcp` stays restricted | `TestGetNamespaceEnumPerEndpoint` (`mcp`, `internal`) |
| S33 | `search` and `list` with `namespace=memories` on `/mcp` | Out of scope: their handlers have memories branches ([`handlers_consolidated.go:112`](../../internal/server/handlers_consolidated.go#L112), [`153`](../../internal/server/handlers_consolidated.go#L153)) that only the enum guards. Unchanged by this record; a follow-up if handler-level defense is wanted there | none |
| S34 | Docs that describe `get`, the endpoints, and namespace names | Decided: [`mcp-tools.md`](../guides/mcp-tools.md) (memories Get cell, `get` section, endpoint note), [`configuration.md`](../guides/configuration.md) (`authorizednamespaces` row: `all` reserved), [`operations-and-security.md`](../guides/operations-and-security.md) (write-boundary list: `all`; `/mcp` note). `README.md` and `architecture.md` do not describe `get` and are unchanged | PLAN docs step; `make markdownlint` |
| S35 | CHANGELOG | Out of scope: the repository has no changelog file at HEAD or in history. The phase commit message carries the change | none |
| S36 | `ReloadTools` or a config hot reload concurrent with a `get` call | Out of scope: an in-flight call keeps the handler it started with (SDK tool removal); the fan-out reads `AuthorizedNamespaces()` once per call (S24) | none |
| S37 | Downstream clients | Out of scope: `mcplib` `RecallClient.BatchGet` documents "a non-memories namespace" (`recall_client.go:822`, v1.4.1). It still works; its comment is mcplib's follow-up | none |

### Missing-case review (2026-12-25)

Re-grounded at `7e7bfb1`. Every cite above holds, with these notes.
`GetByAttributes` is declared at `badger.go:3723`; its doc comment starts at
3720. `Get` ends at `badger.go:1320`; the `GetBatch` limit check is
`badger.go:2655–2657`. `TestRegisteredToolSchemas/preserve_constraints` now
runs through the helper `checkPreserveConstraints`
(~~`registration_schema_test.go:168`~~ *(2026-12-25: called at 168, defined at
217)*, assertion at 233–245) after commit
`bfe8cd6`. `get` already declares `required: ["namespace"]`
(`registration_schema_test.go:142`). No earlier record decided that `get`
skips memories; the rejection arrived in the code sync `93d86d8` with no
record. `prune_records` already treats `all` as a selector
(`server.go:218`), but logs and continues on a partial failure, unlike S13.

Corrections to decided rows:

* S2's verification is weak: `TestHandleUniversal_Get` only asserts a
  non-nil result for a missing key. It does not pin the wrong-domain text or
  the miss. S2 and S17 need a named test each.
* S8: a `query` holding only `tag_match_mode`, `tags: []`, or
  `session_id: ""` counts as no filter and is rejected under `all`.
* S13: `forEachIndexedRecord` checks the context only per index entry
  (`indexkey.go:215–218`). A fan-out over domains with no entries returns
  success under a cancelled context. The fan-out must check `ctx.Err()`
  before each domain, and the test must cancel between domains.
* S13 says "return the cancellation error" without the shape; S19 decides it.

Open rows, each with three options, recommended first. *(2026-12-25: S16 and
S18–S21 are now ruled; see the table. Their options are kept as asked.)*

* **S16, memories on `/mcp`.** (a) Recommended: register `get` on the `/mcp`
  safe server with the authorized enum and a handler flag that rejects
  `memories` and keeps `all` off memories. Cost: one registration flag, two
  enum variants, and the existing exact-key hole closed there; test
  `TestSafeGetRejectsMemories`. (b) Accept the exposure and document it.
  Cost: memory bodies readable by any `/mcp` client; test
  `TestSafeGetReadsMemories`. (c) Remove `get` from the default `safeTools`.
  Cost: `/mcp` clients lose `get` entirely; test `TestSafeToolsOmitGet`.
  **Ruled (a).**
* **S18, omitted namespace.** (a) Recommended: keep `namespace` required;
  `all` is explicit. Cost: none; test `TestGetRequiresNamespace` (schema
  `required` and handler error on `""`). (b) Make it optional, default
  `all`. Cost: changes 0014's pinned `required` for `get`, and an implicit
  every-domain read; test `TestGetDefaultsToAll`. (c) Optional, default
  `standards`, as `search` does. Cost: does not answer the request; test
  `TestGetDefaultsToStandards`. **Ruled (a).**
* **S19, miss and error shape.** (a) Recommended: today's split. Validation
  failures are Go errors; a single-key miss, a store error, and a
  cancellation are `IsError` tool results; a batch miss lists `missing`; an
  attribute miss is `found: 0`. Cost: none new; test `TestGetAllMissShapes`.
  (b) Every failure under `all` is a Go error. Cost: `all` and a named
  namespace disagree on shape; test `TestGetAllErrorsAreProtocolErrors`.
  (c) A single-key miss under `all` is a success with `found: 0`. Cost:
  diverges from the named single-key path; test `TestGetAllMissIsEmpty`.
  **Ruled (a).**
* **S20, size and paging.** (a) Recommended: no limit, as single-namespace
  `get` today, with the cost kept under Consequences. Cost: a weak filter
  can return the store's matching records in one payload; test: S7 asserts
  matches from two or more domains with no truncation. (b) Cap `all`
  attribute results at `default_pagination` with a `truncated` flag. Cost:
  a new response field and an order to cut by; test `TestGetAllAttributeCap`.
  (c) Add `limit` and `offset` to `get`. Cost: schema change on every call
  and a defined order; test `TestGetAllAttributePaging`. **Ruled (a).**
* **S21, a namespace named `all`.** (a) Recommended: on `get`, `all` is
  always the selector; such a domain is still scanned by the fan-out and
  reachable through other tools. Cost: none; test
  `TestGetAllSelectorWinsOverDynamicName`. (b) Reserve `all` at write time.
  Cost: touches `save_to_recall`, which this record leaves alone; test
  `TestSaveRejectsAllNamespace`. (c) Reject `get` with `all` when such a
  domain exists. Cost: the selector fails on some stores; test
  `TestGetAllRejectedWhenDomainNamedAll`. **Ruled (b).** The write paths it
  reaches are S21's table cell; existing data is S27.

### Re-ground and completion review (2026-12-25)

Every assertion above was re-read at `7e7bfb1`, including the go-sdk v1.6.1
and mcplib v1.4.1 module sources the record relies on. Corrections, each
struck in place with this date:

* The enum is enforced server-side by the SDK for every client, not only by
  validating clients (Context item 1; "Leave `get` as it is" option). The
  handler-level exact-key path to `handleRecall` is reachable only by a
  direct call. The S16 restriction is defense in depth plus the enum.
* The third option's cons named `search` and `list` as rejecting memories;
  both accept it. There is no "reserved-namespace rule" in the code; only
  the config comment and per-handler checks keep memories out.
* `update_in_recall`'s store call ignores its `namespace` argument
  (`badger.go:1004`), so S21's guard for it must sit in the handler.
* Directory-mode `ingest_files` swallows store errors (S31), so S21's guard
  must also sit at `ProcessPath`'s entry.
* Line cites corrected: `AllDomains` is declared at `record.go:39`;
  `TestGetByAttributesAndTTLHorizon` starts at `memory_extra_test.go:142`.

Last row, S27. **Ruled out of scope (owner, 2026-12-25: "Greenfield. There is
no all namespace").** The options below are kept as asked; none is built.

* **S27, existing records whose domain is `all`.** A store could hold them
  (Context, last paragraph); S21 only stops new ones.
  (a) Recommended: warn and keep. At serve start, count the keys under the
  `all` domain's time index (keys only, one domain) and, if any, log one
  warning with the count and the remedy: export, then `delete` with
  `namespace=all` and `all: true` on stdio or `/mcp/internal`. Meanwhile the
  data stays readable: `get` with `namespace=all` reaches it by key and, once
  the cache lists the domain, by the fan-out (S28). Cost: one keys-only scan
  at start-up and a new count method on the store; the data stays until the
  owner removes it, and re-importing an exported copy is refused (S30). Tests
  `TestCountDomainKeys` and `TestStartupWarnsOnReservedNamespace`
  (`warns_with_count`, `silent_when_absent`, `count_error`).
  (b) Migrate at start-up: rewrite every `all` record to a new domain such as
  `all_legacy`, indices included, and log it. Cost: a new start-up write path
  over user data (against the drivers), a naming-collision rule, and a change
  that a rollback cannot undo. Test `TestStartupMigratesReservedNamespace`.
  (c) Refuse to start: serve exits with the count and the remedy. Cost: the
  server stays down, and the remedy tools (`delete`, `export`) need a running
  server, so recovery needs an offline tool that does not exist. Test
  `TestStartupRefusesReservedNamespace`.

### Confirmation

Compliance is the tests named in the state table, the plants listed in the
paired plan each caught by its row's test, and the guide, configuration and
operations pages matching this outcome (S34). The paired plan is
[0016-PLAN-get-queries-all-namespaces.md](0016-PLAN-get-queries-all-namespaces.md).

## Consequences

* Good, because one `get` call can read a record without the caller knowing
  which namespace holds it, and memories is in that set.
* Good, because `AuthorizedNamespaces()` and the other tools' enums do not
  grow a reserved name or a sentinel.
* Good, because `all` can no longer be created as a stored domain, so the
  selector and a real domain cannot be confused from now on.
* Neutral, because single-namespace exact-key payloads stay on their
  current handlers, so `all` and a named namespace can still disagree in
  shape for one key.
* ~~Bad, because `get` is on the default `/mcp` set and `recall` is not.
  After this change a client of that endpoint can read memories by key,
  by batch, or by attribute query.~~ *(struck 2026-12-25, S16 ruling:
  `/mcp` keeps today's enum and its `get` handler rejects memories.)*
* Neutral, because `/mcp` and the full endpoints now publish different
  `get` enums, so a client that caches one endpoint's schema cannot reuse it
  on the other.
* Bad, because `namespace=all` with a weak filter scans every domain's
  time index, sequentially, with no new limit, and returns every match in
  one payload (S20). An empty filter is rejected; a one-tag filter is not.
* Bad, because an import file holding a record with domain `all` now fails
  at that record's batch, after earlier batches were stored (S30).
* Neutral, because stored records already in a domain named `all` get no
  handling: none exist (S27, out of scope).

## Pros and Cons of the Options

### Accept `all` and `memories` on `get` only, and fan attribute queries for `all` across every stored domain

* Good, because it matches the request without a new index or a new tool.
* Good, because memories stays reserved in the authorized-namespace list.
* ~~Bad, because the public `get` tool can then return memory bodies.~~
  *(struck 2026-12-25: S16 keeps `/mcp`'s `get` off memories.)*
* Bad, because the two `get` variants (full and `/mcp`) must be kept in step.
* Bad, because fan-out cost grows with the number of domains, not with the
  number of matches.

### Lift the memories ban and leave cross-namespace lookup unsupported

* Good, because it is a smaller handler change and the store path exists.
* Bad, because the caller must still name the namespace, so "query all
  namespaces" remains impossible.
* Neutral, because the public-endpoint exposure of memories still applies
  as soon as the enum includes `memories`.

### Add `memories` and `all` to `AuthorizedNamespaces()`

* Good, because one list would feed every schema.
* ~~Bad, because `save_to_recall`, `search`, `list`, and `delete` would
  advertise names their handlers reject or do not implement.~~ *(corrected
  2026-12-25)* Bad, because `save_to_recall` and `delete` would advertise
  `memories`, which they reject (`server.go:439–445`,
  `handlers_consolidated.go:224–225`), and `search`, `list`,
  `save_to_recall`, `delete`, and `update_in_recall` would advertise `all`,
  which they do not implement.
* Bad, because `search` and `list` accept `memories`
  (`handlers_consolidated.go:112`, `153`), so the change would open memories
  on `/mcp` through them.
* Bad, because the config comment ~~and the reserved-namespace rule exist~~
  *(corrected 2026-12-25: there is no reserved-namespace rule in the code)*
  exists specifically so memories is not in that list (`config.go:120`).

### Leave `get` as it is and keep memories reads on `recall`

* Good, because the default `/mcp` set would still not be a memories reader
  ~~through a validating client~~ *(2026-12-25: through any MCP client; the
  server enforces the enum)*.
* Bad, because it does not do what was asked. ~~Exact-key memories already
  sneaks through `get` when the client does not enforce the enum, and~~
  *(struck 2026-12-25: the server enforces the enum, so only a direct handler
  call reaches that path)* Batch and attribute reads of memories stay
  impossible, and so does a cross-namespace read.

## More Information

No live server and no production store were queried for this record. The
line citations were read in this tree at `7e7bfb1` on 2026-12-24 and again on
2026-12-25. The SDK behavior is read from the go-sdk v1.6.1 and mcplib v1.4.1
module sources pinned in `go.mod`, not from a live probe. The owner's
rulings of 2026-12-25 are quoted by their answer labels in the state table.

*(Note, 2026-12-25; 0018 accepted the same day, not yet built.)* A record,
[0018-MADR-serve-http-endpoints-on-api.md](0018-MADR-serve-http-endpoints-on-api.md),
would rename `/mcp` to `/api` and `/mcp/internal` to `/api/internal` (no
alias), fold S16's restriction into a switch, `apiallowmemories` (default
`false`), that also covers `search`, `list`, `update_in_recall` and
`ingest_files` on `/api`, and so close S33. S32 would hold. Until 0018 is
built, every row above stands as written; its plan replaces this note with the
final one.
