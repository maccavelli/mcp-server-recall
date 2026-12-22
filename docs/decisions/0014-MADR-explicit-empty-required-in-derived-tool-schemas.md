---
status: "accepted"
date: 2026-12-22
---

# 0014-MADR: Make derived tool requirements explicit and batch timestamps optional

## Context and Problem Statement

The documented [`remember` contract](../guides/mcp-tools.md#remember) accepts
one record with `key` and `value` or a batch of `entries` whose items contain
`key` and `value`. Two independent schema defects disagree with that contract:

1. **Missing top-level declaration.** Recall's shared `add` function calls
   `mcplib.WithSchemaDerival(mcpschema.Derive[In](...))`
   ([`registration.go:18–47`](../../internal/server/registration.go#L18)).
   Every field of [`RememberInput`](../../internal/server/handlers_structs.go#L138),
   including `entries` and the embedded `session_id`, is optional at the top
   level. The pinned `mcplib` v1.4.1 reflects the input with invopop
   `ExpandedStruct: true` and marshals it to a map. Invopop v0.14.0 omits
   an empty `Required` slice (`schema.go`, `json:"required,omitempty"`).
   Magictools' `autoPromoteRequiredFields` treats an absent key as a schema
   to repair. With properties present, it promotes those without a default
   or nullable type, excluding `session_id`, `project_id`, `artifact_path`,
   and `context`. It returns immediately if `required` is present, regardless
   of the array's length. See `mcp-server-magictools` at `4893ba3`,
   `internal/client/sync_save_helpers.go:73–147`.
2. **Unexpected nested requirements.** `entries.items` refers to
   `#/$defs/BatchEntry`. The two timestamps are plain JSON tags in
   [`BatchEntry`](../../internal/memory/badger.go#L2449), so reflection
   requires `created_at` and `updated_at` as well as `key` and `value`. In
   contrast, [`SaveBatch`](../../internal/memory/badger.go#L2527) supplies the
   current time when an input timestamp is zero, accepts non-zero times for
   new records, and preserves an existing record's creation time on update.
   The MCP SDK resolves the published schema and validates arguments before
   invoking the handler (go-sdk v1.6.1, `mcp/server.go`, `setSchema` and
   `toolForErr`). The existing [`TestHandlers_Consolidated_Remember_Recall`](../../internal/server/server_test.go#L248)
   calls the handler directly, so its timestamp-free batch cannot expose
   the schema rejection.

With proxy validation enabled, `call_proxy` checks the stored top-level list
before coercion and uses a compiled JSON Schema for nested constraints.
`align_tools` with `full_schema: true` displays the resolved schema. See
`mcp-server-magictools` at `4893ba3`, `internal/handler/proxy_handlers.go:225–272`,
`proxy_service.go:57–122,214–235`, and `align_tools_helpers.go:195–217,257–264`.
The original 2026-12-22 Recall v2.2.0 incident reported
`missing required fields: entries` for a single write and
`missing required fields: value, category, key, tags, title` for a batch-only
write. `align_tools` reported the promoted set as `value`, `category`,
`dedup_threshold`, `entries`, `key`, `tags`, and `title`. A single write with
`entries: []` alongside the single fields passed. This is historical evidence,
not a live re-run. The empty array could satisfy the promoted top-level
presence check and does not select batch mode.

### Reproduction and evidence

On 2026-12-22, against Recall `418ac47`, a Go overlay exercised actual
`registerTools`, MCP `tools/list` and `tools/call` via in-memory transports,
and Badger in a temporary directory. The baseline and the two scratch
specimens differed only in the proposed schema changes. No installed server,
live registry, or production database was used.

| Observation | HEAD | Top-level change only | Both changes |
|---|---|---|---|
| `remember` root `required` | Absent | `[]` | `[]` |
| `$defs.BatchEntry.required` | `["key", "value", "created_at", "updated_at"]` | Unchanged | `["key", "value"]` |
| Direct single `{"key":"single","value":"value"}` | Stored | Stored | Stored |
| Direct batch `{"entries":[{"key":"batch","value":"value"}]}` | Rejected for `created_at` and `updated_at` | Same rejection | Stored with non-zero timestamps |
| Direct non-empty batch plus a non-empty top-level key | Rejected for missing timestamps first | Same rejection | `cannot provide both single and batch fields` |
| Direct batch with valid timestamps | Stored with those timestamps | Same | Same |
| Minimal batch against magictools' pinned compiler (jsonschema/v5 v5.3.1) | Not run separately | Rejected at `/entries/0` for the two timestamps | Valid |

The SDK rejection was `required: missing properties: ["created_at" "updated_at"]`.
The probes also verified that an invalid timestamp string failed typed decoding,
a missing batch key was rejected, and the 16 registered input schemas were
identical before and after reload within each specimen. Comparing the decoded
`remember` schemas across specimens found no other changes. A separate
scratch test at magictools `4893ba3` ran `warnAndRepairToolSchema` and
`SanitizeToolSchema` on the observed root property shape. With `required`
absent, the sorted result was
`[category dedup_threshold entries key tags title value]`. With it present and
empty, the result still marshaled as `[]`. The compiler probe used the actual
Recall wire schema. Neither test exercised a running magictools registry or
the full proxy request path.

### Registration scope at HEAD

| Schema on baseline `tools/list` | Actual registered tools | Effect of proposed root change |
|---|---|---|
| No root `required`, at least one promotable property | `remember`, `recall`, `forget`, `prune_records` | No inferred top-level requirements after sync |
| No root `required`, only telemetry (`session_id`) | `get_metrics`, `reload_cache` | Explicit `[]`; the proxy already has nothing to promote |
| Non-empty root `required` | `save_to_recall` (`server_id`, `project_id`, `outcome`, `state_data`); `export_records` and `import_records` (`filename`); `ingest_files` (`path`); `search` (`query`); `list`, `get`, `delete` (`namespace`); `update_in_recall` (`namespace`, `key`) | Preserve the arrays and all other schema fields |
| Hand-written schema, no root `required` | `get_internal_logs` | Unchanged; `session_id` is excluded and `max_lines` has a default in mcplib v1.4.1 `diagnostic.go:101–121` |

The inventory comes from [`registerAll`](../../internal/server/registration.go#L50),
not the inventory of input structs. Primary, safe, and internal registrations
share `registerAll`; [`ReloadTools`](../../internal/server/registration.go#L91)
re-registers the primary set. A namespace enum is derived from
[`AuthorizedNamespaces`](../../internal/config/config.go#L218), which merges
configured namespaces with the dynamic cache. Repeatability is per tool with
unchanged inputs and the same ordered namespace list, not a promise to freeze
config-driven schemas or the order in which tools are listed.

## Decision Drivers

* Make both documented payloads work without fields the operation does not
  need. Fix the two demonstrated causes, not just the first error returned.
* Preserve typed input checks, nested `key` and `value`, and handler selection
  of single versus batch mode.
* Keep the change local. Do not change proxy validation, the shared mcplib
  contract, namespace ordering, or Badger timestamp defaults.

## Considered Options

1. **Normalize the missing root key in Recall and make the two batch timestamp
   tags optional at the source.** The root prevents promotion; the tags make
   the nested requirements agree with what storage already supports.
2. **Normalize the root alone.** Smaller change, but the wire probe still
   rejects the documented batch in both schema validators.
3. **Make only the timestamps optional.** Fixes the inner schema, but the
   top-level key remains absent. The proxy's promotion predicate would still
   require incompatible fields before it inspects the items.
4. **Change mcplib reflection or the magictools heuristic.** Changes behavior
   for other consumers or sub-servers with absent `required`; still does not
   correct the timestamp tags in Recall.
5. **Hand-write a `oneOf` schema or a separate batch input DTO.** Could express
   conditional validation or separate transport from storage, but would add
   schema or conversion maintenance for fields and modes already shared by the
   handler and store. Reconsider if the transport and storage types diverge.

## Decision Outcome

Chosen option: **normalize the missing root key in Recall and make the two
batch timestamp tags optional at the source**. In `registration.go`, wrap
`mcpschema.Derive` and add a non-nil empty array only when a derived object map
lacks `required`. Preserve a present root key verbatim, even if already empty;
never traverse or rewrite nested requirements in the wrapper. Preserve the
open-object fallback from mcplib and add its missing root key. Leave a
non-map or nil map alone; neither is expected from current object derivation.

In `internal/memory/badger.go`, add only `omitzero` to `BatchEntry.CreatedAt`
and `BatchEntry.UpdatedAt`. Invopop v0.14.0 `requiredFromJSONTags` recognizes
`omitzero`; Go's JSON encoder omits a zero `time.Time` with that option.
Non-zero values retain their JSON names, types, and date-time shape. The
intended nested schema delta is the removal of those two names from
`$defs.BatchEntry.required`, not removal of the properties. Do not change
`Record`, the JSONL format, `SaveBatch`, or `handleRemember`.
[`writeJSONLRecord`](../../internal/memory/badger.go#L3217) marshals `Record`,
and [`ImportJSONL`](../../internal/memory/badger.go#L3269) decodes a separate
line struct and copies timestamp values into `BatchEntry` for saving.

The schema declares unconditional structure, not the mode. The handler
selects batch only when `entries` is non-empty, rejecting a batch when either
top-level `key` or `value` is non-empty. With no non-empty batch, both
single-record values must be non-empty. The batch path also rejects
whitespace-only item keys or values and forces the memory domain
([`server.go:311–352`](../../internal/server/server.go#L311)). `null` is not an
empty batch on the wire: `entries` is an array schema, not nullable.

### State table

| ID | Input or state | Resolution | Verification |
|---|---|---|---|
| S1 | Derived root has no `required`, including telemetry-only and empty object inputs | Decided: emit `required: []`, never omit or emit `null` | `TestRegisteredToolSchemas/optional_roots` |
| S2 | Derived root already has `required` | Decided: preserve its array and other schema fields, including namespace enums | `TestRegisteredToolSchemas/preserve_constraints` |
| S3 | `remember` batch item emitted as a referenced schema | Decided: only `key` and `value` are required; timestamp definitions and other fields stay intact | `TestRegisteredToolSchemas/batch_item` |
| S4 | mcplib reflection/serialization fallback | Decided: keep the open object and add `required: []` | `TestDerivedSchemaFallback` |
| S5 | Reload with unchanged ordered namespace inputs | Decided: publish identical schema JSON by tool name; each derivation operates on a new map | `TestRegisteredToolSchemas/reload` |
| S6 | Diagnostic tool | Out of scope for mutation: shared hand-written schema already bypasses promotion in practice | `TestRegisteredToolSchemas/diagnostic` guards the boundary |
| S7 | Valid single record without `entries` | Decided: create the record without synthetic fields | `TestRememberMCP/single` |
| S8 | Valid batch, one or both timestamps omitted | Decided: store in `memories`; default absent timestamps, honor provided times | `TestRememberMCP/batch_omitted_times` and `/batch_partial_times` |
| S9 | Valid batch with both timestamps supplied | Decided: honor non-zero times for new records; preserve original creation time on update | `TestRememberMCP/batch_explicit_times` and `/batch_update` |
| S10 | `entries: []` with a valid single record | Decided: remain in single mode | `TestRememberMCP/empty_entries_with_single` |
| S11 | No mode, incomplete single record, or only `entries: []` | Decided: existing `key and value are required` tool error | `TestRememberMCP/missing_single_fields` |
| S12 | Non-empty batch with a non-empty top-level `key` or `value` | Decided: existing mixed-mode tool error, no write | `TestRememberMCP/mixed_modes` |
| S13 | Wrong field type, explicit `null` for `entries`, unknown property, or missing item `key` or `value` | Decided: direct Recall MCP still rejects structurally invalid input; no change to proxy's existing coercion/stripping | `TestRememberMCP/invalid_structure` |
| S14 | Invalid timestamp string, or blank batch-item `key`/`value` | Decided: existing typed decode or handler error; no write | `TestRememberMCP/invalid_batch_values` |
| S15 | Direct Go JSON encoding of `BatchEntry` | Decided: omit zero timestamps and preserve non-zero timestamp keys/values | `TestBatchEntryTimestampJSON` |
| S16 | JSONL import/export, storage failures, cancellation, size limits, authorization, actual config changes, concurrent reload behavior | Out of scope: no change to storage, handler logic or config; no new reload synchronization | Existing coverage; run JSONL and batch regressions |
| S17 | Old Recall process or stale magictools registry | Out of scope for code: verify new process, sync, then smoke-test with proxy validation on | PLAN rollout |

## Consequences

* Good, because each layer sees the same unconditional requirements and both
  documented write modes can reach the handler.
* Good, because existing type, unknown-property, and nested-field checks still
  apply at Recall. Configured proxy checks and normalization stay in place.
* Neutral, because overlapping or missing modes remain handler errors rather
  than schema `oneOf` failures.
* Bad, because clients must tolerate a present empty `required` array. It is
  valid under [JSON Schema 2020-12 validation §6.5.3](https://json-schema.org/draft/2020-12/json-schema-validation#section-6.5.3)
  and passed SDK registration and the pinned proxy compiler in the probe.
* Bad, because any Go caller marshaling a zero-timestamp `BatchEntry` now gets
  omitted keys instead of zero-time strings. This does not change the separate
  JSONL format or stored `Record` representation.

## Confirmation

The paired [0014-PLAN-explicit-empty-required-in-derived-tool-schemas.md](0014-PLAN-explicit-empty-required-in-derived-tool-schemas.md)
requires durable in-memory MCP tests for the state table and independent
failure checks for both schema changes. After separately approved rollout, a
full `align_tools` response must publish both intended arrays. With proxy
validation enabled, `call_proxy` must accept both minimal modes and pass a
structurally valid mixed-mode call through to Recall's existing error.
