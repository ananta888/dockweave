package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ananta888/dockweave/internal/rag"
)

func ragRequest(method, path, body string) *http.Request {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	return req.WithContext(ContextWithPeer(req.Context(), "test-admin", 0, RoleAdmin))
}

func TestRAGAPIWorkflow(t *testing.T) {
	root := t.TempDir()
	docs := filepath.Join(root, "docs")
	if err := os.MkdirAll(docs, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(docs, "a.md"), []byte("# Sonderurlaub\n\nPflege eines Kindes: zehn Arbeitstage.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	svc, err := rag.NewService(rag.Config{Enabled: true, Root: filepath.Join(root, "rag"), Backend: "embedded", AllowUnencrypted: true})
	if err != nil {
		t.Fatal(err)
	}
	defer svc.Close()
	srv := NewServer(nil, nil, nil, nil)
	srv.RAG = svc

	// Collection create
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, ragRequest(http.MethodPost, "/api/v1/rag/collections", `{"name":"legal"}`))
	if rec.Code != http.StatusCreated {
		t.Fatalf("create collection: %d %s", rec.Code, rec.Body)
	}
	// Source add
	body, _ := json.Marshal(map[string]any{"name": "docs", "path": docs})
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, ragRequest(http.MethodPost, "/api/v1/rag/collections/legal/sources", string(body)))
	if rec.Code != http.StatusCreated {
		t.Fatalf("add source: %d %s", rec.Code, rec.Body)
	}
	// Index job
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, ragRequest(http.MethodPost, "/api/v1/rag/collections/legal/index", `{}`))
	if rec.Code != http.StatusAccepted {
		t.Fatalf("index: %d %s", rec.Code, rec.Body)
	}
	var job struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &job)
	if job.ID == "" {
		t.Fatal("job id missing")
	}
	deadline := time.Now().Add(3 * time.Second)
	for {
		rec = httptest.NewRecorder()
		srv.ServeHTTP(rec, ragRequest(http.MethodGet, "/api/v1/rag/jobs/"+job.ID, ""))
		var out struct {
			Status string `json:"status"`
		}
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		if out.Status == "succeeded" || out.Status == "failed" {
			if out.Status != "succeeded" {
				t.Fatalf("job failed: %s", rec.Body)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("job timeout")
		}
		time.Sleep(20 * time.Millisecond)
	}
	// Search + context
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, ragRequest(http.MethodPost, "/api/v1/rag/collections/legal/search", `{"query":"Sonderurlaub Pflege","top":2}`))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "a.md") {
		t.Fatalf("search: %d %s", rec.Code, rec.Body)
	}
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, ragRequest(http.MethodPost, "/api/v1/rag/collections/legal/context", `{"query":"Sonderurlaub Pflege"}`))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "untrusted") {
		t.Fatalf("context: %d %s", rec.Code, rec.Body)
	}
	// unknown collection -> 404
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, ragRequest(http.MethodGet, "/api/v1/rag/collections/missing", ""))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("missing collection: %d", rec.Code)
	}
}

func TestRAGAPIDisabled(t *testing.T) {
	svc, err := rag.NewService(rag.Config{})
	if err != nil {
		t.Fatal(err)
	}
	srv := NewServer(nil, nil, nil, nil)
	srv.RAG = svc
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, ragRequest(http.MethodGet, "/api/v1/rag/status", ""))
	if rec.Code != http.StatusNotImplemented {
		t.Fatalf("disabled status = %d", rec.Code)
	}
}
