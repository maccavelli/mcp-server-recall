---
status: "accepted"
date: 2026-12-19
decision-makers: maccavelli
consulted: maccavelli
informed: maccavelli
---

# 0011-MADR: Bump badger, bleve and the OpenTelemetry modules

## Context and Problem Statement

The dependency manifest pins `github.com/dgraph-io/badger/v4 v4.9.1` and
`github.com/blevesearch/bleve/v2 v2.6.0`, both behind their latest patch
releases, and `go.opentelemetry.io/otel` at v1.43.0 (with `otel/sdk` already
behind at v1.37.0). A `govulncheck ./...` scan on 2026-12-19 (Go 1.27.5,
vuln db of the day) reports **one symbol-level vulnerability affecting this
codebase** and two package-level, all in the otel family:

* **GO-2026-6974** — `AttributeValueLengthLimit` bypass via U+FFFD runes in
  `go.opentelemetry.io/otel/sdk`; module `go.opentelemetry.io/otel/trace`
  v1.43.0, fixed in **v1.47.0**. Symbol trace in this tree:
  `internal/memory/badger.go:1521` — `MemoryStore.VacuumSessions` calls
  `badger.DB.Flatten`, which reaches `trace.autoSpan.SetAttributes`.
  This is on a live code path (vacuum runs on demand and from the GC
  trigger).
* **GO-2026-6975** (package-level) — memory-allocation amplification in W3C
  baggage parsing, `go.opentelemetry.io/otel`, fixed in v1.47.0.
* **GO-2026-5158** (package-level) — baggage parsing no longer caps raw
  header length, fixed in v1.44.0.

Two further package/module-level findings exist outside the otel family,
both in `golang.org/x/text` v0.37.0: **GO-2026-5970** (infinite loop in
`golang.org/x/text`, fixed v0.39.0) and **GO-2026-6629** (`x/text/secure/precis`
panic, fixed v0.41.0), plus module-level `x/net` advisories fixed in
v0.64.0 (see Consequences — deliberately out of scope).

Independently of vulnerabilities, the two storage libraries have shipped
data-integrity fixes that this repository consumes directly:

* badger v4.9.3 — value-log GC no longer resurrects deleted keys (#2310).
* badger v4.9.4 — the compactor no longer resurrects previously deleted
  records (#2278); `DropPrefix`/`DropAll` no longer lose acknowledged writes
  (#2313); v4.9.2 fixed an L0→L0 compaction clamp (#2296) and a
  read-only-open path. This repo exercises `db.Flatten` (`badger.go:629`,
  `:1520`, `:1772`) — the compaction path the resurrection fixes land in —
  and deletes records routinely (vacuum, purge, domain delete).
* bleve v2.6.1–2.6.4 — index-metadata files are written only when a writer is
  registered (previously a zero-ID file could be written), a race between
  `Close` and in-flight searches is fixed, and hits may now be collected
  early when the request cannot observe more than `From+Size` matches
  (`TotalRelation: "gte"` added to `SearchResult`).

The repository rule is that dependency changes are recorded in a MADR. The
previous instance of that is 0007-MADR (toolchain bump for a CVE).

All statements below were verified by actually performing the bump in a
throwaway copy of the tree on 2026-12-19: `go get`, `go mod tidy`,
`go build ./...`, `go test ./...` (all packages pass, ~45 s), and
`govulncheck -show verbose ./...` (**0 vulnerabilities found, including
package- and module-level findings**). Nothing in the repository has been
changed yet; the scratch copy was discarded.

## Decision Drivers

* No known-vulnerable code paths: a live path (`VacuumSessions → Flatten`)
  currently reaches GO-2026-6974.
* Data integrity of the LSM/value-log compaction path this codebase relies on
  for GC and vacuuming.
* Changes must be additive; no API migration may be required.
* Minimal, reviewable diff: one commit, `go.mod`/`go.sum` only, no source
  changes unless the compiler demands them (it did not).
* govulncheck at zero findings is a simple, enforceable post-condition.

## Considered Options

1. **Bump badger + bleve only**, leaving otel at v1.43.0.
2. **Bump badger + bleve + the otel family, plus `golang.org/x/text`.**
3. **Option 2 plus `golang.org/x/net` to v0.64.0** to also clear the module-level
   x/net advisories (GO-2026-7052, GO-2026-7051, GO-2026-5025–5029).
4. Do nothing; accept and document.

## Decision Outcome

Chosen option: **Option 2 — bump badger, bleve, the otel family, and
`golang.org/x/text`.**

Concretely (verified working, in this order):

```text
go get github.com/dgraph-io/badger/v4@v4.9.6 \
        github.com/blevesearch/bleve/v2@v2.6.4 \
        go.opentelemetry.io/otel@v1.47.0 \
        go.opentelemetry.io/otel/trace@v1.47.0 \
        go.opentelemetry.io/otel/metric@v1.47.0 \
        go.opentelemetry.io/otel/sdk@v1.47.0
go get golang.org/x/text@v0.41.0
go mod tidy
```

Resolves (verified by post-bump `govulncheck -show verbose ./...` →
"No vulnerabilities found"):

* GO-2026-6974, GO-2026-6975, GO-2026-5158 (otel), GO-2026-5970,
  GO-2026-6629 (x/text).
* Callers: no direct otel imports exist in this repository — the modules are
  pulled in by badger — so the bump is import-graph surgery, not an API
  migration. `badger` requires otel ≥ v1.41.0; v1.47.0 satisfies it.

Transitive consequences of the bleve bump (from its `go.mod`): bleve index
format stays on the zapx v17 line (v17.1.2 → v17.2.5); `bleve_index_api`
v1.3.11 → v1.4.1, `scorch_segment_api/v2` v2.4.7 → v2.4.11, `vellum` v1.2.0 →
v1.2.1, `geo` v0.2.5 → v0.2.8, `go-faiss` v1.1.0 → v1.1.5. `x/net` lands at
v0.55.0 and `x/sys` at v0.48.0 via MVS, without an explicit bump.

Option 3 was rejected: the x/net advisories are module-level findings with no
reachable symbol in this tree, and v0.64.0 is ten minor releases past the v0.55.0
that MVS selects — a much larger jump for zero demonstrated call-site exposure.
If `govulncheck` later reports an x/net symbol-level finding, it gets its own
decision.

`x/text` is included despite being transitive because it is the only
remaining finding source after the core bumps and it clears the scan to zero;
the bump is two minor versions with no API change in the packages bleve uses.

### State table

| State / input | Outcome | Pinned by |
|---|---|---|
| `go build ./...` after bump | compiles unmodified | PLAN Phase 2 |
| Full test suite on bumped tree | all packages pass (verified in scratch) | PLAN Phase 2 |
| Open an existing on-disk DB (badger) | format unchanged; opens clean | PLAN Phase 3 smoke (scratch copy of the data dir) |
| Open an existing bleve index | zapx v17 reads v17.1.2 segments; no reindex forced | PLAN Phase 3 smoke |
| `govulncheck ./...` | 0 symbol-, 0 package-, 0 module-level findings | PLAN Phase 4 |
| `go.mod`/`go.sum` diff | only the modules listed above (+ indirects) | PLAN Phase 1 review |
| Rollback | revert the two files; nothing else touched | PLAN Rollback |
| `total`/`TotalRelation` new field (bleve) | unobserved by this repo; no code reads `Total` | grep gate in PLAN |

Open rows: none.

## Consequences

* Good, because the one reachable vulnerability (GO-2026-6974) is eliminated,
  not merely downgraded in priority.
* Good, because the store's compaction path — the one this repo leans on for
  GC and vacuum — picks up two delete-vs-compaction correctness fixes.
* Good, because the scan returns to zero findings, making a regression visible
  as a diff in `govulncheck` output rather than as noise.
* Good, because `otel/sdk` (currently behind at v1.37.0 while core is v1.43.0)
  is aligned at v1.47.0.
* Neutral, because bleve adds `SearchResult.TotalRelation`; unused here.
* Neutral, because `Total`'s early-stop behaviour can now report a lower-bound
  hit count on very large result sets; this repository neither paginates by
  `Total` nor reads it, so behaviour is unchanged in practice. (Verified:
  no reference to `.Total` on search results outside bleve itself.)
* Bad, because the module cache and CI time grow slightly; no code risk.
* Bad, because one more dependency line to carry — accepted, it is a patch
  line, not a new dependency.
* Not addressed: x/net module-level advisories (Option 3, rejected above);
  `go 1.26.11` / `toolchain go1.27.4` directive is unchanged; `klauspost/compress`
  already current (0007-MADR).

## Confirmation

* PLAN 0011 executed; its gates pass (build, `go test ./...`, scratch-copy
  smoke of open-existing-data-dir, `govulncheck` zero, `make check-records`,
  markdownlint).
* `go.sum` diff confined to the named modules; `go mod verify` clean.

## Pros and Cons of the Options

### Option 1 — badger + bleve only

* Good, because smallest possible diff.
* Bad, because GO-2026-6974 remains reachable via `VacuumSessions → Flatten`;
  the bump would fix storage bugs while leaving the one live vulnerability
  in place. Indefensible for two minutes more of `go get`.

### Option 2 — badger + bleve + otel + x/text (chosen)

* Good, because zero findings, smallest coherent step, verified end-to-end in
  a scratch tree before this record was written.
* Neutral, because it pulls x/text up two minors on behalf of a transitive
  consumer; bleve exercised it in the scratch build and tests passed.
* Bad, because it sets a precedent that "zero findings" is the bar — intended.

### Option 3 — also bump x/net to v0.64.0

* Good, because it silences the remaining module-level advisories.
* Bad, because none are reachable from this import graph (they concern
  `net/http/httputil` reverse proxy and net/idna paths this tree never calls),
  and the jump spans ten minors. Revisit on evidence, not on hygiene alone.

### Option 4 — Do nothing

* Good, because zero churn.
* Bad, because a reachable, published vulnerability and two compaction
  correctness bugs stay live for the sake of one commit.

## More Information

* Scratch-run transcript (discarded tree): `go get` upgraded badger v4.9.1→v4.9.6,
  bleve v2.6.0→v2.6.4, otel family v1.43.0→v1.47.0 (sdk v1.37.0→v1.47.0),
  bleve_index_api v1.3.11→v1.4.1, geo v0.2.5→v0.2.8, go-faiss v1.1.0→v1.1.5,
  scorch_segment_api/v2 v2.4.7→v2.4.11, vellum v1.2.0→v1.2.1,
  zapx/v17 v17.1.2→v17.2.5, x/net v0.54.0→v0.55.0, x/sys v0.47.0→v0.48.0,
  yaml/v3 v3.0.4→v3.0.5, go-logr v1.4.3→v1.4.4, testify v1.11.1→v1.12.1;
  `go mod tidy` then `go get golang.org/x/text@v0.41.0`. Build clean,
  `go test ./...` all packages pass, `govulncheck ./...` → no vulnerabilities
  found; `-show verbose` confirms zero findings at all three levels.
* bleve changelog evidence: `index_meta.go` and `index_impl.go` diffs (read
  from the module cache) show the index-metadata write fix, the Close/read
  race fix, and the `TotalRelation` addition; no zapx major index-format
  change (zapx stays at v17).
* badger changelog evidence: entries for v4.9.2–v4.9.4 quoted in Context;
  the module cache diff additionally touches `levels.go`, `value.go`,
  `db.go`, `table/table.go` (compaction paths), consistent with the above.
* Related records: 0007-MADR (dependency/toolchain bump precedent),
  0010-MADR (unrelated; its PLAN is independent of this change and must not
  be entangled with it).
* This MADR does not authorise edits to `go.mod`/`go.sum`; 0011-PLAN does,
  after approval.
