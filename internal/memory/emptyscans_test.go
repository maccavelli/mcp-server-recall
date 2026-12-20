package memory

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/maccavelli/mcp-server-recall/internal/config"
)

func newEmptyScansTestStore(t *testing.T) *MemoryStore {
	t.Helper()
	store, err := NewMemoryStore(context.Background(), t.TempDir(), "", 0, config.New("test").BatchSettings())
	if err != nil {
		t.Fatalf("failed to create store: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	return store
}

func counters(s *MemoryStore) (cacheHits, cacheMisses, dbHits, dbMisses, emptyScans uint64) {
	cacheHits, cacheMisses, dbHits, dbMisses = s.GetTelemetry()
	emptyScans = s.GetEmptyScans()
	return
}

func TestGetMissingKeyIncrementsDBMissOnly(t *testing.T) {
	store := newEmptyScansTestStore(t)
	_, cacheHits0, dbHits0, dbMisses0, empty0 := counters(store)

	if _, err := store.Get(context.Background(), "definitely-not-a-key"); err == nil {
		t.Fatal("expected error for missing key")
	}

	cacheHits, _, dbHits, dbMisses, emptyScans := counters(store)
	_ = cacheHits0
	if dbMisses-dbMisses0 != 1 {
		t.Errorf("dbMisses delta = %d, want 1", dbMisses-dbMisses0)
	}
	if dbHits != dbHits0 {
		t.Errorf("dbHits changed on miss: %d -> %d", dbHits0, dbHits)
	}
	if emptyScans != empty0 {
		t.Errorf("emptyScans changed on point lookup miss: %d -> %d", empty0, emptyScans)
	}
	_ = cacheHits
}

func TestGetPresentKeyIncrementsDBHitOnly(t *testing.T) {
	store := newEmptyScansTestStore(t)
	ctx := context.Background()
	if _, err := store.Save(ctx, "title", "hit-key", "content", "cat", nil, "", 0); err != nil {
		t.Fatalf("save: %v", err)
	}

	_, _, dbHits0, dbMisses0, empty0 := counters(store)
	if _, err := store.Get(ctx, "hit-key"); err != nil {
		t.Fatalf("get: %v", err)
	}
	_, _, dbHits, dbMisses, emptyScans := counters(store)
	if dbHits-dbHits0 != 1 {
		t.Errorf("dbHits delta = %d, want 1", dbHits-dbHits0)
	}
	if dbMisses != dbMisses0 {
		t.Errorf("dbMisses changed on hit: %d -> %d", dbMisses0, dbMisses)
	}
	if emptyScans != empty0 {
		t.Errorf("emptyScans changed on hit: %d -> %d", empty0, emptyScans)
	}
}

func TestGetBatchCountsPerAbsentKey(t *testing.T) {
	store := newEmptyScansTestStore(t)
	ctx := context.Background()
	if _, err := store.Save(ctx, "t1", "batch-a", "a", "cat", nil, "", 0); err != nil {
		t.Fatalf("save: %v", err)
	}
	if _, err := store.Save(ctx, "t2", "batch-b", "b", "cat", nil, "", 0); err != nil {
		t.Fatalf("save: %v", err)
	}

	_, _, _, dbMisses0, empty0 := counters(store)

	found, missing, err := store.GetBatch(ctx, []string{"batch-a", "batch-b"})
	if err != nil {
		t.Fatalf("GetBatch: %v", err)
	}
	if len(found) != 2 || len(missing) != 0 {
		t.Fatalf("found=%d missing=%v", len(found), missing)
	}
	if _, _, _, dbMisses, empty := counters(store); dbMisses != dbMisses0 || empty != empty0 {
		t.Errorf("all-present batch moved counters: dbMisses %d->%d emptyScans %d->%d", dbMisses0, dbMisses, empty0, empty)
	}

	found, missing, err = store.GetBatch(ctx, []string{"batch-a", "nope-1", "nope-2"})
	if err != nil {
		t.Fatalf("GetBatch: %v", err)
	}
	if len(found) != 1 || len(missing) != 2 {
		t.Fatalf("found=%d missing=%v", len(found), missing)
	}
	if _, _, _, dbMisses, empty := counters(store); dbMisses != dbMisses0+2 || empty != empty0 {
		t.Errorf("absent keys: dbMisses %d->%d (want +2), emptyScans %d->%d (want +0)", dbMisses0, dbMisses, empty0, empty)
	}
}

func TestEmptyScansDoNotCountAsMisses(t *testing.T) {
	store := newEmptyScansTestStore(t)
	ctx := context.Background()

	_, _, _, dbMisses0, empty0 := counters(store)

	// GetRecent on empty store
	got, err := store.GetRecent(ctx, 5)
	if err != nil || len(got) != 0 {
		t.Fatalf("GetRecent on empty store: len=%d err=%v", len(got), err)
	}

	// ListKeys on empty store
	count := 0
	keysSeq, err := store.ListKeys(ctx)
	if err != nil {
		t.Fatalf("ListKeys: %v", err)
	}
	for range keysSeq {
		count++
	}
	if count != 0 {
		t.Fatalf("ListKeys returned %d keys on empty store", count)
	}

	// ListSessions on empty store
	sessions := 0
	sessionsSeq, err := store.ListSessions(ctx, "", "", "", "", "", 10)
	if err != nil {
		t.Fatalf("ListSessions: %v", err)
	}
	for range sessionsSeq {
		sessions++
	}
	if sessions != 0 {
		t.Fatalf("ListSessions returned %d records on empty store", sessions)
	}

	_, _, _, dbMisses, emptyScans := counters(store)
	if dbMisses != dbMisses0 {
		t.Errorf("dbMisses moved on empty scans: %d -> %d", dbMisses0, dbMisses)
	}
	if emptyScans != empty0+3 {
		t.Errorf("emptyScans delta = %d, want 3", emptyScans-empty0)
	}
}

func TestListSessionsEmptyCountsEmptyScan(t *testing.T) {
	store := newEmptyScansTestStore(t)
	ctx := context.Background()

	_, _, _, dbMisses0, empty0 := counters(store)
	sessSeq, err := store.ListSessions(ctx, "", "", "", "", "", 10)
	if err != nil {
		t.Fatalf("ListSessions: %v", err)
	}
	for range sessSeq {
	}
	_, _, _, dbMisses, emptyScans := counters(store)
	if dbMisses != dbMisses0 {
		t.Errorf("dbMisses moved on empty session scan: %d -> %d", dbMisses0, dbMisses)
	}
	if emptyScans != empty0+1 {
		t.Errorf("emptyScans delta = %d, want 1", emptyScans-empty0)
	}
}

func TestEmptyScansWithRecordsPresent(t *testing.T) {
	store := newEmptyScansTestStore(t)
	ctx := context.Background()
	if _, err := store.Save(ctx, "m", "mem-1", "memory content", "cat", nil, "", 0); err != nil {
		t.Fatalf("save memory: %v", err)
	}
	if _, err := store.Save(ctx, "s", "sess-1", "session content", "cat", nil, DomainSessions, 0); err != nil {
		t.Fatalf("save session: %v", err)
	}

	_, _, _, dbMisses0, empty0 := counters(store)

	got, err := store.GetRecent(ctx, 5)
	if err != nil || len(got) != 1 {
		t.Fatalf("GetRecent: len=%d err=%v", len(got), err)
	}
	keysSeq2, err := store.ListKeys(ctx)
	if err != nil {
		t.Fatalf("ListKeys: %v", err)
	}
	for range keysSeq2 {
	}
	sessSeq, err := store.ListSessions(ctx, "", "", "", "", "", 10)
	if err != nil {
		t.Fatalf("ListSessions: %v", err)
	}
	for range sessSeq {
	}

	_, _, _, dbMisses, emptyScans := counters(store)
	if emptyScans != empty0 {
		t.Errorf("emptyScans moved on non-empty scans: %d -> %d", empty0, emptyScans)
	}
	if dbMisses != dbMisses0 {
		t.Errorf("dbMisses moved on non-empty scans: %d -> %d", dbMisses0, dbMisses)
	}
}

func TestZeroResultSearchCountsEmptyScan(t *testing.T) {
	store := newEmptyScansTestStore(t)
	ctx := context.Background()

	_, cacheMisses0, _, dbMisses0, empty0 := counters(store)

	// Bleve is not initialised in tests, so Search takes the badger fallback path.
	n := 0
	searchSeq, err := store.Search(ctx, "zzz-no-such-term-zzz", "", 5)
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	for range searchSeq {
		n++
	}
	if n != 0 {
		t.Fatalf("expected zero results, got %d", n)
	}
	m := 0
	sSearchSeq, err := store.SearchSessions(ctx, "", "zzz-no-such-term-zzz", "", "", "", "", 5)
	if err != nil {
		t.Fatalf("SearchSessions: %v", err)
	}
	for range sSearchSeq {
		m++
	}
	d := 0
	stdSeq, err := store.SearchStandards(ctx, SearchDomainQuery{Query: "zzz-no-such-term-zzz", Limit: 5})
	if err != nil {
		t.Fatalf("SearchStandards: %v", err)
	}
	for range stdSeq {
		d++
	}
	if n+m+d != 0 {
		t.Fatalf("expected zero results across searches, got %d", n+m+d)
	}

	_, cacheMisses, _, dbMisses, emptyScans := counters(store)
	if cacheMisses != cacheMisses0 {
		t.Errorf("cacheMisses moved on zero-result searches: %d -> %d", cacheMisses0, cacheMisses)
	}
	if emptyScans != empty0+3 {
		t.Errorf("emptyScans delta = %d, want 3", emptyScans-empty0)
	}
	if dbMisses != dbMisses0 {
		t.Errorf("dbMisses moved on zero-result searches: %d -> %d", dbMisses0, dbMisses)
	}
}

func TestEmptyScansConcurrent(t *testing.T) {
	store := newEmptyScansTestStore(t)
	_, _, _, _, empty0 := counters(store)

	const workers = 50
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			seq, err := store.ListSessions(context.Background(), "", "", "", "", "", 10)
			if err != nil {
				return
			}
			for range seq {
			}
		}()
	}
	wg.Wait()

	_, _, _, _, emptyScans := counters(store)
	if emptyScans-empty0 != workers {
		t.Errorf("emptyScans delta = %d, want %d", emptyScans-empty0, workers)
	}
}

func TestGetTTLHorizonMovesNoCounters(t *testing.T) {
	store := newEmptyScansTestStore(t)
	ctx := context.Background()

	before := func() [5]uint64 {
		cacheHits, cacheMisses, dbHits, dbMisses, emptyScans := counters(store)
		return [5]uint64{cacheHits, cacheMisses, dbHits, dbMisses, emptyScans}
	}

	b := before()
	_, _, _ = store.GetTTLHorizon(ctx, 30)
	a := before()
	if a != b {
		t.Errorf("GetTTLHorizon on empty store moved counters: %v -> %v", b, a)
	}

	if _, err := store.Save(ctx, "s", "sess-ttl", "session content", "cat", nil, DomainSessions, 0); err != nil {
		t.Fatalf("save: %v", err)
	}
	b = before()
	_, _, _ = store.GetTTLHorizon(ctx, 30)
	a = before()
	if a != b {
		t.Errorf("GetTTLHorizon on non-empty store moved counters: %v -> %v", b, a)
	}
}

func TestGetTTLHorizonOverdueSessionsCountInEveryBucket(t *testing.T) {
	now := time.Now()
	updated := now.Add(-48 * time.Hour)
	h24, h7d, h30d := ttlHorizonBucket(now, updated, 24*time.Hour)
	if h24 != 1 || h7d != 1 || h30d != 1 {
		t.Errorf("overdue session buckets = (%d,%d,%d), want (1,1,1)", h24, h7d, h30d)
	}
}

func TestGetTTLHorizonBuckets(t *testing.T) {
	now := time.Now()
	purge := 100 * 24 * time.Hour
	cases := []struct {
		name    string
		updated time.Time
		want    [3]int
	}{
		{"overdue", now.Add(-200 * 24 * time.Hour), [3]int{1, 1, 1}},
		{"within 24h", now.Add(-(100*24 - 1) * time.Hour), [3]int{1, 1, 1}},
		{"one hour out", now.Add(-(100*24 - 1) * time.Hour), [3]int{1, 1, 1}},
		{"25h out", now.Add(-(100*24 - 25) * time.Hour), [3]int{0, 1, 1}},
		{"within 7d", now.Add(-(100*24 - 24*6) * time.Hour), [3]int{0, 1, 1}},
		{"within 30d", now.Add(-(100*24 - 24*20) * time.Hour), [3]int{0, 0, 1}},
		{"beyond 30d", now.Add(time.Hour), [3]int{0, 0, 0}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h24, h7d, h30d := ttlHorizonBucket(now, tc.updated, purge)
			if got := [3]int{h24, h7d, h30d}; got != tc.want {
				t.Errorf("buckets = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestGetTTLHorizonBucketBoundaries(t *testing.T) {
	now := time.Now()
	purge := 100 * 24 * time.Hour
	cases := []struct {
		name string
		d    time.Duration
		want [3]int
	}{
		{"exactly 24h", 24 * time.Hour, [3]int{1, 1, 1}},
		{"just past 24h", 24*time.Hour + time.Nanosecond, [3]int{0, 1, 1}},
		{"exactly 7d", 7 * 24 * time.Hour, [3]int{0, 1, 1}},
		{"just past 7d", 7*24*time.Hour + time.Nanosecond, [3]int{0, 0, 1}},
		{"exactly 30d", 30 * 24 * time.Hour, [3]int{0, 0, 1}},
		{"just past 30d", 30*24*time.Hour + time.Nanosecond, [3]int{0, 0, 0}},
		{"exactly zero (due now)", 0, [3]int{1, 1, 1}},
		{"one nanosecond overdue", -time.Nanosecond, [3]int{1, 1, 1}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			updated := now.Add(-(purge - tc.d))
			h24, h7d, h30d := ttlHorizonBucket(now, updated, purge)
			if got := [3]int{h24, h7d, h30d}; got != tc.want {
				t.Errorf("buckets = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestGetTTLHorizonBucketsWithoutRecordDecode(t *testing.T) {
	store := newEmptyScansTestStore(t)
	ctx := context.Background()
	if _, err := store.Save(ctx, "s", "sess-horizon", "session content", "cat", nil, DomainSessions, 0); err != nil {
		t.Fatalf("save: %v", err)
	}
	before := func() (uint64, uint64, uint64, uint64, uint64) { return counters(store) }

	_, _, _, dbMisses0, empty0 := before()

	// purgeDays=0 makes every session overdue: all three buckets must report 1.
	h24, h7d, h30d := store.GetTTLHorizon(ctx, 0)
	if h24 != 1 || h7d != 1 || h30d != 1 {
		t.Errorf("buckets = (%d,%d,%d), want (1,1,1)", h24, h7d, h30d)
	}
	_, _, _, dbMisses, emptyScans := before()
	if dbMisses != dbMisses0 || emptyScans != empty0 {
		t.Errorf("horizon scan moved counters: dbMisses %d->%d emptyScans %d->%d", dbMisses0, dbMisses, empty0, emptyScans)
	}
}
