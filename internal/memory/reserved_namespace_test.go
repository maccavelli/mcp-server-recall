package memory

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/maccavelli/mcp-server-recall/internal/config"
)

// Tests for 0016-MADR-get-queries-all-namespaces.md, rows S21, S29, S30, S31:
// the store refuses the domain "all" on every write path.

func newReservedTestStore(t *testing.T) (*MemoryStore, context.Context) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	store, err := NewMemoryStore(ctx, t.TempDir(), "", 0, config.BatchConfig{MaxBatchSize: 100})
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = store.Close()
		cancel()
	})
	return store, ctx
}

// storedUnderAll counts the records indexed under the domain "all".
func storedUnderAll(ctx context.Context, t *testing.T, store *MemoryStore) int {
	t.Helper()
	found, err := store.GetByAttributes(ctx, ReservedNamespaceAll, &AttributeQuery{})
	if err != nil {
		t.Fatal(err)
	}
	return len(found)
}

func TestSaveRejectsReservedNamespace(t *testing.T) {
	t.Run("save", func(t *testing.T) {
		store, ctx := newReservedTestStore(t)
		_, err := store.Save(ctx, "t", "save-all", "c", "cat", nil, "all", 0)
		if !errors.Is(err, ErrReservedNamespace) {
			t.Errorf("S21 Save to all: err = %v, want ErrReservedNamespace", err)
		}
		if _, gErr := store.Get(ctx, "save-all"); gErr == nil {
			t.Error("S21 Save to all stored the record")
		}
	})
	t.Run("save_batch", func(t *testing.T) {
		store, ctx := newReservedTestStore(t)
		_, _, err := store.SaveBatch(ctx, []BatchEntry{
			{Key: "batch-ok", Value: "v", Domain: DomainStandards},
			{Key: "batch-all", Value: "v", Domain: "all"},
		})
		if !errors.Is(err, ErrReservedNamespace) {
			t.Errorf("S21 SaveBatch with an all entry: err = %v, want ErrReservedNamespace", err)
		}
		for _, key := range []string{"batch-ok", "batch-all"} {
			if _, gErr := store.Get(ctx, key); gErr == nil {
				t.Errorf("S21 SaveBatch with an all entry stored %s", key)
			}
		}
	})
	t.Run("process_path_file", func(t *testing.T) {
		store, ctx := newReservedTestStore(t)
		file := filepath.Join(t.TempDir(), "note.md")
		if err := os.WriteFile(file, []byte("# Heading\n\nbody\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := store.ProcessPath(ctx, file, "all"); !errors.Is(err, ErrReservedNamespace) {
			t.Errorf("S21 ProcessPath file to all: err = %v, want ErrReservedNamespace", err)
		}
		if n := storedUnderAll(ctx, t, store); n != 0 {
			t.Errorf("S21 ProcessPath file to all stored %d records", n)
		}
	})
	t.Run("process_path_dir", func(t *testing.T) {
		store, ctx := newReservedTestStore(t)
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "note.md"), []byte("# Heading\n\nbody\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := store.ProcessPath(ctx, dir, "all"); !errors.Is(err, ErrReservedNamespace) {
			t.Errorf("S31 ProcessPath directory to all: err = %v, want ErrReservedNamespace", err)
		}
		if n := storedUnderAll(ctx, t, store); n != 0 {
			t.Errorf("S31 ProcessPath directory to all stored %d records", n)
		}
	})
	t.Run("case_variant_allowed", func(t *testing.T) {
		store, ctx := newReservedTestStore(t)
		if _, err := store.Save(ctx, "t", "save-All", "c", "cat", nil, "All", 0); err != nil {
			t.Fatalf("S29 Save to All: %v", err)
		}
		rec, err := store.Get(ctx, "save-All")
		if err != nil || rec.Domain != "All" {
			t.Errorf("S29 Save to All: rec = %v, err = %v, want domain All", rec, err)
		}
	})
}

// S30: an import holding an all record stores the buffers before it and none
// of the buffer that holds it.
func TestImportRejectsReservedNamespace(t *testing.T) {
	store, ctx := newReservedTestStore(t)
	var b strings.Builder
	for i := 1; i <= 101; i++ {
		fmt.Fprintf(&b, `{"key":"imp-%03d","content":"c%d","domain":"standards","category":"c"}`+"\n", i, i)
	}
	b.WriteString(`{"key":"imp-bad","content":"bad","domain":"all","category":"c"}` + "\n")
	file := filepath.Join(t.TempDir(), "import.jsonl")
	if err := os.WriteFile(file, []byte(b.String()), 0o600); err != nil {
		t.Fatal(err)
	}

	stored, _, err := store.ImportJSONL(ctx, file, "")
	if !errors.Is(err, ErrReservedNamespace) {
		t.Fatalf("S30 import: err = %v, want ErrReservedNamespace", err)
	}
	if stored != 100 {
		t.Errorf("S30 import: stored = %d, want 100 (the first buffer)", stored)
	}
	for i := 1; i <= 100; i++ {
		key := fmt.Sprintf("imp-%03d", i)
		if _, gErr := store.Get(ctx, key); gErr != nil {
			t.Errorf("S30 import: %s from the first buffer is missing: %v", key, gErr)
		}
	}
	for _, key := range []string{"imp-101", "imp-bad"} {
		if _, gErr := store.Get(ctx, key); gErr == nil {
			t.Errorf("S30 import: %s from the rejected buffer was stored", key)
		}
	}
}
