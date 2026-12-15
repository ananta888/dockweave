package skillcatalog

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestRAGExampleScript exercises the bundled example RAG workflow: index local
// text files, retrieve via BM25, print citation-ready context, and support an
// explicitly configured embeddings endpoint for hybrid search.
func TestRAGExampleScript(t *testing.T) {
	py, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 not available")
	}
	script, err := filepath.Abs(filepath.Join("bundled", "rag-example", "scripts", "rag.py"))
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	docs := filepath.Join(dir, "docs")
	if err := os.MkdirAll(filepath.Join(docs, ".hidden"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(docs, "urlaub.md"), []byte("# Sonderurlaub\n\nBei Pflege eines Kindes sind zehn Arbeitstage Sonderurlaub moeglich.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(docs, "miete.md"), []byte("# Mieterhoehung\n\nDie Zustimmung des Mieters muss innerhalb der Frist erfolgen.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(docs, ".env"), []byte("SECRET_TOKEN=darf-nicht-indiziert-werden\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(docs, ".hidden", "secret.md"), []byte("geheimer inhalt\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	index := filepath.Join(dir, "index.json")
	run := func(args ...string) string {
		t.Helper()
		cmd := exec.Command(py, append([]string{script}, args...)...)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("rag.py %v: %v\n%s", args, err, out)
		}
		return string(out)
	}
	run("index", "--root", docs, "--store", index, "--chunk-chars", "160", "--overlap", "20")
	raw, err := os.ReadFile(index)
	if err != nil {
		t.Fatal(err)
	}
	var idx struct {
		FileCount  int `json:"file_count"`
		ChunkCount int `json:"chunk_count"`
	}
	if err := json.Unmarshal(raw, &idx); err != nil {
		t.Fatal(err)
	}
	if idx.FileCount != 2 || idx.ChunkCount == 0 {
		t.Fatalf("unexpected index counts: %+v", idx)
	}
	if strings.Contains(string(raw), "darf-nicht-indiziert-werden") || strings.Contains(string(raw), "geheimer inhalt") {
		t.Fatal("skipped files were indexed")
	}

	out := run("context", "--store", index, "--query", "Sonderurlaub Pflege Kind", "--top", "2")
	if !strings.Contains(out, "Sonderurlaub") || !strings.Contains(out, "urlaub.md") || !strings.Contains(out, "[1]") {
		t.Fatalf("context missing expected source/content:\n%s", out)
	}
	search := run("search", "--store", index, "--query", "Mieterhoehung Frist", "--json")
	var sr struct {
		Mode    string `json:"mode"`
		Results []struct {
			Path string `json:"path"`
		} `json:"results"`
	}
	if err := json.Unmarshal([]byte(search), &sr); err != nil {
		t.Fatalf("search JSON: %v\n%s", err, search)
	}
	if sr.Mode != "lexical" || len(sr.Results) == 0 || !strings.HasSuffix(sr.Results[0].Path, "miete.md") {
		t.Fatalf("unexpected search result: %+v", sr)
	}
	stats := run("stats", "--store", index)
	if !strings.Contains(stats, `"file_count": 2`) {
		t.Fatalf("stats unexpected:\n%s", stats)
	}

	// Optional embeddings endpoint (fake OpenAI-compatible server in this test):
	// simple topic vectors let us verify hybrid retrieval without any external
	// service. The script only calls the endpoint when explicitly configured.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/embeddings") {
			http.NotFound(w, r)
			return
		}
		var req struct {
			Input json.RawMessage `json:"input"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "bad json", http.StatusBadRequest)
			return
		}
		var inputs []string
		if err := json.Unmarshal(req.Input, &inputs); err != nil {
			var one string
			if err := json.Unmarshal(req.Input, &one); err != nil {
				http.Error(w, "bad input", http.StatusBadRequest)
				return
			}
			inputs = []string{one}
		}
		data := make([]map[string]any, len(inputs))
		for i, in := range inputs {
			l := strings.ToLower(in)
			vec := []float64{0, 0, 0}
			if strings.Contains(l, "urlaub") || strings.Contains(l, "pflege") || strings.Contains(l, "sonderurlaub") {
				vec[0] = 1
			}
			if strings.Contains(l, "miete") || strings.Contains(l, "frist") || strings.Contains(l, "mieterhoehung") {
				vec[1] = 1
			}
			if strings.Contains(l, "rag") {
				vec[2] = 1
			}
			data[i] = map[string]any{"index": i, "embedding": vec}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"data": data})
	}))
	defer srv.Close()
	embIndex := filepath.Join(dir, "index-emb.json")
	run("index", "--root", docs, "--store", embIndex, "--chunk-chars", "160", "--overlap", "20",
		"--embeddings-url", srv.URL, "--embeddings-model", "demo")
	embStats := run("stats", "--store", embIndex)
	if !strings.Contains(embStats, `"model": "demo"`) || !strings.Contains(embStats, `"dim": 3`) {
		t.Fatalf("embedding metadata missing:\n%s", embStats)
	}
	out = run("context", "--store", embIndex, "--query", "Sonderurlaub Pflege", "--mode", "hybrid",
		"--embeddings-url", srv.URL)
	if !strings.Contains(out, "retrieval: hybrid") || !strings.Contains(out, "urlaub.md") {
		t.Fatalf("hybrid context failed:\n%s", out)
	}
}
