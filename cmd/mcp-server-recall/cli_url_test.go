package main

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

const staleHintLine = "MCP_REC_URL ends in /mcp; recall now serves /api"

// staleServer is a server that answers the old internal path with 410, as a
// recall built after 0018 does, and counts the requests it got there. It
// points MCP_REC_URL at its old /mcp base.
func staleServer(t *testing.T) *atomic.Int64 {
	t.Helper()
	hits := &atomic.Int64{}
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/mcp/internal" {
			hits.Add(1)
			http.Error(w, "recall moved to /api and /api/internal; update MCP_REC_URL", http.StatusGone)
			return
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(ts.Close)
	t.Setenv("MCP_REC_URL", ts.URL+"/mcp")
	return hits
}

// wantStaleHint checks a command's error for the A9 hint line, and that the
// command reached the old internal path.
func wantStaleHint(t *testing.T, command string, err error, hits *atomic.Int64) {
	t.Helper()
	if err == nil || !strings.Contains(err.Error(), staleHintLine) {
		t.Errorf("A9 %s against a stale MCP_REC_URL: want the hint line %q, got %v", command, staleHintLine, err)
	}
	if hits.Load() == 0 {
		t.Errorf("A9 %s: no request reached /mcp/internal", command)
	}
}

// A9, per command: export's connection fails on the 410 and its error carries
// the hint (export.go's deadline path).
func TestCLIStaleURLHintExport(t *testing.T) {
	hits := staleServer(t)
	err := exportCmd.RunE(exportCmd, []string{filepath.Join(t.TempDir(), "out.jsonl")})
	wantStaleHint(t, "export", err, hits)
}

// A9, per command: import (import.go's WaitForRecallServer path).
func TestCLIStaleURLHintImport(t *testing.T) {
	hits := staleServer(t)
	err := importCmd.RunE(importCmd, []string{filepath.Join(t.TempDir(), "in.jsonl")})
	wantStaleHint(t, "import", err, hits)
}

// A9, per command: prune (prune.go's WaitForRecallServer path).
func TestCLIStaleURLHintPrune(t *testing.T) {
	hits := staleServer(t)
	err := runPruneViaMCP("sessions", 30)
	wantStaleHint(t, "prune", err, hits)
}

// A9 (0018-MADR-serve-http-endpoints-on-api.md): a failed CLI connection
// while MCP_REC_URL still names the old path gets one hint line; the URL is
// not rewritten.
func TestCLIStaleRecallURLHint(t *testing.T) {
	const hint = staleHintLine
	base := errors.New("failed to connect to recall server after 10s")
	cases := []struct {
		name, url string
		hinted    bool
	}{
		{"old_path", "http://localhost:47669/mcp", true},
		{"old_path_slash", "http://localhost:47669/mcp/", true},
		{"new_path", "http://localhost:47669/api", false},
		{"unset", "", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("MCP_REC_URL", tc.url)
			got := withStaleURLHint(base)
			if !errors.Is(got, base) {
				t.Errorf("A9 %s: the original error is not wrapped: %v", tc.name, got)
			}
			if has := strings.Contains(got.Error(), hint); has != tc.hinted {
				t.Errorf("A9 %s: hint present = %v, want %v; error %q", tc.name, has, tc.hinted, got.Error())
			}
		})
	}
}
