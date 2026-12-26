package server

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/maccavelli/mcp-server-recall/internal/config"
	"github.com/maccavelli/mcp-server-recall/internal/memory"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Tests for 0018-MADR-serve-http-endpoints-on-api.md, rows A16 to A29. Each
// test names the row it pins.

const (
	memKey     = "mem-api"
	memContent = "content-mem-api"
)

// a24Tools are A24's tools with no namespace argument.
var a24Tools = []string{"recall", "remember", "forget", "export_records", "import_records"}

// setConfig writes recall.yaml into the fixture's config directory and swaps
// in a config read from it, as a reload replaces the state. Handlers read
// rs.cfg on every call; registration reads it when a session is built.
func setConfig(t *testing.T, fx *schemaFixture, yaml string) {
	t.Helper()
	dir := fx.rs.cfg.AppConfigDir()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "recall.yaml"), []byte(yaml), 0o600); err != nil {
		t.Fatal(err)
	}
	fx.rs.cfg = config.New("t")
}

// apiYAML is a recall.yaml with the memories switch, a safeTools list, and an
// export directory.
func apiYAML(allow bool, exportDir string, tools ...string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "apiallowmemories: %t\n", allow)
	if exportDir != "" {
		fmt.Fprintf(&b, "exportdir: %q\n", filepath.ToSlash(exportDir))
	}
	if len(tools) > 0 {
		b.WriteString("safetools:\n")
		for _, name := range tools {
			fmt.Fprintf(&b, "  - %s\n", name)
		}
	}
	return b.String()
}

func publicSession(t *testing.T, fx *schemaFixture) *mcp.ClientSession {
	t.Helper()
	return connectEndpoint(t, fx, fx.rs.RegisterSafeTools)
}

// flippedOffSession builds an /api session while the switch is true (so its
// enums list memories), then turns the switch off. Calls on it reach the
// handler guard, which reads the live switch (A29).
func flippedOffSession(t *testing.T, fx *schemaFixture, tools ...string) *mcp.ClientSession {
	t.Helper()
	writeDynamicNamespaces(t, fx, nsMemories)
	setConfig(t, fx, apiYAML(true, "", tools...))
	cc := publicSession(t, fx)
	setConfig(t, fx, apiYAML(false, "", tools...))
	return cc
}

func wireCall(t *testing.T, fx *schemaFixture, cc *mcp.ClientSession, name string, args map[string]any) *mcp.CallToolResult {
	t.Helper()
	res, err := cc.CallTool(fx.ctx, &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("call %s %v: %v", name, args, err)
	}
	return res
}

// wantWireRefused checks an IsError result carrying the A31 refusal text and
// none of the leak text.
func wantWireRefused(t *testing.T, label string, res *mcp.CallToolResult, leak string) {
	t.Helper()
	text := callContentText(res)
	if !res.IsError || !strings.Contains(text, errRestrictedMemories.Error()) || (leak != "" && strings.Contains(text, leak)) {
		t.Errorf("%s: want IsError with %q and no %q, got IsError=%v %s", label, errRestrictedMemories.Error(), leak, res.IsError, text)
	}
}

// wantEnumRejected checks the SDK schema rejection, before any handler runs.
func wantEnumRejected(t *testing.T, label string, res *mcp.CallToolResult, leak string) {
	t.Helper()
	text := callContentText(res)
	if !res.IsError || !strings.Contains(text, `validating "arguments"`) || strings.Contains(text, leak) {
		t.Errorf("%s: want the SDK enum rejection and no %q, got IsError=%v %s", label, leak, res.IsError, text)
	}
}

func wantRefused(t *testing.T, label string, res *mcp.CallToolResult, err error) {
	t.Helper()
	if !errors.Is(err, errRestrictedMemories) || res != nil {
		t.Errorf("%s: want errRestrictedMemories and no result, got err=%v res=%v", label, err, res)
	}
}

func wantNotRefused(t *testing.T, label string, res *mcp.CallToolResult) {
	t.Helper()
	if res.IsError {
		t.Errorf("%s: unexpected IsError: %s", label, callContentText(res))
	}
}

// memoriesCount counts the records in the memories domain.
func memoriesCount(t *testing.T, fx *schemaFixture) int {
	t.Helper()
	seq, err := fx.store.ListKeys(fx.ctx)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for range seq {
		n++
	}
	return n
}

func wantRecord(t *testing.T, fx *schemaFixture, label, key, title, content string) {
	t.Helper()
	rec, err := fx.store.Get(fx.ctx, key)
	if err != nil {
		t.Fatalf("%s: read %s: %v", label, key, err)
	}
	if rec.Title != title || rec.Content != content {
		t.Errorf("%s: record %s = title %q content %q, want title %q content %q", label, key, rec.Title, rec.Content, title, content)
	}
}

// ingestFile writes a small markdown file to ingest.
func ingestFile(t *testing.T) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "note.md")
	if err := os.WriteFile(p, []byte("# Ingested note\n\nA short paragraph for the ingest test.\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

// logBuffer collects slog output from any goroutine.
type logBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *logBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *logBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// countLines counts the log lines holding every part.
func (b *logBuffer) countLines(parts ...string) int {
	n := 0
	for line := range strings.SplitSeq(b.String(), "\n") {
		all := line != ""
		for _, p := range parts {
			all = all && strings.Contains(line, p)
		}
		if all {
			n++
		}
	}
	return n
}

// captureLogs routes the default logger to a buffer for the test's length.
func captureLogs(t *testing.T) *logBuffer {
	t.Helper()
	buf := &logBuffer{}
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(buf, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(prev) })
	return buf
}

// A17 to A21, A24: the switch is false.
func TestAPIMemoriesOff(t *testing.T) {
	t.Run("get_key", func(t *testing.T) {
		fx := newSchemaFixture(t)
		seedRecord(t, fx, memKey, memory.DomainMemories)
		cc := flippedOffSession(t, fx, "get")
		wantWireRefused(t, "A17 get key", wireCall(t, fx, cc, "get", map[string]any{"namespace": nsMemories, "key": memKey}), memContent)
		res, _, err := fx.rs.handleUniversalGetScoped(fx.ctx, nil, UniversalGetInput{Namespace: nsMemories, Key: memKey}, scopePublic)
		wantRefused(t, "A17 get key handler", res, err)
	})
	t.Run("get_keys", func(t *testing.T) {
		fx := newSchemaFixture(t)
		seedRecord(t, fx, memKey, memory.DomainMemories)
		cc := flippedOffSession(t, fx, "get")
		wantWireRefused(t, "A17 get keys", wireCall(t, fx, cc, "get", map[string]any{"namespace": nsMemories, "keys": []string{memKey}}), memContent)
		res, _, err := fx.rs.executeBatchGetScoped(fx.ctx, nil, UniversalGetInput{Namespace: nsMemories, Keys: []string{memKey}}, scopePublic)
		wantRefused(t, "A17 batch path", res, err)
	})
	t.Run("get_query", func(t *testing.T) {
		fx := newSchemaFixture(t)
		seedRecord(t, fx, memKey, memory.DomainMemories, "api-tag")
		cc := flippedOffSession(t, fx, "get")
		wantWireRefused(t, "A17 get query", wireCall(t, fx, cc, "get", map[string]any{"namespace": nsMemories, "query": map[string]any{"tags": []string{"api-tag"}}}), memContent)
		res, _, err := fx.rs.executeAttributeGetScoped(fx.ctx, nil, UniversalGetInput{Namespace: nsMemories, Query: &AttributeQuery{Tags: []string{"api-tag"}}}, scopePublic)
		wantRefused(t, "A17 attribute path", res, err)
	})
	t.Run("get_all_not_selector", func(t *testing.T) {
		fx := newSchemaFixture(t)
		seedRecord(t, fx, memKey, memory.DomainMemories, "api-tag")
		paths := map[string]func() (*mcp.CallToolResult, error){
			"key": func() (*mcp.CallToolResult, error) {
				res, _, err := fx.rs.handleUniversalGetScoped(fx.ctx, nil, UniversalGetInput{Namespace: nsAll, Key: memKey}, scopePublic)
				return res, err
			},
			"keys": func() (*mcp.CallToolResult, error) {
				res, _, err := fx.rs.executeBatchGetScoped(fx.ctx, nil, UniversalGetInput{Namespace: nsAll, Keys: []string{memKey}}, scopePublic)
				return res, err
			},
			"query": func() (*mcp.CallToolResult, error) {
				res, _, err := fx.rs.executeAttributeGetScoped(fx.ctx, nil, UniversalGetInput{Namespace: nsAll, Query: &AttributeQuery{Tags: []string{"api-tag"}}}, scopePublic)
				return res, err
			},
		}
		for name, call := range paths {
			res, err := call()
			if err == nil || !strings.Contains(err.Error(), "invalid namespace") || res != nil {
				t.Errorf("A17 all %s on /api: want the invalid-namespace error and no record, got err=%v res=%v", name, err, res)
			}
		}
	})
	t.Run("get_enum_dynamic_cache", func(t *testing.T) {
		fx := newSchemaFixture(t)
		writeDynamicNamespaces(t, fx, nsMemories)
		seedRecord(t, fx, memKey, memory.DomainMemories)
		cc := publicSession(t, fx)
		got := enumStrings(t, clientToolSchemas(fx.ctx, t, cc)["get"])
		if slices.Contains(got, nsMemories) || slices.Contains(got, nsAll) {
			t.Errorf("A17 /api get enum with memories in the dynamic cache = %v, want neither memories nor all", got)
		}
		wantEnumRejected(t, "A17 get memories on the wire", wireCall(t, fx, cc, "get", map[string]any{"namespace": nsMemories, "key": memKey}), memContent)
	})
	t.Run("search", func(t *testing.T) {
		fx := newSchemaFixture(t)
		seedRecord(t, fx, memKey, memory.DomainMemories)
		cc := flippedOffSession(t, fx, "search")
		wantWireRefused(t, "A18 search", wireCall(t, fx, cc, "search", map[string]any{"namespace": nsMemories, "query": "content"}), memKey)
	})
	t.Run("search_enum_dynamic_cache", func(t *testing.T) {
		fx := newSchemaFixture(t)
		writeDynamicNamespaces(t, fx, nsMemories)
		seedRecord(t, fx, memKey, memory.DomainMemories)
		setConfig(t, fx, apiYAML(false, "", "search"))
		cc := publicSession(t, fx)
		if got := enumStrings(t, clientToolSchemas(fx.ctx, t, cc)["search"]); slices.Contains(got, nsMemories) {
			t.Errorf("A18 /api search enum with memories in the dynamic cache = %v, want no memories", got)
		}
		wantEnumRejected(t, "A18 search memories on the wire", wireCall(t, fx, cc, "search", map[string]any{"namespace": nsMemories, "query": "content"}), memKey)
	})
	t.Run("list_keys", func(t *testing.T) {
		fx := newSchemaFixture(t)
		seedRecord(t, fx, memKey, memory.DomainMemories)
		cc := flippedOffSession(t, fx, "list")
		wantWireRefused(t, "A19 list keys", wireCall(t, fx, cc, "list", map[string]any{"namespace": nsMemories}), memKey)
	})
	t.Run("list_aggregations", func(t *testing.T) {
		fx := newSchemaFixture(t)
		seedRecord(t, fx, memKey, memory.DomainMemories)
		cc := flippedOffSession(t, fx, "list")
		wantWireRefused(t, "A19 list aggregations", wireCall(t, fx, cc, "list", map[string]any{"namespace": nsMemories, "output_format": "aggregations"}), `"cat"`)
	})
	t.Run("list_categories", func(t *testing.T) {
		fx := newSchemaFixture(t)
		seedRecord(t, fx, memKey, memory.DomainMemories)
		res, _, err := fx.rs.listHandler(scopePublic)(fx.ctx, nil, UniversalListInput{Namespace: "categories"})
		wantRefused(t, "A19 list categories", res, err)
	})
	t.Run("update_named", func(t *testing.T) {
		fx := newSchemaFixture(t)
		seedRecord(t, fx, memKey, memory.DomainMemories)
		cc := flippedOffSession(t, fx, "update_in_recall")
		res := wireCall(t, fx, cc, "update_in_recall", map[string]any{"namespace": nsMemories, "key": memKey, "title": "changed"})
		wantWireRefused(t, "A20 update named", res, "")
		wantRecord(t, fx, "A20 update named", memKey, "title-"+memKey, memContent)
	})
	t.Run("update_cross_namespace_key", func(t *testing.T) {
		fx := newSchemaFixture(t)
		seedRecord(t, fx, memKey, memory.DomainMemories)
		cc := flippedOffSession(t, fx, "update_in_recall")
		res := wireCall(t, fx, cc, "update_in_recall", map[string]any{
			"namespace": nsStandards, "key": memKey, "title": "changed",
			"replacements": []map[string]any{{"target": "content", "replacement": "edited"}},
		})
		wantWireRefused(t, "A20 update by key under standards", res, "")
		wantRecord(t, fx, "A20 update by key under standards", memKey, "title-"+memKey, memContent)
		missing := wireCall(t, fx, cc, "update_in_recall", map[string]any{"namespace": nsStandards, "key": "no-such-key", "title": "x"})
		if text := callContentText(missing); !missing.IsError || !strings.Contains(text, "Failed to update record") {
			t.Errorf("A20 missing key: want today's store error, got IsError=%v %s", missing.IsError, text)
		}
	})
	t.Run("update_rename_onto_memory", func(t *testing.T) {
		const stdKey = "std-rename"
		fx := newSchemaFixture(t)
		seedRecord(t, fx, memKey, memory.DomainMemories)
		seedRecord(t, fx, stdKey, memory.DomainStandards)
		setConfig(t, fx, apiYAML(false, "", "update_in_recall"))
		cc := publicSession(t, fx)
		args := map[string]any{"namespace": nsStandards, "key": stdKey, "new_key": memKey, "title": "changed"}
		wantWireRefused(t, "A40 rename onto a memory key", wireCall(t, fx, cc, "update_in_recall", args), "already exists")
		wantRecord(t, fx, "A40 rename: the memory", memKey, "title-"+memKey, memContent)
		wantRecord(t, fx, "A40 rename: the source", stdKey, "title-"+stdKey, "content-"+stdKey)
		// The finding: in the store, a rename cannot cross into memories. The
		// full-scope handler gets the store's collision error and changes nothing.
		res, _, err := fx.rs.updateHandler(scopeFull)(fx.ctx, nil, UpdateInRecallInput{Namespace: nsStandards, Key: stdKey, NewKey: memKey, Title: "changed"})
		if err != nil || res == nil || !res.IsError || !strings.Contains(callContentText(res), "already exists") {
			t.Errorf("A40 full-scope rename onto a memory key: want the store's collision error, got err=%v res=%v", err, res)
		}
		wantRecord(t, fx, "A40 full-scope rename: the memory", memKey, "title-"+memKey, memContent)
		wantRecord(t, fx, "A40 full-scope rename: the source", stdKey, "title-"+stdKey, "content-"+stdKey)
	})
	t.Run("ingest_default", func(t *testing.T) {
		fx := newSchemaFixture(t)
		cc := flippedOffSession(t, fx, "ingest_files")
		before := memoriesCount(t, fx)
		wantWireRefused(t, "A21 ingest default", wireCall(t, fx, cc, "ingest_files", map[string]any{"path": ingestFile(t)}), "")
		if after := memoriesCount(t, fx); after != before {
			t.Errorf("A21 ingest default: memories count %d -> %d, want unchanged", before, after)
		}
	})
	t.Run("ingest_named", func(t *testing.T) {
		fx := newSchemaFixture(t)
		cc := flippedOffSession(t, fx, "ingest_files")
		before := memoriesCount(t, fx)
		wantWireRefused(t, "A21 ingest named", wireCall(t, fx, cc, "ingest_files", map[string]any{"path": ingestFile(t), "namespace": nsMemories}), "")
		if after := memoriesCount(t, fx); after != before {
			t.Errorf("A21 ingest named: memories count %d -> %d, want unchanged", before, after)
		}
	})
	t.Run("memories_only_tools", testMemoriesOnlyToolsOff)
}

// exportFixture seeds imp-1, exports the store to a file in exportDir, then
// deletes imp-1, so an import of the file would bring it back.
func exportFixture(t *testing.T, fx *schemaFixture, exportDir string) string {
	t.Helper()
	seedRecord(t, fx, "imp-1", memory.DomainMemories)
	importPath := filepath.Join(exportDir, "seed.jsonl")
	if _, err := fx.store.ExportJSONL(fx.ctx, importPath, "", nil); err != nil {
		t.Fatal(err)
	}
	if err := fx.store.Delete(fx.ctx, "imp-1"); err != nil {
		t.Fatal(err)
	}
	return importPath
}

// A24, switch false: each namespace-less memories tool refuses on /api, the
// store is unchanged, and listing each logs one Warn per process.
func testMemoriesOnlyToolsOff(t *testing.T) {
	logs := captureLogs(t)
	fx := newSchemaFixture(t)
	seedRecord(t, fx, memKey, memory.DomainMemories)
	exportDir := t.TempDir()
	importPath := exportFixture(t, fx, exportDir)
	setConfig(t, fx, apiYAML(false, exportDir, a24Tools...))
	cc := publicSession(t, fx)
	_ = publicSession(t, fx)
	exportPath := filepath.Join(exportDir, "out.jsonl")

	wantWireRefused(t, "A24 remember", wireCall(t, fx, cc, "remember", map[string]any{"key": "rem-off", "value": "v"}), "")
	if _, err := fx.store.Get(fx.ctx, "rem-off"); err == nil {
		t.Error("A24 remember: rem-off was stored")
	}
	wantWireRefused(t, "A24 recall", wireCall(t, fx, cc, "recall", map[string]any{"key": memKey}), memContent)
	wantWireRefused(t, "A24 forget", wireCall(t, fx, cc, "forget", map[string]any{"key": memKey}), "")
	wantRecord(t, fx, "A24 forget", memKey, "title-"+memKey, memContent)
	wantWireRefused(t, "A24 export_records", wireCall(t, fx, cc, "export_records", map[string]any{"filename": exportPath}), "")
	if _, err := os.Stat(exportPath); err == nil {
		t.Error("A24 export_records: export file written")
	}
	wantWireRefused(t, "A24 import_records", wireCall(t, fx, cc, "import_records", map[string]any{"filename": importPath}), "")
	if _, err := fx.store.Get(fx.ctx, "imp-1"); err == nil {
		t.Error("A24 import_records: imp-1 was imported")
	}
	for _, name := range a24Tools {
		if n := logs.countLines("memories tool listed in safeTools", "tool="+name); n != 1 {
			t.Errorf("A24 warn for listed %s: %d log lines after two sessions, want 1", name, n)
		}
	}
}

// A22, A23: the existing save_to_recall and delete refusals hold whatever the
// switch says. The false case uses a session built while the switch was true,
// so the enum lets memories reach the handler.
func TestAPIMemoriesSwitch(t *testing.T) {
	sessions := map[string]func(*testing.T, *schemaFixture) *mcp.ClientSession{
		"false": func(t *testing.T, fx *schemaFixture) *mcp.ClientSession {
			return flippedOffSession(t, fx, "save_to_recall", "delete")
		},
		"true": func(t *testing.T, fx *schemaFixture) *mcp.ClientSession {
			writeDynamicNamespaces(t, fx, nsMemories)
			setConfig(t, fx, apiYAML(true, "", "save_to_recall", "delete"))
			return publicSession(t, fx)
		},
	}
	t.Run("save_to_recall_refused", func(t *testing.T) {
		for value, session := range sessions {
			fx := newSchemaFixture(t)
			cc := session(t, fx)
			res := wireCall(t, fx, cc, "save_to_recall", map[string]any{
				"namespace": nsMemories, "key": "save-mem", "server_id": "s", "project_id": "p", "outcome": "ok", "state_data": "x",
			})
			if text := callContentText(res); !res.IsError || !strings.Contains(text, `Invalid namespace: "memories". Use the 'remember'`) {
				t.Errorf("A22 save_to_recall memories, switch %s: want the existing refusal, got IsError=%v %s", value, res.IsError, text)
			}
			if _, err := fx.store.Get(fx.ctx, "save-mem"); err == nil {
				t.Errorf("A22 save_to_recall memories, switch %s: save-mem was stored", value)
			}
		}
	})
	t.Run("delete_refused", func(t *testing.T) {
		for value, session := range sessions {
			fx := newSchemaFixture(t)
			seedRecord(t, fx, memKey, memory.DomainMemories)
			cc := session(t, fx)
			res := wireCall(t, fx, cc, "delete", map[string]any{"namespace": nsMemories, "key": memKey})
			if text := callContentText(res); !res.IsError || !strings.Contains(text, "delete operation not permitted on 'memories' namespace") {
				t.Errorf("A23 delete memories, switch %s: want the existing refusal, got IsError=%v %s", value, res.IsError, text)
			}
			wantRecord(t, fx, "A23 delete memories, switch "+value, memKey, "title-"+memKey, memContent)
		}
	})
}

// A24, A25: the switch is true, so /api treats memories as stdio does.
func TestAPIMemoriesOn(t *testing.T) {
	setup := func(t *testing.T, tools ...string) (*schemaFixture, *mcp.ClientSession) {
		t.Helper()
		fx := newSchemaFixture(t)
		writeDynamicNamespaces(t, fx, nsMemories)
		seedRecord(t, fx, memKey, memory.DomainMemories, "api-tag")
		setConfig(t, fx, apiYAML(true, "", tools...))
		return fx, publicSession(t, fx)
	}
	t.Run("get_full_enum", func(t *testing.T) {
		fx, cc := setup(t, "get")
		got := enumStrings(t, clientToolSchemas(fx.ctx, t, cc)["get"])
		if !slices.Contains(got, nsMemories) || !slices.Contains(got, nsAll) {
			t.Errorf("A25 /api get enum with the switch true = %v, want memories and all", got)
		}
	})
	t.Run("get_key", func(t *testing.T) {
		fx, cc := setup(t, "get")
		res := wireCall(t, fx, cc, "get", map[string]any{"namespace": nsMemories, "key": memKey})
		if text := callContentText(res); res.IsError || !strings.Contains(text, memContent) {
			t.Errorf("A25 get memories key: want the record, got IsError=%v %s", res.IsError, text)
		}
	})
	t.Run("get_all_selector", func(t *testing.T) {
		fx, cc := setup(t, "get")
		res := wireCall(t, fx, cc, "get", map[string]any{"namespace": nsAll, "key": memKey})
		if res.IsError || resultData(t, res)[fieldDomain] != memory.DomainMemories {
			t.Errorf("A25 get all key: want the memories record, got IsError=%v %s", res.IsError, callContentText(res))
		}
	})
	t.Run("search", func(t *testing.T) {
		fx, cc := setup(t, "search")
		res := wireCall(t, fx, cc, "search", map[string]any{"namespace": nsMemories, "query": "content"})
		if text := callContentText(res); res.IsError || !strings.Contains(text, memKey) {
			t.Errorf("A25 search memories: want %s, got IsError=%v %s", memKey, res.IsError, text)
		}
	})
	t.Run("list", func(t *testing.T) {
		fx, cc := setup(t, "list")
		res := wireCall(t, fx, cc, "list", map[string]any{"namespace": nsMemories})
		if text := callContentText(res); res.IsError || !strings.Contains(text, memKey) {
			t.Errorf("A25 list memories: want %s, got IsError=%v %s", memKey, res.IsError, text)
		}
	})
	t.Run("update", func(t *testing.T) {
		fx, cc := setup(t, "update_in_recall")
		wantNotRefused(t, "A25 update memories", wireCall(t, fx, cc, "update_in_recall", map[string]any{"namespace": nsMemories, "key": memKey, "title": "new-title"}))
		wantRecord(t, fx, "A25 update memories", memKey, "new-title", memContent)
	})
	t.Run("ingest", func(t *testing.T) {
		fx, cc := setup(t, "ingest_files")
		before := memoriesCount(t, fx)
		wantNotRefused(t, "A25 ingest default", wireCall(t, fx, cc, "ingest_files", map[string]any{"path": ingestFile(t)}))
		if after := memoriesCount(t, fx); after <= before {
			t.Errorf("A25 ingest default: memories count %d -> %d, want it to grow", before, after)
		}
	})
	t.Run("memories_only_tools", testMemoriesOnlyToolsOn)
}

// A24, switch true: each namespace-less memories tool runs on /api, and no
// listed-tool Warn is logged.
func testMemoriesOnlyToolsOn(t *testing.T) {
	logs := captureLogs(t)
	fx := newSchemaFixture(t)
	seedRecord(t, fx, memKey, memory.DomainMemories)
	exportDir := t.TempDir()
	importPath := exportFixture(t, fx, exportDir)
	setConfig(t, fx, apiYAML(true, exportDir, a24Tools...))
	cc := publicSession(t, fx)
	exportPath := filepath.Join(exportDir, "out.jsonl")

	wantNotRefused(t, "A24 on remember", wireCall(t, fx, cc, "remember", map[string]any{"key": "rem-on", "value": "v"}))
	rememberStored(t, fx.store, "rem-on", "v")
	if res := wireCall(t, fx, cc, "recall", map[string]any{"key": memKey}); res.IsError || !strings.Contains(callContentText(res), memContent) {
		t.Errorf("A24 on recall: want the record, got IsError=%v %s", res.IsError, callContentText(res))
	}
	wantNotRefused(t, "A24 on forget", wireCall(t, fx, cc, "forget", map[string]any{"key": memKey}))
	if _, err := fx.store.Get(fx.ctx, memKey); err == nil {
		t.Error("A24 on forget: record still present")
	}
	wantNotRefused(t, "A24 on export_records", wireCall(t, fx, cc, "export_records", map[string]any{"filename": exportPath}))
	if _, err := os.Stat(exportPath); err != nil {
		t.Errorf("A24 on export_records: no export file: %v", err)
	}
	wantNotRefused(t, "A24 on import_records", wireCall(t, fx, cc, "import_records", map[string]any{"filename": importPath}))
	if _, err := fx.store.Get(fx.ctx, "imp-1"); err != nil {
		t.Errorf("A24 on import_records: imp-1 not imported: %v", err)
	}
	if n := logs.countLines("memories tool listed in safeTools"); n != 0 {
		t.Errorf("A24 on: %d listed-tool warnings, want 0", n)
	}
}

// A26: stdio and /api/internal ignore the switch.
func TestAPIMemoriesSwitchIgnoredOffAPI(t *testing.T) {
	fx := newSchemaFixture(t)
	seedRecord(t, fx, memKey, memory.DomainMemories)
	setConfig(t, fx, apiYAML(false, ""))
	if res := getWire(t, fx, map[string]any{"namespace": nsMemories, "key": memKey}); res.IsError || !strings.Contains(callContentText(res), memContent) {
		t.Errorf("A26 stdio get memories, switch false: want the record, got IsError=%v %s", res.IsError, callContentText(res))
	}
	internal := connectEndpoint(t, fx, fx.rs.RegisterSafeToolsInternal)
	if res := wireCall(t, fx, internal, "get", map[string]any{"namespace": nsMemories, "key": memKey}); res.IsError || !strings.Contains(callContentText(res), memContent) {
		t.Errorf("A26 /api/internal get memories, switch false: want the record, got IsError=%v %s", res.IsError, callContentText(res))
	}
}

// A29: the guard reads the live switch per call; schemas are fixed per session.
func TestAPIMemoriesSwitchReload(t *testing.T) {
	t.Run("off_applies_next_call", func(t *testing.T) {
		fx := newSchemaFixture(t)
		writeDynamicNamespaces(t, fx, nsMemories)
		seedRecord(t, fx, memKey, memory.DomainMemories)
		setConfig(t, fx, apiYAML(true, "", "get"))
		cc := publicSession(t, fx)
		args := map[string]any{"namespace": nsMemories, "key": memKey}
		if res := wireCall(t, fx, cc, "get", args); res.IsError || !strings.Contains(callContentText(res), memContent) {
			t.Fatalf("A29 before the flip: want the record, got IsError=%v %s", res.IsError, callContentText(res))
		}
		setConfig(t, fx, apiYAML(false, "", "get"))
		wantWireRefused(t, "A29 next call after turning the switch off", wireCall(t, fx, cc, "get", args), memContent)
	})
	t.Run("on_applies_next_session", func(t *testing.T) {
		fx := newSchemaFixture(t)
		seedRecord(t, fx, memKey, memory.DomainMemories)
		setConfig(t, fx, apiYAML(false, "", "get"))
		before := publicSession(t, fx)
		setConfig(t, fx, apiYAML(true, "", "get"))
		if got := enumStrings(t, clientToolSchemas(fx.ctx, t, before)["get"]); slices.Contains(got, nsMemories) {
			t.Errorf("A29 open session after turning the switch on: get enum = %v, want no memories", got)
		}
		args := map[string]any{"namespace": nsMemories, "key": memKey}
		wantEnumRejected(t, "A29 open session call", wireCall(t, fx, before, "get", args), memContent)
		after := publicSession(t, fx)
		if res := wireCall(t, fx, after, "get", args); res.IsError || !strings.Contains(callContentText(res), memContent) {
			t.Errorf("A29 next session: want the record, got IsError=%v %s", res.IsError, callContentText(res))
		}
	})
}

// toolNames lists a session's tool names, sorted.
func toolNames(ctx context.Context, t *testing.T, cc *mcp.ClientSession) []string {
	t.Helper()
	var names []string
	for name := range clientToolSchemas(ctx, t, cc) {
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}
