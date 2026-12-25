package server

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/maccavelli/mcp-server-recall/internal/memory"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// S21 (0016-MADR-get-queries-all-namespaces.md): every write tool refuses the
// namespace "all", even when the dynamic cache lists it.
func TestWriteToolsRejectAllNamespace(t *testing.T) {
	exportDir := t.TempDir()
	t.Setenv("MCP_RECALL_EXPORTDIR", exportDir)
	fx := newSchemaFixture(t)
	writeDynamicNamespaces(t, fx, nsAll)
	seedRecord(t, fx, "upd-1", memory.DomainStandards)

	ingestDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(ingestDir, "note.md"), []byte("# Heading\n\nbody text\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	importFile := filepath.Join(exportDir, "reserved.jsonl")
	line := `{"key":"imp-all","content":"imported","domain":"all","category":"c"}` + "\n"
	if err := os.WriteFile(importFile, []byte(line), 0o600); err != nil {
		t.Fatal(err)
	}

	calls := map[string]func() (*mcp.CallToolResult, any, error){
		"save_to_recall": func() (*mcp.CallToolResult, any, error) {
			return fx.rs.handleSaveToRecall(fx.ctx, nil, SaveToRecallInput{
				Namespace: nsAll, Key: "save-all", ServerID: "srv", ProjectID: "p", Outcome: "ok", StateData: "state",
			})
		},
		"ingest_files": func() (*mcp.CallToolResult, any, error) {
			return fx.rs.handleIngestFiles(fx.ctx, nil, IngestFilesInput{Path: ingestDir, Namespace: nsAll})
		},
		"import_records": func() (*mcp.CallToolResult, any, error) {
			return fx.rs.handleImportMemories(fx.ctx, nil, ImportMemoriesInput{Filename: importFile})
		},
		"update_in_recall": func() (*mcp.CallToolResult, any, error) {
			return fx.rs.handleUpdateInRecall(fx.ctx, nil, UpdateInRecallInput{Namespace: nsAll, Key: "upd-1", Title: "renamed"})
		},
	}
	for name, call := range calls {
		t.Run(name, func(t *testing.T) {
			res, _, err := call()
			if err != nil {
				t.Fatalf("S21 %s: want an IsError result, got Go error %v", name, err)
			}
			if res == nil || !res.IsError || !strings.Contains(callContentText(res), `namespace "all" is reserved`) {
				t.Errorf("S21 %s: want an IsError result naming the reservation, got %v", name, res)
				if res != nil {
					t.Logf("text: %s", callContentText(res))
				}
			}
		})
	}

	stored, err := fx.store.GetByAttributes(fx.ctx, nsAll, &memory.AttributeQuery{})
	if err != nil {
		t.Fatal(err)
	}
	if len(stored) != 0 {
		t.Errorf("S21: %d records stored under domain all, want 0", len(stored))
	}
	if rec, err := fx.store.Get(fx.ctx, "upd-1"); err != nil || rec.Title != "title-upd-1" {
		t.Errorf("S21 update_in_recall: the record changed: %v %v", rec, err)
	}
}
