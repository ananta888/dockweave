package configio

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ananta888/dockweave/internal/model"
	"github.com/ananta888/dockweave/internal/rag"
)

func TestRAGConfigBundleRoundTripIdempotentAndSecretFree(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	docs := filepath.Join(root, "docs")
	if err := os.MkdirAll(docs, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(docs, "a.md"), []byte("# Vertrag\n\nFrist und Kündigung.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	src := newEnv(t)
	src.svc.DaemonConfig = map[string]string{
		"RAG_ENABLED": "true", "RAG_ROOT": "/var/lib/dockweave/rag",
	}
	ragSvc, err := rag.NewService(rag.Config{
		Enabled: true, Root: filepath.Join(root, "rag1"), Backend: "embedded",
		AllowUnencrypted: true, AllowedRoots: []string{root}, RateLimitPerMin: 0,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ragSvc.Close() })
	src.svc.RAG = ragSvc
	uid, gid := os.Getuid(), os.Getgid()
	if _, err := src.svc.Agents.Create(ctx, &model.Agent{Name: "agent-a", Type: "custom", Image: "x", UID: uid, GID: gid}, "test"); err != nil {
		t.Fatal(err)
	}
	if _, err := ragSvc.CreateCollection(ctx, rag.CreateCollectionRequest{Name: "legal", Backend: "embedded", Description: "Legal docs"}, "test"); err != nil {
		t.Fatal(err)
	}
	if _, err := ragSvc.AddSource(ctx, "legal", rag.AddSourceRequest{Name: "docs", Path: docs, Scope: "docs", Trust: "internal", Tags: "legal", Include: "*.md"}, "test"); err != nil {
		t.Fatal(err)
	}
	if _, err := ragSvc.AddGrant(ctx, "legal", rag.AddGrantRequest{AgentID: "agent-a", Permission: "read"}, "test"); err != nil {
		t.Fatal(err)
	}
	if _, err := ragSvc.AddGrant(ctx, "legal", rag.AddGrantRequest{Workspace: "proj", Permission: "read"}, "test"); err != nil {
		t.Fatal(err)
	}
	// Add a source we expect to fail validation on import target? No: keep valid.

	b, err := src.svc.Export(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if b.RAG == nil || len(b.RAG.Collections) != 1 || len(b.RAG.Collections[0].Sources) != 1 || len(b.RAG.Collections[0].Grants) != 2 {
		t.Fatalf("rag bundle incomplete: %+v", b.RAG)
	}
	data, _ := json.Marshal(b)
	for _, secret := range []string{"API_KEY", "password", "secret_key", "token"} {
		if strings.Contains(string(data), secret) {
			t.Fatalf("bundle contains secret marker %q", secret)
		}
	}

	// Import into fresh deployment with RAG enabled.
	dst := newEnv(t)
	ragDst, err := rag.NewService(rag.Config{
		Enabled: true, Root: filepath.Join(root, "rag2"), Backend: "embedded",
		AllowUnencrypted: true, AllowedRoots: []string{root}, RateLimitPerMin: 0,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ragDst.Close() })
	dst.svc.RAG = ragDst
	var b2 Bundle
	if err := json.Unmarshal(data, &b2); err != nil {
		t.Fatal(err)
	}
	res, err := dst.svc.Import(ctx, &b2)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Errors) != 0 {
		t.Fatalf("rag import errors: %v", res.Errors)
	}
	srcs, err := ragDst.ListSources(ctx, "legal")
	if err != nil || len(srcs) != 1 || srcs[0].Trust != "internal" || srcs[0].Tags != "legal" {
		t.Fatalf("imported sources: %v %+v", err, srcs)
	}
	grants, err := ragDst.ListGrants(ctx, "legal")
	if err != nil || len(grants) < 2 {
		t.Fatalf("imported grants: %v %+v", err, grants)
	}
	// Second import is idempotent: no duplicates, entries skipped.
	res2, err := dst.svc.Import(ctx, &b2)
	if err != nil {
		t.Fatal(err)
	}
	if len(res2.Errors) != 0 {
		t.Fatalf("idempotent import errors: %v", res2.Errors)
	}
	for _, c := range res2.Created {
		if strings.HasPrefix(c, "rag ") {
			t.Fatalf("duplicate rag entity created on second import: %s", c)
		}
	}
	grants2, _ := ragDst.ListGrants(ctx, "legal")
	if len(grants2) != len(grants) {
		t.Fatalf("grants duplicated: %d -> %d", len(grants), len(grants2))
	}
}

func TestConfigImportRAGDisabledAndInvalidRefs(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	// Disabled RAG on target reports error, keeps other import working.
	dst := newEnv(t)
	b := &Bundle{
		Format: Format,
		RAG: &RAGBundle{Collections: []RAGCollectionSpec{{
			Name: "legal", Backend: "embedded", ChunkChars: 1200, Overlap: 200,
		}}},
	}
	res, err := dst.svc.Import(ctx, b)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Errors) == 0 || !strings.Contains(res.Errors[0], "rag") {
		t.Fatalf("expected rag disabled error: %+v", res.Errors)
	}
	// Invalid source path and unknown agent produce per-entity errors.
	ragSvc, err := rag.NewService(rag.Config{Enabled: true, Root: filepath.Join(root, "rag"), Backend: "embedded", AllowUnencrypted: true, AllowedRoots: []string{root}, RateLimitPerMin: 0})
	if err != nil {
		t.Fatal(err)
	}
	defer ragSvc.Close()
	dst.svc.RAG = ragSvc
	b2 := &Bundle{
		Format: Format,
		RAG: &RAGBundle{Collections: []RAGCollectionSpec{{
			Name: "legal", Backend: "embedded", ChunkChars: 1200, Overlap: 200,
			Sources: []RAGSourceSpec{{Name: "missing", Path: filepath.Join(root, "does-not-exist"), Enabled: true}},
			Grants:  []RAGGAGrantSpec{{Agent: "ghost", Permission: "read"}},
		}}},
	}
	res, err = dst.svc.Import(ctx, b2)
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(res.Errors, "; ")
	if !strings.Contains(joined, "rag source legal/missing") || !strings.Contains(joined, "unknown agent") {
		t.Fatalf("invalid rag refs not reported: %v", res.Errors)
	}
}
