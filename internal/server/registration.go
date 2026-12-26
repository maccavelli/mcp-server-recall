// Package server provides functionality for the server subsystem.
package server

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"slices"

	"github.com/maccavelli/mcp-server-recall/internal/memory"
	"github.com/maccavelli/mcplib"

	mcpschema "github.com/maccavelli/mcplib/schema"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// deriveSchema wraps schema.Derive so every object schema published by an
// add() site declares an explicit top-level required array, even when
// reflection produced none. An absent key makes consumers guess; an empty
// array states the unconditional requirement explicitly. A present required
// key is preserved verbatim. Non-object or unreadable results pass through
// unchanged.
func deriveSchema[In any](namespaces ...string) func(*mcp.Tool) {
	derive := mcpschema.Derive[In](namespaces...)
	return func(t *mcp.Tool) {
		derive(t)
		schema, ok := t.InputSchema.(map[string]any)
		if !ok || schema == nil {
			return
		}
		if _, exists := schema["required"]; !exists {
			schema["required"] = []any{}
		}
	}
}

// endpointScope names the endpoint a tool set is registered for
// (0018-MADR-serve-http-endpoints-on-api.md A17 to A29; 0016 S16, S32).
type endpointScope int

const (
	// scopeFull is stdio and /api/internal: memories and the all selector are
	// served whatever apiallowmemories says.
	scopeFull endpointScope = iota
	// scopePublic is /api: its handlers refuse memories while the live
	// apiallowmemories is false, read on every call (A29).
	scopePublic
)

// registeredTools are the tools registerAll gates on an endpoint's list.
var registeredTools = []string{
	"remember", "recall", "get_metrics", "save_to_recall", "forget",
	"reload_cache", "prune_records", "export_records", "import_records",
	"ingest_files", "search", "list", "get", "delete", "update_in_recall",
}

// diagnosticTool is registered on every endpoint outside the lists (A11).
const diagnosticTool = "get_internal_logs"

// neverOnAPITool is served on stdio and /api/internal only, whatever
// safeTools and apiallowmemories say (A39, owner ruling R1).
const neverOnAPITool = "prune_records"

// memoriesOnlyTools read or write memories or the whole store with no
// namespace argument; on /api the switch governs them (A24).
var memoriesOnlyTools = []string{"recall", "remember", "forget", "export_records", "import_records"}

// getEnum is get's namespace enum. A nil list stays nil (no enum, as when
// the server has no config). The full variant appends memories, then all,
// each only when absent (S1, S28).
func getEnum(authorized []string, full bool) []string {
	if authorized == nil {
		return nil
	}
	enum := slices.Clone(authorized)
	if !full {
		return enum
	}
	for _, name := range []string{nsMemories, memory.ReservedNamespaceAll} {
		if !slices.Contains(enum, name) {
			enum = append(enum, name)
		}
	}
	return enum
}

// apiAllowMemories reads the live switch.
func (rs *MCPRecallServer) apiAllowMemories() bool {
	return rs != nil && rs.cfg != nil && rs.cfg.APIAllowMemories()
}

// endpointNamespaces is the namespace enum for an endpoint's tools: the
// authorized list, without memories unless the endpoint serves it at build
// time (A17 to A19, A25).
func (rs *MCPRecallServer) endpointNamespaces(full bool) []string {
	if rs == nil || rs.cfg == nil {
		return nil
	}
	namespaces := rs.cfg.AuthorizedNamespaces()
	if full {
		return namespaces
	}
	return slices.DeleteFunc(namespaces, func(n string) bool { return n == nsMemories })
}

func add[In any](
	rs *MCPRecallServer,
	srv *mcp.Server,
	safeMap map[string]bool,
	name, desc string,
	handler func(context.Context, *mcp.CallToolRequest, In) (*mcp.CallToolResult, any, error),
) {
	if safeMap != nil && !safeMap[name] {
		return
	}
	var namespaces []string
	if rs != nil && rs.cfg != nil {
		namespaces = rs.cfg.AuthorizedNamespaces()
	}
	addNS(rs, srv, safeMap, name, desc, namespaces, handler)
}

// addNS registers a tool whose namespace enum is the given list.
func addNS[In any](
	rs *MCPRecallServer,
	srv *mcp.Server,
	safeMap map[string]bool,
	name, desc string,
	namespaces []string,
	handler func(context.Context, *mcp.CallToolRequest, In) (*mcp.CallToolResult, any, error),
) {
	if safeMap != nil && !safeMap[name] {
		return
	}

	wrapped := func(ctx context.Context, req *mcp.CallToolRequest, in In) (*mcp.CallToolResult, any, error) {
		if rs != nil && rs.closed.Load() {
			return nil, nil, fmt.Errorf("server is shutting down")
		}
		if req != nil && req.Params != nil && len(req.Params.Arguments) > 0 {
			var check In
			dec := json.NewDecoder(bytes.NewReader(req.Params.Arguments))
			dec.DisallowUnknownFields()
			if err := dec.Decode(&check); err != nil {
				return nil, nil, fmt.Errorf("invalid request arguments: %w", err)
			}
		}
		return handler(ctx, req, in)
	}
	mcplib.HardenedAddTool(srv, &mcp.Tool{Name: name, Description: desc}, wrapped, mcplib.WithSchemaDerival(deriveSchema[In](namespaces...)))
}

// registerAll registers the tools on srv. A nil safeMap registers every tool
// (stdio). The memories switch is read once here to choose get's variant and
// the enums (A25); /api handlers read it again on every call (A29).
func (rs *MCPRecallServer) registerAll(srv *mcp.Server, safeMap map[string]bool, scope endpointScope) {
	full := scope == scopeFull || rs.apiAllowMemories()
	ns := rs.endpointNamespaces(full)
	addNS(rs, srv, safeMap, "remember", "[DIRECTIVE: Dialogue Ingestion] Archives unstructured chat inputs into the semantic vector engine. Use exclusively to persist natural language human-agent interactions. [PROSE: Use this tool to save a conversational summary or informal note into the semantic memory database so it can be searched later.] Keywords: memorize-chat, archive-dialogue, persist-conversation-snippet", ns, publicMemoriesOnly(rs, scope, rs.handleRemember))
	addNS(rs, srv, safeMap, "recall", "[DIRECTIVE: Historical Interaction Fetcher] Pulls verbatim transcripts of previous AI-human turns using a specific chronological token. Strictly for dialogue reconstruction. [PROSE: Use this tool to retrieve exactly what was said in a past conversation by referencing its specific dialogue identifier.] Keywords: read-transcript, fetch-chat-turn, reconstruct-historical-interaction", ns, publicMemoriesOnly(rs, scope, rs.handleRecall))
	addNS(rs, srv, safeMap, "get_metrics", "[DIRECTIVE: Recall System Telemetry Monitor] Emits live instrumentation data for the recall server, including memory allocation, cache hit ratios, and storage volume statistics. [PROSE: Use this tool to check the system health, memory usage, or performance statistics of the recall database server.] Keywords: ram-instrumentation, runtime-statistics, monitor-storage-capacity", ns, rs.handleGetMetrics)
	addNS(rs, srv, safeMap, "save_to_recall", "[DIRECTIVE: JSON Blob Writer] Writes strictly formatted JSON configuration payloads directly to a namespace partition. Used purely for structured state serialization. [PROSE: Use this tool when you have a fully formed, new standard or project specification payload that you need to save into the database.] Keywords: serialize-json-state, write-config-payload, format-structural-blob", ns, rs.handleSaveToRecall)
	addNS(rs, srv, safeMap, "forget", "[DIRECTIVE: Chat Transcript Eraser] Permanently drops informal conversational dialogue entries from the matrix. Do not use for structured keys or files. [PROSE: Use this tool to erase a specific, informal conversation or dialogue snippet from memory so it is no longer referenced.] Keywords: drop-chat-snippet, erase-informal-dialogue, scrub-transcript-memory", ns, publicMemoriesOnly(rs, scope, rs.handleForget))
	addNS(rs, srv, safeMap, "reload_cache", "[DIRECTIVE: Recall Index Reconstruction] Forces a cold reboot of the recall Bleve full-text engine to repair matrix drift. Administrative utility to rebuild search structures. [PROSE: Use this tool if search results seem broken or out of sync, as it will completely rebuild the full-text search index from scratch.] Keywords: cold-reboot-bleve, rebuild-fulltext-engine, repair-matrix-drift", ns, rs.handleReloadCache)
	mcplib.RegisterDiagnosticTool(
		srv,
		rs.logs,
		"recall persistence engine",
	)
	if scope == scopeFull {
		addNS(rs, srv, safeMap, neverOnAPITool, "[DIRECTIVE: Recall TTL Garbage Collection] Identifies and purges stale items from the recall database that have exceeded their time-to-live threshold. Primarily used for automated lifecycle maintenance. [PROSE: Use this tool to force a garbage collection cycle and delete any records that have expired.] Keywords: ttl-cleanup, purge-stale-items, automated-lifecycle-maintenance", ns, rs.handleContextVacuum)
	}

	addNS(rs, srv, safeMap, "export_records", "[DIRECTIVE: Recall Outbound File Archiver] Serializes the complete recall database state to a JSONL file on the host filesystem for offsite disaster recovery. [PROSE: Use this tool to trigger a complete backup of the database to a local file for safekeeping.] Keywords: write-jsonl-backup, offsite-disaster-recovery, serialize-to-host-file", ns, publicMemoriesOnly(rs, scope, rs.handleExportMemories))
	addNS(rs, srv, safeMap, "import_records", "[DIRECTIVE: Recall Inbound Recovery Loader] Deserializes a JSONL file from the host filesystem to completely overwrite the current recall database mapping. [PROSE: Use this tool to restore the database from a previous JSONL backup file, completely wiping current data in the process.] Keywords: read-jsonl-backup, load-recovery-file, overwrite-active-database", ns, publicMemoriesOnly(rs, scope, rs.handleImportMemories))
	addNS(rs, srv, safeMap, "ingest_files", "[DIRECTIVE: Documentation Library Importer] Ingests physical text, markdown, JSON, or XML documentation files directly into the personal memories namespace. Use this exclusively to build out a personalized reference library. [PROSE: Use this tool to upload a file from your local disk directly into the database as a new memory or reference document.] Keywords: import-documentation-file, build-reference-library, ingest-markdown-text", ns, rs.ingestHandler(scope))

	if safeMap == nil || safeMap["search"] {
		addNS(rs, srv, safeMap, "search", "[DIRECTIVE: Fuzzy Semantic Scanner] Performs RAG comparisons against the embedding matrix to discover conceptually similar passages. Do not use for exact URI lookups. [PROSE: Use this tool to perform a fuzzy search across all records using natural language keywords to find relevant information.] Keywords: rag-comparisons, discover-conceptual-similarity, fuzzy-passage-scanner", ns, rs.searchHandler(scope))
	}
	if safeMap == nil || safeMap["list"] {
		addNS(rs, srv, safeMap, "list", "[DIRECTIVE: String Array Generator] Outputs a flat list of all exact URIs within a partition. Use strictly to see what identifiers exist before attempting targeted lookups. [PROSE: Use this tool to get a full list of all available keys or record names within a specific namespace, like 'standards' or 'projects'.] Keywords: output-flat-list, show-identifier-strings, partition-uri-dump", ns, rs.listHandler(scope))
	}
	if safeMap == nil || safeMap["get"] {
		addNS(rs, srv, safeMap, "get", "[DIRECTIVE: Precision Payload Retriever] Retrieves strictly formatted JSON data by exact URI identifier, batch keys, or via programmatic attribute queries (tags, session_id, symbolname). [PROSE: Use this tool when you know the exact key or specific tags of a record and need to download its full content and metadata.] Keywords: retrieve-precision-data, read-specific-uri, attribute-query-retrieval", getEnum(ns, full), rs.getHandler(scope))
	}
	if safeMap == nil || safeMap["delete"] {
		addNS(rs, srv, safeMap, "delete", "[DIRECTIVE: Targeted URI Destructor] Hard-deletes a single structural entity using its exact string identifier. Distinct from garbage collection or conversational erasure. [PROSE: Use this tool to permanently and precisely delete a specific memory, standard, or record from the database by its exact key.] Keywords: hard-delete-entity, obliterate-specific-uri, targeted-structural-removal", ns, rs.handleUniversalDelete)
	}
	if safeMap == nil || safeMap["update_in_recall"] {
		addNS(rs, srv, safeMap, "update_in_recall", "[DIRECTIVE: In-Place Record Mutator] Edits a Recall DB record natively in-place by applying exact-match text replacements to its content, and allows renaming the key or updating metadata. [PROSE: Use this tool to surgically update, rename, or re-categorize an existing record in the database without downloading its full payload.] Keywords: edit, update, in-place, mutate, rename, metadata", ns, rs.updateHandler(scope))
	}
}

// registerTools registers all MCP tools on the primary server.
func (rs *MCPRecallServer) registerTools() {
	rs.registerAll(rs.mcpServer, nil, scopeFull)
	slog.Info("All hardened and featured tools registered")
}

// ReloadTools dynamically rebuilds tool schemas and re-registers them when configuration changes.
func (rs *MCPRecallServer) ReloadTools() {
	slog.Info("Reloading MCP tools to reflect dynamic namespace configuration")

	rs.mcpServer.RemoveTools(registeredTools...)
	rs.registerTools()
}

// warnOnce logs msg at Warn once per key for this server, which is once per
// process: serve builds one server (A12, A24).
func (rs *MCPRecallServer) warnOnce(key, msg string, args ...any) {
	if _, seen := rs.warned.LoadOrStore(key, true); !seen {
		slog.Warn(msg, args...)
	}
}

// listMap turns a configured tool list into registerAll's map, logging one
// Warn per distinct name that matches no tool (A12). get_internal_logs counts
// as known (A11).
func (rs *MCPRecallServer) listMap(listName, endpoint string, names []string) map[string]bool {
	safeMap := make(map[string]bool, len(names))
	for _, name := range names {
		safeMap[name] = true
		if name != diagnosticTool && !slices.Contains(registeredTools, name) {
			rs.warnOnce("unknown:"+listName+":"+name, "unknown tool in "+listName, "tool", name, "endpoint", endpoint)
		}
	}
	return safeMap
}

// RegisterSafeTools registers the safeTools list on an /api session server.
// The list and the memories switch are read per session (A28, A25).
// prune_records is never registered here; naming it logs one Warn (A39).
func (rs *MCPRecallServer) RegisterSafeTools(srv *mcp.Server) {
	safeConfig := rs.cfg.SafeTools()
	safeMap := rs.listMap("safeTools", "/api", safeConfig)
	if safeMap[neverOnAPITool] {
		rs.warnOnce("never:"+neverOnAPITool, "tool in safeTools is never served on /api", "tool", neverOnAPITool, "endpoint", "/api")
	}
	if !rs.apiAllowMemories() {
		for _, name := range memoriesOnlyTools {
			if safeMap[name] {
				rs.warnOnce("memories:"+name, "memories tool listed in safeTools refuses on /api while apiallowmemories is false", "tool", name, "endpoint", "/api")
			}
		}
	}
	rs.registerAll(srv, safeMap, scopePublic)
	slog.Info("safeTools registered on /api", fieldCount, len(safeConfig))
}

// RegisterSafeToolsInternal registers the safeToolsInternal list on an
// /api/internal session server.
func (rs *MCPRecallServer) RegisterSafeToolsInternal(srv *mcp.Server) {
	safeConfig := rs.cfg.SafeToolsInternal()
	safeMap := rs.listMap("safeToolsInternal", "/api/internal", safeConfig)
	rs.registerAll(srv, safeMap, scopeFull)
	slog.Info("safeToolsInternal registered on /api/internal", fieldCount, len(safeConfig))
}
