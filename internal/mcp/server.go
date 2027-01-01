// Package mcp implements the Model Context Protocol (MCP) JSON-RPC 2.0 server over standard I/O.
package mcp

import (
	"bufio"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/recscse/codive/internal/db"
	"github.com/recscse/codive/internal/git"
	"github.com/recscse/codive/internal/graph"
	"github.com/recscse/codive/internal/indexer"
	"github.com/recscse/codive/internal/ranker"
	"github.com/recscse/codive/internal/scanner"
	"github.com/recscse/codive/internal/symbols"
	"github.com/recscse/codive/internal/workspace"
)

// JSONRPCRequest represents an incoming JSON-RPC 2.0 message.
type JSONRPCRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      any             `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
	// Result and Error are set when the message is the client's response to
	// a request the server sent (such as roots/list); Method is then empty.
	Result json.RawMessage `json:"result,omitempty"`
	Error  *JSONRPCError   `json:"error,omitempty"`
}

// JSONRPCResponse represents an outgoing JSON-RPC 2.0 response.
type JSONRPCResponse struct {
	JSONRPC string        `json:"jsonrpc"`
	ID      any           `json:"id,omitempty"`
	Result  any           `json:"result,omitempty"`
	Error   *JSONRPCError `json:"error,omitempty"`
}

// JSONRPCError represents a JSON-RPC 2.0 error object.
type JSONRPCError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

// Tool represents an MCP Tool definition.
type Tool struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
}

// ContentItem represents a text content piece in MCP tool response.
type ContentItem struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

// ToolCallResult represents the output format of a tool execution.
type ToolCallResult struct {
	Content []ContentItem `json:"content"`
	IsError bool          `json:"isError,omitempty"`
}

// Server handles MCP JSON-RPC protocol messages over reader/writer streams.
type Server struct {
	rootDir  string
	version  string
	database *sql.DB
	// pool holds the database connections opened for workspaces. It is the
	// server's own unless SetDatabasePool shared one in.
	pool *DBPool
	// gate, when set, runs before every tool call and may refuse it. A daemon
	// uses it to hold tool calls until the repository's index exists, while
	// initialize and tools/list are answered at once.
	gate func(ctx context.Context) error
	// pinned stops the server from guessing its workspace from the process's
	// working directory. A daemon's working directory says nothing about the
	// client it is serving.
	pinned bool
	// freshen, when set, brings a workspace's index up to date before a
	// tool reads it (see SetFreshnessHook).
	freshen func(ctx context.Context, dir string, database *sql.DB)

	// clientSupportsRoots is set when the client declares the MCP roots
	// capability; the server then asks it which workspace is open instead of
	// relying on the path it was started with.
	clientSupportsRoots bool
	// rootFromClient is true once rootDir came from the client's roots.
	rootFromClient bool
	rootsRequests  int
	// outbound holds server-initiated messages (requests to the client),
	// written by Serve after the message currently being handled.
	outbound []any
	// learn collects feedback on read_symbol intent results.
	learn learner
	// session tracks delivered context across conversation turns.
	session *SessionTracker
}

// SetFreshnessHook registers fn to run before any index-reading tool call,
// with the target workspace and its database, so answers reflect recent
// edits even when no background sync has run yet. fn should be cheap when
// the index is already fresh.
func (s *Server) SetFreshnessHook(fn func(ctx context.Context, dir string, database *sql.DB)) {
	s.freshen = fn
}

// rootsRequestPrefix identifies codive's roots/list requests among responses.
const rootsRequestPrefix = "codive-roots-"

// requestRoots queues a roots/list request to the client.
func (s *Server) requestRoots() {
	s.rootsRequests++
	s.outbound = append(s.outbound, map[string]any{
		"jsonrpc": "2.0",
		"id":      fmt.Sprintf("%s%d", rootsRequestPrefix, s.rootsRequests),
		"method":  "roots/list",
	})
}

// handleResponse processes the client's reply to a server-initiated request.
func (s *Server) handleResponse(req JSONRPCRequest) {
	id, _ := req.ID.(string)
	if !strings.HasPrefix(id, rootsRequestPrefix) || req.Error != nil {
		return
	}
	var result struct {
		Roots []struct {
			URI string `json:"uri"`
		} `json:"roots"`
	}
	if err := json.Unmarshal(req.Result, &result); err != nil {
		return
	}
	// The first local root is the workspace; other roots stay reachable via
	// the tools' workspace_path argument.
	for _, r := range result.Roots {
		dir, ok := fileURIToPath(r.URI)
		if !ok {
			continue
		}
		if info, err := os.Stat(dir); err == nil && info.IsDir() {
			s.rootDir = dir
			s.rootFromClient = true
			return
		}
	}
}

// fileURIToPath converts a file:// URI (as sent in MCP roots) to a local path.
func fileURIToPath(uri string) (string, bool) {
	u, err := url.Parse(uri)
	if err != nil || u.Scheme != "file" {
		return "", false
	}
	p := u.Path
	// file:///C:/work -> /C:/work: drop the slash before a drive letter.
	if len(p) >= 3 && p[0] == '/' && p[2] == ':' {
		p = p[1:]
	}
	if u.Host != "" && u.Host != "localhost" {
		p = "//" + u.Host + p // UNC share
	}
	return filepath.Clean(filepath.FromSlash(p)), p != ""
}

// NewServer creates a new MCP Server instance. version is reported to MCP
// clients in the "initialize" response and should be the same build-time
// version string embedded in the CLI binary (main.Version), so the server's
// self-reported version never drifts from the binary that's actually running.
func NewServer(rootDir string, database *sql.DB, version string) *Server {
	if strings.TrimSpace(version) == "" {
		version = "dev"
	}
	return &Server{
		rootDir:  rootDir,
		version:  version,
		database: database,
		pool:     &DBPool{m: make(map[string]*sql.DB)},
		session:  NewSessionTracker(),
	}
}

// DBPool is a set of open database connections keyed by workspace directory.
// Servers that share a pool share the connections, so several client sessions
// on one repository write through one handle.
type DBPool struct {
	mu sync.RWMutex
	m  map[string]*sql.DB
	// shared is set once the pool is handed to SetDatabasePool: the pool's
	// owner closes its connections, not the servers using it.
	shared bool
}

// NewDBPool returns an empty pool for SetDatabasePool.
func NewDBPool() *DBPool { return &DBPool{m: make(map[string]*sql.DB), shared: true} }

// Put registers an open database for dir. The pool does not close it. A
// different connection already registered for dir (one a server opened on
// demand for a workspace_path argument) is closed, since nothing else tracks
// it and leaving it open would keep a second writer on the same index.
func (p *DBPool) Put(dir string, database *sql.DB) {
	p.mu.Lock()
	key := filepath.Clean(dir)
	old := p.m[key]
	p.m[key] = database
	p.mu.Unlock()
	if old != nil && old != database {
		db.UnregisterRoot(old)
		_ = old.Close()
	}
}

// Remove forgets the connection for dir.
func (p *DBPool) Remove(dir string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	delete(p.m, filepath.Clean(dir))
}

func (p *DBPool) get(dir string) (*sql.DB, bool) {
	p.mu.RLock()
	defer p.mu.RUnlock()
	c, ok := p.m[filepath.Clean(dir)]
	return c, ok && c != nil
}

// getOrPut returns the connection already registered for dir, if any, and
// otherwise registers database. The caller closes database when it isn't the
// one returned. Opening a database runs migrations, so it is done outside the
// pool's lock, and two sessions resolving the same workspace at once must end
// up sharing one handle rather than each keeping a writer of its own.
func (p *DBPool) getOrPut(dir string, database *sql.DB) (*sql.DB, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	key := filepath.Clean(dir)
	if c, ok := p.m[key]; ok && c != nil {
		return c, false
	}
	p.m[key] = database
	return database, true
}

// CloseAll closes and removes every connection in the pool.
func (p *DBPool) CloseAll() {
	p.mu.Lock()
	conns := make([]*sql.DB, 0, len(p.m))
	for dir, c := range p.m {
		if c != nil {
			conns = append(conns, c)
		}
		delete(p.m, dir)
	}
	p.mu.Unlock()
	for _, c := range conns {
		db.UnregisterRoot(c)
		_ = c.Close()
	}
}

// SetDatabasePool makes the server use pool for the connections it resolves.
// Connections in a shared pool stay open when the server closes.
func (s *Server) SetDatabasePool(pool *DBPool) {
	pool.mu.Lock()
	pool.shared = true
	pool.mu.Unlock()
	s.pool = pool
}

// SetReadyGate makes the server call fn before every tool call; a non-nil
// error is returned to the client as the tool's error.
func (s *Server) SetReadyGate(fn func(ctx context.Context) error) { s.gate = fn }

// PinWorkspace stops the server from choosing its workspace by the process's
// working directory; it uses the directory it was created with (or the one the
// client reports as its root), and resolves relative workspace_path arguments
// against it.
func (s *Server) PinWorkspace() { s.pinned = true }

// Close closes every database connection the server opened on demand for
// workspaces it resolved. The database passed to NewServer is owned by the
// caller and is left open, and so are the connections of a shared pool.
func (s *Server) Close() {
	// Record feedback gathered so far before the databases close.
	s.resolveIntents(context.Background(), true)
	s.pool.mu.Lock()
	defer s.pool.mu.Unlock()
	if s.pool.shared {
		return
	}
	for dir, conn := range s.pool.m {
		if conn != nil && conn != s.database {
			_ = conn.Close()
		}
		delete(s.pool.m, dir)
	}
}

// getDBForPath resolves the workspace for a tool call and returns its index.
// ctx bounds an on-demand first index of the workspace, so a call on a large
// unindexed repository ends at the tool-call deadline instead of blocking the
// session until the whole repository is indexed.
func (s *Server) getDBForPath(ctx context.Context, targetPath string) (*sql.DB, string, error) {
	searchDir := s.rootDir
	if strings.TrimSpace(targetPath) != "" {
		if s.pinned && !filepath.IsAbs(targetPath) {
			targetPath = filepath.Join(s.rootDir, targetPath)
		}
		if abs, err := filepath.Abs(targetPath); err == nil {
			searchDir = abs
		}
	} else if !s.rootFromClient && !s.pinned {
		// Without client roots, prefer the current working directory if it
		// has an index: some clients start servers in the open workspace.
		if cwd, err := os.Getwd(); err == nil && cwd != "" {
			if _, err := os.Stat(filepath.Join(cwd, ".codive", "index.db")); err == nil {
				searchDir = cwd
			}
		}
	}

	if err := workspace.ValidateIndexRoot(searchDir); err != nil {
		return nil, searchDir, err
	}

	// Traverse upwards looking for nearest .codive/index.db
	curr := searchDir
	var resolvedDir string
	for {
		dbPath := filepath.Join(curr, ".codive", "index.db")
		if _, err := os.Stat(dbPath); err == nil {
			resolvedDir = curr
			break
		}
		parent := filepath.Dir(curr)
		if parent == curr || parent == "" {
			break
		}
		curr = parent
	}

	// If no index exists anywhere, auto-index the target workspace on-the-fly.
	// Only the configured workspace or a git repository qualifies:
	// workspace_path comes from the agent, and auto-indexing something like a
	// drive root or home directory would walk (and copy into FTS) everything
	// under it.
	if resolvedDir == "" {
		if err := checkAutoIndexable(searchDir, s.rootDir); err != nil {
			return nil, searchDir, err
		}
		resolvedDir = searchDir
		indexDir := filepath.Join(resolvedDir, ".codive")
		dbPath := filepath.Join(indexDir, "index.db")
		_, statErr := os.Stat(indexDir)
		createdIndexDir := os.IsNotExist(statErr)

		dbConn, openErr := db.Open(dbPath)
		if openErr != nil {
			return nil, resolvedDir, fmt.Errorf("failed to create an index for %s: %w", resolvedDir, openErr)
		}
		if _, err := indexer.Rebuild(ctx, dbConn, resolvedDir, nil); err != nil {
			db.UnregisterRoot(dbConn)
			_ = dbConn.Close()
			// A rebuild that didn't commit leaves an index.db with no files in
			// it; left behind, the next call would find it and answer from an
			// empty index. Remove what this call created.
			if createdIndexDir {
				_ = os.RemoveAll(indexDir)
			} else {
				for _, suffix := range []string{"", "-wal", "-shm"} {
					_ = os.Remove(dbPath + suffix)
				}
			}
			return nil, resolvedDir, fmt.Errorf("failed to auto-index %s (run `codive init %s` to index it outside a tool call): %w", resolvedDir, resolvedDir, err)
		}
		if existing, added := s.pool.getOrPut(resolvedDir, dbConn); !added {
			db.UnregisterRoot(dbConn)
			_ = dbConn.Close()
			return existing, resolvedDir, nil
		}
		return dbConn, resolvedDir, nil
	}

	if resolvedDir != "" {
		if err := workspace.ValidateIndexRoot(resolvedDir); err != nil {
			return nil, resolvedDir, err
		}
	}

	absPath := resolvedDir
	if cached, ok := s.pool.get(absPath); ok {
		return cached, absPath, nil
	}

	dbPath := filepath.Join(absPath, ".codive", "index.db")
	dbConn, err := db.Open(dbPath)
	if err != nil {
		return nil, absPath, fmt.Errorf("failed to open database for %s: %w", absPath, err)
	}

	if existing, added := s.pool.getOrPut(absPath, dbConn); !added {
		// Another session opened it first; share that handle.
		db.UnregisterRoot(dbConn)
		_ = dbConn.Close()
		return existing, absPath, nil
	}

	return dbConn, absPath, nil
}

const (
	// maxOutputLineChars caps any single line in a tool response. Minified or
	// generated files can have one line of hundreds of kilobytes; without a
	// cap a single matching line becomes a six-figure-token response.
	maxOutputLineChars = 2000
	// maxOutputChars caps a whole tool response (~20k tokens).
	maxOutputChars = 80000
)

// guardOutput enforces the per-line and total size caps on a tool response,
// marking every cut so the agent knows the text is incomplete rather than
// mistaking it for the real content.
func guardOutput(text string) string {
	if len(text) <= maxOutputLineChars && len(text) <= maxOutputChars {
		return text
	}
	lines := strings.Split(text, "\n")
	for i, l := range lines {
		if len(l) > maxOutputLineChars {
			half := maxOutputLineChars / 2
			head := truncateUTF8(l, half)
			tail := l[len(l)-half:]
			for len(tail) > 0 && !utf8.RuneStart(tail[0]) {
				tail = tail[1:]
			}
			lines[i] = fmt.Sprintf("%s … [%d chars clipped from this line] … %s", head, len(l)-len(head)-len(tail), tail)
		}
	}
	out := strings.Join(lines, "\n")
	if len(out) > maxOutputChars {
		out = truncateUTF8(out, maxOutputChars) + fmt.Sprintf("\n\n[Output truncated at %d characters. Narrow the request (a path, line range, directory_filter, or smaller limit) to see the rest.]", maxOutputChars)
	}
	return out
}

// truncateUTF8 cuts s to at most n bytes without splitting a UTF-8 sequence.
func truncateUTF8(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

// toolCallTimeout bounds how long a single tools/call may run.
const toolCallTimeout = 60 * time.Second

// supportedProtocolVersions lists the MCP revisions this server can speak,
// newest first. It only uses tools with text content, which all of them
// share; 2025-03-26 additionally requires accepting JSON-RPC batches, which
// Serve handles.
var supportedProtocolVersions = []string{"2025-06-18", "2025-03-26", "2024-11-05"}

// negotiateProtocolVersion follows the MCP lifecycle rule: echo the client's
// requested version when supported, otherwise offer the newest one we have
// and let the client decide whether to disconnect.
func negotiateProtocolVersion(requested string) string {
	for _, v := range supportedProtocolVersions {
		if v == requested {
			return v
		}
	}
	return supportedProtocolVersions[0]
}

// checkAutoIndexable reports whether dir may be indexed on demand: it must be
// an existing directory that is either the server's configured workspace or
// the root of a git repository (.git is a directory, or a file in worktrees).
func checkAutoIndexable(dir, rootDir string) error {
	info, err := os.Stat(dir)
	if err != nil || !info.IsDir() {
		return fmt.Errorf("workspace %s is not an accessible directory", dir)
	}
	if absRoot, err := filepath.Abs(rootDir); err == nil && filepath.Clean(dir) == filepath.Clean(absRoot) {
		return nil
	}
	if _, err := os.Stat(filepath.Join(dir, ".git")); err == nil {
		return nil
	}
	return fmt.Errorf("no codive index found for %s, and it is not a git repository root, so it won't be auto-indexed; run `codive init %s` to index it explicitly", dir, dir)
}

// Serve reads JSON-RPC messages from in and writes responses to out until EOF.
func (s *Server) Serve(in io.Reader, out io.Writer) error {
	reader := bufio.NewReader(in)
	encoder := json.NewEncoder(out)

	for {
		// Send any requests queued while handling the previous message (e.g.
		// roots/list) before blocking on the next read.
		for _, msg := range s.outbound {
			if err := encoder.Encode(msg); err != nil {
				return err
			}
		}
		s.outbound = s.outbound[:0]

		line, err := reader.ReadBytes('\n')
		if err != nil {
			if err == io.EOF {
				return nil
			}
			return err
		}

		line = []byte(strings.TrimSpace(string(line)))
		if len(line) == 0 {
			continue
		}

		// JSON-RPC batch (an array of requests): part of MCP 2025-03-26, which
		// this server advertises, so it must be accepted.
		if line[0] == '[' {
			var batch []json.RawMessage
			if err := json.Unmarshal(line, &batch); err != nil {
				_ = encoder.Encode(parseErrorResponse())
				continue
			}
			if len(batch) == 0 {
				_ = encoder.Encode(JSONRPCResponse{JSONRPC: "2.0", Error: &JSONRPCError{Code: -32600, Message: "Invalid Request: empty batch"}})
				continue
			}
			var responses []*JSONRPCResponse
			for _, raw := range batch {
				var req JSONRPCRequest
				if err := json.Unmarshal(raw, &req); err != nil {
					responses = append(responses, &JSONRPCResponse{JSONRPC: "2.0", Error: &JSONRPCError{Code: -32600, Message: "Invalid Request"}})
					continue
				}
				if resp := s.handleRequest(context.Background(), req); resp != nil {
					responses = append(responses, resp)
				}
			}
			// A batch of only notifications gets no response at all.
			if len(responses) > 0 {
				if err := encoder.Encode(responses); err != nil {
					return err
				}
			}
			continue
		}

		var req JSONRPCRequest
		if err := json.Unmarshal(line, &req); err != nil {
			_ = encoder.Encode(parseErrorResponse())
			continue
		}

		resp := s.handleRequest(context.Background(), req)
		if resp != nil {
			if err := encoder.Encode(resp); err != nil {
				return err
			}
		}
	}
}

func parseErrorResponse() JSONRPCResponse {
	return JSONRPCResponse{
		JSONRPC: "2.0",
		Error:   &JSONRPCError{Code: -32700, Message: "Parse error"},
	}
}

func (s *Server) handleRequest(ctx context.Context, req JSONRPCRequest) *JSONRPCResponse {
	if req.Method == "" && req.ID != nil {
		// A response to a request the server sent, not a request itself.
		s.handleResponse(req)
		return nil
	}
	if strings.HasPrefix(req.Method, "notifications/") {
		if s.clientSupportsRoots && (req.Method == "notifications/initialized" || req.Method == "notifications/roots/list_changed") {
			s.requestRoots()
		}
		return nil
	}

	switch req.Method {
	case "initialize":
		var initParams struct {
			ProtocolVersion string `json:"protocolVersion"`
			Capabilities    struct {
				Roots *json.RawMessage `json:"roots"`
			} `json:"capabilities"`
		}
		_ = json.Unmarshal(req.Params, &initParams)
		s.clientSupportsRoots = initParams.Capabilities.Roots != nil
		return &JSONRPCResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result: map[string]any{
				"protocolVersion": negotiateProtocolVersion(initParams.ProtocolVersion),
				"capabilities": map[string]any{
					"tools": map[string]any{},
				},
				"serverInfo": map[string]any{
					"name":    "codive",
					"version": s.version,
				},
			},
		}

	case "ping":
		return &JSONRPCResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result:  map[string]any{},
		}

	case "tools/list":
		tools := []Tool{
			{
				Name:        "get_execution_flow",
				Description: "Trace the multi-hop forward execution pathway from an API endpoint, HTTP handler, or function down to database/callee calls with call depth, branching, and test suite discovery. Each hop carries its evidence (edge kind, how it was resolved, confidence, source line); calls that could not be resolved along the path are listed rather than guessed.",
				InputSchema: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"node_id": map[string]any{
							"type":        "string",
							"description": "Where to start: a node ID ('endpoint:GET:/api/users', 'sym:pkg/auth.go:Login:24'), an endpoint ('GET /api/orders/{id}' or a concrete 'GET /api/orders/42'), or a symbol ('OrderController.getOrder', 'Login')",
						},
						"depth": map[string]any{
							"type":        "integer",
							"description": "Maximum call depth to traverse (default 6)",
						},
						"format": map[string]any{
							"type":        "string",
							"enum":        []string{"json", "text"},
							"description": "'json' (default) returns the flow object; 'text' returns a much smaller readable trace with the evidence for each hop (recommended for agents)",
						},
						"workspace_path": map[string]any{
							"type":        "string",
							"description": "Optional path to target repository root",
						},
					},
					"required": []string{"node_id"},
				},
			},
			{
				Name:        "get_relationships",
				Description: "STRUCTURAL GRAPH QUERY. Answers questions find_symbol and find_references can't: implementations of an interface or method, subclasses, supertypes, injected dependencies and their dependents (Spring DI), REST endpoints with their handlers and security rules, Spring components, JPA entities and their tables/relations, configuration keys, and the tests linked to a symbol. Every result names how it was established and its confidence.",
				InputSchema: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"relation": map[string]any{
							"type":        "string",
							"enum":        graph.RelationNames,
							"description": "What to find. endpoints/components/entities/config list everything (symbol filters by name); the others need a symbol",
						},
						"symbol": map[string]any{
							"type":        "string",
							"description": "A type, method or endpoint: 'OrderService', 'OrderService.placeOrder', 'GET /api/orders/{id}'. Optional filter for the listing relations",
						},
						"format": map[string]any{
							"type":        "string",
							"enum":        []string{"text", "json"},
							"description": "'text' (default) or 'json'",
						},
						"workspace_path": map[string]any{
							"type":        "string",
							"description": "Optional path to target repository root",
						},
					},
					"required": []string{"relation"},
				},
			},
			{
				Name:        "get_codebase_graph",
				Description: "Query the structural codebase architecture graph (nodes & edges) for files, symbols, endpoints, and packages.",
				InputSchema: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"limit": map[string]any{
							"type":        "integer",
							"description": "Maximum number of nodes to return (default 100, keeping JSON responses complete within output limits)",
						},
						"workspace_path": map[string]any{
							"type":        "string",
							"description": "Optional path to target repository root",
						},
					},
				},
			},
			{
				Name:        "get_repo_map",
				Description: "PRIMARY REPO DISCOVERY TOOL. Call this FIRST before list_dir or find_by_name to inspect the whole project structure, file tree, and declared symbol signatures in a single token-efficient call.",
				InputSchema: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"workspace_path": map[string]any{
							"type":        "string",
							"description": "Optional path to target repository root (defaults to configured workspace)",
						},
						"max_depth": map[string]any{
							"type":        "integer",
							"description": "Optional maximum folder depth to include (e.g. 2 for high-level overview)",
						},
						"directory_filter": map[string]any{
							"type":        "string",
							"description": "Optional subdirectory prefix to filter the map (e.g. 'backend/routers')",
						},
						"include_symbols": map[string]any{
							"type":        "boolean",
							"description": "Whether to include symbol signatures in the map (default: true)",
						},
						"token_budget": map[string]any{
							"type":        "integer",
							"description": "Maximum token budget limit (default: 3000 tokens) to prevent context inflation",
						},
					},
				},
			},
			{
				Name:        "find_symbol",
				Description: "PREFERRED OVER GREP for locating code definitions. Instantly finds exact function, class, struct, or interface definitions, line numbers, and type signatures across the codebase without scanning raw text.",
				InputSchema: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"query": map[string]any{
							"type":        "string",
							"description": "Symbol name or substring to search for (e.g. 'AuthService', 'ScanIncremental', 'InitSchema')",
						},
						"workspace_path": map[string]any{
							"type":        "string",
							"description": "Optional path to target repository root",
						},
					},
					"required": []string{"query"},
				},
			},
			{
				Name:        "find_references",
				Description: "FASTEST REFERENCE FINDER. Discovers all call sites, usages, and imports of any symbol, function, or class across the codebase in 1 step.",
				InputSchema: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"symbol": map[string]any{
							"type":        "string",
							"description": "The symbol or function name to find callers/references for",
						},
						"limit": map[string]any{
							"type":        "integer",
							"description": "Maximum number of call sites to return (default: 30)",
						},
						"workspace_path": map[string]any{
							"type":        "string",
							"description": "Optional path to target repository root",
						},
					},
					"required": []string{"symbol"},
				},
			},
			{
				Name:        "get_git_changes",
				Description: "PRIMARY GIT DIFF TOOL. Returns modified files and uncommitted diffs with AST-aware context (enclosing function and class names) instead of raw unified diff text, saving 90% of diff tokens.",
				InputSchema: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"workspace_path": map[string]any{
							"type":        "string",
							"description": "Optional path to target repository root",
						},
						"include_hunks": map[string]any{
							"type":        "boolean",
							"description": "Optional: include exact diff hunks scoped strictly to modified functions (default: false)",
						},
					},
				},
			},
			{
				Name:        "search_code",
				Description: "FULL-TEXT CODE SEARCH over the indexed files. Lists every matching line with its line number, grouped by file, best-matching files first. Several words match files containing all of them, anywhere; wrap the query in double quotes for an exact phrase. Matching ignores case and works on whole words, so use grep for regular expressions or partial-word patterns.",
				InputSchema: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"query": map[string]any{
							"type":        "string",
							"description": "Words to find (all must appear in a file), or a phrase in double quotes, e.g. \"retry backoff\"",
						},
						"limit": map[string]any{
							"type":        "integer",
							"description": "Maximum number of files to return (default: 20). The heading says when more files match.",
						},
						"max_lines_per_file": map[string]any{
							"type":        "integer",
							"description": "Maximum matching lines listed per file (default: 10). The rest are counted.",
						},
						"workspace_path": map[string]any{
							"type":        "string",
							"description": "Optional path to target repository root",
						},
					},
					"required": []string{"query"},
				},
			},
			{
				Name:        "get_file_skeleton",
				Description: "TOKEN-SAVING SKELETONIZER. Strips function bodies and returns only imports, type definitions, structs, interfaces, and function signatures with line numbers, turning a 2,000-line file into a concise ~50-token skeleton.",
				InputSchema: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"path": map[string]any{
							"type":        "string",
							"description": "Relative path to the source file in the repository",
						},
						"workspace_path": map[string]any{
							"type":        "string",
							"description": "Optional path to target repository root",
						},
					},
					"required": []string{"path"},
				},
			},
			{
				Name:        "find_callers",
				Description: "CALL GRAPH ANALYSIS. Discovers all locations and functions where the specified function/symbol is called across the entire repository.",
				InputSchema: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"symbol": map[string]any{
							"type":        "string",
							"description": "The function or method name to find callers for",
						},
						"limit": map[string]any{
							"type":        "integer",
							"description": "Maximum number of caller sites to return (default: 30)",
						},
						"workspace_path": map[string]any{
							"type":        "string",
							"description": "Optional path to target repository root",
						},
					},
					"required": []string{"symbol"},
				},
			},
			{
				Name:        "find_callees",
				Description: "CALL GRAPH ANALYSIS. Discovers what internal functions, methods, and types are called/invoked inside the specified function's implementation.",
				InputSchema: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"symbol": map[string]any{
							"type":        "string",
							"description": "The function or method name to inspect callees for",
						},
						"workspace_path": map[string]any{
							"type":        "string",
							"description": "Optional path to target repository root",
						},
					},
					"required": []string{"symbol"},
				},
			},
			{
				Name:        "find_tests_for",
				Description: "TEST FILE LOCATOR. Automatically locates the corresponding unit/integration test file and specific test functions for a given source file or symbol.",
				InputSchema: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"target": map[string]any{
							"type":        "string",
							"description": "Source file path (e.g. 'internal/scanner/scanner.go') or symbol name",
						},
						"workspace_path": map[string]any{
							"type":        "string",
							"description": "Optional path to target repository root",
						},
					},
					"required": []string{"target"},
				},
			},
			{
				Name:        "pack_feature_context",
				Description: "ONE-SHOT FEATURE DISCOVERY. Given a feature keyword (e.g. 'auth', 'uploads', 'scanner'), bundles related routes, data models, schemas, skeletons, and test suites into a single compressed context summary.",
				InputSchema: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"topic": map[string]any{
							"type":        "string",
							"description": "Feature name or topic keyword (e.g. 'auth', 'database', 'scanner')",
						},
						"workspace_path": map[string]any{
							"type":        "string",
							"description": "Optional path to target repository root",
						},
					},
					"required": []string{"topic"},
				},
			},
			{
				Name:        "save_decision",
				Description: "PERSISTENT AGENT MEMORY. Records durable architectural decisions, tricky bug root causes, or design invariants so future agents never repeat mistakes.",
				InputSchema: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"topic": map[string]any{
							"type":        "string",
							"description": "Topic or subsystem name (e.g. 'database', 'auth', 'caching')",
						},
						"summary": map[string]any{
							"type":        "string",
							"description": "Concise summary of the architectural rule, decision, or invariant",
						},
						"workspace_path": map[string]any{
							"type":        "string",
							"description": "Optional path to target repository root",
						},
					},
					"required": []string{"topic", "summary"},
				},
			},
			{
				Name:        "get_decisions",
				Description: "PERSISTENT AGENT MEMORY. Retrieves past architectural decisions, rules, and invariants stored by previous AI agents.",
				InputSchema: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"topic": map[string]any{
							"type":        "string",
							"description": "Optional topic keyword to filter decisions",
						},
						"workspace_path": map[string]any{
							"type":        "string",
							"description": "Optional path to target repository root",
						},
					},
				},
			},
			{
				Name:        "blast_radius",
				Description: "PR BLAST RADIUS ANALYZER. Answers 'If I change this symbol, what will break?' by evaluating callers, affected modules, and exact test suites to execute before refactoring.",
				InputSchema: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"symbol": map[string]any{
							"type":        "string",
							"description": "Symbol name or function to analyze (e.g. 'GenerateToken', 'ScanIncremental')",
						},
						"workspace_path": map[string]any{
							"type":        "string",
							"description": "Optional path to target repository root",
						},
					},
					"required": []string{"symbol"},
				},
			},
			{
				Name:        "read_file_context",
				Description: "Reads the verified content of a source file along with its AST metadata and declared symbol outline. Returns at most 1000 lines per call; use start_line/end_line to page through larger files.",
				InputSchema: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"path": map[string]any{
							"type":        "string",
							"description": "Relative path to the source file in the repository",
						},
						"start_line": map[string]any{
							"type":        "integer",
							"description": "Optional first line to return (1-based, inclusive). Defaults to 1.",
						},
						"end_line": map[string]any{
							"type":        "integer",
							"description": "Optional last line to return (1-based, inclusive). Defaults to start_line + 999.",
						},
						"workspace_path": map[string]any{
							"type":        "string",
							"description": "Optional path to target repository root",
						},
					},
					"required": []string{"path"},
				},
			},
			{
				Name:        "find_files",
				Description: "FASTEST FILE LOCATOR. Instantly finds files in the repository matching a name, glob, or path pattern (e.g. '*test*.go', 'controllers/*', '*.json') without scanning the disk.",
				InputSchema: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"pattern": map[string]any{
							"type":        "string",
							"description": "File name, wildcard, or path pattern to search for (e.g. '*config*', 'src/**/*.ts', '*.py')",
						},
						"limit": map[string]any{
							"type":        "integer",
							"description": "Maximum number of files to return (default: 50)",
						},
						"workspace_path": map[string]any{
							"type":        "string",
							"description": "Optional path to target repository root",
						},
					},
					"required": []string{"pattern"},
				},
			},
			readSymbolTool,
		}
		return &JSONRPCResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result: map[string]any{
				"tools": tools,
			},
		}

	case "tools/call":
		var callParams struct {
			Name      string         `json:"name"`
			Arguments map[string]any `json:"arguments"`
		}
		if err := json.Unmarshal(req.Params, &callParams); err != nil {
			return &JSONRPCResponse{
				JSONRPC: "2.0",
				ID:      req.ID,
				Error:   &JSONRPCError{Code: -32602, Message: "Invalid tool call params"},
			}
		}

		// Requests are served one at a time, so a single runaway call (a huge
		// git diff, a slow query on a giant index) must not block every call
		// after it. Context-aware work (SQLite queries, git subprocesses) is
		// cancelled at the deadline and the call reports an error instead.
		callCtx, cancel := context.WithTimeout(ctx, toolCallTimeout)
		defer cancel()
		result, err := s.executeTool(callCtx, callParams.Name, callParams.Arguments)
		if err == nil && callCtx.Err() != nil {
			err = fmt.Errorf("%s did not finish within %v: %w", callParams.Name, toolCallTimeout, callCtx.Err())
		}
		if err != nil {
			return &JSONRPCResponse{
				JSONRPC: "2.0",
				ID:      req.ID,
				Result: ToolCallResult{
					IsError: true,
					Content: []ContentItem{{Type: "text", Text: fmt.Sprintf("Error: %v", err)}},
				},
			}
		}

		for i := range result.Content {
			result.Content[i].Text = guardOutput(result.Content[i].Text)
		}
		return &JSONRPCResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result:  result,
		}

	default:
		return &JSONRPCResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Error:   &JSONRPCError{Code: -32601, Message: fmt.Sprintf("Method not found: %s", req.Method)},
		}
	}
}

func (s *Server) executeTool(ctx context.Context, name string, args map[string]any) (*ToolCallResult, error) {
	if s.gate != nil {
		if err := s.gate(ctx); err != nil {
			return nil, err
		}
	}
	wsPath, _ := args["workspace_path"].(string)
	targetDB, targetDir, err := s.getDBForPath(ctx, wsPath)
	if err != nil {
		return nil, err
	}

	// Decisions don't come from source files, so they don't need a fresh index.
	if s.freshen != nil && name != "save_decision" && name != "get_decisions" {
		s.freshen(ctx, targetDir, targetDB)
	}

	// Feedback for intent ranking: note which earlier results this call
	// uses, then record queries whose feedback window has closed.
	s.learn.observe(name, args, targetDir)
	s.resolveIntents(ctx, false)

	// Advance conversation turn in session tracker
	if s.session != nil {
		s.session.NextTurn()
	}

	switch name {
	case "get_execution_flow":
		nodeID, _ := args["node_id"].(string)
		if strings.TrimSpace(nodeID) == "" {
			return nil, fmt.Errorf("node_id parameter is required")
		}
		maxDepth := 6
		if d, ok := args["depth"].(float64); ok && d > 0 {
			maxDepth = int(d)
		}
		st, err := s.prepareGraph(ctx, targetDB, targetDir)
		if err != nil {
			return nil, err
		}
		if !st.Usable() {
			return graphUnavailable(st), nil
		}
		startID, err := graph.ResolveNodeRef(ctx, targetDB, nodeID)
		if err != nil {
			return nil, err
		}
		flow, err := graph.TraverseExecutionFlow(ctx, targetDB, startID, maxDepth)
		if err != nil {
			return nil, err
		}
		if f, _ := args["format"].(string); f == "text" {
			return withGraphNote(&ToolCallResult{Content: []ContentItem{{Type: "text", Text: graph.FormatFlow(flow)}}}, st), nil
		}
		outBytes, _ := json.MarshalIndent(flow, "", "")
		return withGraphNote(&ToolCallResult{
			Content: []ContentItem{{
				Type: "text",
				Text: string(outBytes),
			}},
		}, st), nil

	case "get_relationships":
		relation, _ := args["relation"].(string)
		symbol, _ := args["symbol"].(string)
		if strings.TrimSpace(relation) == "" {
			return nil, fmt.Errorf("relation is required: one of %s", strings.Join(graph.RelationNames, ", "))
		}
		st, err := s.prepareGraph(ctx, targetDB, targetDir)
		if err != nil {
			return nil, err
		}
		if !st.Usable() {
			return graphUnavailable(st), nil
		}
		items, err := graph.Relationships(ctx, targetDB, relation, symbol)
		if err != nil {
			return nil, err
		}
		text := graph.FormatRelationships(relation, symbol, items)
		if f, _ := args["format"].(string); f == "json" {
			text = graph.MarshalRelationships(items)
		}
		return withGraphNote(&ToolCallResult{Content: []ContentItem{{Type: "text", Text: text}}}, st), nil

	case "get_codebase_graph":
		limit := 100
		if l, ok := args["limit"].(float64); ok && l > 0 {
			limit = int(l)
		}
		st, err := s.prepareGraph(ctx, targetDB, targetDir)
		if err != nil {
			return nil, err
		}
		if !st.Usable() {
			return graphUnavailable(st), nil
		}
		snapshot, err := graph.LoadGraph(ctx, targetDB, limit)
		if err != nil {
			return nil, err
		}
		outBytes, _ := json.MarshalIndent(snapshot, "", "")
		return withGraphNote(&ToolCallResult{
			Content: []ContentItem{{
				Type: "text",
				Text: string(outBytes),
			}},
		}, st), nil
	case "get_repo_map":
		maxDepth := 0
		if d, ok := args["max_depth"].(float64); ok && d > 0 {
			maxDepth = int(d)
		}
		includeSymbols := true
		if inc, ok := args["include_symbols"].(bool); ok {
			includeSymbols = inc
		}
		tokenBudget := 3000
		if tb, ok := args["token_budget"].(float64); ok && tb > 0 {
			tokenBudget = int(tb)
		}
		dirFilter, _ := args["directory_filter"].(string)

		allFiles, err := db.GetAllFiles(ctx, targetDB)
		if err != nil {
			return nil, err
		}
		// Counts only: loading every symbol of a large repository to show a
		// few hundred of them used to run past the call's deadline.
		symbolCounts, err := db.SymbolCountsByFile(ctx, targetDB)
		if err != nil {
			return nil, err
		}

		filterNorm := filepath.ToSlash(dirFilter)
		filterNorm = strings.Trim(filterNorm, "/")

		var filePaths []string
		for p := range allFiles {
			pNorm := filepath.ToSlash(p)
			if filterNorm != "" && pNorm != filterNorm && !strings.HasPrefix(pNorm, filterNorm+"/") {
				continue
			}
			if maxDepth > 0 {
				depth := len(strings.Split(pNorm, "/"))
				if depth > maxDepth {
					continue
				}
			}
			filePaths = append(filePaths, p)
		}

		// Sort by depth (shallower/root first)
		sort.Slice(filePaths, func(i, j int) bool {
			pi := filePaths[i]
			pj := filePaths[j]
			di := strings.Count(filepath.ToSlash(pi), "/")
			dj := strings.Count(filepath.ToSlash(pj), "/")
			if di != dj {
				return di < dj
			}
			return pi < pj
		})

		dirMap := make(map[string][]string)
		for _, p := range filePaths {
			dir := filepath.Dir(p)
			if dir == "." {
				dir = "(root)"
			}
			dirMap[dir] = append(dirMap[dir], p)
		}

		var dirs []string
		for d := range dirMap {
			dirs = append(dirs, d)
		}
		sort.Strings(dirs)

		totalSymbols := 0
		for _, p := range filePaths {
			totalSymbols += symbolCounts[p]
		}

		maxChars := tokenBudget * 4
		var sb strings.Builder
		sb.WriteString(fmt.Sprintf("# Repository Map: `%s`\n", targetDir))
		sb.WriteString(fmt.Sprintf("> 📍 **Workspace Root**: `%s` | **Indexed Files**: %d | **Total Symbols**: %d\n\n", targetDir, len(filePaths), totalSymbols))

		// Too many directories to list even one file each within the budget:
		// summarise by module instead, so the map stays a map.
		headerChars := 0
		for _, d := range dirs {
			headerChars += len(d) + 8
		}
		if headerChars > maxChars/2 {
			sb.WriteString(moduleSummary(filePaths, allFiles, symbolCounts, filterNorm, maxChars-sb.Len()))
			return &ToolCallResult{
				Content: []ContentItem{{Type: "text", Text: strings.TrimSpace(sb.String())}},
			}, nil
		}

		// File entries are rendered when the budget reaches them, so symbols
		// are loaded only for files that are shown.
		renderEntry := func(f string) string {
			fileRec := allFiles[f]
			var syms []db.SymbolRecord
			if includeSymbols && symbolCounts[f] > 0 {
				syms, _ = db.FindSymbolsInFile(ctx, targetDB, f)
			}
			var b strings.Builder
			if len(syms) == 0 {
				b.WriteString(fmt.Sprintf("  📄 `%s` (%s, %d bytes)\n", filepath.Base(f), fileRec.Language, fileRec.SizeBytes))
			} else {
				b.WriteString(fmt.Sprintf("  📄 `%s` (%s, %d bytes) — %d symbols:\n", filepath.Base(f), fileRec.Language, fileRec.SizeBytes, len(syms)))
				for _, sym := range syms {
					sig := strings.TrimSpace(sym.Signature)
					if sig == "" {
						sig = sym.Name
					}
					b.WriteString(fmt.Sprintf("     • [%s] `%s` (L%d)\n", sym.Kind, sig, sym.LineNumber))
				}
			}
			return b.String()
		}

		renderedEntries := make(map[string]string)
		entry := func(f string) string {
			e, ok := renderedEntries[f]
			if !ok {
				e = renderEntry(f)
				renderedEntries[f] = e
			}
			return e
		}

		filesToShow := make(map[string]int, len(dirs))
		currentChars := sb.Len()
		for _, d := range dirs {
			currentChars += len(fmt.Sprintf("## %s\n\n", d))
		}

		maxPossibleFiles := 0
		for _, d := range dirs {
			if len(dirMap[d]) > maxPossibleFiles {
				maxPossibleFiles = len(dirMap[d])
			}
		}

		budgetExhausted := false
		for round := 0; round < maxPossibleFiles && !budgetExhausted; round++ {
			madeProgress := false
			for _, d := range dirs {
				files := dirMap[d]
				if round < len(files) {
					cost := len(entry(files[round]))
					if currentChars+cost <= maxChars || filesToShow[d] == 0 {
						filesToShow[d]++
						currentChars += cost
						madeProgress = true
					} else {
						budgetExhausted = true
						break
					}
				}
			}
			if !madeProgress {
				break
			}
		}

		truncatedFiles := 0

		for _, d := range dirs {
			sb.WriteString(fmt.Sprintf("## %s\n", d))
			shownCount := filesToShow[d]
			files := dirMap[d]
			for i := 0; i < shownCount && i < len(files); i++ {
				sb.WriteString(entry(files[i]))
			}
			if shownCount < len(files) {
				omitted := len(files) - shownCount
				truncatedFiles += omitted
				sb.WriteString(fmt.Sprintf("  ... +%d file(s) omitted in %s\n", omitted, d))
			}
			sb.WriteString("\n")
		}

		if truncatedFiles > 0 {
			sb.WriteString(fmt.Sprintf("> ⚠️ *Map truncated (+%d files omitted across modules) to stay within %d tokens. Use 'directory_filter' or 'max_depth' to inspect deeper submodules.*\n", truncatedFiles, tokenBudget))
		}

		return &ToolCallResult{
			Content: []ContentItem{{Type: "text", Text: strings.TrimSpace(sb.String())}},
		}, nil

	case "find_symbol":
		query, _ := args["query"].(string)
		if strings.TrimSpace(query) == "" {
			return nil, fmt.Errorf("query argument is required")
		}
		limit := 30
		if l, ok := args["limit"].(float64); ok && l > 0 {
			limit = int(l)
		}
		syms, err := db.FindSymbols(ctx, targetDB, query)
		if err != nil {
			return nil, err
		}

		// Line-number drift protection: refresh each file that will actually
		// be shown (once per file, not per match), then re-query if anything
		// was re-parsed so the locations printed below are the current ones.
		refreshed := false
		checked := make(map[string]bool)
		for _, sym := range syms[:min(limit, len(syms))] {
			if !checked[sym.FilePath] {
				checked[sym.FilePath] = true
				if s.ensureFreshSymbols(ctx, targetDB, targetDir, sym.FilePath) {
					refreshed = true
				}
			}
		}
		if refreshed {
			if fresh, err := db.FindSymbols(ctx, targetDB, query); err == nil {
				syms = fresh
			}
		}

		if len(syms) == 0 {
			return &ToolCallResult{
				Content: []ContentItem{{Type: "text", Text: s.symbolNotFound(ctx, targetDB, targetDir, query)}},
			}, nil
		}

		total := len(syms)
		syms = syms[:min(limit, total)]

		var sb strings.Builder
		if total > len(syms) {
			// Exact name matches sort first, so the most likely targets are
			// always inside the shown slice.
			sb.WriteString(fmt.Sprintf("### Symbol Matches for `%s` (showing %d of %d — exact name matches first; use a more specific query or raise `limit` to see more)\n\n", query, len(syms), total))
		} else {
			sb.WriteString(fmt.Sprintf("### Symbol Matches for `%s` (Found: %d)\n\n", query, total))
		}

		// Auto-recall: inject matching architectural decisions before results
		decisions, _ := db.GetDecisions(ctx, targetDB, query)
		if len(decisions) > 0 {
			sb.WriteString("**📌 Architectural Constraints (auto-recalled)**\n")
			for _, d := range decisions {
				sb.WriteString(fmt.Sprintf("- [%s] %s *(recorded %s)*\n",
					d.Topic, d.Summary, d.CreatedAt.Format("2006-01-02")))
			}
			sb.WriteString("\n---\n\n")
		}

		for i, sym := range syms {
			// Semantic classification
			role := classifySymbolRole(sym)

			sb.WriteString(fmt.Sprintf("%d. **[%s]** `%s`\n", i+1, role, sym.Name))
			sb.WriteString(fmt.Sprintf("   - **File:** `%s` (L%d)\n", sym.FilePath, sym.LineNumber))
			if sym.Signature != "" && sym.Signature != sym.Name {
				sig := sym.Signature
				if len(sig) > 160 {
					sig = sig[:157] + "..."
				}
				sb.WriteString(fmt.Sprintf("   - **Signature:** `%s`\n", sig))
			}
			// Extract annotations from signature
			if anns := extractAnnotations(sym.Signature); len(anns) > 0 {
				sb.WriteString(fmt.Sprintf("   - **Annotations:** %s\n", strings.Join(anns, ", ")))
			}
			sb.WriteString("\n")
		}

		used := estimateTokens(sb.String())
		sb.WriteString(tokenFooter(used, 0))
		db.RecordTelemetry(ctx, targetDB, "find_symbol", used, 0)

		return &ToolCallResult{
			Content: []ContentItem{{Type: "text", Text: sb.String()}},
		}, nil

	case "find_references", "find_callers":
		symbol, _ := args["symbol"].(string)
		if strings.TrimSpace(symbol) == "" {
			return nil, fmt.Errorf("symbol argument is required")
		}
		limit := 30
		if l, ok := args["limit"].(float64); ok && l > 0 {
			limit = int(l)
		}

		var page *db.ReferencePage
		var err error
		var heading, emptyMsg, telemetryName string
		if name == "find_callers" {
			// Genuinely narrower than find_references: excludes the symbol's own
			// declaration and anything that isn't a real call expression.
			page, err = db.FindCallersPage(ctx, targetDB, symbol, limit)
			heading, emptyMsg, telemetryName = "Callers", "No callers found for '%s'", "find_callers"
		} else {
			page, err = db.FindReferencesPage(ctx, targetDB, symbol, limit)
			heading, emptyMsg, telemetryName = "References", "No references found for '%s'", "find_references"
		}
		if err != nil {
			return nil, err
		}
		refs := page.Refs

		if len(refs) == 0 {
			return &ToolCallResult{
				Content: []ContentItem{{Type: "text", Text: fmt.Sprintf(emptyMsg, symbol)}},
			}, nil
		}

		var sb strings.Builder
		if page.More {
			// Never let a capped list read as the complete set: an agent that
			// believes "30 references" when there are 3,000 will under-scope a
			// refactor.
			sb.WriteString(fmt.Sprintf("### %s for `%s` (showing first %d — MORE EXIST; raise `limit` for the full list)\n\n", heading, symbol, len(refs)))
		} else {
			sb.WriteString(fmt.Sprintf("### %s for `%s` (Found: %d, complete)\n\n", heading, symbol, len(refs)))
		}

		// Grouped by file (results already arrive file by file), so each path
		// is written once instead of once per hit.
		// Lines that declare the symbol are marked, so a reference list isn't
		// read as "every line here is a caller".
		declared := make(map[string]bool)
		if defs, err := db.FindSymbolsByName(ctx, targetDB, symbol); err == nil {
			for _, d := range defs {
				declared[fmt.Sprintf("%s:%d", d.FilePath, d.LineNumber)] = true
			}
		}
		// How each call was resolved, when the stored graph is current. Reads
		// only; it never rebuilds the graph.
		var resolved map[string]graph.CallResolution
		if name == "find_callers" {
			resolved, _ = graph.CallResolutions(ctx, targetDB, symbol)
		}
		currentFile := ""
		for _, ref := range refs {
			if ref.FilePath != currentFile {
				currentFile = ref.FilePath
				sb.WriteString(fmt.Sprintf("**%s** [%s]\n", ref.FilePath, classifyRefRole(ref.FilePath)))
			}
			note := graph.CallerNote(resolved, ref.FilePath, ref.LineNumber)
			if declared[fmt.Sprintf("%s:%d", ref.FilePath, ref.LineNumber)] {
				note = "  ← definition"
			}
			sb.WriteString(fmt.Sprintf("  L%d: %s%s\n", ref.LineNumber, strings.TrimSpace(ref.Snippet), note))
		}

		used := estimateTokens(sb.String())
		sb.WriteString(tokenFooter(used, 0))
		db.RecordTelemetry(ctx, targetDB, telemetryName, used, 0)

		return &ToolCallResult{
			Content: []ContentItem{{Type: "text", Text: sb.String()}},
		}, nil

	case "find_callees":
		symbol, _ := args["symbol"].(string)
		if strings.TrimSpace(symbol) == "" {
			return nil, fmt.Errorf("symbol argument is required")
		}

		// Languages with a resolved call graph (Java) answer from it, with the
		// evidence for each call; the rest use the symbol index.
		text, ok, graphNote := graphCallees(ctx, targetDB, targetDir, symbol)
		if ok {
			return &ToolCallResult{Content: []ContentItem{{Type: "text", Text: appendNote(text, graphNote)}}}, nil
		}

		callees, err := db.FindCallees(ctx, targetDB, symbol)
		if err != nil {
			return nil, err
		}

		if len(callees) == 0 {
			return &ToolCallResult{
				Content: []ContentItem{{Type: "text", Text: appendNote(fmt.Sprintf("No internal callees found inside '%s'", symbol), graphNote)}},
			}, nil
		}

		var sb strings.Builder
		sb.WriteString(fmt.Sprintf("Found %d internal callee(s) called inside '%s':\n\n", len(callees), symbol))
		for i, c := range callees {
			sb.WriteString(fmt.Sprintf("%d. [%s] %s\n   Location: %s:%d\n\n", i+1, c.Kind, c.Name, c.FilePath, c.LineNumber))
		}
		return &ToolCallResult{
			Content: []ContentItem{{Type: "text", Text: sb.String()}},
		}, nil

	case "find_tests_for":
		target, _ := args["target"].(string)
		if strings.TrimSpace(target) == "" {
			return nil, fmt.Errorf("target argument is required")
		}

		tests, search, err := db.FindTestsForDetailed(ctx, targetDB, target)
		if err != nil {
			return nil, err
		}
		// Tests the graph links to the symbol by evidence (calls, requests to
		// its endpoint, @WebMvcTest, @InjectMocks), before name matches.
		linked, graphNote := graphTests(ctx, targetDB, targetDir, target)

		var sb strings.Builder
		sb.WriteString(linked)
		if len(tests) == 0 {
			if linked == "" {
				// Never a bare "none": say what was searched, so a miss can be
				// told apart from tests the search can't see.
				sb.WriteString(fmt.Sprintf("No test files found for '%s' (searched %d indexed files).\n", target, search.FilesIndexed))
			}
		} else {
			sb.WriteString(fmt.Sprintf("Found %d test file(s) for '%s':\n\n", len(tests), target))
			for i, t := range tests {
				sb.WriteString(fmt.Sprintf("%d. 🧪 %s  (%s)\n", i+1, t.TestFilePath, t.Reason))
				for _, name := range t.TestNames {
					sb.WriteString(fmt.Sprintf("   • %s\n", name))
				}
				sb.WriteString("\n")
			}
			if search.MoreMentions {
				sb.WriteString("More test files mention it than are listed; use find_references for the full set.\n")
			}
		}
		sb.WriteString(testSearchNote(search, graphNote))
		return &ToolCallResult{
			Content: []ContentItem{{Type: "text", Text: strings.TrimSpace(sb.String())}},
		}, nil

	case "get_file_skeleton":
		relPath, _ := args["path"].(string)
		if strings.TrimSpace(relPath) == "" {
			return nil, fmt.Errorf("path argument is required")
		}
		relPath = filepath.ToSlash(relPath)

		fullPath, err := validateSafeRelPath(targetDir, relPath)
		if err != nil {
			return nil, err
		}

		// Key session deduplication by workspace + path + content stamp so an
		// edited file (or a same-named file in another workspace) is never
		// skipped, and failed calls never poison dedup state.
		stamp := ""
		if info, statErr := os.Stat(fullPath); statErr == nil && !info.IsDir() {
			stamp = fmt.Sprintf("%d:%d", info.Size(), info.ModTime().UTC().UnixNano())
		}
		sessionKey := filepath.Clean(targetDir) + "\x00" + relPath

		force, _ := args["force"].(bool)
		if !force && s.session != nil && stamp != "" {
			if seen, firstTurn := s.session.CheckAndRecordFileStamped(sessionKey, stamp); seen {
				return &ToolCallResult{
					Content: []ContentItem{{
						Type: "text",
						Text: s.session.CompactFileRef(relPath, firstTurn),
					}},
				}, nil
			}
		}

		s.ensureFreshSymbols(ctx, targetDB, targetDir, relPath)

		contentBytes, err := os.ReadFile(fullPath)
		if err != nil {
			ftsContent, ftsErr := db.GetFileContent(ctx, targetDB, relPath)
			if ftsErr != nil {
				return nil, fmt.Errorf("cannot read file %s: %w", relPath, err)
			}
			contentBytes = []byte(ftsContent)
		}
		if s.session != nil && (force || stamp == "") {
			s.session.CheckAndRecordFileStamped(sessionKey, stamp)
		}

		// The alternative to an outline is reading the file, so the file's
		// own size is the baseline.
		rawTokenEstimate := estimateTokens(string(contentBytes))

		syms, _ := db.FindSymbolsInFile(ctx, targetDB, relPath)
		lang := scanner.DetectLanguage(relPath)
		skel := symbols.GenerateSkeleton(relPath, lang, contentBytes, syms)

		var sb strings.Builder

		// Auto-recall: inject architectural decisions relevant to this file
		basename := filepath.Base(relPath)
		nameWithoutExt := strings.TrimSuffix(basename, filepath.Ext(basename))
		decisions, _ := db.GetDecisions(ctx, targetDB, nameWithoutExt)
		if len(decisions) > 0 {
			sb.WriteString("**📌 Architectural Constraints (auto-recalled for this file)**\n")
			for _, d := range decisions {
				sb.WriteString(fmt.Sprintf("- **[%s]** %s *(recorded %s)*\n",
					d.Topic, d.Summary, d.CreatedAt.Format("2006-01-02")))
			}
			sb.WriteString("\n---\n\n")
		}

		sb.WriteString(skel)

		used := estimateTokens(sb.String())
		sb.WriteString(tokenFooter(used, rawTokenEstimate))
		db.RecordTelemetry(ctx, targetDB, "get_file_skeleton", used, rawTokenEstimate)

		return &ToolCallResult{
			Content: []ContentItem{{Type: "text", Text: sb.String()}},
		}, nil

	case "pack_feature_context":
		topic, _ := args["topic"].(string)
		if strings.TrimSpace(topic) == "" {
			return nil, fmt.Errorf("topic argument is required")
		}

		topicTerms := strings.Fields(topic)
		expanded := ranker.ExpandTerms(topicTerms)

		// Cap synonym expansion so large repos do not trigger dozens of repeated scans.
		maxExpanded := 5
		if len(expanded) > maxExpanded {
			expanded = expanded[:maxExpanded]
		}

		syms, _ := db.FindSymbols(ctx, targetDB, topic)
		seenSym := make(map[string]bool)
		var allSyms []db.SymbolRecord
		for _, s := range syms {
			key := fmt.Sprintf("%s:%d", s.FilePath, s.LineNumber)
			if !seenSym[key] {
				seenSym[key] = true
				allSyms = append(allSyms, s)
			}
		}

		if len(allSyms) < 12 {
			for _, expTerm := range expanded {
				if strings.EqualFold(expTerm, topic) {
					continue
				}
				moreSyms, _ := db.FindSymbols(ctx, targetDB, expTerm)
				for _, s := range moreSyms {
					key := fmt.Sprintf("%s:%d", s.FilePath, s.LineNumber)
					if !seenSym[key] {
						seenSym[key] = true
						allSyms = append(allSyms, s)
						if len(allSyms) >= 16 {
							break
						}
					}
				}
				if len(allSyms) >= 16 {
					break
				}
			}
		}
		syms = allSyms

		ftsMatches, _ := db.SearchFTS(ctx, targetDB, topic, 10)
		if len(ftsMatches) < 5 {
			for _, expTerm := range expanded {
				if strings.EqualFold(expTerm, topic) {
					continue
				}
				moreFTS, _ := db.SearchFTS(ctx, targetDB, expTerm, 5)
				for _, m := range moreFTS {
					ftsMatches = append(ftsMatches, m)
				}
				if len(ftsMatches) >= 15 {
					break
				}
			}
		}

		tests, _ := db.FindTestsFor(ctx, targetDB, topic)
		if len(tests) == 0 {
			for _, expTerm := range expanded {
				if strings.EqualFold(expTerm, topic) {
					continue
				}
				moreTests, _ := db.FindTestsFor(ctx, targetDB, expTerm)
				if len(moreTests) > 0 {
					tests = append(tests, moreTests...)
					break
				}
			}
		}

		decisions, _ := db.GetDecisions(ctx, targetDB, topic)
		if len(decisions) == 0 {
			for _, expTerm := range expanded {
				if strings.EqualFold(expTerm, topic) {
					continue
				}
				moreDecs, _ := db.GetDecisions(ctx, targetDB, expTerm)
				if len(moreDecs) > 0 {
					decisions = append(decisions, moreDecs...)
					break
				}
			}
		}

		var typeSyms []db.SymbolRecord
		var fnSyms []db.SymbolRecord
		for _, s := range syms {
			if s.Kind == "struct" || s.Kind == "interface" || s.Kind == "class" || s.Kind == "type" {
				typeSyms = append(typeSyms, s)
			} else {
				fnSyms = append(fnSyms, s)
			}
		}

		var sb strings.Builder
		sb.WriteString(fmt.Sprintf("# 📦 Feature Context Pack: `%s`\n\n", topic))

		// -------------------------------------------------------------
		// ZONE 1 (PRIMING ANCHOR): Decisions & Invariants + Core Types
		// -------------------------------------------------------------
		if len(decisions) > 0 {
			sb.WriteString("## 🧠 Stored Architectural Decisions\n")
			for _, d := range decisions {
				sb.WriteString(fmt.Sprintf("- **[%s]** %s\n", d.Topic, d.Summary))
			}
			sb.WriteString("\n")
		}

		if len(typeSyms) > 0 {
			sb.WriteString("## 🧬 Core Types & Interfaces\n")
			for i, s := range typeSyms {
				if i >= 10 {
					sb.WriteString(fmt.Sprintf("... +%d other type definitions\n", len(typeSyms)-10))
					break
				}
				sb.WriteString(fmt.Sprintf("- `[%s]` **%s** (`%s:%d`)\n  `%s`\n", s.Kind, s.Name, s.FilePath, s.LineNumber, s.Signature))
			}
			sb.WriteString("\n")
		}

		// -------------------------------------------------------------
		// ZONE 2 (MIDDLE BODY): Call Relationships + Structural Skeletons
		// -------------------------------------------------------------
		var relSyms []db.SymbolRecord
		for _, s := range fnSyms {
			if s.Kind == "function" || s.Kind == "method" {
				relSyms = append(relSyms, s)
				if len(relSyms) >= 5 {
					break
				}
			}
		}
		if len(relSyms) > 0 {
			symbolsByFile := make(map[string][]db.SymbolRecord)
			fileSymbols := func(path string) []db.SymbolRecord {
				if syms, ok := symbolsByFile[path]; ok {
					return syms
				}
				syms, _ := db.FindSymbolsInFile(ctx, targetDB, path)
				symbolsByFile[path] = syms
				return syms
			}

			sb.WriteString("## 🔗 Call Relationships\n")
			for _, s := range relSyms {
				callers, _ := db.FindCallers(ctx, targetDB, s.Name, 6)
				callees, _ := db.FindCallees(ctx, targetDB, s.Name)

				sb.WriteString(fmt.Sprintf("- **%s** (`%s:%d`)\n", s.Name, s.FilePath, s.LineNumber))

				if len(callers) > 0 {
					seen := make(map[string]bool)
					var names []string
					for _, c := range callers {
						label := symbols.EnclosingFunctionName(fileSymbols(c.FilePath), c.LineNumber)
						if label == "" {
							label = fmt.Sprintf("%s:%d", c.FilePath, c.LineNumber)
						}
						if !seen[label] {
							seen[label] = true
							names = append(names, label)
						}
					}
					sb.WriteString(fmt.Sprintf("  - Called from: %s\n", strings.Join(names, ", ")))
				} else {
					sb.WriteString("  - Called from: *(no callers found in indexed code — may be an entry point or unused)*\n")
				}

				if len(callees) > 0 {
					names := make([]string, 0, len(callees))
					for i, c := range callees {
						if i >= 8 {
							names = append(names, fmt.Sprintf("+%d more", len(callees)-8))
							break
						}
						names = append(names, c.Name)
					}
					sb.WriteString(fmt.Sprintf("  - Calls: %s\n", strings.Join(names, ", ")))
				}
			}
			sb.WriteString("\n")
		}

		seenFile := make(map[string]bool)
		var candidateFiles []string
		addCandidate := func(f string) {
			if seenFile[f] {
				return
			}
			if db.IsTestPath(f) {
				return
			}
			seenFile[f] = true
			candidateFiles = append(candidateFiles, f)
		}
		for _, s := range syms {
			addCandidate(s.FilePath)
		}
		for _, m := range ftsMatches {
			addCandidate(m.Path)
		}

		var codeFiles, otherFiles []string
		for _, f := range candidateFiles {
			if symbols.IsASTCapableLanguage(scanner.DetectLanguage(f)) {
				codeFiles = append(codeFiles, f)
			} else {
				otherFiles = append(otherFiles, f)
			}
		}
		candidateFiles = append(codeFiles, otherFiles...)

		if len(candidateFiles) > 0 {
			sb.WriteString("## 📄 Structural File Skeletons\n\n")
			shown := 0
			for _, f := range candidateFiles {
				if shown >= 3 {
					break
				}
				fullPath, err := validateSafeRelPath(targetDir, f)
				if err != nil {
					continue
				}
				content, err := os.ReadFile(fullPath)
				if err != nil {
					continue
				}
				lang := scanner.DetectLanguage(f)
				fileSyms, _ := db.FindSymbolsInFile(ctx, targetDB, f)
				skel := symbols.GenerateSkeleton(f, lang, content, fileSyms)
				sb.WriteString(fmt.Sprintf("```\n%s\n```\n\n", skel))
				shown++
			}
		}

		// -------------------------------------------------------------
		// ZONE 3 (RECENCY ANCHOR): Implementation Functions + Unit Tests
		// -------------------------------------------------------------
		if len(fnSyms) > 0 {
			sb.WriteString("## ⚡ Implementation Functions\n")
			for i, s := range fnSyms {
				if i >= 10 {
					sb.WriteString(fmt.Sprintf("... +%d other functions\n", len(fnSyms)-10))
					break
				}
				sb.WriteString(fmt.Sprintf("- `[%s]` **%s** (`%s:%d`)\n  `%s`\n", s.Kind, s.Name, s.FilePath, s.LineNumber, s.Signature))
			}
			sb.WriteString("\n")
		}

		if len(tests) > 0 {
			sb.WriteString("## 🧪 Relevant Test Suites\n")
			for _, t := range tests {
				sb.WriteString(fmt.Sprintf("- **%s**\n", t.TestFilePath))
				for _, name := range t.TestNames {
					sb.WriteString(fmt.Sprintf("   • `%s`\n", name))
				}
			}
			sb.WriteString("\n")
		}

		return &ToolCallResult{
			Content: []ContentItem{{Type: "text", Text: strings.TrimSpace(sb.String())}},
		}, nil

	case "save_decision":
		topic, _ := args["topic"].(string)
		summary, _ := args["summary"].(string)
		if strings.TrimSpace(topic) == "" || strings.TrimSpace(summary) == "" {
			return nil, fmt.Errorf("both topic and summary arguments are required")
		}

		rec, err := db.SaveDecision(ctx, targetDB, topic, summary)
		if err != nil {
			return nil, err
		}

		return &ToolCallResult{
			Content: []ContentItem{{
				Type: "text",
				Text: fmt.Sprintf("✓ Recorded architectural decision for [%s]: %s (ID: %d)", rec.Topic, rec.Summary, rec.ID),
			}},
		}, nil

	case "get_decisions":
		topic, _ := args["topic"].(string)
		decisions, err := db.GetDecisions(ctx, targetDB, topic)
		if err != nil {
			return nil, err
		}

		if len(decisions) == 0 {
			return &ToolCallResult{
				Content: []ContentItem{{Type: "text", Text: fmt.Sprintf("No architectural decisions found matching '%s'", topic)}},
			}, nil
		}

		var sb strings.Builder
		sb.WriteString(fmt.Sprintf("Found %d architectural decision(s):\n\n", len(decisions)))
		for i, d := range decisions {
			sb.WriteString(fmt.Sprintf("%d. [%s] %s\n   Recorded: %s (ID: %d)\n\n",
				i+1, d.Topic, d.Summary, d.CreatedAt.Format("2006-01-02 15:04:05 UTC"), d.ID))
		}

		return &ToolCallResult{
			Content: []ContentItem{{Type: "text", Text: sb.String()}},
		}, nil

	case "blast_radius":
		symbol, _ := args["symbol"].(string)
		if strings.TrimSpace(symbol) == "" {
			return nil, fmt.Errorf("symbol argument is required")
		}

		// The graph answer when the graph can give one; a build that takes
		// longer than the wait carries on in the background, and this call
		// answers from the previous graph or from text search, saying so.
		st, graphErr := s.prepareGraph(ctx, targetDB, targetDir)
		if graphErr == nil && st.Usable() {
			exact, err := graph.AnalyzeBlastStored(ctx, targetDB, symbol)
			if err == nil && exact != nil {
				return &ToolCallResult{
					Content: []ContentItem{{Type: "text", Text: appendNote(exact.Format(), st.Note())}},
				}, nil
			}
		}

		res, err := db.AnalyzeBlastRadius(ctx, targetDB, symbol)
		if err != nil {
			return nil, err
		}

		var sb strings.Builder
		if !st.Usable() {
			sb.WriteString(st.Note() + "\n\n")
		}
		sb.WriteString(fmt.Sprintf("💥 Blast Radius Analysis for '%s' (text search by name, no call graph for this symbol):\n\n", res.Symbol))
		plus := ""
		if res.MoreReferences {
			plus = "+"
		}
		sb.WriteString(fmt.Sprintf("  • Risk Level: %s (%d%s references across %d%s files)\n", res.RiskLevel, len(res.References), plus, len(res.AffectedFiles), plus))
		if res.MoreReferences {
			sb.WriteString("  • Note: reference scan capped — counts and file list below are a lower bound, not the full set.\n")
		}
		if len(res.AffectedFiles) > 0 {
			sb.WriteString("  • Affected Files:\n")
			for _, f := range res.AffectedFiles {
				sb.WriteString(fmt.Sprintf("     - %s\n", f))
			}
		}
		if len(res.TestsToRun) > 0 {
			sb.WriteString("  • Tests to Run:\n")
			for _, t := range res.TestsToRun {
				sb.WriteString(fmt.Sprintf("     - %s\n", t))
			}
		} else {
			sb.WriteString("  • Tests to Run: None detected\n")
		}

		return &ToolCallResult{
			Content: []ContentItem{{Type: "text", Text: strings.TrimSpace(sb.String())}},
		}, nil

	case "get_git_changes":
		includeHunks, _ := args["include_hunks"].(bool)
		gitRes, err := git.GetGitChangesWithOptions(ctx, targetDir, targetDB, git.GitChangesOptions{IncludeHunks: includeHunks})
		if err != nil {
			return nil, err
		}
		return &ToolCallResult{
			Content: []ContentItem{{Type: "text", Text: git.FormatGitChanges(gitRes)}},
		}, nil

	case "search_code":
		return s.searchCode(ctx, targetDB, targetDir, args)

	case "read_symbol":
		return s.readSymbol(ctx, targetDB, targetDir, args)

	case "read_file_context":
		relPath, _ := args["path"].(string)
		if strings.TrimSpace(relPath) == "" {
			return nil, fmt.Errorf("path argument is required")
		}
		relPath = filepath.ToSlash(relPath)

		// Line-Number Drift Protection
		s.ensureFreshSymbols(ctx, targetDB, targetDir, relPath)

		fullPath, err := validateSafeRelPath(targetDir, relPath)
		if err != nil {
			return nil, err
		}
		contentBytes, err := os.ReadFile(fullPath)
		if err != nil {
			// Fallback to FTS content if disk read fails
			ftsContent, ftsErr := db.GetFileContent(ctx, targetDB, relPath)
			if ftsErr != nil {
				return nil, fmt.Errorf("cannot read file %s: %w", relPath, err)
			}
			contentBytes = []byte(ftsContent)
		}

		syms, _ := db.FindSymbolsInFile(ctx, targetDB, relPath)

		var sb strings.Builder
		sb.WriteString(fmt.Sprintf("=== File: %s (%d bytes) ===\n", relPath, len(contentBytes)))
		if len(syms) > 0 {
			sb.WriteString("Declared Symbols:\n")
			for _, sym := range syms {
				sb.WriteString(fmt.Sprintf(" - [%s] %s (L%d)\n", sym.Kind, sym.Name, sym.LineNumber))
			}
			sb.WriteString("\n")
		}
		startLine, _ := args["start_line"].(float64)
		endLine, _ := args["end_line"].(float64)
		body, note, err := selectLines(string(contentBytes), int(startLine), int(endLine), maxReadLines)
		if err != nil {
			return nil, err
		}
		sb.WriteString("--- Content ---\n")
		sb.WriteString(body)
		if note != "" {
			sb.WriteString("\n" + note)
		}
		sb.WriteString("\n=== End of File ===")

		return &ToolCallResult{
			Content: []ContentItem{{Type: "text", Text: sb.String()}},
		}, nil

	case "find_files":
		pattern, _ := args["pattern"].(string)
		limit := 50
		if l, ok := args["limit"].(float64); ok && l > 0 {
			limit = int(l)
		}
		files, err := db.FindFiles(ctx, targetDB, pattern, limit)
		if err != nil {
			return nil, err
		}
		if len(files) == 0 {
			return &ToolCallResult{
				Content: []ContentItem{{Type: "text", Text: fmt.Sprintf("No files found matching pattern '%s'", pattern)}},
			}, nil
		}
		var sb strings.Builder
		sb.WriteString(fmt.Sprintf("Found %d file(s) matching '%s':\n\n", len(files), pattern))
		for _, f := range files {
			sb.WriteString(fmt.Sprintf("- %s (%s, %d bytes)\n", f.Path, f.Language, f.SizeBytes))
		}
		used := estimateTokens(sb.String())
		sb.WriteString(tokenFooter(used, 0))
		db.RecordTelemetry(ctx, targetDB, "find_files", used, 0)
		return &ToolCallResult{
			Content: []ContentItem{{Type: "text", Text: sb.String()}},
		}, nil

	default:
		return nil, fmt.Errorf("unknown tool: %s", name)
	}
}

// maxReadLines caps how much of a file read_file_context returns when no
// explicit range is requested, so one call on a generated or vendored file
// can't dump megabytes into the agent's context.
const maxReadLines = 1000

// selectLines returns lines [start, end] (1-based, inclusive) of content. A
// zero start means line 1 and a zero end means start+limit-1; the range is
// clamped to the file and to limit lines. note, when non-empty, tells the
// agent the output is partial and how to fetch the rest.
func selectLines(content string, start, end, limit int) (body, note string, err error) {
	lines := strings.Split(content, "\n")
	total := len(lines)
	if start < 0 || end < 0 {
		return "", "", fmt.Errorf("start_line and end_line must be positive")
	}
	if start == 0 {
		start = 1
	}
	if start > total {
		return "", "", fmt.Errorf("start_line %d is past the end of the file (%d lines)", start, total)
	}
	if end == 0 || end > start+limit-1 {
		end = start + limit - 1
	}
	if end > total {
		end = total
	}
	if end < start {
		return "", "", fmt.Errorf("end_line %d is before start_line %d", end, start)
	}
	body = strings.Join(lines[start-1:end], "\n")
	if start > 1 || end < total {
		note = fmt.Sprintf("[Showing lines %d-%d of %d. Pass start_line/end_line (max %d lines per call) to read more.]", start, end, total, limit)
	}
	return body, note, nil
}

// validateSafeRelPath ensures that relPath does not escape the root repository directory.
func validateSafeRelPath(rootDir string, relPath string) (string, error) {
	cleanRel := filepath.Clean(filepath.FromSlash(relPath))
	if filepath.IsAbs(cleanRel) {
		return "", fmt.Errorf("absolute paths are not permitted: %s", relPath)
	}
	// Anything returned here goes into the agent's context and on to its
	// model provider, so credential files are refused outright.
	if scanner.IsSecretPath(cleanRel) {
		return "", fmt.Errorf("refusing to read %s: the file name suggests it contains credentials", relPath)
	}
	if cleanRel == ".." || strings.HasPrefix(cleanRel, ".."+string(os.PathSeparator)) || strings.Contains(cleanRel, filepath.FromSlash("/../")) {
		return "", fmt.Errorf("directory traversal outside repository boundary is prohibited: %s", relPath)
	}
	absRoot, err := filepath.Abs(rootDir)
	if err != nil {
		return "", err
	}
	absTarget := filepath.Join(absRoot, cleanRel)
	absTargetClean, err := filepath.Abs(absTarget)
	if err != nil {
		return "", err
	}
	relCheck, err := filepath.Rel(absRoot, absTargetClean)
	if err != nil || relCheck == ".." || strings.HasPrefix(relCheck, ".."+string(os.PathSeparator)) {
		return "", fmt.Errorf("path escapes repository boundary: %s", relPath)
	}

	// Lexical containment is not enough: a path inside the workspace can be
	// a symlink to a file outside it. Resolve both sides before any file read
	// and re-check the real target against the real workspace root.
	resolvedRoot, err := filepath.EvalSymlinks(absRoot)
	if err != nil {
		return "", fmt.Errorf("cannot resolve workspace root: %w", err)
	}
	resolvedTarget, err := filepath.EvalSymlinks(absTargetClean)
	if err != nil {
		// Preserve the normal not-found path so callers can remove stale index
		// entries or return a standard file-not-found error.
		if os.IsNotExist(err) {
			return absTargetClean, nil
		}
		return "", fmt.Errorf("cannot resolve workspace path %s: %w", relPath, err)
	}
	relResolved, err := filepath.Rel(resolvedRoot, resolvedTarget)
	if err != nil || relResolved == ".." || strings.HasPrefix(relResolved, ".."+string(os.PathSeparator)) {
		return "", fmt.Errorf("resolved path escapes repository boundary: %s", relPath)
	}
	if scanner.IsSecretPath(relResolved) {
		return "", fmt.Errorf("refusing to read %s: the resolved file name suggests it contains credentials", relPath)
	}
	return resolvedTarget, nil
}

// ensureFreshSymbols re-parses an already-indexed file whose size or mtime on
// disk no longer matches the index, so line numbers don't drift between
// background syncs. It reports whether symbols were rewritten. Files that
// aren't in the index are left alone: they're either ignored (node_modules,
// .codiveignore, binaries) or not yet picked up by a scan, and indexing them
// here would bypass those filters.
func (s *Server) ensureFreshSymbols(ctx context.Context, database *sql.DB, rootDir string, relPath string) bool {
	fullPath, err := validateSafeRelPath(rootDir, relPath)
	if err != nil {
		return false
	}
	info, statErr := os.Stat(fullPath)
	rec, indexed, err := db.GetFile(ctx, database, relPath)

	// If file was deleted on disk, clean it from the index immediately
	if os.IsNotExist(statErr) {
		if indexed {
			_ = db.ApplyIndexChanges(ctx, database, db.IndexChanges{
				Deleted: []string{relPath},
			})
			return true
		}
		return false
	}
	if statErr != nil || info.IsDir() || info.Size() > scanner.MaxFileSize {
		return false
	}

	if !indexed {
		return false
	}

	modTime := info.ModTime().UTC()
	if rec.SizeBytes == info.Size() && rec.LastModified.Equal(modTime) {
		return false
	}

	content, err := os.ReadFile(fullPath)
	if err != nil {
		return false
	}
	rec.SizeBytes = info.Size()
	rec.LastModified = modTime
	rec.LastIndexed = time.Now().UTC()

	hash := scanner.HashBytes(content)
	if hash == rec.ContentHash {
		// Only the mtime changed: refresh it so the next check short-circuits.
		_ = db.ApplyIndexChanges(ctx, database, db.IndexChanges{MetadataOnly: []db.FileRecord{rec}})
		return false
	}
	rec.ContentHash = hash

	syms, terms := indexer.ParseFile(relPath, rec.Language, content)
	err = db.ApplyIndexChanges(ctx, database, db.IndexChanges{
		Files:       []db.FileRecord{rec},
		Symbols:     syms,
		FTS:         map[string]string{relPath: string(content)},
		SymbolTerms: terms,
	})
	return err == nil
}

// ── LLM-output helpers ─────────────────────────────────────────────────────

// classifySymbolRole returns a human-readable semantic role for display in
// find_symbol results. It distinguishes definitions, tests, and mocks. Every
// symbol in a test file starts with "Test"; only a real test (`@Test`,
// `TestX`, `test_x`, `it(`) is a "Test Case", so a helper, a fixture or a
// mock setup in a test file is not reported as one.
func classifySymbolRole(sym db.SymbolRecord) string {
	isTest := db.IsTestPath(sym.FilePath)
	kind := sym.Kind
	switch {
	case isTest && (kind == "function" || kind == "method") && db.IsTestSymbol(sym):
		return "Test Case"
	case isTest:
		return "Test Helper"
	case kind == "class" || kind == "struct" || kind == "interface":
		return "Type Definition"
	case kind == "method":
		return "Method Definition"
	case kind == "function":
		return "Function Definition"
	case kind == "annotation":
		return "Annotation"
	case kind == "dependency":
		return "Dependency"
	default:
		return "Symbol Definition"
	}
}

// classifyRefRole returns the semantic role for a reference/caller result.
func classifyRefRole(filePath string) string {
	lower := strings.ToLower(filepath.ToSlash(filePath))
	switch {
	case strings.Contains(lower, "_test.") || strings.Contains(lower, "/test/") ||
		strings.HasPrefix(filepath.Base(lower), "test"):
		return "Test Mock / Assertion"
	case strings.Contains(lower, "mock") || strings.Contains(lower, "stub") || strings.Contains(lower, "fake"):
		return "Mock / Stub"
	case strings.Contains(lower, "config") || strings.Contains(lower, "configuration"):
		return "Configuration"
	default:
		return "Source"
	}
}

// extractAnnotations extracts Java/Spring/Go annotation tags from a signature string.
func extractAnnotations(sig string) []string {
	var anns []string
	parts := strings.Fields(sig)
	for _, p := range parts {
		if strings.HasPrefix(p, "@") {
			// Clean trailing punctuation: @Slf4j, @Service, etc.
			clean := strings.TrimRight(p, "({,")
			if len(clean) > 1 && len(clean) < 40 {
				anns = append(anns, clean)
			}
		}
	}
	return anns
}

// estimateTokens returns a rough token count using the GPT-4 approximation
// of ~4 characters per token for English/code text.
func estimateTokens(text string) int {
	return (len(text) + 3) / 4
}

// tokenFooter produces the footer line appended to a tool response: the
// size of the response and, for tools that return part of a file, the size
// of the whole file it stands in for. wholeFileTokens is 0 for tools with no
// such baseline (searches, reference lookups); no saving is claimed for them.
func tokenFooter(usedTokens, wholeFileTokens int) string {
	if wholeFileTokens <= usedTokens {
		return fmt.Sprintf("\n\n---\n*Context: ~%d tokens*\n", usedTokens)
	}
	return fmt.Sprintf("\n\n---\n*Context: ~%d tokens | Whole file: ~%d tokens (%d%% smaller)*\n",
		usedTokens, wholeFileTokens, (wholeFileTokens-usedTokens)*100/wholeFileTokens)
}
