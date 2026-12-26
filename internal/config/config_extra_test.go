package config

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestAuthorizedNamespaces(t *testing.T) {
	sandboxHome(t)
	c := New("1.0")
	ns := c.AuthorizedNamespaces()
	if len(ns) == 0 {
		t.Fatal("expected namespaces")
	}
}

func TestResolveAPIPort(t *testing.T) {
	t.Setenv("MCP_ENDPOINT_API_PORT", "9090")
	port := ResolveAPIPort()
	if port != 9090 {
		t.Fatalf("expected 9090, got %d", port)
	}

	t.Setenv("MCP_ENDPOINT_API_PORT", "")
	port2 := ResolveAPIPort()
	if port2 != 47669 {
		t.Fatalf("expected fallback 47669, got %d", port2)
	}
}

// A8 (0018-MADR-serve-http-endpoints-on-api.md): the default base URL ends
// in /api; an override is returned verbatim.
func TestResolveRecallURL(t *testing.T) {
	t.Setenv("MCP_REC_URL", "http://test")
	url := ResolveRecallURL()
	if url != "http://test" {
		t.Fatalf("expected http://test, got %s", url)
	}
	t.Setenv("MCP_REC_URL", "")
	t.Setenv("MCP_ENDPOINT_API_PORT", "")
	if got, want := ResolveRecallURL(), "http://localhost:47669/api"; got != want {
		t.Errorf("A8 default recall URL = %q, want %q", got, want)
	}
	t.Setenv("MCP_ENDPOINT_API_PORT", "48669")
	if got, want := ResolveRecallURL(), "http://localhost:48669/api"; got != want {
		t.Errorf("A8 default recall URL with a port override = %q, want %q", got, want)
	}
}

// writeRecallYAML writes recall.yaml into the sandboxed config directory.
func writeRecallYAML(t *testing.T, body string) {
	t.Helper()
	dir, err := ConfigDir()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "recall.yaml"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

var defaultSafeToolsInternal = []string{
	"recall", "export_records", "import_records", "save_to_recall", "search", "get", "list",
	"delete", "prune_records", "forget", "reload_cache", "get_internal_logs", "get_metrics",
}

// A15: the struct reads safeToolsInternal; the old template spelling
// safetools_internal is not read, so the default list applies.
func TestSafeToolsInternalYAMLKey(t *testing.T) {
	t.Run("camel_key_honoured", func(t *testing.T) {
		sandboxHome(t)
		writeRecallYAML(t, "safeToolsInternal:\n  - get\n")
		if got := New("t").SafeToolsInternal(); !slices.Equal(got, []string{"get"}) {
			t.Errorf("A15 safeToolsInternal: [get] read as %v, want [get]", got)
		}
	})
	t.Run("underscore_key_ignored", func(t *testing.T) {
		sandboxHome(t)
		writeRecallYAML(t, "safetools_internal:\n  - get\n")
		if got := New("t").SafeToolsInternal(); !slices.Equal(got, defaultSafeToolsInternal) {
			t.Errorf("A15 safetools_internal: [get] read as %v, want the default list %v", got, defaultSafeToolsInternal)
		}
	})
}

// A14: with no safetools key, the four defaults apply.
func TestSafeToolsDefault(t *testing.T) {
	sandboxHome(t)
	want := []string{"save_to_recall", "search", "get", "list"}
	if got := New("t").SafeTools(); !slices.Equal(got, want) {
		t.Errorf("A14 SafeTools() with no key = %v, want %v", got, want)
	}
}

// A16: apiallowmemories defaults to false and reads true from the file.
func TestAPIAllowMemoriesDefault(t *testing.T) {
	t.Run("absent", func(t *testing.T) {
		sandboxHome(t)
		if New("t").APIAllowMemories() {
			t.Error("A16 no key: APIAllowMemories() = true, want false")
		}
	})
	t.Run("true", func(t *testing.T) {
		sandboxHome(t)
		writeRecallYAML(t, "apiallowmemories: true\n")
		if !New("t").APIAllowMemories() {
			t.Error("A16 apiallowmemories: true: APIAllowMemories() = false, want true")
		}
	})
}
