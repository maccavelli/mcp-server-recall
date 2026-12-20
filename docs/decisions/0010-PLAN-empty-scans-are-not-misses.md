---
status: "implemented"
date: 2026-12-19
associated-madr: "0010-MADR-empty-scans-are-not-misses.md"
---

# 0010-PLAN: Make the database-miss counter mean "absent key", add empty-scan accounting, and decouple the TTL horizon from the record scan

Implementation plan for
[0010-MADR](0010-MADR-empty-scans-are-not-misses.md). Execution begins only
after the owner approves **this document**. Every count, path and line number
below was re-verified against the working tree on 2026-12-19; re-verify with
`grep -n` before each phase, and treat any drift as a deviation under
"Deviation protocol".

## Grounding Reference

### Counter sites (internal/memory/badger.go)

| Site | Lines | Current behaviour | MADR decision |
|---|---|---|---|
| `Get` | 1269; miss at 1290; hit at 1295 | `ErrKeyNotFound` → `dbMisses++` | unchanged |
| `Search` (memory) | 1302; `cacheHits` 1327/1389, `cacheMisses` 1341/1396 | zero-result → `cacheMisses++` | zero-result → `emptyScans++` |
| `GetRecent` | 1916; `dbHits` 1937, `dbMisses` 1939 | per-record hits; empty → miss | no per-record hits; empty → `emptyScans++` |
| `ListKeys` | 1947; `dbHits` 1960, `dbMisses` 1964 | same shape | same fix |
| `ListSessions` | 2005; `dbHits` 2040, `dbMisses` 2051 | same shape; also called by `GetTTLHorizon` (203), `VacuumSessions` (1421), `SearchSessions` (2121), MCP `list_sessions` | same fix; internal callers leave the counted path |
| `SearchSessions` | 2063; `cacheHits` 2100/2144, `cacheMisses` 2114/2151 | zero-result → `cacheMisses++` | zero-result → `emptyScans++` |
| `SearchDomain` / `SearchStandards` | 2963; `cacheHits` 2980/3049, `cacheMisses` 2994/3056 | zero-result → `cacheMisses++` | zero-result → `emptyScans++` |
| `GetBatch` | 2630; callers `server.go:536`, `handlers_consolidated.go:292` | counts nothing | per absent/unreadable key → `dbMisses++` |
| Counters declared | 83–86; read via `GetTelemetry` 111 | four `atomic.Uint64` | add `emptyScans`, add `GetEmptyScans()` |

### Telemetry and metrics surfaces

| Surface | Location | Change |
|---|---|---|
| UDP payload struct | `internal/telemetry/udp.go` `MetricPayload` (db fields at 33–35) | add `EmptyScans int64 json:"empty_scans"` |
| 10 s snapshot loop | `internal/telemetry/snapshot.go:134-147` (calls `GetTTLHorizon` at 230) | none structurally; counter semantics flow through |
| Snapshot struct | `snapshot.go` `AnalyticsStats` (38–46, populated ~245) | add `EmptyScans uint64 json:"empty_scans"` |
| UDP emit call site | `internal/server/server.go` telemetry goroutine, `GetTelemetry()` at :110 | also read `GetEmptyScans()`, set payload field next to `payload.DBMisses` (:146) |
| `get_metrics` output | `internal/server/server.go:798-800` (counters), `:869` (`"db_misses"`), `:919` (text row) | add `"empty_scans"` next to `db_misses`; text line `- Empty Scans: %d` |
| Serve-time log line | `cmd/mcp-server-recall/serve.go:152` (`"db_misses", m.DBMisses`) | add `"empty_scans", m.EmptyScans` |
| Dashboard hot state | `cmd/mcp-server-recall/dashboard_views.go:458` (hot row), `:469` (recorded row), `:86` and `:113` (hit-rate calc) | add `{"Empty Scans", ...}` rows; do **not** fold into `DBMisses` rows |
| Dashboard receiver | `cmd/mcp-server-recall/dashboard.go:49,292` (`udpMetricsMsg = telemetry.MetricPayload`) | no change — new field rides the existing struct |

### Index internals the TTL rewrite relies on (0006-MADR)

* `encodeTimeValue` — `internal/memory/indexkey.go` (~line 64): `UpdatedAt`
  as 16-char lowercase hex of `uint64(UnixNano)`; lexicographic == numeric.
* `indexPrefix(domain, kindTime, "")` — `indexkey.go` (~line 110): prefix
  `_x\0<domain>\0t\0`.
* `decodeIndexKey` — `indexkey.go:146`: returns `(domain, kind, value, recordKey, ok)`;
  `value` is the hex timestamp.
* `forEachIndexKey` — `indexkey.go:173`: scan yielding record keys only; the
  new iterator generalises it to yield the decoded `value` instead.
* Time entries are written for every record (`badger.go:2408`) and deleted at
  `badger.go:2384`; time is the only domain membership index, so an
  index-only scan is complete for the sessions domain.

### Callers of the counter-bearing sites

* `GetTelemetry` — `internal/telemetry/snapshot.go:168`, `internal/server/server.go:110`,
  `internal/server/server.go:798`. Signature unchanged; `emptyScans` is read
  via a new `GetEmptyScans() uint64` so the 4-tuple contract stays stable.
* `GetTTLHorizon` — `internal/telemetry/snapshot.go:230` (every 10 s),
  `internal/server/server.go:801` (`get_metrics`). Both become free of counter
  side effects.
* Magictools polls `get_metrics` via `fetchRecallDBMetrics`
  (`mcp-server-magictools/internal/client/snapshot_helpers.go:48`, ~30 s cadence,
  `health_monitor.go:197`) and renders `db_misses` only in a dashboard delta
  column (`dashboard_views_mid.go:273`). No changes required there; adding a
  display row is explicitly out of scope.
* Bleve hydration uses `s.Get` directly (`badger.go:1325`, `:2098`, `:2977`).
  These are genuine point lookups and keep moving `dbHits`/`dbMisses`; a
  bleve/badger drift (`gErr != nil`) will legitimately increment `dbMisses`.
  This is a signal, not noise, and stays.

### Test infrastructure

* Store construction in tests: `memory.NewMemoryStore(context.Background(), tmpDir, "", 0, config.New("test").BatchSettings())` with `t.TempDir()` (see `internal/memory/badger_test.go`, `telemetry_test.go`).
* Session records: `store.Save(ctx, title, key, content, cat, tags, memory.DomainSessions, 0)`.
* Handler tests: `internal/server/server_test.go` — `createTestServer(t)`, `makeReq`, `srv.handleGetMetrics(ctx, makeReq(`{}`), GetMetricsInput{})` (pattern at `server_test.go:131-135`).
* Snapshot tests: `internal/telemetry/snapshot_test.go` sets `MCP_RECALL_DBPATH` and drives `StartTelemetryLoop`/`WriteSnapshot` directly.
* Counters are read with `GetTelemetry()` (and `GetEmptyScans()` once added). No existing test references `dbMisses`/`cacheMisses`/`emptyScans` (verified: `grep -rn 'dbMisses\|cacheMisses\|emptyScans' --include=*_test.go` → no matches).

### Observed baseline (2026-12-19, this machine)

`db_misses = 21366` with `sessions: 0`, `memories: 7`; counters in-memory,
reset on restart. Two internal pollers identified: the 10 s snapshot loop and
magictools' `get_metrics`. Both funnel into `ListSessions` → `dbMisses++`.

## Prerequisites

1. Owner approval of this PLAN (status flips `proposed` → `in-progress`).
2. `0010-MADR-empty-scans-are-not-misses.md` approved as written; in particular
   the bucketing semantics (cumulative horizons, overdue counts in all three)
   and the inclusion of the `cacheMisses`/`GetBatch` scope. No scope changes
   without amending the MADR first.
3. Branch off the commit that carries this pair. Do not work on a protected
   branch without explicit per-turn authorization.
4. `go test ./...` green on the base commit before any edit.

## Scope

In scope: everything named in the MADR decision and this plan — counter
semantics, the `emptyScans` counter, the index-only TTL horizon, wire-format
additions, dashboard/log rows, tests, docs.

Out of scope:

* Any change to magictools (display-only consumer; works unchanged).
* Changing TTL bucket semantics (decided in the MADR; pinned, not altered).
* Persisting counters across restarts; Prometheus/OTel; removing the
  `dbHits`/`cacheHits` per-result counting on hits.
* Reworking `GetTTLHorizon`'s O(sessions) index scan into O(1) aggregate
  (would need a new aggregate index; separate decision if ever wanted).
* `VacuumSessions` calling `ListSessions` — it needs records, not just counts;
  after the fix it no longer inflates counters as a side effect. No change.

## Phase 1 — Counter semantics in `internal/memory/badger.go`

1. Add `emptyScans atomic.Uint64` to the struct (next to line 83–86) and
   `func (s *MemoryStore) GetEmptyScans() uint64 { return s.emptyScans.Load() }`
   next to `GetTelemetry` (line 111). Leave the 4-tuple unchanged.
2. Delete `s.dbMisses.Add(1)` at the three scan sites (1939, 1964, 2051);
   replace each with `s.emptyScans.Add(1)` inside the same `if count == 0`
   branch so the increment happens under the same condition as today.
3. Delete the per-record `s.dbHits.Add(1)` / `s.dbHits.Add(uint64(len(results)))`
   at 1937, 1960, 2040 (scans stop producing hit counts; see MADR
   consequences).
4. Replace the six `s.cacheMisses.Add(1)` zero-result increments
   (1341, 1396, 2114, 2151, 2994, 3056) with `s.emptyScans.Add(1)`. Leave the
   per-result `cacheHits` increments untouched.
5. `GetBatch`: inside the `txn.View` loop, where a key is absent or unreadable
   (both paths already append to `missing`), add one `s.dbMisses.Add(1)` each.
6. `Get` (1290): unchanged.
7. After this phase: `go build ./... && go test ./internal/memory/ -run
   'Get|Batch|EmptyScan|Search|List' -count=1`. Fix compile fallout (there is
   none expected — signatures unchanged).

Exit criterion: phase 1 alone cannot be merged; it lands with Phase 2–4 in one
change set so counters never describe a half-migrated state.

## Phase 2 — Index-only TTL horizon in `indexkey.go` and `badger.go`

1. In `internal/memory/indexkey.go`, add
   `forEachTimeIndexValue(ctx context.Context, txn *badger.Txn,
   indexPrefix []byte, fn func(updated time.Time) bool) error` beside
   `forEachIndexKey`. Same iterator options (`PrefetchValues = false`), same
   `ctx` cancellation semantics, but it decodes the `value` component of the
   index key with `decodeIndexKey` and passes `time.Unix(0, int64(n))` where
   `n` is parsed from the hex with `strconv.ParseUint(value, 16, 64)`. A key
   that fails to decode is skipped (same posture as orphaned index entries).
2. In `badger.go`, add a pure helper:

   ```go
   func ttlHorizonBucket(now, updated time.Time, purge time.Duration) (h24, h7d, h30d int) {
       d := purge - now.Sub(updated)
       switch {
       case d <= 24*time.Hour:
           return 1, 1, 1
       case d <= 7*24*time.Hour:
           return 0, 1, 1
       case d <= 30*24*time.Hour:
           return 0, 0, 1
       default:
           return 0, 0, 0
       }
   }
   ```

   Boundary semantics match the MADR state table: `d <= 24h` includes overdue
   (negative) deltas and exactly-24h; exclusive lower bounds beyond that.
3. Rewrite `GetTTLHorizon` to: open one `db.View`, iterate
   `indexPrefix(DomainSessions, kindTime, "")` via `forEachTimeIndexValue`, cast
   each timestamp through `ttlHorizonBucket` and accumulate. No `Record`
   decode, no `ListSessions` call, no counter writes. Signature unchanged:
   `func (s *MemoryStore) GetTTLHorizon(ctx context.Context, purgeDays int) (h24, h7d, h30d int)`.
4. Leave `VacuumSessions` untouched (it needs records).
5. `gofmt` + `go vet` on the two files.

## Phase 3 — Wire format and observability surfaces

1. `internal/telemetry/udp.go`: add ``EmptyScans int64 `json:"empty_scans"` ``
   to `MetricPayload` after `DBMisses`. The struct is pooled
   (`MetricPayloadPool`) — confirm the `reset`/reallocation path zeroes the
   new field like its neighbours; if the pool reuses stale structs without a
   reset, note it in the PR and fix by setting the field unconditionally each
   emit cycle (preferred anyway).
2. `internal/telemetry/snapshot.go`: add ``EmptyScans uint64 `json:"empty_scans"` ``
   to `AnalyticsStats`; in `WriteSnapshot`, call `store.GetEmptyScans()` and
   populate it next to `DBMisses` (around line 245).
3. `internal/server/server.go`: in the 500 ms telemetry goroutine (around line
   110/146) set `payload.EmptyScans = int64(store.GetEmptyScans()) //nolint:gosec // telemetry counters are bounded operational metrics`. In `handleGetMetrics` (around 798/869/919): read
   `emptyScans := rs.store.GetEmptyScans()`, add `"empty_scans": emptyScans`
   to the structured map under `storage`, and add
   `fmt.Fprintf(&sb, "- Empty Scans: %d\n", emptyScans)` after the DB Hits line.
4. `cmd/mcp-server-recall/serve.go`: add `"empty_scans", m.EmptyScans,` to the
   `cache metrics` slog line (after `db_misses`).
5. `cmd/mcp-server-recall/dashboard_views.go`: add a row
   `{"Empty Scans", fmt.Sprintf("%v", m.hotState.EmptyScans)}` after the
   `BadgerDB Key Misses` row (:458), and
   `{"Empty Scans", fmt.Sprintf("%v", an["empty_scans"])}` after the recorded
   `db_misses` row (:469). Do not modify the hit/miss ratio math at :85-87
   and :113-114.
6. `docs/guides/dashboard-and-observability.md`: update the two metric-table
   rows ("Cache hits/misses", "DB hits/misses" at :153-154) to state the new
   semantics and add an "Empty scans" row pointing at `empty_scans`.

## Phase 4 — Tests (one per MADR state-table row; new file `internal/memory/emptyscans_test.go`)

All tests use the standard `NewMemoryStore` helper pattern. Counter baselines
are captured before the action and asserted as deltas.

1. `TestGetMissingKeyIncrementsDBMissOnly` — absent key: `dbMisses` +1,
   `emptyScans` +0, `dbHits` +0.
2. `TestGetPresentKeyIncrementsDBHitOnly` — hit path unchanged (extends the
   existing unasserted behaviour).
3. `TestGetBatchCountsPerAbsentKey` — 3 keys, 1 absent: `dbMisses` +1; both
   present: `dbMisses` +0; all-absent: +2 for two keys.
4. `TestEmptyScansDoNotCountAsMisses` — `GetRecent(5)`, `ListKeys`,
   `ListSessions(...)` on an empty store: each returns zero items,
   `dbMisses` +0, `emptyScans` +1 per call. Second loop with records present
   (save one memory + one session): `emptyScans` unchanged.
5. `TestListSessionsEmptyCountsEmptyScan` — explicit handle-level path via
   store only (handler-level covered by existing list tests remaining green).
6. `TestZeroResultSearchCountsEmptyScan` — `Search(ctx, "definitely-no-such-term", "", 5)`
   with bleve disabled (default in tests): `emptyScans` +1, `cacheMisses` +0;
   same for `SearchDomain` (via `SearchStandards`) and `SearchSessions`.
7. `TestEmptyScansConcurrent` — 50 goroutines × `ListSessions` on empty store;
   final `emptyScans` delta == 50.
8. `TestGetTTLHorizonMovesNoCounters` — save a session, snapshot
   `GetTelemetry()` + `GetEmptyScans()` before/after `GetTTLHorizon` on empty
   and non-empty stores; all deltas zero.
9. `TestGetTTLHorizonBuckets` — table test of `ttlHorizonBucket` with injected
   `now`: overdue; 1h; exactly 24h; 25h; exactly 168h; 169h; exactly 720h;
   721h; future. Expect (1,1,1) / (1,1,1) / (1,1,1) / (0,1,1) / (0,1,1) /
   (0,0,1) / (0,0,1) / (0,0,0) / (0,0,0).
10. `TestGetTTLHorizonOverdueSessionsCountInEveryBucket` — store-level: save a
    session, then call `ttlHorizonBucket` with `now` 48h in the future relative
    to the record's `UpdatedAt` (pure function) — expect `(1,1,1)`. (The store
    cannot backdate `UpdatedAt` through the public API, so the overdue case is
    pinned at the pure-function layer; the scan itself is pinned by test 8.)
11. `TestGetTTLHorizonBucketBoundaries` — covered by (9) table; keep both
   names so the MADR table maps 1:1.
12. `TestGetTTLHorizonBucketsWithoutRecordDecode` — save one session; the
    horizon scan returns h24=1; and `dbHits`/`dbMisses`/`emptyScans` are all
    unchanged (proves no `ListSessions` call remains on the path).
13. `TestSnapshotCarriesEmptyScans` (`internal/telemetry/snapshot_test.go`) —
    `WriteSnapshot` into a temp `MCP_RECALL_DBPATH`; read the written JSON and
    assert `analytics.empty_scans` exists and `db_misses` is still present.
14. `TestGetMetricsDoesNotSelfCount` (`internal/server/server_test.go`) —
    call `handleGetMetrics` twice; second call's structured map shows
    `db_misses` unchanged from the first, and `empty_scans` present.
15. `TestSnapshotDoesNotSelfCount` — counters flat across two
    `WriteSnapshot` invocations on a store with zero scan activity.

Run: `go test ./internal/memory/ ./internal/server/ ./internal/telemetry/ -run 'EmptyScan|TTLHorizon|GetBatch|GetMetrics|Snapshot|DBMiss|Telemetry' -count=1` then the full `go test ./...`.

## Phase 5 — Docs, gates, record

1. `docs/guides/dashboard-and-observability.md`: metric-table rows updated
   (Phase 3.6). Architecture doc unchanged (it documents structure, not
   counter semantics).
2. `docs/README.md`: PLAN row (this file) next to the MADR row; MADR row
   already present, status flips to `accepted` when the owner approves.
3. `make check-records` and `npx --yes markdownlint-cli2@0.23.2` clean.
4. `scripts/go-precheck.sh` on every changed `.go` file; `make lint` if the
   toolchain is installed, else note the skip in the PR description.
5. Live check (manual, recording output in the PR): fresh scratch DB, run
   `get_metrics` twice 30 s apart; `db_misses` flat, `empty_scans` advancing
   by exactly the number of scan operations performed.

## Deviation protocol

Any discovery that forces a change to the MADR (e.g. a counter site the grep
missed, or `forEachTimeIndexValue` proving infeasible) stops the phase. The
MADR is amended first — Decision Outcome or consequences — then the PLAN, then
code. Never the reverse. Bucketing semantics are decided; changing them is a
MADR amendment, not an implementation detail.

## Rollback

* Revert the commits for Phases 1–4. No data migration exists to undo —
  counters are in-memory, the wire fields are additive, and the on-disk
  format, index schema and record layout are untouched.
* After rollback, `empty_scans` disappears from payloads; consumers ignore
  absent fields (JSON) so dashboards degrade to exactly today's behaviour.
* The TTL path reverts to `ListSessions` + decode; correctness is unaffected,
  only the 10 s decode cost returns.
* If rollback happens mid-phase (Phase 1 landed without 2–4), revert Phase 1
  as one unit; counters are self-contained.

## Completion Criteria

* Every MADR state-table row is pinned by a named, passing test listed in
  Phase 4; `go test ./...` green; `-race` run of the Phase-4 regex green.
* `grep -n 'dbMisses.Add' internal/memory/badger.go` returns exactly the
  `Get` and `GetBatch` sites; `grep -n 'cacheMisses.Add' internal/memory/badger.go`
  returns nothing; `grep -rn 'emptyScans.Add' internal/memory/badger.go` lists
  only the intended sites (3 scan sites + 6 search sites).
* `get_metrics` output contains `empty_scans`; snapshot JSON contains
  `analytics.empty_scans`; UDP payload contains `empty_scans`; dashboard shows
  the new row; `docs/guides/dashboard-and-observability.md` matches reality.
* `make check-records` and markdownlint exit 0; `docs/README.md` index lists
  the PLAN; the MADR status is `accepted` and the PLAN records its execution
  (dates, commands, deviations) per the records convention.
* Two consecutive live `get_metrics` calls 30 s apart show `db_misses`
  unchanged — the acceptance signal the whole exercise exists for.

## Execution record

Executed 2026-12-19. Status after execution: implemented.

Commits: none made by the executor; changes are in the working tree.

### Phase 1 — counters (done, with one deviation)

* `emptyScans atomic.Uint64` added beside the other counters; `GetEmptyScans()`
  added; `GetTelemetry` signature unchanged as planned.
* `dbMisses` sites removed from `GetRecent`, `ListKeys`, `ListSessions`, and
  the three search paths; zero-result scan sites now increment `emptyScans`.
* `dbHits` per-record increments on scans removed (including `ListKeys`).
* `GetBatch` now counts one `dbMisses` per absent or corrupt key.
* **Deviation 1:** `SearchSessions`' fallback path double-counted (inner
  `ListSessions` empty-scan increment plus its own zero-result increment).
  The outer increment is now guarded by `len(candidates) > 0` — when the inner
  scan already counted, the outer path does not count again. Preserves
  "one emptyScan per scan that finds nothing".
* **Deviation 2:** `CacheMetrics` gained `EmptyScans` (`empty_scans`) because
  the `serve.go` `cache metrics` log line consumes that struct; without it the
  new field had no carrier. Same additive JSON shape as the rest.

### Phase 2 — TTL horizon (done)

* New `forEachTimeIndexValue` in `internal/memory/indexkey.go` (index-only,
  `PrefetchValues=false`, decodes the hex timestamp component).
* New pure `ttlHorizonBucket(now, updated, purge)` in `badger.go` implementing
  the MADR's cumulative semantics exactly; `GetTTLHorizon` reimplemented on the
  index scan; no record decodes, no counter movement. Behaviour for
  `GetTTLHorizon` callers unchanged apart from the removal of the scan counters.

### Phase 3 — wire format (done)

`MetricPayload.EmptyScans` (UDP), `AnalyticsStats.EmptyScans` (snapshot JSON),
`get_metrics` structured map + `- Empty Scans:` text line, `serve.go` log line,
dashboard rows (live + recorded). Guide table updated
(`docs/guides/dashboard-and-observability.md`). `cache_misses` is now
always zero and documented as unused; `cache_hits` keeps per-result meaning.

### Phase 4 — tests (done)

New `internal/memory/emptyscans_test.go` (13 tests incl. table-driven boundary
and bucket tests), two tests in `internal/telemetry/snapshot_test.go`, one in
`internal/server/server_test.go`. All MADR state-table rows are pinned; the
overdue case is pinned at the pure-function level because the store cannot
backdate `UpdatedAt` through the public API (noted in the MADR-derived test
names).

One test authoring bug fixed during execution: the initial
`TestGetTTLHorizonOverdueSessionsCountInEveryBucket` used parameters that made
the session non-overdue (48h old vs 30d purge); the function was correct, the
test was wrong. Fixed by using a 48h age against a 24h purge.

### Phase 5 — gates (done)

* `go build ./...`, `go vet ./...`, `gofmt` clean (two files reformatted).
* `go test ./...` — all packages pass; `-race` on the new/affected tests passes.
* `scripts/go-precheck.sh` on changed files: pre-existing golint findings in
  `internal/telemetry/udp.go:16` and `:58` (present on the base tree, verified
  via `git stash`), none introduced.
* `make check-records` → clean; markdownlint → 0 issues.
* Live acceptance (scratch binary, stdio MCP, scratch `MCP_RECALL_DBPATH`,
  throwaway `TMPDIR` for the singleton lock; the user's running instance on
  47669 was not touched): `remember` + two `list` (namespace=sessions) calls,
  then `get_metrics` twice: `DB Misses: 0` stable, `Empty Scans` advanced
  0 → 2 by exactly the number of empty scans, unchanged across the no-op third
  call. Snapshot JSON carries `analytics.empty_scans`.

### Not done / observed

* `.gitignore` modification predates this work (not ours; left alone).
* No commit, tag, or push made — awaiting the owner's instruction.
* `cache_misses` remains on the wire with zero increments, deliberately, for
  consumer compatibility.
