package server

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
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
	return clientToolSchemas(f.ctx, f.t, f.client)
}

// clientToolSchemas lists a client session's tools and decodes each wire
// input schema.
func clientToolSchemas(ctx context.Context, t *testing.T, cc *mcp.ClientSession) map[string]map[string]any {
	t.Helper()
	schemas := map[string]map[string]any{}
	for tool, err := range cc.Tools(ctx, nil) {
		if err != nil {
			t.Fatalf("list tools: %v", err)
		}
		raw, err := json.Marshal(tool.InputSchema)
		if err != nil {
			t.Fatalf("marshal schema for %s: %v", tool.Name, err)
		}
		var m map[string]any
		if err := json.Unmarshal(raw, &m); err != nil {
			t.Fatalf("decode wire schema for %s: %v", tool.Name, err)
		}
		schemas[tool.Name] = m
	}
	return schemas
}

// connectEndpoint builds a fresh MCP server the way an HTTP endpoint does
// (register is RegisterSafeTools or RegisterSafeToolsInternal), connects an
// in-memory client to it, and returns the client session.
func connectEndpoint(t *testing.T, fx *schemaFixture, register func(*mcp.Server)) *mcp.ClientSession {
	t.Helper()
	srv := mcp.NewServer(&mcp.Implementation{Name: "recall-endpoint-test", Version: "0"}, nil)
	register(srv)
	serverTransport, clientTransport := mcp.NewInMemoryTransports()
	ss, err := srv.Connect(fx.ctx, serverTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	cc, err := mcp.NewClient(&mcp.Implementation{Name: "probe", Version: "0"}, nil).Connect(fx.ctx, clientTransport, nil)
	if err != nil {
		_ = ss.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = cc.Close()
		_ = ss.Close()
	})
	return cc
}

// enumStrings returns get's namespace enum as strings.
func enumStrings(t *testing.T, schema map[string]any) []string {
	t.Helper()
	var out []string
	for _, v := range namespaceEnum(t, schema) {
		s, ok := v.(string)
		if !ok {
			t.Fatalf("enum value %v is not a string", v)
		}
		out = append(out, s)
	}
	return out
}

// S1, S32: the get enum per endpoint (0016-MADR-get-queries-all-namespaces.md).
func TestGetNamespaceEnumPerEndpoint(t *testing.T) {
	fx := newSchemaFixture(t)
	authorized := fx.rs.cfg.AuthorizedNamespaces()
	full := append(slices.Clone(authorized), nsMemories, "all")

	cases := []struct {
		name    string
		schemas func(t *testing.T) map[string]map[string]any
		want    []string
	}{
		{"stdio", func(_ *testing.T) map[string]map[string]any { return fx.toolSchemas() }, full},
		{"internal", func(t *testing.T) map[string]map[string]any {
			return clientToolSchemas(fx.ctx, t, connectEndpoint(t, fx, fx.rs.RegisterSafeToolsInternal))
		}, full},
		{"api", func(t *testing.T) map[string]map[string]any {
			return clientToolSchemas(fx.ctx, t, connectEndpoint(t, fx, fx.rs.RegisterSafeTools))
		}, authorized},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			schema, ok := tc.schemas(t)["get"]
			if !ok {
				t.Fatalf("%s endpoint does not register get", tc.name)
			}
			if got := enumStrings(t, schema); !slices.Equal(got, tc.want) {
				t.Errorf("%s get enum = %v, want %v", tc.name, got, tc.want)
			}
		})
	}
}

// S16, now 0018's switch-false state (A27): get on /api keeps the authorized
// enum and refuses memories on every path.
func TestSafeGetRejectsMemories(t *testing.T) {
	fx := newSchemaFixture(t)
	safe := connectEndpoint(t, fx, fx.rs.RegisterSafeTools)

	t.Run("enum", func(t *testing.T) {
		got := enumStrings(t, clientToolSchemas(fx.ctx, t, safe)["get"])
		if slices.Contains(got, nsMemories) || slices.Contains(got, "all") {
			t.Errorf("S16 /api get enum = %v, want neither memories nor all", got)
		}
	})
	t.Run("wire_memories", func(t *testing.T) {
		res, err := safe.CallTool(fx.ctx, &mcp.CallToolParams{Name: "get", Arguments: map[string]any{"namespace": nsMemories, "key": "k"}})
		if err != nil {
			t.Fatal(err)
		}
		if !res.IsError {
			t.Errorf("S16 /api get memories: want IsError, got %s", callContentText(res))
		}
	})
	restricted := map[string]UniversalGetInput{
		"handler_key":   {Namespace: nsMemories, Key: "k"},
		"handler_keys":  {Namespace: nsMemories, Keys: []string{"k"}},
		"handler_query": {Namespace: nsMemories, Query: &AttributeQuery{Tags: []string{"t"}}},
	}
	for name, in := range restricted {
		t.Run(name, func(t *testing.T) {
			res, _, err := fx.rs.handleUniversalGetScoped(fx.ctx, nil, in, scopePublic)
			if !errors.Is(err, errRestrictedMemories) || res != nil {
				t.Errorf("S16 %s: want errRestrictedMemories and no result, got err=%v res=%v", name, err, res)
			}
		})
	}
	t.Run("handler_all_not_selector", func(t *testing.T) {
		if _, err := fx.store.Save(fx.ctx, "t", "mem-hidden", "content-mem-hidden", "c", nil, memory.DomainMemories, 0); err != nil {
			t.Fatal(err)
		}
		res, _, err := fx.rs.handleUniversalGetScoped(fx.ctx, nil, UniversalGetInput{Namespace: "all", Key: "mem-hidden"}, scopePublic)
		if err == nil || !strings.Contains(err.Error(), "invalid namespace") || res != nil {
			t.Errorf("S16 restricted all: want the invalid-namespace error and no record, got err=%v res=%v", err, res)
		}
	})
}

// fifteenTools are the tools registerAll gates on an endpoint's list.
var fifteenTools = []string{
	"remember", "recall", "get_metrics", "save_to_recall", "forget",
	"reload_cache", "prune_records", "export_records", "import_records",
	"ingest_files", "search", "list", "get", "delete", "update_in_recall",
}

// safeToolsYAML is a recall.yaml whose safetools list is exactly names.
func safeToolsYAML(names ...string) string {
	if len(names) == 0 {
		return "safetools: []\n"
	}
	return "safetools:\n  - " + strings.Join(names, "\n  - ") + "\n"
}

// A10: every registerAll tool named in safeTools is served on /api, except
// prune_records, which /api never serves (A39, owner ruling R1).
func TestSafeToolsServesEveryTool(t *testing.T) {
	fx := newSchemaFixture(t)
	setConfig(t, fx, safeToolsYAML(fifteenTools...))
	got := toolNames(fx.ctx, t, publicSession(t, fx))
	for _, name := range fifteenTools {
		if name == "prune_records" {
			continue
		}
		if !slices.Contains(got, name) {
			t.Errorf("A10 /api with all fifteen listed: %s missing from tools/list %v", name, got)
		}
	}
	if slices.Contains(got, "prune_records") {
		t.Errorf("A10 /api with all fifteen listed: prune_records served, want it never on /api (A39): %v", got)
	}
}

// A39: prune_records is never served on /api, whatever safeTools and the
// switch say; naming it logs one Warn per process; /api/internal serves it.
func TestPruneRecordsNeverOnAPI(t *testing.T) {
	const never = "tool in safeTools is never served on /api"
	// Each switch value gets its own fixture, so its own warnOnce state: the
	// warning must appear for each value, once after two sessions.
	var fx *schemaFixture
	for _, allow := range []bool{false, true} {
		logs := captureLogs(t)
		fx = newSchemaFixture(t)
		setConfig(t, fx, apiYAML(allow, "", "get", "prune_records"))
		for range 2 {
			if got := toolNames(fx.ctx, t, publicSession(t, fx)); slices.Contains(got, "prune_records") {
				t.Errorf("A39 /api with prune_records listed, switch %t: tools = %v, want no prune_records", allow, got)
			}
		}
		if n := logs.countLines(never, "tool=prune_records", "endpoint=/api"); n != 1 {
			t.Errorf("A39 never-served warning, switch %t, after two sessions: %d log lines, want 1\n%s", allow, n, logs.String())
		}
		if n := logs.countLines("unknown tool", "tool=prune_records"); n != 0 {
			t.Errorf("A39 prune_records reported as unknown, switch %t: %d log lines, want 0", allow, n)
		}
	}
	setConfig(t, fx, "safeToolsInternal:\n  - prune_records\n")
	if got := toolNames(fx.ctx, t, connectEndpoint(t, fx, fx.rs.RegisterSafeToolsInternal)); !slices.Contains(got, "prune_records") {
		t.Errorf("A39 /api/internal with prune_records listed: tools = %v, want prune_records", got)
	}

	quiet := captureLogs(t)
	unlisted := newSchemaFixture(t)
	setConfig(t, unlisted, apiYAML(false, "", "get"))
	publicSession(t, unlisted)
	if n := quiet.countLines(never); n != 0 {
		t.Errorf("A39 prune_records not listed: %d never-served log lines, want 0", n)
	}
}

// A11: get_internal_logs is served on every endpoint, outside the lists.
func TestDiagnosticToolAlwaysServed(t *testing.T) {
	cases := map[string]struct {
		yaml     string
		register func(*schemaFixture) func(*mcp.Server)
	}{
		"api_default_list": {"", func(fx *schemaFixture) func(*mcp.Server) { return fx.rs.RegisterSafeTools }},
		"api_empty_list":   {safeToolsYAML(), func(fx *schemaFixture) func(*mcp.Server) { return fx.rs.RegisterSafeTools }},
		"internal":         {"", func(fx *schemaFixture) func(*mcp.Server) { return fx.rs.RegisterSafeToolsInternal }},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			fx := newSchemaFixture(t)
			if tc.yaml != "" {
				setConfig(t, fx, tc.yaml)
			}
			if got := toolNames(fx.ctx, t, connectEndpoint(t, fx, tc.register(fx))); !slices.Contains(got, "get_internal_logs") {
				t.Errorf("A11 %s: get_internal_logs missing from tools/list %v", name, got)
			}
		})
	}
}

// A12: an unknown name in a list logs one Warn per distinct name.
func TestUnknownSafeToolWarnsOnce(t *testing.T) {
	logs := captureLogs(t)
	fx := newSchemaFixture(t)
	setConfig(t, fx, safeToolsYAML("get", "get_internal_logs", "bogus_one"))
	publicSession(t, fx)
	publicSession(t, fx)
	if n := logs.countLines("unknown tool in safeTools", "tool=bogus_one"); n != 1 {
		t.Errorf("A12 bogus_one after two sessions: %d log lines, want 1", n)
	}
	setConfig(t, fx, safeToolsYAML("get", "bogus_one", "bogus_two"))
	publicSession(t, fx)
	if n := logs.countLines("unknown tool in safeTools", "tool=bogus_two"); n != 1 {
		t.Errorf("A12 bogus_two: %d log lines, want 1", n)
	}
	if n := logs.countLines("unknown tool in safeTools", "tool=bogus_one"); n != 1 {
		t.Errorf("A12 bogus_one after a third session: %d log lines, want 1", n)
	}
	for _, known := range []string{"get", "get_internal_logs"} {
		if n := logs.countLines("unknown tool", "tool="+known+" "); n != 0 {
			t.Errorf("A12 known name %s: %d unknown-tool log lines, want 0", known, n)
		}
	}
	setConfig(t, fx, "safeToolsInternal:\n  - get\n  - bogus_internal\n")
	connectEndpoint(t, fx, fx.rs.RegisterSafeToolsInternal)
	connectEndpoint(t, fx, fx.rs.RegisterSafeToolsInternal)
	if n := logs.countLines("unknown tool in safeToolsInternal", "tool=bogus_internal"); n != 1 {
		t.Errorf("A12 bogus_internal after two internal sessions: %d log lines, want 1", n)
	}
}

// A13: an empty safetools list serves none of the fifteen on /api.
func TestSafeToolsEmptyList(t *testing.T) {
	fx := newSchemaFixture(t)
	setConfig(t, fx, safeToolsYAML())
	if got := toolNames(fx.ctx, t, publicSession(t, fx)); !slices.Equal(got, []string{"get_internal_logs"}) {
		t.Errorf("A13 safetools: []: /api tools = %v, want only get_internal_logs", got)
	}
}

// A28: each new /api session reads the list; open sessions keep theirs.
func TestSafeToolsReadPerSession(t *testing.T) {
	fx := newSchemaFixture(t)
	setConfig(t, fx, safeToolsYAML("get"))
	first := publicSession(t, fx)
	setConfig(t, fx, safeToolsYAML("search"))
	second := publicSession(t, fx)
	if got := toolNames(fx.ctx, t, second); !slices.Equal(got, []string{"get_internal_logs", "search"}) {
		t.Errorf("A28 session after the edit: tools = %v, want [get_internal_logs search]", got)
	}
	if got := toolNames(fx.ctx, t, first); !slices.Equal(got, []string{"get", "get_internal_logs"}) {
		t.Errorf("A28 session before the edit: tools = %v, want [get get_internal_logs]", got)
	}
}

// S28: a namespace named all in the authorized list (here the dynamic cache).
func TestConfiguredAllNamespace(t *testing.T) {
	setup := func(t *testing.T) *schemaFixture {
		t.Helper()
		fx := newSchemaFixture(t)
		writeDynamicNamespaces(t, fx, nsAll)
		fx.rs.ReloadTools()
		return fx
	}
	t.Run("enum_once", func(t *testing.T) {
		fx := setup(t)
		got := enumStrings(t, fx.toolSchemas()["get"])
		count := 0
		for _, n := range got {
			if n == nsAll {
				count++
			}
		}
		if count != 1 || !slices.Contains(got, nsMemories) {
			t.Errorf("S28 get enum with all configured = %v, want all exactly once and memories", got)
		}
	})
	t.Run("save_refused", func(t *testing.T) {
		fx := setup(t)
		res, err := fx.callTool("save_to_recall", map[string]any{
			"namespace": nsAll, "key": "cfg-all", "server_id": "s", "project_id": "p", "outcome": "ok", "state_data": "x",
		})
		if err != nil {
			t.Fatal(err)
		}
		if !res.IsError || !strings.Contains(callContentText(res), `namespace "all" is reserved`) {
			t.Errorf("S28 save_to_recall to a configured all: want the reservation error, got IsError=%v %s", res.IsError, callContentText(res))
		}
	})
	t.Run("get_is_selector", func(t *testing.T) {
		fx := setup(t)
		seedRecord(t, fx, "cfg-mem", memory.DomainMemories)
		res := getWire(t, fx, map[string]any{"namespace": nsAll, "key": "cfg-mem"})
		if res.IsError || resultData(t, res)[fieldDomain] != memory.DomainMemories {
			t.Errorf("S28 get all with all configured: want the memories record, got IsError=%v %s", res.IsError, callContentText(res))
		}
	})
	t.Run("fanout_scans_listed_all", func(t *testing.T) {
		fx := setup(t)
		domains := fx.rs.fanOutDomains()
		if !slices.Contains(domains, nsAll) {
			t.Fatalf("S28 fan-out domains %v do not include a configured all", domains)
		}
		var visited []string
		scan := func(_ context.Context, domain string, _ *memory.AttributeQuery) (map[string]*memory.Record, error) {
			visited = append(visited, domain)
			return nil, nil
		}
		if _, err := fanOutAttributeScan(fx.ctx, domains, &memory.AttributeQuery{Tags: []string{"x"}}, scan); err != nil {
			t.Fatal(err)
		}
		if !slices.Contains(visited, nsAll) {
			t.Errorf("S28 fan-out visited %v, want it to scan all", visited)
		}
	})
}

// S11: an unknown namespace fails on the wire and at the handler.
func TestGetRejectsUnknownNamespace(t *testing.T) {
	fx := newSchemaFixture(t)
	t.Run("wire", func(t *testing.T) {
		res, err := fx.callTool("get", map[string]any{"namespace": "bogus", "key": "k"})
		if err != nil {
			t.Fatal(err)
		}
		if !res.IsError || !strings.Contains(callContentText(res), `validating "arguments"`) {
			t.Errorf("S11 wire: want the SDK enum rejection, got IsError=%v %s", res.IsError, callContentText(res))
		}
	})
	t.Run("handler", func(t *testing.T) {
		cases := map[string]UniversalGetInput{
			"key":   {Namespace: "bogus", Key: "k"},
			"keys":  {Namespace: "bogus", Keys: []string{"k"}},
			"query": {Namespace: "bogus", Query: &AttributeQuery{Tags: []string{"t"}}},
		}
		for name, in := range cases {
			_, _, err := fx.rs.handleUniversalGet(fx.ctx, nil, in)
			if err == nil || !strings.Contains(err.Error(), "invalid namespace") {
				t.Errorf("S11 handler %s: want the invalid-namespace error, got %v", name, err)
			}
		}
	})
}

// S18: namespace stays required on get.
func TestGetRequiresNamespace(t *testing.T) {
	fx := newSchemaFixture(t)
	t.Run("schema_required", func(t *testing.T) {
		got, present := requiredRoot(fx.toolSchemas()["get"])
		if !present || len(got) != 1 || got[0] != "namespace" {
			t.Errorf("S18 get required = %v (present %v), want [namespace]", got, present)
		}
	})
	wire := map[string]map[string]any{
		"wire_omitted": {"key": "k"},
		"wire_empty":   {"namespace": "", "key": "k"},
	}
	for name, args := range wire {
		t.Run(name, func(t *testing.T) {
			res, err := fx.callTool("get", args)
			if err != nil {
				t.Fatal(err)
			}
			if !res.IsError || !strings.Contains(callContentText(res), `validating "arguments"`) {
				t.Errorf("S18 %s: want the SDK schema rejection, got IsError=%v %s", name, res.IsError, callContentText(res))
			}
		})
	}
	t.Run("handler_empty", func(t *testing.T) {
		_, _, err := fx.rs.handleUniversalGet(fx.ctx, nil, UniversalGetInput{Key: "k"})
		if err == nil || !strings.Contains(err.Error(), "invalid namespace") {
			t.Errorf("S18 handler with an empty namespace: want the invalid-namespace error, got %v", err)
		}
	})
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
	// get's enum on stdio is the configured namespace list, then memories,
	// then all (0016-MADR-get-queries-all-namespaces.md S1).
	namespaces := fx.rs.cfg.AuthorizedNamespaces()
	if len(namespaces) == 0 {
		t.Fatal("fixture must see a non-empty namespace list")
	}
	gotEnum := namespaceEnum(t, schemas["get"])
	wantEnum := make([]any, 0, len(namespaces)+2)
	for _, n := range namespaces {
		wantEnum = append(wantEnum, n)
	}
	wantEnum = append(wantEnum, "memories", "all")
	if !reflect.DeepEqual(gotEnum, wantEnum) {
		t.Errorf("get namespace enum = %v, want %v", gotEnum, wantEnum)
	}
	// Every other namespace-bearing tool keeps the configured list alone.
	authorized := make([]any, 0, len(namespaces))
	for _, n := range namespaces {
		authorized = append(authorized, n)
	}
	for _, name := range []string{"save_to_recall", "search", "list", "delete", "update_in_recall"} {
		if got := namespaceEnum(t, schemas[name]); !reflect.DeepEqual(got, authorized) {
			t.Errorf("%s namespace enum = %v, want %v", name, got, authorized)
		}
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
	// stdio's get keeps memories and all after a reload (0016-MADR S26).
	enum := namespaceEnum(t, after["get"])
	if n := len(enum); n < 2 || enum[n-2] != "memories" || enum[n-1] != "all" {
		t.Errorf("get namespace enum after reload = %v, want it to end with memories, all", enum)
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
