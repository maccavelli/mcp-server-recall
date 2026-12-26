package main

import (
	"bytes"
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/maccavelli/mcp-server-recall/internal/config"
	"github.com/maccavelli/mcp-server-recall/internal/memory"
	"github.com/maccavelli/mcp-server-recall/internal/server"
	"github.com/maccavelli/mcplib"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Tests for 0018-MADR-serve-http-endpoints-on-api.md, rows A1 to A6 and A31.

// syncLog collects slog output from any goroutine.
type syncLog struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (l *syncLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.Write(p)
}

func (l *syncLog) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.String()
}

// count counts the log lines holding every part.
func (l *syncLog) count(parts ...string) int {
	n := 0
	for line := range strings.SplitSeq(l.String(), "\n") {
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

// countEnding counts the log lines that end with suffix and hold every part.
func (l *syncLog) countEnding(suffix string, parts ...string) int {
	n := 0
	for line := range strings.SplitSeq(l.String(), "\n") {
		ok := strings.HasSuffix(line, suffix)
		for _, p := range parts {
			ok = ok && strings.Contains(line, p)
		}
		if ok {
			n++
		}
	}
	return n
}

func captureSlog(t *testing.T) *syncLog {
	t.Helper()
	l := &syncLog{}
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(l, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(prev) })
	return l
}

// newAPIRecallServer builds a real recall server on an isolated home, with
// the telemetry listener off, and the safeTools lists given as recall.yaml.
func newAPIRecallServer(t *testing.T, yaml string) *server.MCPRecallServer {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, ".local", "share"))
	t.Setenv("XDG_CACHE_HOME", filepath.Join(home, ".cache"))
	t.Setenv("USERPROFILE", home)
	t.Setenv("APPDATA", filepath.Join(home, "AppData", "Roaming"))
	t.Setenv("LOCALAPPDATA", filepath.Join(home, "AppData", "Local"))
	t.Setenv("MCP_TELEMETRY_UDP_PORTS", "none")
	if yaml != "" {
		dir, err := config.ConfigDir()
		if err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "recall.yaml"), []byte(yaml), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	cfg := config.New("t")
	ctx, cancel := context.WithCancel(t.Context())
	store, err := memory.NewMemoryStore(ctx, filepath.Join(home, "db"), "", 0, config.BatchConfig{MaxBatchSize: 16})
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	rs, err := server.NewMCPRecallServer(ctx, cfg, store, mcplib.NewLogBuffer(), slog.Default(), nil, nil)
	if err != nil {
		cancel()
		_ = store.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() {
		rs.Close()
		_ = store.Close()
		cancel()
	})
	return rs
}

// connectHTTP initializes an MCP client named name against url.
func connectHTTP(t *testing.T, url, name string) *mcp.ClientSession {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	t.Cleanup(cancel)
	cc, err := mcp.NewClient(&mcp.Implementation{Name: name, Version: "0"}, nil).Connect(ctx, &mcp.StreamableClientTransport{Endpoint: url, MaxRetries: -1}, nil)
	if err != nil {
		t.Fatalf("connect %s: %v", url, err)
	}
	t.Cleanup(func() { _ = cc.Close() })
	return cc
}

func httpToolNames(t *testing.T, cc *mcp.ClientSession) []string {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	var names []string
	for tool, err := range cc.Tools(ctx, nil) {
		if err != nil {
			t.Fatalf("list tools: %v", err)
		}
		names = append(names, tool.Name)
	}
	slices.Sort(names)
	return names
}

// serveLocal sends one request to mux from a loopback peer.
func serveLocal(mux http.Handler, method, path string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(`{}`))
	req.RemoteAddr = "127.0.0.1:50000"
	rr := httptest.NewRecorder()
	mux.ServeHTTP(rr, req)
	return rr
}

const apiListsYAML = "safetools:\n  - search\n  - list\nsafeToolsInternal:\n  - get\n  - delete\n"

func TestAPIMux(t *testing.T) {
	t.Run("api_serves_safe_tools", func(t *testing.T) {
		ts := httptest.NewServer(newAPIMux(newAPIRecallServer(t, apiListsYAML)))
		t.Cleanup(ts.Close)
		want := []string{"get_internal_logs", "list", "search"}
		if got := httpToolNames(t, connectHTTP(t, ts.URL+"/api", "api-probe")); !slices.Equal(got, want) {
			t.Errorf("A1 /api tools = %v, want %v", got, want)
		}
	})
	t.Run("internal_serves_internal_tools", func(t *testing.T) {
		ts := httptest.NewServer(newAPIMux(newAPIRecallServer(t, apiListsYAML)))
		t.Cleanup(ts.Close)
		want := []string{"delete", "get", "get_internal_logs"}
		if got := httpToolNames(t, connectHTTP(t, ts.URL+"/api/internal", "internal-probe")); !slices.Equal(got, want) {
			t.Errorf("A2 /api/internal tools = %v, want %v", got, want)
		}
	})
	t.Run("old_paths_gone", func(t *testing.T) {
		logs := captureSlog(t)
		mux := newAPIMux(nil)
		for _, path := range []string{"/mcp", "/mcp/internal"} {
			for range 2 {
				rr := serveLocal(mux, http.MethodPost, path)
				if rr.Code != http.StatusGone || !strings.Contains(rr.Body.String(), "recall moved to /api and /api/internal; update MCP_REC_URL") {
					t.Errorf("A3 %s: status %d body %q, want 410 with the move hint", path, rr.Code, rr.Body.String())
				}
			}
			if n := logs.countEnding("path="+path, "level=WARN", "removed recall path"); n != 1 {
				t.Errorf("A3 %s after two hits: %d Warn lines, want 1\n%s", path, n, logs.String())
			}
		}
	})
	t.Run("unregistered_paths_404", func(t *testing.T) {
		mux := newAPIMux(nil)
		for _, path := range []string{"/", "/api/", "/api/internal/", "/apix", "/api/other"} {
			rr := serveLocal(mux, http.MethodPost, path)
			if rr.Code != http.StatusNotFound || !strings.Contains(rr.Body.String(), "404 page not found") {
				t.Errorf("A4 %s: status %d body %q, want the mux 404", path, rr.Code, rr.Body.String())
			}
		}
	})
	t.Run("non_loopback_403", func(t *testing.T) {
		mux := newAPIMux(nil)
		// The old paths' 410 sits behind the same guard (A3).
		for _, path := range []string{"/api", "/api/internal", "/mcp", "/mcp/internal"} {
			req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(`{}`))
			req.RemoteAddr = "192.0.2.1:1"
			rr := httptest.NewRecorder()
			mux.ServeHTTP(rr, req)
			if rr.Code != http.StatusForbidden {
				t.Errorf("A5 %s from 192.0.2.1: status %d, want 403", path, rr.Code)
			}
		}
	})
	t.Run("audit_registry", func(t *testing.T) {
		httpClients = &ClientRegistry{clients: make(map[string]string)}
		ts := httptest.NewServer(newAPIMux(newAPIRecallServer(t, apiListsYAML)))
		t.Cleanup(ts.Close)
		connectHTTP(t, ts.URL+"/api/internal", "internal-audit-probe")
		if got := httpClients.GetClients(); len(got) != 0 {
			t.Errorf("A6 initialize on /api/internal registered %v, want no client", got)
		}
		connectHTTP(t, ts.URL+"/api", "api-audit-probe")
		var names []string
		for _, name := range httpClients.GetClients() {
			names = append(names, name)
		}
		if !slices.Contains(names, "api-audit-probe") {
			t.Errorf("A6 initialize on /api: registry clients %v, want api-audit-probe", names)
		}
	})
	t.Run("startup_log_names_paths", func(t *testing.T) {
		logs := captureSlog(t)
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		srv := startStreamableHTTPAPI(ctx, nil, make(chan error, 1), 0)
		_ = srv.Close()
		if logs.count("starting Streamable HTTP API", "paths=\"[/api /api/internal]\"") != 1 {
			t.Errorf("A31 startup log does not name both paths:\n%s", logs.String())
		}
	})
}
