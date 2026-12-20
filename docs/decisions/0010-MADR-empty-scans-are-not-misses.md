---
status: "accepted"
date: 2026-12-19
decision-makers: maccavelli
consulted: maccavelli
informed: maccavelli
---

# 0010-MADR: Count database misses only for absent point lookups, not for empty scans

## Context and Problem Statement

Recall exposes a `db_misses` counter through four surfaces: the MCP `get_metrics`
tool (`internal/server/server.go:869` and the text rendering at `server.go:919`),
the UDP telemetry payload (`internal/telemetry/udp.go:35`), the persisted
snapshot (`internal/telemetry/snapshot.go:40`), and the terminal dashboard
(`cmd/mcp-server-recall/dashboard_views.go`, rows "BadgerDB Key Misses").

On 2026-12-19 the running server reported `DB Hits: 0 | Misses: 21366` with a
`sessions` namespace containing **zero** records and all other namespaces
empty except `memories: 7`. Investigation (read-only, this tree at the same
date) shows the counter is not measuring what its name claims. It is fed by
three distinct paths, only one of which is a lookup:

1. `Get` (`internal/memory/badger.go:1269`) — increments `dbMisses` only on
   `badger.ErrKeyNotFound` (`badger.go:1290`), and `dbHits` on success
   (`badger.go:1295`). This is a genuine miss.
2. `GetRecent` (`badger.go:1916`), `ListKeys` (`badger.go:1947`) and
   `ListSessions` (`badger.go:2005`) — each increments `dbMisses` once whenever
   the scan yields **zero records** (`badger.go:1939`, `:1964`, `:2051`), and
   `dbHits` once **per record** otherwise.
3. An internal telemetry path that runs every 10 seconds regardless of load:
   `StartTelemetryLoop` ticks `WriteSnapshot` (`internal/telemetry/snapshot.go:134-147`),
   which calls `GetTTLHorizon` (`snapshot.go:230`); `handleGetMetrics` also calls
   `GetTTLHorizon` on every `get_metrics` request (`server.go:801`).
   `GetTTLHorizon` (`badger.go:202`) is implemented as
   `ListSessions(ctx, "", "", "", "", "", 0)`. With an empty `sessions` domain
   every invocation lands on `badger.go:2051` and increments `dbMisses` by one.
   The same path increments `dbHits` once **per session record** when sessions
   exist, so the inflation is not limited to the empty case.

Magictools polls `get_metrics` on its dashboard snapshot cycle
(`internal/client/snapshot_helpers.go:48-68`, invoked from
`health_monitor.go`, nominal period ~30 s) and its recall-hydration pass lists
sessions per configured server (`internal/intelligence/hydrator_recall_helpers.go`).
Every one of those calls funnels into path 3. Arithmetically, six 10-second
telemetry ticks per minute plus ~2 get_metrics polls per minute account for the
observed magnitude (~21k over ~29.7 h of app uptime, in-memory counters reset
on restart). The magictools watchdog `ping` is **not** a contributor: the ping
is rejected at the protocol layer before reaching the store, and no DB code
runs.

So: an empty-but-healthy scan of an empty domain increments "misses". The
metric is a false positive generator, and the internal TTL probe additionally
decodes every session record twice per 10 s (once in the snapshot writer, once
per `get_metrics`) purely to compute an expiry histogram, at
O(sessions) work per call, paying a `json.Unmarshal` per record via
`forEachIndexedRecord` → `loadRecordFromTxn` (`internal/memory/indexkey.go:202-232`).

The same defect shape exists one layer out: `Search` (`badger.go:1341`, `:1396`),
`SearchDomain`/`SearchStandards` (`badger.go:2994`, `:3056`) and `SearchSessions`
(`badger.go:2114`, `:2151`) increment `cacheMisses` when a search legitimately
returns zero documents. `GetBatch` (`badger.go:2630`) counts nothing at all —
not hits, not misses — so partial batch lookups are invisible. No test in the
repository pins any of these counters. No consumer anywhere (magictools
dashboard `dashboard_views_mid.go`, recall's own dashboard, UDP payload,
snapshot JSON) uses the miss value for alerting, thresholding, or control flow;
they render it as a delta row. The cost of redefining the semantics is therefore
display-only.

## Decision Drivers

* A miss counter that fires on healthy empty-state reads is worse than no
  counter: it trains operators to ignore it and trains them wrong.
* Internal telemetry probes must not move the counters they report. A system
  cannot measure itself through the path it observes.
* Semantics must stay legible to a future reader: one counter, one meaning.
  redis/memcached define a miss as a lookup of an absent key; nothing defines
  an empty `SCAN` as a miss. SQL treats `SELECT` returning zero rows as a
  successful statement, not an error class.
* Consumers are display-only today; the wire format must remain backward
  compatible anyway, because magictools and older dashboards decode it.
* The TTL horizon exists to answer "what must be purged soon"; its buckets
  must read as cumulative horizons, or the number is unactionable.
* The fix must not regress the `get_metrics` hot path — it is called by
  magictools on a timer and currently re-decodes the session set per call.
* Repo convention: behavior-changing decisions are MADRs; the index-key design
  of 0006-MADR is what makes a cheap TTL probe possible and must be reused, not
  duplicated.

## Considered Options

1. **Do nothing; document the quirk.** Add a note to the dashboard and
   `docs/architecture.md` saying "misses include empty scans".
2. **Bypass the counters only for the internal TTL probe.** Give the telemetry
   path its own scan that does not touch `dbHits`/`dbMisses`, leave the MCP
   list paths counting empty scans as misses.
3. **Fix the semantics: point lookups miss, empty scans do not; add an explicit
   `empty_scans` counter; scan the time index by key alone for the TTL probe.**
   Apply the same rule to the search-side `cacheMisses` and make `GetBatch`
   account its misses. (Chosen.)
4. **Replace the hand-rolled counters with an OpenTelemetry metrics pipeline**
   (`counter` instruments, per-operation labels).
5. **Rate-limit or EWMA-smooth the miss counters** so empty-scan spikes are
   damped rather than removed.

## Decision Outcome

Chosen option: **Option 3 — misses mean absent keys, empty scans get their own counter, and the TTL probe reads the index, not the records.**

Concretely:

1. **`dbMisses` is reserved for absent point lookups.** Incremented only in
   `Get` on `ErrKeyNotFound` (unchanged) and in `GetBatch` for each requested
   key that is absent or unreadable (currently uncounted — this closes the
   gap in the other direction). `GetRecent`, `ListKeys` and `ListSessions`
   stop incrementing `dbMisses` on an empty result and stop incrementing
   `dbHits` per record; per-record hit counting on scans conflates "rows
   returned" with cache-hit economics.
2. **New monotonic counter `emptyScans`** incremented exactly where those
   `dbMisses` increments were removed (zero-result scans), emitted as
   `empty_scans` in: `MetricPayload` (UDP), `AnalyticsStats` (snapshot JSON),
   the `get_metrics` structured map and text output, and both dashboards.
   The signal "how often do we scan and find nothing" is preserved — under a
   name that says what it is — instead of being deleted.
3. **The search-side mirror is fixed in the same change.** `cacheMisses` stops
   incrementing on zero-result searches; those go to a shared `emptyScans`
   counter (same counter, all zero-result scans; no per-caller label, to keep
   cardinality at one). `cacheHits` keeps its per-result meaning to avoid
   silently changing the meaning of a second metric.
4. **`GetTTLHorizon` is reimplemented as an index-only scan.** The time index
   stores `UpdatedAt` as a fixed-width hex component
   (`encodeTimeValue`, `internal/memory/indexkey.go`, per
   0006-MADR), and `decodeIndexKey` already returns it. A new internal
   iterator over `indexPrefix(DomainSessions, kindTime, "")` decodes the
   16-hex timestamp component and buckets it into h24/h7d/h30d — no record
   decode, no `forEachIndexedRecord`, no counters touched, no `ListSessions`
   call. `ForEachIndexKey` precedent exists (`forEachIndexKey`,
   `indexkey.go:173`); a small variant that yields the time component is
   added next to it. The bucketing semantics are decided below, not merely
   carried over.
5. **Wire format is additive only.** `empty_scans` is new; `db_misses`,
   `db_hits`, `cache_hits`, `cache_misses` keep their names and keep meaning
   "now including an accurate definition for misses". Magictools requires no
   change; its dashboard delta column goes flat, which is the point.
6. **Counters remain in-memory and unsampled.** No persistence, no migration.
   Restart resets them; that is already true today and is not changed here.
7. **No dependency, no API contract break, no on-disk format change.**

### TTL horizon bucket semantics (decided here, not carried over)

The three horizons h24/h7d/h30d are **cumulative**: h24 counts sessions whose
`UpdatedAt` is within 24 h of the purge deadline **or already past it**; every
such session also counts in h7d, and sessions also within 7 days count in h30d.
Equivalently: h30d is the set of sessions expiring within 30 days, h7d the
subset expiring within 7, h24 the subset expiring within 24 — each superset
including everything the narrower bucket contains, because "already overdue"
is within every horizon by definition.

This is not the status quo preserved by inertia; it is the reading that makes
the metric actionable for its actual consumer (the operator deciding whether
to run a purge now or wait), it matches how the numbers are presented beside
each other, and it is the only reading in which h24 can never be empty while
h7d and h30d are populated by overdue records. The alternative — exclusive
buckets (overdue gets its own bucket, or counts only in h24) — was considered
and rejected: it changes the meaning of all three published fields with no
correctness benefit, and it hides overdue volume from the widest-horizon
number that operators actually watch.

Overdue sessions therefore count in h24, h7d and h30d **by decision**, and that
is pinned by test (`TestGetTTLHorizonOverdueSessionsCountInEveryBucket`), not
arrived at by accident. Bucketing is by absolute delta against `now` at scan
time; `UpdatedAt` is the indexed value. A record with a future `UpdatedAt`
counts in no bucket, also pinned by test.

### State table

One row per input/state this change can meet. "Pinned by" names the test that
locks the row; the PLAN owns writing them.

| State / input | Outcome | Pinned by |
|---|---|---|
| `Get` on absent key | `dbMisses` +1 | `TestGetMissingKeyIncrementsDBMissOnly` |
| `Get` on present key | `dbHits` +1, `dbMisses` +0 | existing + extended `Get` tests |
| `GetBatch` with 3 keys, 1 absent, 1 corrupt | `dbMisses` +2, no error | `TestGetBatchCountsPerAbsentKey` |
| `GetRecent` / `ListKeys` / `ListSessions` on an empty domain | `dbMisses` +0, `emptyScans` +1, zero records | `TestEmptyScansDoNotCountAsMisses` |
| Same scans with N records present | `emptyScans` +0; no `dbHits` per-record increment (see consequences) | same test |
| `list_sessions` MCP call on empty sessions namespace | `dbMisses` +0, `emptyScans` +1 | `TestListSessionsEmptyCountsEmptyScan` |
| `get_metrics` on empty store | counters unchanged by the call itself | `TestGetMetricsDoesNotSelfCount` |
| 10 s telemetry snapshot tick on empty store | counters unchanged | `TestSnapshotDoesNotSelfCount` |
| `Search` / `SearchDomain` / `SearchSessions` with zero results | `cacheMisses` +0, `emptyScans` +1 | `TestZeroResultSearchCountsEmptyScan` |
| `GetTTLHorizon` with sessions present and absent | correct h24/h7d/h30d bucketing; zero counter movement | `TestGetTTLHorizonBucketsWithoutRecordDecode`, `TestGetTTLHorizonMovesNoCounters` |
| Concurrent empty scans from N goroutines | `emptyScans` == N (atomic add), no lost updates | `TestEmptyScansConcurrent` |
| Snapshot JSON / UDP payload consumer ignoring unknown fields | `empty_scans` present, old fields intact | `TestSnapshotCarriesEmptyScans` |
| Restart between snapshots | counters reset; `empty_scans` present from first snapshot | covered by existing restart behavior; no new state |
| Session `UpdatedAt` already past the purge deadline | counts in h24, h7d and h30d (cumulative horizons, decided above) | `TestGetTTLHorizonOverdueSessionsCountInEveryBucket` |
| Session `UpdatedAt` within 7 days but past 24 h | counts in h7d and h30d, not h24 | `TestGetTTLHorizonBuckets` table cases |
| Session `UpdatedAt` in the future | counts in no bucket | `TestGetTTLHorizonBuckets` table cases |
| Session `UpdatedAt` exactly at a bucket boundary | boundary is inclusive of the wider bucket (within-24h includes exactly-24h) | `TestGetTTLHorizonBucketBoundaries` |

Open rows: none. If review finds one, status stays `proposed`.

## Consequences

* Good, because `db_misses` becomes a trustworthy signal again: nonzero means
  "someone asked for a key that does not exist", which is actionable (caller
  bug, stale reference, or attack) instead of "it is currently 03:12".
* Good, because the internal telemetry loop stops mutating what it measures;
  `get_metrics` becomes safe to poll.
* Good, because the TTL probe drops from O(sessions) record decodes per call
  (×2 per 10 s) to one index scan with no decodes — the 10-second telemetry
  tick stops being the most expensive query the store runs.
* Good, because `db_hits` loses its per-record scan inflation, so the hit side
  of the ratio becomes meaningful alongside it.
* Good, because `GetBatch` stops being a blind spot.
* Good, because the empty-scan signal is preserved under an honest name rather
  than deleted.
* Neutral, because `empty_scans` is a new wire field: old consumers ignore it
  (JSON), and the UDP struct is additive.
* Neutral, because per-record `dbHits` on scans disappear. Anyone diffing
  absolute counter values across the change will see a discontinuity at the
  upgrade boundary; there is no persisted baseline to preserve (counters are
  process-local), so nothing migrates.
* Bad, because `cache_misses` keeps its name while its zero-result increments
  move to `empty_scans`; a reader comparing old dashboards against new ones
  must know this MADR exists. Mitigated by the dashboard row label.
* Bad, because the semantics of `db_hits`/`cache_hits` are now asymmetric
  (point lookup = 1 per op; scan = 0). This is deliberate — "rows returned"
  was never a hit rate — but it is a behaviour change and is called out here.
* Neutral, because the bucketing rule is now explicit and pinned by tests
  rather than implicit in the fallthrough order of an `if` chain; no operator-
  visible number changes.
* Note: `GetTTLHorizon` remains O(sessions) in index entries; only an
  aggregate index could make it O(1), which is out of scope.

## Confirmation

* `go test ./...` green, including the new tests named in the state table.
* `go test -race -run 'EmptyScan|TTLHorizon|GetBatch|GetMetrics|Snapshot' ./...`
  green.
* `make check-records` and `make markdownlint` pass (docs changes in the same
  change).
* Live check on a scratch store: open the dashboard, run `get_metrics` twice
  30 s apart, and observe `db_misses` flat and `empty_scans` advancing by the
  number of scan operations performed. This is a manual acceptance step in the
  PLAN, not a unit test.
* Grep gate: `dbMisses.Add` appears exactly at the `Get` and `GetBatch` sites
  and nowhere else; `cacheMisses.Add` does not appear on any empty-result path.

## Pros and Cons of the Options

### Option 1 — Do nothing; document the quirk

* Good, because zero code churn.
* Bad, because a metric that fires on a healthy empty store trains operators
  to ignore it; the next real miss storm is invisible.
* Bad, because the `GetTTLHorizon` record-decode cost every 10 s stays.

### Option 2 — Bypass counters only for the TTL probe

* Good, because it fixes the dominant poll without touching public semantics.
* Good, because smallest possible diff.
* Bad, because every empty MCP `list_sessions` / `get_metrics`-adjacent call
  still poisons `db_misses`; the fix treats the loudest caller, not the class.
* Bad, because the counters would depend on which caller reached the code —
  two identical scans counting differently is worse than either consistent rule.

### Option 3 — Misses mean absent keys; empty scans counted separately (chosen)

* Good, because one rule, uniformly applied, no caller-dependent behaviour.
* Good, because it fixes cause (semantics) and cost (TTL probe) together.
* Neutral, because it touches both counter families and both dashboards.
* Bad, because it is the largest of the three code options; the PLAN phases it
  to keep each step green.

### Option 4 — OpenTelemetry metrics pipeline

* Good, because industry-standard instruments and export paths.
* Bad, because the repo deliberately hand-rolls counters and atomic gauges;
  introducing OTel for one semantic fix is a dependency and architecture change
  this decision does not need and the repo's dependency policy (a MADR per new
  dependency) would rightly resist.
* Bad, because it still leaves the definition of "miss" undecided — the
  semantics fix is orthogonal and mandatory either way.

### Option 5 — Rate-limit or EWMA the counters

* Good, because dashboards become smooth.
* Bad, because it hides the defect instead of removing it and loses monotonicity,
  which breaks the delta math the dashboards already do (`dbDeltaStr`).

## More Information

Verified at this tree (2026-12-19), file:line:

* `internal/memory/badger.go:1290` — `dbMisses` on `ErrKeyNotFound` (keep).
* `internal/memory/badger.go:1939, :1964, :2051` — `dbMisses` on empty scans (remove).
* `internal/memory/badger.go:202` — `GetTTLHorizon`, implemented as
  `ListSessions(ctx, "", ...)`; called from `server.go:801` (`handleGetMetrics`)
  and `internal/telemetry/snapshot.go:230` (10 s loop, `snapshot.go:134-147`).
* `internal/memory/badger.go:2384, :2408` — time index stores `UpdatedAt`
  (`encodeTimeValue`, `internal/memory/indexkey.go`), which is what
  `GetTTLHorizon` buckets on; `decodeIndexKey` (`indexkey.go:146`) returns it.
  An index-only scan is therefore sufficient.
* `internal/memory/badger.go:1341, :1396` (`Search`), `:2114, :2151`
  (`SearchSessions`), `:2994, :3056` (`SearchDomain`) — `cacheMisses` on
  zero-result searches.
* `internal/memory/badger.go:2630` — `GetBatch` counts neither hits nor misses.
* Counters: `internal/memory/badger.go:83-86`, read via `GetTelemetry`
  (`badger.go:111`), exposed at `internal/server/server.go:144-146` (telemetry
  payload), `server.go:869` (structured `get_metrics`), `server.go:919` (text),
  `internal/telemetry/udp.go:33-36`, `internal/telemetry/snapshot.go:38-42,245`,
  and `cmd/mcp-server-recall/dashboard_views.go` (hot-state rows) and
  `cmd/mcp-server-recall/serve.go` (`cache metrics` log line).
* Magictools consumer: `mcp-server-magictools/internal/client/snapshot_helpers.go:48`
  (`fetchRecallDBMetrics`) and `internal/client/health_monitor.go`; the only
  render site is `dashboard_views_mid.go:273`. No thresholds, no alerts.
* The magictools watchdog `ping` is unrelated: pings are rejected at the
  protocol layer before reaching the store; no code path from `ping` to
  `badger.go` exists.
* Counter inaccuracy magnitude observed: `db_misses = 21366` with
  `sessions: 0`, `memories: 7`, over ~29.7 h app uptime, counters in-memory.
* No test in the repository references `dbMisses`, `cacheMisses`, or
  `GetTTLHorizon`'s counter effects (verified by search).
* Related records: `0006-MADR-domain-scoped-secondary-indexes.md` — the index
  key design this decision leans on for the key-only TTL scan.
* Implementation is tracked in the paired PLAN once approved; this MADR does
  not authorize code changes.
