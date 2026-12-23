package server

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/invopop/jsonschema"

	"github.com/maccavelli/mcplib"

	"github.com/maccavelli/mcp-server-recall/internal/config"
	"github.com/maccavelli/mcp-server-recall/internal/memory"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// schemaFixture is an in-memory MCP server wired the same way the production
// registration path is wired, without telemetry or network listeners. It
// isolates configuration from the host.
type schemaFixture struct {
	t      *testing.T
	srv    *mcp.Server
	rs     *MCPRecallServer
	client *mcp.ClientSession
	store  *memory.MemoryStore
	ctx    context.Context
}

func newSchemaFixture(t *testing.T) *schemaFixture {
	t.Helper()
	tmp := t.TempDir()
	home := filepath.Join(tmp, "home")
	if err := os.MkdirAll(home, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("USERPROFILE", home) // windows user config base
	t.Setenv("APPDATA", filepath.Join(home, "AppData", "Roaming"))
	t.Cleanup(func() {})

	cfg := config.New("t")

	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)

	store, err := memory.NewMemoryStore(ctx, filepath.Join(tmp, "db"), "", 0, config.BatchConfig{MaxBatchSize: 16})
	if err != nil {
		cancel()
		t.Fatal(err)
	}

	rs := &MCPRecallServer{
		mcpServer:     mcp.NewServer(&mcp.Implementation{Name: "recall-test", Version: "0"}, nil),
		store:         store,
		logs:          mcplib.NewLogBuffer(),
		cfg:           cfg,
		stopTelemetry: make(chan struct{}),
	}
	rs.registerTools()

	serverTransport, clientTransport := mcp.NewInMemoryTransports()
	ss, err := rs.mcpServer.Connect(ctx, serverTransport, nil)
	if err != nil {
		cancel()
		_ = store.Close()
		t.Fatal(err)
	}
	cc, err := mcp.NewClient(&mcp.Implementation{Name: "probe", Version: "0"}, nil).Connect(ctx, clientTransport, nil)
	if err != nil {
		cancel()
		_ = store.Close()
		_ = ss.Close()
		t.Fatal(err)
	}

	f := &schemaFixture{t: t, srv: rs.mcpServer, rs: rs, client: cc, store: store, ctx: ctx}
	t.Cleanup(func() {
		_ = cc.Close()
		_ = ss.Close()
		_ = store.Close()
		cancel()
	})
	return f
}

func (f *schemaFixture) toolSchemas() map[string]map[string]any {
	f.t.Helper()
	schemas := map[string]map[string]any{}
	for tool, err := range f.client.Tools(f.ctx, nil) {
		if err != nil {
			f.t.Fatalf("list tools: %v", err)
		}
		raw, err := json.Marshal(tool.InputSchema)
		if err != nil {
			f.t.Fatalf("marshal schema for %s: %v", tool.Name, err)
		}
		var m map[string]any
		if err := json.Unmarshal(raw, &m); err != nil {
			f.t.Fatalf("decode wire schema for %s: %v", tool.Name, err)
		}
		schemas[tool.Name] = m
	}
	return schemas
}

func schemaJSON(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func requiredRoot(m map[string]any) ([]any, bool) {
	r, ok := m["required"]
	if !ok {
		return nil, false
	}
	s, ok := r.([]any)
	if !ok {
		return nil, false
	}
	return s, true
}

var (
	optionalDerivedTools  = []string{"remember", "recall", "forget", "prune_records", "get_metrics", "reload_cache"}
	nonEmptyRequiredTools = map[string][]string{
		"save_to_recall":   {"server_id", "project_id", "outcome", "state_data"},
		"export_records":   {"filename"},
		"import_records":   {"filename"},
		"ingest_files":     {"path"},
		"search":           {"query"},
		"list":             {"namespace"},
		"get":              {"namespace"},
		"delete":           {"namespace"},
		"update_in_recall": {"namespace", "key"},
	}
	expectedRegisteredTools = []string{
		"remember", "recall", "get_metrics", "save_to_recall", "forget",
		"reload_cache", "get_internal_logs", "prune_records", "export_records",
		"import_records", "ingest_files", "search", "list", "get", "delete",
		"update_in_recall",
	}
)

func TestRegisteredToolSchemas(t *testing.T) {
	fx := newSchemaFixture(t)
	schemas := fx.toolSchemas()

	if got := len(schemas); got != len(expectedRegisteredTools) {
		t.Fatalf("registered tool count = %d, want %d (%v)", got, len(expectedRegisteredTools), expectedRegisteredTools)
	}
	for _, name := range expectedRegisteredTools {
		if _, ok := schemas[name]; !ok {
			t.Errorf("registered tool %q missing from tools/list", name)
		}
	}

	t.Run("optional_roots", func(t *testing.T) { checkOptionalRoots(t, schemas) })
	t.Run("preserve_constraints", func(t *testing.T) { checkPreserveConstraints(t, fx, schemas) })
	t.Run("batch_item", func(t *testing.T) { checkBatchItem(t, schemas) })
	t.Run("diagnostic", func(t *testing.T) { checkDiagnostic(t, schemas) })
	t.Run("reload", func(t *testing.T) { checkReload(t, fx) })
}

func checkOptionalRoots(t *testing.T, schemas map[string]map[string]any) {
	t.Helper()
	for _, name := range optionalDerivedTools {
		req, present := requiredRoot(schemas[name])
		if !present {
			t.Errorf("%s: top-level required missing: %s", name, schemaJSON(t, schemas[name]))
			continue
		}
		if req == nil || len(req) != 0 {
			t.Errorf("%s: root required = %v, want empty array", name, req)
		}
		// Re-encode to guarantee the wire form is [], not null.
		if got := string(schemaJSON(t, req)); got != "[]" {
			t.Errorf("%s: required encodes as %s, want []", name, got)
		}
	}
}

// namespaceEnum returns the enum of get's namespace property as []any.
func namespaceEnum(t *testing.T, schema map[string]any) []any {
	t.Helper()
	props, ok := schema["properties"].(map[string]any)
	if !ok {
		t.Fatal("get schema has no properties object")
	}
	ns, ok := props["namespace"].(map[string]any)
	if !ok {
		t.Fatal("get schema has no namespace property")
	}
	gotEnum := []any{}
	switch e := ns["enum"].(type) {
	case []any:
		gotEnum = e
	case []string:
		for _, s := range e {
			gotEnum = append(gotEnum, s)
		}
	default:
		t.Fatalf("get namespace enum has unexpected type %T", ns["enum"])
	}
	return gotEnum
}

func checkPreserveConstraints(t *testing.T, fx *schemaFixture, schemas map[string]map[string]any) {
	t.Helper()
	for name, want := range nonEmptyRequiredTools {
		got, present := requiredRoot(schemas[name])
		if !present {
			t.Fatalf("%s: root required missing", name)
		}
		gotStrings := []string{}
		for _, v := range got {
			s, _ := v.(string)
			gotStrings = append(gotStrings, s)
		}
		if !reflect.DeepEqual(gotStrings, want) {
			t.Errorf("%s required = %v, want %v", name, gotStrings, want)
		}
	}
	// get's enum must mirror the configured namespace list.
	namespaces := fx.rs.cfg.AuthorizedNamespaces()
	if len(namespaces) == 0 {
		t.Fatal("fixture must see a non-empty namespace list")
	}
	gotEnum := namespaceEnum(t, schemas["get"])
	wantEnum := make([]any, 0, len(namespaces))
	for _, n := range namespaces {
		wantEnum = append(wantEnum, n)
	}
	if !reflect.DeepEqual(gotEnum, wantEnum) {
		t.Errorf("get namespace enum = %v, want %v", gotEnum, wantEnum)
	}
}

func checkBatchItem(t *testing.T, schemas map[string]map[string]any) {
	t.Helper()
	raw := schemaJSON(t, schemas["remember"])
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	defs, ok := m["$defs"].(map[string]any)
	if !ok {
		t.Fatal("remember schema missing $defs")
	}
	batch, ok := defs["BatchEntry"].(map[string]any)
	if !ok {
		t.Fatal("remember schema missing $defs.BatchEntry")
	}
	reqRaw, ok := batch["required"]
	if !ok {
		t.Fatal("BatchEntry has no required key")
	}
	got := []string{}
	for _, v := range reqRaw.([]any) {
		got = append(got, v.(string))
	}
	if want := []string{"key", "value"}; !reflect.DeepEqual(got, want) {
		t.Errorf("BatchEntry required = %v, want %v", got, want)
	}
	props, ok := batch["properties"].(map[string]any)
	if !ok {
		t.Fatal("BatchEntry has no properties")
	}
	for _, field := range []string{"created_at", "updated_at"} {
		prop, ok := props[field].(map[string]any)
		if !ok {
			t.Errorf("BatchEntry missing %s property", field)
			continue
		}
		if prop["type"] != "string" || prop["format"] != "date-time" {
			t.Errorf("BatchEntry.%s = %v, want date-time string", field, prop)
		}
	}
	if batch["additionalProperties"] != false {
		t.Errorf("BatchEntry additionalProperties = %v, want false", batch["additionalProperties"])
	}
}

func checkDiagnostic(t *testing.T, schemas map[string]map[string]any) {
	t.Helper()
	schema, ok := schemas["get_internal_logs"]
	if !ok {
		t.Fatal("get_internal_logs missing from tools/list")
	}
	if _, has := schema["required"]; has {
		t.Errorf("get_internal_logs must not have a root required key, got %v", schema["required"])
	}
	props, _ := schema["properties"].(map[string]any)
	if props == nil {
		t.Fatal("get_internal_logs missing properties")
	}
	if _, ok := props["session_id"]; !ok {
		t.Error("get_internal_logs missing session_id")
	}
	maxLines, ok := props["max_lines"].(map[string]any)
	if !ok {
		t.Fatal("get_internal_logs missing max_lines")
	}
	if d, ok := maxLines["default"]; !ok || d != float64(0) {
		t.Errorf("get_internal_logs max_lines default = %v, want 0", maxLines["default"])
	}
}

func checkReload(t *testing.T, fx *schemaFixture) {
	t.Helper()
	before := fx.toolSchemas()
	beforeJSON := map[string][]byte{}
	for name, schema := range before {
		beforeJSON[name] = schemaJSON(t, schema)
	}
	fx.rs.ReloadTools()
	after := fx.toolSchemas()
	for name, want := range beforeJSON {
		got, ok := after[name]
		if !ok {
			t.Errorf("tool %s missing after reload", name)
			continue
		}
		if string(schemaJSON(t, got)) != string(want) {
			t.Errorf("tool %s schema changed across reload with unchanged config", name)
		}
	}
}

type panickingJSONSchema struct{}

func (panickingJSONSchema) JSONSchema() *jsonschema.Schema { panic("intentional schema panic") }

func TestDerivedSchemaFallback(t *testing.T) {
	// Route a panicking schema implementation through the same registration
	// path used by add(). mcplib must recover to the open-object fallback.
	// Registration applies only at registration time; listing the tool is safe.
	cfg := config.New("t")
	_ = cfg
	srv := mcp.NewServer(&mcp.Implementation{Name: "probe", Version: "0"}, nil)
	rs := &MCPRecallServer{mcpServer: srv, cfg: cfg, logs: mcplib.NewLogBuffer()}
	noop := func(ctx context.Context, req *mcp.CallToolRequest, in panickingJSONSchema) (*mcp.CallToolResult, any, error) {
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "ok"}}}, nil, nil
	}
	add(rs, srv, nil, "panicky", "fallback probe", noop)

	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	serverTransport, clientTransport := mcp.NewInMemoryTransports()
	ss, err := srv.Connect(ctx, serverTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ss.Close() }()
	cc, err := mcp.NewClient(&mcp.Implementation{Name: "probe", Version: "0"}, nil).Connect(ctx, clientTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cc.Close() }()

	var found map[string]any
	for tool, err := range cc.Tools(ctx, nil) {
		if err != nil {
			t.Fatal(err)
		}
		if tool.Name != "panicky" {
			continue
		}
		raw, err := json.Marshal(tool.InputSchema)
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(raw, &found); err != nil {
			t.Fatal(err)
		}
	}
	if found == nil {
		t.Fatal("panicky tool missing from tools/list")
	}
	if got, want := found["type"], "object"; got != want {
		t.Errorf("fallback type = %v, want %v", got, want)
	}
	if got, want := found["additionalProperties"], any(true); got != want {
		t.Errorf("fallback additionalProperties = %v, want %v", got, want)
	}
	req, present := requiredRoot(found)
	if !present {
		t.Fatal("fallback schema lacks top-level required")
	}
	if req == nil || len(req) != 0 {
		t.Errorf("fallback required = %v, want []", found["required"])
	}
}

// zeroPropertyInput has no fields, so reflection yields an object schema with
// neither properties nor required. The real add() path must still publish an
// explicit empty required array for it (state S1, synthetic zero-property case).
type zeroPropertyInput struct{}

func TestDerivedSchemaZeroProperty(t *testing.T) {
	cfg := config.New("t")
	srv := mcp.NewServer(&mcp.Implementation{Name: "probe", Version: "0"}, nil)
	rs := &MCPRecallServer{mcpServer: srv, cfg: cfg, logs: mcplib.NewLogBuffer()}
	noop := func(ctx context.Context, req *mcp.CallToolRequest, in zeroPropertyInput) (*mcp.CallToolResult, any, error) {
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "ok"}}}, nil, nil
	}
	add(rs, srv, nil, "zero_props", "zero-property probe", noop)

	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	serverTransport, clientTransport := mcp.NewInMemoryTransports()
	ss, err := srv.Connect(ctx, serverTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ss.Close() }()
	cc, err := mcp.NewClient(&mcp.Implementation{Name: "probe", Version: "0"}, nil).Connect(ctx, clientTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cc.Close() }()

	var found map[string]any
	for tool, err := range cc.Tools(ctx, nil) {
		if err != nil {
			t.Fatal(err)
		}
		if tool.Name != "zero_props" {
			continue
		}
		raw, err := json.Marshal(tool.InputSchema)
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(raw, &found); err != nil {
			t.Fatal(err)
		}
	}
	if found == nil {
		t.Fatal("zero_props tool missing from tools/list")
	}
	if props, has := found["properties"].(map[string]any); has && len(props) != 0 {
		t.Fatalf("fixture must have zero properties, got %v", props)
	}
	req, present := requiredRoot(found)
	if !present {
		t.Fatalf("zero-property schema lacks top-level required: %v", found)
	}
	if req == nil || len(req) != 0 {
		t.Errorf("zero-property required = %v, want []", found["required"])
	}
}

func (f *schemaFixture) callTool(name string, args any) (*mcp.CallToolResult, error) {
	return f.client.CallTool(f.ctx, &mcp.CallToolParams{Name: name, Arguments: args})
}

func callContentText(res *mcp.CallToolResult) string {
	var b strings.Builder
	for _, c := range res.Content {
		if tc, ok := c.(*mcp.TextContent); ok {
			b.WriteString(tc.Text)
		}
	}
	structured, _ := json.Marshal(res.StructuredContent)
	b.Write(structured)
	return b.String()
}

func rememberStored(t *testing.T, store *memory.MemoryStore, key, wantValue string) {
	t.Helper()
	rec, err := store.Get(context.Background(), key)
	if err != nil {
		t.Fatalf("read stored key %q: %v", key, err)
	}
	if rec.Content != wantValue {
		t.Errorf("stored content for %q = %q, want %q", key, rec.Content, wantValue)
	}
	if rec.Domain != memory.DomainMemories {
		t.Errorf("stored domain for %q = %q, want %q", key, rec.Domain, memory.DomainMemories)
	}
}

func TestRememberMCP(t *testing.T) {
	t.Run("single", rememberSingle)
	t.Run("batch_omitted_times", rememberBatchOmittedTimes)
	t.Run("batch_partial_times", rememberBatchPartialTimes)
	t.Run("batch_explicit_times", rememberBatchExplicitTimes)
	t.Run("batch_update", rememberBatchUpdate)
	t.Run("empty_entries_with_single", rememberEmptyEntriesWithSingle)
	t.Run("missing_single_fields", rememberMissingSingleFields)
	t.Run("mixed_modes", rememberMixedModes)
	t.Run("invalid_structure", rememberInvalidStructure)
	t.Run("invalid_batch_values", rememberInvalidBatchValues)
}

func rememberSingle(t *testing.T) {
	fx := newSchemaFixture(t)
	res, err := fx.callTool("remember", map[string]any{"key": "mcp-single", "value": "single-value"})
	if err != nil {
		t.Fatalf("call: %v", err)
	}
	if res.IsError {
		t.Fatalf("unexpected error result: %s", callContentText(res))
	}
	rememberStored(t, fx.store, "mcp-single", "single-value")
}

func rememberBatchOmittedTimes(t *testing.T) {
	fx := newSchemaFixture(t)
	res, err := fx.callTool("remember", map[string]any{
		"entries": []map[string]any{
			{"key": "mcp-batch-1", "value": "v1"},
			{"key": "mcp-batch-2", "value": "v2"},
		},
	})
	if err != nil {
		t.Fatalf("call: %v", err)
	}
	if res.IsError {
		t.Fatalf("unexpected error result: %s", callContentText(res))
	}
	for _, key := range []string{"mcp-batch-1", "mcp-batch-2"} {
		rec, err := fx.store.Get(context.Background(), key)
		if err != nil {
			t.Fatalf("read %q: %v", key, err)
		}
		if rec.CreatedAt.IsZero() || rec.UpdatedAt.IsZero() {
			t.Errorf("%s stored with zero timestamps: created=%v updated=%v", key, rec.CreatedAt, rec.UpdatedAt)
		}
		if rec.Domain != memory.DomainMemories {
			t.Errorf("%s domain = %q, want memories", key, rec.Domain)
		}
	}
}

func rememberBatchPartialTimes(t *testing.T) {
	fx := newSchemaFixture(t)
	created := "2020-05-01T00:00:00Z"
	res, err := fx.callTool("remember", map[string]any{
		"entries": []map[string]any{
			{"key": "mcp-partial-created", "value": "v", "created_at": created},
		},
	})
	if err != nil || res.IsError {
		t.Fatalf("created_at call: %v %s", err, callContentText(res))
	}
	rec, err := fx.store.Get(context.Background(), "mcp-partial-created")
	if err != nil {
		t.Fatal(err)
	}
	if want, _ := time.Parse(time.RFC3339, created); !rec.CreatedAt.Equal(want) {
		t.Errorf("created_at = %v, want %v", rec.CreatedAt, want)
	}
	if rec.UpdatedAt.IsZero() {
		t.Error("updated_at was not defaulted when only created_at was supplied")
	}

	updated := "2021-06-01T00:00:00Z"
	res, err = fx.callTool("remember", map[string]any{
		"entries": []map[string]any{
			{"key": "mcp-partial-updated", "value": "v", "updated_at": updated},
		},
	})
	if err != nil || res.IsError {
		t.Fatalf("updated_at call: %v %s", err, callContentText(res))
	}
	rec, err = fx.store.Get(context.Background(), "mcp-partial-updated")
	if err != nil {
		t.Fatal(err)
	}
	if want, _ := time.Parse(time.RFC3339, updated); !rec.UpdatedAt.Equal(want) {
		t.Errorf("updated_at = %v, want %v", rec.UpdatedAt, want)
	}
	if rec.CreatedAt.IsZero() {
		t.Error("created_at was not defaulted when only updated_at was supplied")
	}
}

func rememberBatchExplicitTimes(t *testing.T) {
	fx := newSchemaFixture(t)
	res, err := fx.callTool("remember", map[string]any{
		"entries": []map[string]any{
			{"key": "mcp-all-times", "value": "v", "created_at": "2019-01-02T03:04:05Z", "updated_at": "2019-01-02T04:05:06Z"},
		},
	})
	if err != nil || res.IsError {
		t.Fatalf("call: %v %s", err, callContentText(res))
	}
	rec, err := fx.store.Get(context.Background(), "mcp-all-times")
	if err != nil {
		t.Fatal(err)
	}
	if want, _ := time.Parse(time.RFC3339, "2019-01-02T03:04:05Z"); !rec.CreatedAt.Equal(want) {
		t.Errorf("created_at = %v, want %v", rec.CreatedAt, want)
	}
	if want, _ := time.Parse(time.RFC3339, "2019-01-02T04:05:06Z"); !rec.UpdatedAt.Equal(want) {
		t.Errorf("updated_at = %v, want %v", rec.UpdatedAt, want)
	}
}

func rememberBatchUpdate(t *testing.T) {
	fx := newSchemaFixture(t)
	first := time.Date(2020, 2, 3, 4, 5, 6, 0, time.UTC)
	res, err := fx.callTool("remember", map[string]any{
		"entries": []map[string]any{
			{"key": "mcp-update-target", "value": "v1", "created_at": first.Format(time.RFC3339), "updated_at": first.Format(time.RFC3339)},
		},
	})
	if err != nil || res.IsError {
		t.Fatalf("seed: %v %s", err, callContentText(res))
	}
	before, err := fx.store.Get(context.Background(), "mcp-update-target")
	if err != nil {
		t.Fatal(err)
	}
	updated := time.Date(2030, 7, 8, 9, 10, 11, 0, time.UTC)
	res, err = fx.callTool("remember", map[string]any{
		"entries": []map[string]any{
			{"key": "mcp-update-target", "value": "v2", "created_at": time.Date(2010, 1, 1, 0, 0, 0, 0, time.UTC).Format(time.RFC3339), "updated_at": updated.Format(time.RFC3339)},
		},
	})
	if err != nil || res.IsError {
		t.Fatalf("update: %v %s", err, callContentText(res))
	}
	after, err := fx.store.Get(context.Background(), "mcp-update-target")
	if err != nil {
		t.Fatal(err)
	}
	if !after.CreatedAt.Equal(before.CreatedAt) {
		t.Errorf("created_at changed on update: was %v, now %v", before.CreatedAt, after.CreatedAt)
	}
	if !after.UpdatedAt.Equal(updated) {
		t.Errorf("updated_at = %v, want %v", after.UpdatedAt, updated)
	}
}

func rememberEmptyEntriesWithSingle(t *testing.T) {
	fx := newSchemaFixture(t)
	res, err := fx.callTool("remember", map[string]any{"key": "mcp-empty-batch", "value": "v", "entries": []any{}})
	if err != nil {
		t.Fatal(err)
	}
	if res.IsError {
		t.Fatalf("unexpected error: %s", callContentText(res))
	}
	rememberStored(t, fx.store, "mcp-empty-batch", "v")
}

func rememberMissingSingleFields(t *testing.T) {
	cases := map[string]map[string]any{
		"empty":       {},
		"key_only":    {"key": "mcp-only-key"},
		"value_only":  {"value": "value"},
		"empty_batch": {"entries": []any{}},
	}
	for name, args := range cases {
		t.Run(name, func(t *testing.T) {
			fx := newSchemaFixture(t)
			res, err := fx.callTool("remember", args)
			if err != nil {
				t.Fatalf("call: %v", err)
			}
			if !res.IsError {
				t.Fatalf("expected tool error, got %s", callContentText(res))
			}
			if !strings.Contains(callContentText(res), "key and value are required") {
				t.Errorf("unexpected error text: %s", callContentText(res))
			}
		})
	}
}

func rememberMixedModes(t *testing.T) {
	cases := map[string]map[string]any{
		"with_key":   {"key": "mcp-mixed-key", "entries": []map[string]any{{"key": "mcp-mixed-item", "value": "v"}}},
		"with_value": {"value": "top-value", "entries": []map[string]any{{"key": "mcp-mixed-item2", "value": "v"}}},
	}
	for name, args := range cases {
		t.Run(name, func(t *testing.T) {
			fx := newSchemaFixture(t)
			res, err := fx.callTool("remember", args)
			if err != nil {
				t.Fatalf("call: %v", err)
			}
			if !res.IsError {
				t.Fatalf("expected error, got %s", callContentText(res))
			}
			if !strings.Contains(callContentText(res), "cannot provide both single and batch fields") {
				t.Errorf("unexpected error: %s", callContentText(res))
			}
			if _, err := fx.store.Get(context.Background(), "mcp-mixed-item"); err == nil {
				t.Error("mixed-mode batch was written for mcp-mixed-item")
			}
		})
	}
}

func rememberInvalidStructure(t *testing.T) {
	cases := map[string]any{
		"wrong_type":         map[string]any{"key": "mcp-bad-type", "value": 123},
		"null_entries":       map[string]any{"entries": nil},
		"unknown_property":   map[string]any{"key": "mcp-bad-unknown", "value": "v", "unexpected": true},
		"missing_item_key":   map[string]any{"entries": []map[string]any{{"value": "v"}}},
		"missing_item_value": map[string]any{"entries": []map[string]any{{"key": "mcp-bad-item"}}},
	}
	for name, args := range cases {
		t.Run(name, func(t *testing.T) {
			fx := newSchemaFixture(t)
			res, err := fx.callTool("remember", args)
			if err != nil {
				t.Fatalf("call: %v", err)
			}
			if !res.IsError {
				t.Fatalf("expected structural rejection, got %s", callContentText(res))
			}
		})
	}
}

func rememberInvalidBatchValues(t *testing.T) {
	fx := newSchemaFixture(t)
	res, err := fx.callTool("remember", map[string]any{
		"entries": []map[string]any{
			{"key": "mcp-bad-time", "value": "v", "created_at": "not-a-date"},
		},
	})
	if err != nil {
		t.Fatalf("call: %v", err)
	}
	if !res.IsError {
		t.Fatalf("expected error for bad timestamp, got %s", callContentText(res))
	}
	if _, err := fx.store.Get(context.Background(), "mcp-bad-time"); err == nil {
		t.Error("bad timestamp entry was stored")
	}

	for name, entry := range map[string]map[string]any{
		"blank_key":   {"key": "   ", "value": "v"},
		"blank_value": {"key": "mcp-blank-value", "value": "   "},
	} {
		res, err := fx.callTool("remember", map[string]any{"entries": []map[string]any{entry}})
		if err != nil {
			t.Fatalf("%s call: %v", name, err)
		}
		if !res.IsError {
			t.Errorf("%s: expected error, got %s", name, callContentText(res))
		}
	}
	if _, err := fx.store.Get(context.Background(), "mcp-blank-value"); err == nil {
		t.Error("blank-value entry was stored")
	}
}

func TestBatchEntryTimestampJSON(t *testing.T) {
	zero := memory.BatchEntry{Key: "k", Value: "v"}
	b, err := json.Marshal(zero)
	if err != nil {
		t.Fatal(err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(b, &decoded); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"created_at", "updated_at"} {
		if _, ok := decoded[key]; ok {
			t.Errorf("zero-time %s was emitted: %s", key, b)
		}
	}
	if decoded["key"] != "k" || decoded["value"] != "v" {
		t.Errorf("required fields missing from marshaled BatchEntry: %s", b)
	}

	created := time.Date(2021, 3, 4, 5, 6, 7, 0, time.UTC)
	updated := time.Date(2022, 8, 9, 10, 11, 12, 0, time.UTC)
	full := memory.BatchEntry{Key: "k", Value: "v", CreatedAt: created, UpdatedAt: updated}
	b, err = json.Marshal(full)
	if err != nil {
		t.Fatal(err)
	}
	decoded = map[string]any{}
	if err := json.Unmarshal(b, &decoded); err != nil {
		t.Fatal(err)
	}
	if got := decoded["created_at"]; got != created.Format(time.RFC3339Nano) {
		t.Errorf("created_at = %v, want %v", got, created.Format(time.RFC3339Nano))
	}
	if got := decoded["updated_at"]; got != updated.Format(time.RFC3339Nano) {
		t.Errorf("updated_at = %v, want %v", got, updated.Format(time.RFC3339Nano))
	}
}
