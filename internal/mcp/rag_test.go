package mcp

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/ananta888/dockweave/pkg/sdk"
)

func TestRAGOnlyBridgeMode(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/rag/status", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"enabled":true,"backend":"embedded","healthy":true}`))
	})
	mux.HandleFunc("POST /api/v1/rag/collections/legal/search", func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(r.Header.Get("Content-Type"), "application/json") {
			http.Error(w, "bad content type", 400)
			return
		}
		w.Write([]byte(`{"query":"x","mode":"lexical","results":[{"path":"a.md","text":"evidence"}]}`))
	})
	api := httptest.NewServer(mux)
	defer api.Close()
	srv := &Server{Client: sdk.NewHTTP(api.URL), RAGOnly: true}
	replies := runRPC(t, srv,
		`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"list_agents"}}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"rag_status"}}`,
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"rag_search","arguments":{"collection":"legal","query":"x"}}}`,
	)
	if len(replies) != 4 {
		t.Fatalf("expected 4 replies, got %d", len(replies))
	}
	tools := replies[0]["result"].(map[string]any)["tools"].([]any)
	if len(tools) != 4 {
		t.Fatalf("RAGOnly tools/list expected 4 tools, got %d", len(tools))
	}
	for _, raw := range tools {
		name := raw.(map[string]any)["name"].(string)
		if !strings.HasPrefix(name, "rag_") {
			t.Fatalf("RAGOnly exposed non-RAG tool %q", name)
		}
	}
	if replies[1]["error"] == nil {
		t.Fatal("RAGOnly bridge must reject non-RAG tool calls")
	}
	for _, i := range []int{2, 3} {
		content := replies[i]["result"].(map[string]any)["content"].([]any)[0].(map[string]any)
		text := content["text"].(string)
		if i == 2 && !strings.Contains(text, "embedded") {
			t.Fatalf("rag_status result: %s", text)
		}
		if i == 3 && !strings.Contains(text, "evidence") {
			t.Fatalf("rag_search result: %s", text)
		}
	}
}
