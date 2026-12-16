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

func newRAGTestServer(t *testing.T, cfg rag.Config, setup func(root, docs string)) (*Server, *rag.Service, string) {
	t.Helper()
	root := t.TempDir()
	docs := filepath.Join(root, "docs")
	if err := os.MkdirAll(docs, 0o755); err != nil {
		t.Fatal(err)
	}
	if setup != nil {
		setup(root, docs)
	}
	if cfg.Root == "" {
		cfg.Root = filepath.Join(root, "rag")
	}
	cfg.Enabled = true
	cfg.AllowUnencrypted = true
	if cfg.Backend == "" {
		cfg.Backend = "embedded"
	}
	svc, err := rag.NewService(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = svc.Close() })
	srv := NewServer(nil, nil, nil, nil)
	srv.RAG = svc
	return srv, svc, docs
}

func waitAPIJob(t *testing.T, srv *Server, id string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, ragRequest(http.MethodGet, "/api/v1/rag/jobs/"+id, ""))
		var j struct {
			Status string `json:"status"`
		}
		_ = json.Unmarshal(rec.Body.Bytes(), &j)
		if j.Status == "succeeded" || j.Status == "failed" || j.Status == "cancelled" {
			if j.Status != "succeeded" {
				t.Fatalf("job ended %s: %s", j.Status, rec.Body.String())
			}
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("job timeout")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestRAGAPIACLMonitorConfirmExtended(t *testing.T) {
	srv, _, docs := newRAGTestServer(t, rag.Config{RateLimitPerMin: 0}, func(root, docs string) {
		_ = os.WriteFile(filepath.Join(docs, "a.md"), []byte("# Recht\n\nAnspruch nach § 616 BGB und Frist.\n"), 0o644)
	})
	// admin create/add/index
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, ragRequest(http.MethodPost, "/api/v1/rag/collections", `{"name":"legal"}`))
	if rec.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", rec.Code, rec.Body)
	}
	body, _ := json.Marshal(map[string]any{"name": "docs", "path": docs, "trust": "internal", "tags": "legal"})
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, ragRequest(http.MethodPost, "/api/v1/rag/collections/legal/sources", string(body)))
	if rec.Code != http.StatusCreated {
		t.Fatalf("add source: %d %s", rec.Code, rec.Body)
	}
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, ragRequest(http.MethodPost, "/api/v1/rag/collections/legal/index", `{}`))
	if rec.Code != http.StatusAccepted {
		t.Fatalf("index: %d %s", rec.Code, rec.Body)
	}
	var job struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &job)
	waitAPIJob(t, srv, job.ID)

	// Monitor role: GET allowed, mutation denied by handler/middleware.
	middleware := PeerAuthMiddleware(NewAuthPolicy([]uint32{0}, []uint32{2000}), srv.mux)
	monGet := httptest.NewRequest(http.MethodGet, "/api/v1/rag/collections", nil)
	monGet = monGet.WithContext(ContextWithPeer(monGet.Context(), "monitor", 2000, RoleMonitor))
	rec = httptest.NewRecorder()
	middleware.ServeHTTP(rec, monGet)
	if rec.Code != http.StatusOK {
		t.Fatalf("monitor GET: %d %s", rec.Code, rec.Body)
	}
	monPost := httptest.NewRequest(http.MethodPost, "/api/v1/rag/collections", strings.NewReader(`{"name":"evil"}`))
	monPost = monPost.WithContext(ContextWithPeer(monPost.Context(), "monitor", 2000, RoleMonitor))
	rec = httptest.NewRecorder()
	middleware.ServeHTTP(rec, monPost)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("monitor POST: %d %s", rec.Code, rec.Body)
	}
	// Handler-level fail-closed check even without middleware.
	rec = httptest.NewRecorder()
	direct := httptest.NewRequest(http.MethodPost, "/api/v1/rag/collections", strings.NewReader(`{"name":"evil"}`))
	direct = direct.WithContext(ContextWithPeer(direct.Context(), "monitor", 2000, RoleMonitor))
	srv.ServeHTTP(rec, direct)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("direct monitor POST should be forbidden: %d", rec.Code)
	}

	// ACL: agent without grant is forbidden; with agent/workspace grant allowed.
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, ragRequest(http.MethodPost, "/api/v1/rag/collections/legal/search", `{"query":"Frist","agent_id":"ag_x"}`))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("ungranted agent search: %d %s", rec.Code, rec.Body)
	}
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, ragRequest(http.MethodPost, "/api/v1/rag/collections/legal/grants", `{"agent_id":"ag_x","permission":"read"}`))
	if rec.Code != http.StatusCreated {
		t.Fatalf("grant: %d %s", rec.Code, rec.Body)
	}
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, ragRequest(http.MethodPost, "/api/v1/rag/collections/legal/search", `{"query":"Frist","agent_id":"ag_x"}`))
	if rec.Code != http.StatusOK {
		t.Fatalf("granted agent search: %d %s", rec.Code, rec.Body)
	}
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, ragRequest(http.MethodPost, "/api/v1/rag/collections/legal/grants", `{"workspace":"proj","permission":"read"}`))
	if rec.Code != http.StatusCreated {
		t.Fatalf("workspace grant: %d %s", rec.Code, rec.Body)
	}
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, ragRequest(http.MethodPost, "/api/v1/rag/collections/legal/context", `{"query":"§ 616 BGB","workspace":"proj"}`))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "untrusted") {
		t.Fatalf("workspace context: %d %s", rec.Code, rec.Body)
	}

	// Destructive delete requires confirm.
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, ragRequest(http.MethodDelete, "/api/v1/rag/collections/legal", ""))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("delete without confirm: %d %s", rec.Code, rec.Body)
	}

	// Metrics, subject report, source changed, import-json, reindex.
	for _, path := range []string{"/api/v1/rag/metrics", "/api/v1/rag/subject-report?collection=legal"} {
		rec = httptest.NewRecorder()
		srv.ServeHTTP(rec, ragRequest(http.MethodGet, path, ""))
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: %d %s", path, rec.Code, rec.Body)
		}
		if path == "/api/v1/rag/subject-report?collection=legal" && strings.Contains(rec.Body.String(), "Anspruch nach") {
			t.Fatal("subject report leaked chunk text")
		}
	}
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, ragRequest(http.MethodPost, "/api/v1/rag/sources/changed", `{"path":"`+filepath.Join(docs, "a.md")+`"}`))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "marked_stale") {
		t.Fatalf("source changed: %d %s", rec.Code, rec.Body)
	}
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, ragRequest(http.MethodPost, "/api/v1/rag/retention/purge", `{"older_than_days":30,"dry_run":true}`))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "dry_run") {
		t.Fatalf("purge dry run: %d %s", rec.Code, rec.Body)
	}
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, ragRequest(http.MethodPost, "/api/v1/rag/collections/legal/reindex", `{"new_name":"legal_v2","activate":true}`))
	if rec.Code != http.StatusAccepted {
		t.Fatalf("reindex: %d %s", rec.Code, rec.Body)
	}
	var reindex struct {
		Job struct {
			ID string `json:"id"`
		} `json:"job"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &reindex)
	waitAPIJob(t, srv, reindex.Job.ID)

	// Legacy JSON import route.
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, ragRequest(http.MethodPost, "/api/v1/rag/collections", `{"name":"legacy"}`))
	if rec.Code != http.StatusCreated {
		t.Fatal(rec.Body.String())
	}
	rawLegacy := `{"format":"dockweave-rag-example-v1","chunks":[{"path":"/alt.md","start_line":1,"end_line":2,"text":"Legacy Inhalt Frist"}]}`
	rec = httptest.NewRecorder()
	req := ragRequest(http.MethodPost, "/api/v1/rag/collections/legacy/import-json", rawLegacy)
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "documents") {
		t.Fatalf("import-json: %d %s", rec.Code, rec.Body)
	}
	// Confirmed delete works.
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, ragRequest(http.MethodDelete, "/api/v1/rag/collections/legacy?confirm=true", ""))
	if rec.Code != http.StatusNoContent {
		t.Fatalf("confirmed delete: %d %s", rec.Code, rec.Body)
	}
}

func TestRAGAPIRateLimitAndValidation(t *testing.T) {
	srv, _, docs := newRAGTestServer(t, rag.Config{RateLimitPerMin: 1, MaxQueryChars: 20}, func(root, docs string) {
		_ = os.WriteFile(filepath.Join(docs, "a.md"), []byte("# A\n\nInhalt Frist.\n"), 0o644)
	})
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, ragRequest(http.MethodPost, "/api/v1/rag/collections", `{"name":"c"}`))
	if rec.Code != http.StatusCreated {
		t.Fatal(rec.Body.String())
	}
	body, _ := json.Marshal(map[string]any{"name": "d", "path": docs})
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, ragRequest(http.MethodPost, "/api/v1/rag/collections/c/sources", string(body)))
	if rec.Code != http.StatusCreated {
		t.Fatal(rec.Body.String())
	}
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, ragRequest(http.MethodPost, "/api/v1/rag/collections/c/index", `{}`))
	var job struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &job)
	waitAPIJob(t, srv, job.ID)
	// Oversized query -> 400 invalid.
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, ragRequest(http.MethodPost, "/api/v1/rag/collections/c/search", `{"query":"`+strings.Repeat("x", 30)+`"}`))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("oversized query: %d %s", rec.Code, rec.Body)
	}
	// First valid search consumes the single slot; second is 429.
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, ragRequest(http.MethodPost, "/api/v1/rag/collections/c/search", `{"query":"Frist"}`))
	if rec.Code != http.StatusOK {
		t.Fatalf("first search: %d %s", rec.Code, rec.Body)
	}
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, ragRequest(http.MethodPost, "/api/v1/rag/collections/c/search", `{"query":"Inhalt"}`))
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("rate limited search: %d %s", rec.Code, rec.Body)
	}
	// Invalid/malformed JSON body -> 400.
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, ragRequest(http.MethodPost, "/api/v1/rag/collections/c/context", `{bad`))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("malformed context: %d", rec.Code)
	}
}
