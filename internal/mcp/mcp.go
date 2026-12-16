// Package mcp implements a minimal Model Context Protocol server (stdio
// transport) exposing READ-ONLY DockWeave tools. It runs unprivileged and
// talks to the daemon exclusively through the public API socket.
//
// Protocol: JSON-RPC 2.0 over newline-delimited JSON on stdin/stdout,
// compatible with the MCP stdio transport (initialize / tools/list /
// tools/call / ping).
package mcp

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/ananta888/dockweave/pkg/sdk"
)

// Server is the MCP stdio server.
type Server struct {
	Client *sdk.Client
	// Out/In default to os.Stdout/os.Stdin (injectable for tests).
	In  io.Reader
	Out io.Writer
	// RAGOnly restricts tools/list and tools/call to the read-only RAG tools
	// when connected through the per-agent RAG bridge.
	RAGOnly bool
}

// latest protocol version this server speaks.
const protocolVersion = "2025-06-18"

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

// JSON-RPC error codes.
const (
	errParse     = -32700
	errMethod    = -32601
	errInvalidPr = -32602
	errInternal  = -32603
)

// Serve runs until the input stream ends.
func (s *Server) Serve(ctx context.Context) error {
	in := s.In
	out := s.Out
	if in == nil || out == nil {
		return fmt.Errorf("mcp: In/Out must be set")
	}
	sc := bufio.NewScanner(in)
	sc.Buffer(make([]byte, 0, 1<<20), 1<<20)
	for sc.Scan() {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		line := sc.Bytes()
		if len(line) == 0 {
			continue
		}
		var req rpcRequest
		if err := json.Unmarshal(line, &req); err != nil {
			s.reply(out, nil, nil, &rpcError{errParse, "parse error"})
			continue
		}
		// Notifications (no id) get no response.
		if len(req.ID) == 0 {
			continue
		}
		result, rerr := s.dispatch(ctx, req)
		s.reply(out, req.ID, result, rerr)
	}
	return sc.Err()
}

func (s *Server) dispatch(ctx context.Context, req rpcRequest) (any, *rpcError) {
	switch req.Method {
	case "initialize":
		return map[string]any{
			"protocolVersion": protocolVersion,
			"capabilities":    map[string]any{"tools": map[string]any{}},
			"serverInfo":      map[string]any{"name": "dockweave", "version": "1"},
		}, nil
	case "ping":
		return map[string]any{}, nil
	case "tools/list":
		defs := toolDefs()
		if s.RAGOnly {
			filtered := defs[:0]
			for _, d := range defs {
				if strings.HasPrefix(d.Name, "rag_") {
					filtered = append(filtered, d)
				}
			}
			defs = filtered
		}
		return map[string]any{"tools": defs}, nil
	case "tools/call":
		var p struct {
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
		}
		if err := json.Unmarshal(req.Params, &p); err != nil {
			return nil, &rpcError{errInvalidPr, "invalid params"}
		}
		return s.callTool(ctx, p.Name, p.Arguments)
	default:
		return nil, &rpcError{errMethod, "method not found: " + req.Method}
	}
}

type toolDef struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	InputSchema any    `json:"inputSchema"`
}

func toolDefs() []toolDef {
	obj := func(props map[string]any) any {
		return map[string]any{"type": "object", "properties": props}
	}
	return []toolDef{
		{Name: "list_agents", Description: "List all DockWeave agents with state", InputSchema: obj(nil)},
		{Name: "get_agent", Description: "Get one agent by ID or name", InputSchema: obj(map[string]any{
			"id": map[string]any{"type": "string"},
		})},
		{Name: "list_workspaces", Description: "List registered workspaces", InputSchema: obj(nil)},
		{Name: "list_mounts", Description: "List mount states (optionally per agent)", InputSchema: obj(map[string]any{
			"agent": map[string]any{"type": "string"},
		})},
		{Name: "get_activity", Description: "Live activity snapshot of all agents", InputSchema: obj(nil)},
		{Name: "get_conflicts", Description: "Current multi-agent file conflicts", InputSchema: obj(nil)},
		{Name: "list_events", Description: "Recent audit events", InputSchema: obj(map[string]any{
			"limit": map[string]any{"type": "integer"},
		})},
		{Name: "rag_status", Description: "RAG service status and counts (read-only)", InputSchema: obj(nil)},
		{Name: "rag_collections", Description: "List RAG collections (read-only)", InputSchema: obj(nil)},
		{Name: "rag_search", Description: "Search a RAG collection and return ranked cited chunks", InputSchema: obj(map[string]any{
			"collection": map[string]any{"type": "string"},
			"query":      map[string]any{"type": "string"},
			"top":        map[string]any{"type": "integer"},
			"mode":       map[string]any{"type": "string"},
			"agent_id":   map[string]any{"type": "string"},
		})},
		{Name: "rag_context", Description: "Build prompt-ready RAG context with [n] citations", InputSchema: obj(map[string]any{
			"collection": map[string]any{"type": "string"},
			"query":      map[string]any{"type": "string"},
			"top":        map[string]any{"type": "integer"},
			"mode":       map[string]any{"type": "string"},
			"max_chars":  map[string]any{"type": "integer"},
			"agent_id":   map[string]any{"type": "string"},
		})},
	}
}

func (s *Server) callTool(ctx context.Context, name string, args json.RawMessage) (any, *rpcError) {
	if s.RAGOnly && !strings.HasPrefix(name, "rag_") {
		return nil, &rpcError{errMethod, "tool not available on the read-only agent RAG bridge: " + name}
	}
	var a map[string]any
	if len(args) > 0 {
		if err := json.Unmarshal(args, &a); err != nil {
			return nil, &rpcError{errInvalidPr, "invalid arguments"}
		}
	}
	var payload any
	var err error
	switch name {
	case "list_agents":
		payload, err = s.Client.ListAgents(ctx)
	case "get_agent":
		id, _ := a["id"].(string)
		if id == "" {
			return nil, &rpcError{errInvalidPr, "id required"}
		}
		payload, err = s.Client.GetAgent(ctx, id)
	case "list_workspaces":
		payload, err = s.Client.ListWorkspaces(ctx)
	case "list_mounts":
		agent, _ := a["agent"].(string)
		payload, err = s.Client.ListMounts(ctx, agent)
	case "get_activity":
		payload, err = s.Client.Activity(ctx)
	case "get_conflicts":
		payload, err = s.Client.Conflicts(ctx)
	case "list_events":
		limit := 50
		if v, ok := a["limit"].(float64); ok && v > 0 {
			limit = int(v)
		}
		payload, err = s.Client.Events(ctx, limit)
	case "rag_status":
		payload, err = s.ragCall(ctx, http.MethodGet, "/api/v1/rag/status", nil)
	case "rag_collections":
		payload, err = s.ragCall(ctx, http.MethodGet, "/api/v1/rag/collections", nil)
	case "rag_search", "rag_context":
		collection, _ := a["collection"].(string)
		query, _ := a["query"].(string)
		if strings.TrimSpace(collection) == "" || strings.TrimSpace(query) == "" {
			return nil, &rpcError{errInvalidPr, "collection and query are required"}
		}
		body := map[string]any{"query": query}
		for _, k := range []string{"top", "mode", "agent_id", "max_chars"} {
			if v, ok := a[k]; ok {
				body[k] = v
			}
		}
		suffix := "search"
		if name == "rag_context" {
			suffix = "context"
		}
		payload, err = s.ragCall(ctx, http.MethodPost, "/api/v1/rag/collections/"+url.PathEscape(collection)+"/"+suffix, body)
	default:
		return nil, &rpcError{errMethod, "unknown tool: " + name}
	}
	if err != nil {
		return textResult("error: " + err.Error()), nil
	}
	b, merr := json.MarshalIndent(payload, "", "  ")
	if merr != nil {
		return nil, &rpcError{errInternal, merr.Error()}
	}
	return textResult(string(b)), nil
}

func (s *Server) ragCall(ctx context.Context, method, path string, body any) (any, error) {
	var out any
	if err := s.Client.DoWithHeaders(ctx, method, path, nil, body, &out); err != nil {
		return nil, err
	}
	return out, nil
}

func textResult(text string) any {
	return map[string]any{
		"content": []map[string]any{{"type": "text", "text": text}},
	}
}

func (s *Server) reply(w io.Writer, id json.RawMessage, result any, rerr *rpcError) {
	resp := map[string]any{"jsonrpc": "2.0", "id": id}
	if rerr != nil {
		resp["error"] = rerr
	} else {
		resp["result"] = result
	}
	b, err := json.Marshal(resp)
	if err != nil {
		return
	}
	fmt.Fprintln(w, string(b))
}

// unused helper guard
var _ = strings.TrimSpace
