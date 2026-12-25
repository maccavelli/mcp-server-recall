package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/maccavelli/mcp-server-recall/internal/memory"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Tests for 0016-MADR-get-queries-all-namespaces.md. Each test names the
// state-table row it pins.

const nsAll = "all"

// seedRecord saves one record whose content is "content-<key>".
func seedRecord(t *testing.T, fx *schemaFixture, key, domain string, tags ...string) {
	t.Helper()
	if _, err := fx.store.Save(fx.ctx, "title-"+key, key, "content-"+key, "cat", tags, domain, 0); err != nil {
		t.Fatalf("seed %s in %s: %v", key, domain, err)
	}
}

// writeDynamicNamespaces writes the dynamic namespace cache that
// AuthorizedNamespaces merges into the configured list.
func writeDynamicNamespaces(t *testing.T, fx *schemaFixture, names ...string) {
	t.Helper()
	dir := fx.rs.cfg.AppConfigDir()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(names)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".recall-dynamic-namespaces.json"), b, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, n := range names {
		if !slices.Contains(fx.rs.cfg.AuthorizedNamespaces(), n) {
			t.Fatalf("fixture: %q not in AuthorizedNamespaces after writing the cache", n)
		}
	}
}

// structuredMap decodes a result's StructuredContent through JSON, so a
// direct handler result and a wire result read the same way.
func structuredMap(t *testing.T, res *mcp.CallToolResult) map[string]any {
	t.Helper()
	if res == nil {
		t.Fatal("nil result")
	}
	raw, err := json.Marshal(res.StructuredContent)
	if err != nil {
		t.Fatal(err)
	}
	m := map[string]any{}
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatalf("structured content is not an object: %s", raw)
	}
	return m
}

// resultData returns the result's data object, failing when it has none.
func resultData(t *testing.T, res *mcp.CallToolResult) map[string]any {
	t.Helper()
	data, ok := structuredMap(t, res)[fieldData].(map[string]any)
	if !ok {
		t.Fatalf("result has no data object: IsError=%v %s", res.IsError, callContentText(res))
	}
	return data
}

// resultEntries returns data.entries as key -> record object.
func resultEntries(t *testing.T, res *mcp.CallToolResult) map[string]map[string]any {
	t.Helper()
	out := map[string]map[string]any{}
	raw, _ := resultData(t, res)[fieldEntries].(map[string]any)
	for k, v := range raw {
		rec, ok := v.(map[string]any)
		if !ok {
			t.Fatalf("entry %q is not an object: %v", k, v)
		}
		out[k] = rec
	}
	return out
}

// resultMissing returns data.missing as strings.
func resultMissing(t *testing.T, res *mcp.CallToolResult) []string {
	t.Helper()
	var out []string
	raw, _ := resultData(t, res)[fieldMissing].([]any)
	for _, v := range raw {
		s, _ := v.(string)
		out = append(out, s)
	}
	return out
}

// sortedKeys lists a map's keys in order, for messages and comparisons.
func sortedKeys(m map[string]map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

// getWire calls get through the stdio MCP client.
func getWire(t *testing.T, fx *schemaFixture, args map[string]any) *mcp.CallToolResult {
	t.Helper()
	res, err := fx.callTool("get", args)
	if err != nil {
		t.Fatalf("get %v: %v", args, err)
	}
	return res
}

func strPtr(s string) *string { return &s }

// S2: memories and a key on a full endpoint take handleRecall.
func TestGetMemoriesByKey(t *testing.T) {
	fx := newSchemaFixture(t)
	seedRecord(t, fx, "mem-key", memory.DomainMemories)
	seedRecord(t, fx, "std-key", memory.DomainStandards)

	res := getWire(t, fx, map[string]any{"namespace": nsMemories, "key": "mem-key"})
	if res.IsError || !strings.Contains(callContentText(res), "content-mem-key") {
		t.Errorf("S2 memories key: want the record's content, got IsError=%v %s", res.IsError, callContentText(res))
	}
	res = getWire(t, fx, map[string]any{"namespace": nsMemories, "key": "std-key"})
	if !res.IsError || !strings.Contains(callContentText(res), "belongs to the standards domain") {
		t.Errorf("S2 standards key under memories: want IsError naming the standards domain, got IsError=%v %s", res.IsError, callContentText(res))
	}
	res = getWire(t, fx, map[string]any{"namespace": nsMemories, "key": "absent-key"})
	if !res.IsError || !strings.Contains(callContentText(res), "memory not found") {
		t.Errorf("S2 missing key: want IsError with memory not found, got IsError=%v %s", res.IsError, callContentText(res))
	}
}

// S3: memories and keys return only memories records.
func TestGetBatchMemories(t *testing.T) {
	fx := newSchemaFixture(t)
	seedRecord(t, fx, "mem-key", memory.DomainMemories)
	seedRecord(t, fx, "std-key", memory.DomainStandards)

	res := getWire(t, fx, map[string]any{"namespace": nsMemories, "keys": []string{"mem-key", "std-key"}})
	if res.IsError {
		t.Fatalf("S3 memories batch: unexpected IsError: %s", callContentText(res))
	}
	if got := sortedKeys(resultEntries(t, res)); !slices.Equal(got, []string{"mem-key"}) {
		t.Errorf("S3 memories batch entries = %v, want [mem-key]", got)
	}
	if got := resultMissing(t, res); !slices.Equal(got, []string{"std-key"}) {
		t.Errorf("S3 memories batch missing = %v, want [std-key]", got)
	}
}

// S4: memories and a query scan the memories domain, an empty filter included.
func TestGetAttributesMemories(t *testing.T) {
	fx := newSchemaFixture(t)
	seedRecord(t, fx, "mem-a", memory.DomainMemories, "t1")
	seedRecord(t, fx, "mem-b", memory.DomainMemories)
	seedRecord(t, fx, "std-a", memory.DomainStandards, "t1")

	cases := []struct {
		name  string
		query map[string]any
		want  []string
	}{
		{"tag", map[string]any{"tags": []string{"t1"}}, []string{"mem-a"}},
		{"empty", map[string]any{}, []string{"mem-a", "mem-b"}},
	}
	for _, tc := range cases {
		res := getWire(t, fx, map[string]any{"namespace": nsMemories, "query": tc.query})
		if res.IsError {
			t.Errorf("S4 %s: unexpected IsError: %s", tc.name, callContentText(res))
			continue
		}
		if got := sortedKeys(resultEntries(t, res)); !slices.Equal(got, tc.want) {
			t.Errorf("S4 %s: memories query entries = %v, want %v", tc.name, got, tc.want)
		}
	}
}

// S5: all and a key return the record from any domain with its domain.
func TestGetAllByKey(t *testing.T) {
	fx := newSchemaFixture(t)
	seedRecord(t, fx, "mem-k", memory.DomainMemories)
	seedRecord(t, fx, "std-k", memory.DomainStandards)

	for key, domain := range map[string]string{"mem-k": memory.DomainMemories, "std-k": memory.DomainStandards} {
		res := getWire(t, fx, map[string]any{"namespace": nsAll, "key": key})
		if res.IsError {
			t.Errorf("S5 all key %s: unexpected IsError: %s", key, callContentText(res))
			continue
		}
		data := resultData(t, res)
		rec, _ := data["record"].(map[string]any)
		if data[fieldKey] != key || data[fieldDomain] != domain || rec == nil || rec[fieldContent] != "content-"+key {
			t.Errorf("S5 all key %s: data = %v, want key, domain %s and the record", key, data, domain)
		}
	}
	res := getWire(t, fx, map[string]any{"namespace": nsAll, "key": "absent-k"})
	if !res.IsError {
		t.Errorf("S5 all missing key: want IsError, got %s", callContentText(res))
	}
}

// S6: all and keys return every found record; misses are listed.
func TestGetAllByKeys(t *testing.T) {
	fx := newSchemaFixture(t)
	seedRecord(t, fx, "m1", memory.DomainMemories)
	seedRecord(t, fx, "s1", memory.DomainStandards)
	seedRecord(t, fx, "x1", memory.DomainSessions)

	res := getWire(t, fx, map[string]any{"namespace": nsAll, "keys": []string{"m1", "s1", "x1", "nope", "s1"}})
	if res.IsError {
		t.Fatalf("S6 all keys: unexpected IsError: %s", callContentText(res))
	}
	if got := sortedKeys(resultEntries(t, res)); !slices.Equal(got, []string{"m1", "s1", "x1"}) {
		t.Errorf("S6 all keys entries = %v, want [m1 s1 x1]", got)
	}
	if got := resultMissing(t, res); !slices.Equal(got, []string{"nope"}) {
		t.Errorf("S6 all keys missing = %v, want [nope]", got)
	}
	if got := resultData(t, res)[fieldFound]; got != float64(3) {
		t.Errorf("S6 all keys found = %v, want 3", got)
	}
	res = getWire(t, fx, map[string]any{"namespace": nsAll, "keys": []string{""}})
	if !res.IsError {
		t.Errorf("S6 all keys with an empty key: want IsError, got %s", callContentText(res))
	}
}

// S7, S20: all and a query fan out over every domain, memories included,
// with no truncation.
func TestGetAllByAttributes(t *testing.T) {
	fx := newSchemaFixture(t)
	seedRecord(t, fx, "fan-mem", memory.DomainMemories, "shared")
	seedRecord(t, fx, "fan-std", memory.DomainStandards, "shared")
	seedRecord(t, fx, "fan-ses", memory.DomainSessions, "shared")
	seedRecord(t, fx, "fan-other", memory.DomainProjects, "other")

	res := getWire(t, fx, map[string]any{"namespace": nsAll, "query": map[string]any{"tags": []string{"shared"}}})
	if res.IsError {
		t.Fatalf("S7 all query: unexpected IsError: %s", callContentText(res))
	}
	want := []string{"fan-mem", "fan-ses", "fan-std"}
	if got := sortedKeys(resultEntries(t, res)); !slices.Equal(got, want) {
		t.Errorf("S7 all query entries = %v, want %v", got, want)
	}
	if got := resultData(t, res)[fieldFound]; got != float64(3) {
		t.Errorf("S7 all query found = %v, want 3", got)
	}
}

// S8: all with a query that holds no filter fails before any scan.
func TestGetAllRejectsEmptyQuery(t *testing.T) {
	fx := newSchemaFixture(t)
	empty := map[string]*AttributeQuery{
		"empty_object":        {},
		"tag_match_mode_only": {TagMatchMode: "any"},
		"empty_tags":          {Tags: []string{}},
		"empty_session_id":    {SessionID: strPtr("")},
	}
	for name, q := range empty {
		res, _, err := fx.rs.handleUniversalGet(fx.ctx, nil, UniversalGetInput{Namespace: nsAll, Query: q})
		if err == nil || !strings.Contains(err.Error(), "requires at least one filter") {
			t.Errorf("S8 %s: want the no-filter error, got err=%v res=%v", name, err, res)
		}
	}
	res, _, err := fx.rs.handleUniversalGet(fx.ctx, nil, UniversalGetInput{Namespace: nsAll, Query: &AttributeQuery{Tags: []string{""}}})
	if err != nil || res == nil || res.IsError {
		t.Errorf("S8 tags [\"\"] is a filter: want success, got err=%v res=%v", err, res)
	}
}

// S9: all with no selector keeps the strictly-required error.
func TestGetAllRequiresSelector(t *testing.T) {
	fx := newSchemaFixture(t)
	for name, in := range map[string]UniversalGetInput{
		"bare":               {Namespace: nsAll},
		"top_level_session":  {Namespace: nsAll, SessionID: strPtr("sess-1")},
		"top_level_empty_id": {Namespace: nsAll, SessionID: strPtr("")},
	} {
		_, _, err := fx.rs.handleUniversalGet(fx.ctx, nil, in)
		if err == nil || !strings.Contains(err.Error(), "strictly required") {
			t.Errorf("S9 %s: want the strictly-required error, got %v", name, err)
		}
	}
}

// S10: key and keys together are refused first, on every namespace.
func TestGetRejectsKeyAndKeys(t *testing.T) {
	fx := newSchemaFixture(t)
	for _, ns := range []string{nsAll, nsMemories, nsStandards} {
		_, _, err := fx.rs.handleUniversalGet(fx.ctx, nil, UniversalGetInput{Namespace: ns, Key: "a", Keys: []string{"b"}})
		if err == nil || !strings.Contains(err.Error(), "mutually exclusive") {
			t.Errorf("S10 %s: want the mutual-exclusion error, got %v", ns, err)
		}
	}
}

// S12: the batch limit applies under all and memories.
func TestGetBatchOverLimitIncludesAll(t *testing.T) {
	fx := newSchemaFixture(t)
	keys := make([]string, 17) // the fixture's MaxBatchSize is 16
	for i := range keys {
		keys[i] = fmt.Sprintf("k%02d", i)
	}
	for _, ns := range []string{nsAll, nsMemories} {
		res, _, err := fx.rs.handleUniversalGet(fx.ctx, nil, UniversalGetInput{Namespace: ns, Keys: keys})
		if err != nil || res == nil || !res.IsError || !strings.Contains(callContentText(res), "exceeds maximum") {
			t.Errorf("S12 %s: want an IsError batch-limit result, got err=%v res=%v", ns, err, res)
		}
	}
}

// S13: the fan-out checks the context before each domain, so a cancel between
// domains fails the call even when every later domain is empty.
func TestGetAllAttributeCancel(t *testing.T) {
	t.Run("between_domains", func(t *testing.T) {
		fx := newSchemaFixture(t)
		seedRecord(t, fx, "only-mem", memory.DomainMemories, "c")
		ctx, cancel := context.WithCancel(fx.ctx)
		defer cancel()
		scans := 0
		scan := func(ctx context.Context, domain string, q *memory.AttributeQuery) (map[string]*memory.Record, error) {
			scans++
			found, err := fx.store.GetByAttributes(ctx, domain, q)
			cancel() // after the first domain
			return found, err
		}
		found, err := fanOutAttributeScan(ctx, fx.rs.fanOutDomains(), &memory.AttributeQuery{Tags: []string{"c"}}, scan)
		if !errors.Is(err, context.Canceled) || found != nil {
			t.Errorf("S13 cancel between domains: want context.Canceled and a nil map, got err=%v found=%v (scans %d)", err, found, scans)
		}
		if scans != 1 {
			t.Errorf("S13 cancel between domains: %d scans ran, want 1", scans)
		}
	})
	t.Run("handler_precancelled", func(t *testing.T) {
		fx := newSchemaFixture(t)
		ctx, cancel := context.WithCancel(fx.ctx)
		cancel()
		res, _, err := fx.rs.handleUniversalGet(ctx, nil, UniversalGetInput{Namespace: nsAll, Query: &AttributeQuery{Tags: []string{"c"}}})
		if err != nil || res == nil || !res.IsError || !strings.Contains(callContentText(res), "context canceled") {
			t.Errorf("S13 pre-cancelled all query on an empty store: want an IsError cancel result, got err=%v res=%v", err, res)
		}
	})
}

// S14: a dynamic authorized namespace is in the all fan-out.
func TestGetAllIncludesDynamicNamespace(t *testing.T) {
	fx := newSchemaFixture(t)
	writeDynamicNamespaces(t, fx, "custom_ns")
	seedRecord(t, fx, "dyn-1", "custom_ns", "dyn")

	res, _, err := fx.rs.handleUniversalGet(fx.ctx, nil, UniversalGetInput{Namespace: nsAll, Query: &AttributeQuery{Tags: []string{"dyn"}}})
	if err != nil || res == nil || res.IsError {
		t.Fatalf("S14 all query: want success, got err=%v res=%v", err, res)
	}
	if got := sortedKeys(resultEntries(t, res)); !slices.Equal(got, []string{"dyn-1"}) {
		t.Errorf("S14 all query over a dynamic namespace: entries = %v, want [dyn-1]", got)
	}
}

// S17: a named namespace keeps its handler's domain check and never shows the
// other domain's content.
func TestGetNamedNamespaceWrongDomain(t *testing.T) {
	fx := newSchemaFixture(t)
	seedRecord(t, fx, "mem-secret", memory.DomainMemories)

	want := map[string]string{
		nsStandards: "is not a standards record (domain: memories)",
		nsProjects:  "is not a projects record (domain: memories)",
		nsSessions:  "belongs to domain 'memories', not requested domain 'sessions'",
	}
	for ns, text := range want {
		res, _, err := fx.rs.handleUniversalGet(fx.ctx, nil, UniversalGetInput{Namespace: ns, Key: "mem-secret"})
		if err != nil || res == nil || !res.IsError {
			t.Errorf("S17 %s: want an IsError result, got err=%v res=%v", ns, err, res)
			continue
		}
		got := callContentText(res)
		if !strings.Contains(got, text) || strings.Contains(got, "content-mem-secret") {
			t.Errorf("S17 %s: want %q and no record content, got %s", ns, text, got)
		}
	}
}

// S19: the miss and error shapes under all.
func TestGetAllMissShapes(t *testing.T) {
	fx := newSchemaFixture(t)

	t.Run("bad_input", func(t *testing.T) {
		res, _, err := fx.rs.handleUniversalGet(fx.ctx, nil, UniversalGetInput{Namespace: nsAll, Query: &AttributeQuery{}})
		if err == nil || res != nil {
			t.Errorf("S19 bad input: want a Go error and no result, got err=%v res=%v", err, res)
		}
	})
	t.Run("single_miss", func(t *testing.T) {
		res, _, err := fx.rs.handleUniversalGet(fx.ctx, nil, UniversalGetInput{Namespace: nsAll, Key: "absent"})
		if err != nil || res == nil || !res.IsError {
			t.Errorf("S19 single-key miss: want an IsError result, got err=%v res=%v", err, res)
		}
	})
	t.Run("batch_miss", func(t *testing.T) {
		res, _, err := fx.rs.handleUniversalGet(fx.ctx, nil, UniversalGetInput{Namespace: nsAll, Keys: []string{"absent"}})
		if err != nil || res == nil || res.IsError {
			t.Fatalf("S19 batch miss: want success, got err=%v res=%v", err, res)
		}
		if got := resultMissing(t, res); !slices.Equal(got, []string{"absent"}) {
			t.Errorf("S19 batch miss: missing = %v, want [absent]", got)
		}
	})
	t.Run("attribute_miss", func(t *testing.T) {
		res, _, err := fx.rs.handleUniversalGet(fx.ctx, nil, UniversalGetInput{Namespace: nsAll, Query: &AttributeQuery{Tags: []string{"no-such-tag"}}})
		if err != nil || res == nil || res.IsError {
			t.Fatalf("S19 attribute miss: want success, got err=%v res=%v", err, res)
		}
		if got := resultData(t, res)[fieldFound]; got != float64(0) {
			t.Errorf("S19 attribute miss: found = %v, want 0", got)
		}
	})
	t.Run("cancel", func(t *testing.T) {
		ctx, cancel := context.WithCancel(fx.ctx)
		cancel()
		res, _, err := fx.rs.handleUniversalGet(ctx, nil, UniversalGetInput{Namespace: nsAll, Query: &AttributeQuery{Tags: []string{"x"}}})
		if err != nil || res == nil || !res.IsError || !strings.Contains(callContentText(res), "context canceled") {
			t.Errorf("S19 cancel: want an IsError result naming the cancellation, got err=%v res=%v", err, res)
		}
	})
}

// S22: every result under all carries the record's domain.
func TestGetAllResultCarriesDomain(t *testing.T) {
	fx := newSchemaFixture(t)
	seeds := map[string]string{
		"dom-mem": memory.DomainMemories,
		"dom-std": memory.DomainStandards,
		"dom-ses": memory.DomainSessions,
	}
	for key, domain := range seeds {
		seedRecord(t, fx, key, domain, "dom")
	}

	t.Run("key", func(t *testing.T) {
		for key, domain := range seeds {
			res := getWire(t, fx, map[string]any{"namespace": nsAll, "key": key})
			if got := resultData(t, res)[fieldDomain]; got != domain {
				t.Errorf("S22 key %s: data.domain = %v, want %s", key, got, domain)
			}
		}
	})
	check := func(t *testing.T, res *mcp.CallToolResult) {
		t.Helper()
		entries := resultEntries(t, res)
		if len(entries) != len(seeds) {
			t.Errorf("S22: %d entries, want %d", len(entries), len(seeds))
		}
		for key, rec := range entries {
			if rec[fieldDomain] != seeds[key] {
				t.Errorf("S22 entry %s: domain = %v, want %s", key, rec[fieldDomain], seeds[key])
			}
		}
	}
	t.Run("keys", func(t *testing.T) {
		check(t, getWire(t, fx, map[string]any{"namespace": nsAll, "keys": []string{"dom-mem", "dom-std", "dom-ses"}}))
	})
	t.Run("query", func(t *testing.T) {
		check(t, getWire(t, fx, map[string]any{"namespace": nsAll, "query": map[string]any{"tags": []string{"dom"}}}))
	})
}

// S23: a deleted record is missing on every all path.
func TestGetAllSkipsDeletedRecords(t *testing.T) {
	fx := newSchemaFixture(t)
	// Delete removes memories records only, so the records live there.
	seedRecord(t, fx, "del-1", memory.DomainMemories, "gone")
	seedRecord(t, fx, "keep-1", memory.DomainMemories, "gone")
	if err := fx.store.Delete(fx.ctx, "del-1"); err != nil {
		t.Fatal(err)
	}

	res := getWire(t, fx, map[string]any{"namespace": nsAll, "key": "del-1"})
	if !res.IsError || !strings.Contains(callContentText(res), "not found") {
		t.Errorf("S23 deleted key: want IsError not found, got IsError=%v %s", res.IsError, callContentText(res))
	}
	res = getWire(t, fx, map[string]any{"namespace": nsAll, "keys": []string{"del-1"}})
	if res.IsError || !slices.Equal(resultMissing(t, res), []string{"del-1"}) || len(resultEntries(t, res)) != 0 {
		t.Errorf("S23 deleted key in a batch: want it missing, got %s", callContentText(res))
	}
	res = getWire(t, fx, map[string]any{"namespace": nsAll, "query": map[string]any{"tags": []string{"gone"}}})
	if res.IsError {
		t.Fatalf("S23 query: unexpected IsError: %s", callContentText(res))
	}
	if got := sortedKeys(resultEntries(t, res)); !slices.Equal(got, []string{"keep-1"}) {
		t.Errorf("S23 query after delete: entries = %v, want [keep-1]", got)
	}
}
