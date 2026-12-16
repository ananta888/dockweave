package rag

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ananta888/dockweave/internal/model"
)

func TestServiceIndexSearchContextAndGrants(t *testing.T) {
	root := t.TempDir()
	docs := filepath.Join(root, "docs")
	if err := os.MkdirAll(docs, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(docs, "urlaub.md"), []byte("# Sonderurlaub\n\nBei Pflege eines Kindes sind zehn Arbeitstage Sonderurlaub moeglich.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(docs, "miete.md"), []byte("# Mieterhoehung\n\nDie Zustimmung des Mieters muss innerhalb der Frist erfolgen.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(docs, ".env"), []byte("SECRET_TOKEN=must-not-be-indexed\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	svc, err := NewService(Config{Enabled: true, Root: filepath.Join(root, "rag"), Backend: "embedded", AllowUnencrypted: true})
	if err != nil {
		t.Fatal(err)
	}
	defer svc.Close()
	ctx := context.Background()
	if _, err := svc.CreateCollection(ctx, CreateCollectionRequest{Name: "docs"}, "tester"); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.AddSource(ctx, "docs", AddSourceRequest{Name: "docs", Path: docs}, "tester"); err != nil {
		t.Fatal(err)
	}
	job, err := svc.StartIndexJob(ctx, "docs", "tester")
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		j, err := svc.GetJob(ctx, job.ID)
		if err != nil {
			t.Fatal(err)
		}
		if j.Status == "succeeded" || j.Status == "failed" {
			if j.Status != "succeeded" {
				t.Fatalf("index job failed: %s", j.Error)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("index job timeout")
		}
		time.Sleep(20 * time.Millisecond)
	}
	res, mode, err := svc.Search(ctx, "docs", "Sonderurlaub Pflege Kind", 3, "auto", "")
	if err != nil {
		t.Fatal(err)
	}
	if mode != "lexical" || len(res) == 0 || !strings.HasSuffix(res[0].Path, "urlaub.md") {
		t.Fatalf("unexpected search: mode=%s results=%+v", mode, res)
	}
	ctxRes, err := svc.Context(ctx, "docs", "Mieterhoehung Frist", 2, 2000, "lexical", "")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(ctxRes.Text, "miete.md") || !strings.Contains(ctxRes.Text, "[1]") || !strings.Contains(ctxRes.Text, "untrusted") {
		t.Fatalf("unexpected context:\n%s", ctxRes.Text)
	}
	// Secret file must not be indexed.
	if chunks, err := svc.store.ListChunks(ctx, mustColl(t, svc, "docs").ID); err != nil {
		t.Fatal(err)
	} else {
		for _, c := range chunks {
			if strings.Contains(c.Text, "must-not-be-indexed") {
				t.Fatal("secret file was indexed")
			}
		}
	}
	if _, err := svc.AddGrant(ctx, "docs", AddGrantRequest{AgentID: "ag_test", Permission: "read"}, "tester"); err != nil {
		t.Fatal(err)
	}
	if ok, err := svc.CanAccess(ctx, "docs", "ag_test", "read"); err != nil || !ok {
		t.Fatalf("grant check: %v %v", ok, err)
	}
	if _, _, err := svc.Search(ctx, "docs", "Sonderurlaub", 2, "auto", "ag_other"); !errors.Is(err, ErrForbidden) {
		t.Fatalf("expected forbidden, got %v", err)
	}
	if err := svc.RevokeGrant(ctx, "docs", "ag_test", "tester"); err != nil {
		t.Fatal(err)
	}
	if ok, _ := svc.CanAccess(ctx, "docs", "ag_test", "read"); ok {
		t.Fatal("grant still active after revoke")
	}
	if err := svc.DeleteDocument(ctx, "docs", filepath.Join(docs, "miete.md"), "tester"); err != nil {
		t.Fatal(err)
	}
	if err := svc.DeleteCollection(ctx, "docs", "tester"); err != nil {
		t.Fatal(err)
	}
}

func mustColl(t *testing.T, svc *Service, name string) *model.RAGCollection {
	t.Helper()
	c, err := svc.GetCollection(context.Background(), name)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestDisabledService(t *testing.T) {
	svc, err := NewService(Config{})
	if err != nil {
		t.Fatal(err)
	}
	if svc.Enabled() {
		t.Fatal("disabled config enabled service")
	}
	if _, err := svc.ListCollections(context.Background()); !errors.Is(err, ErrDisabled) {
		t.Fatalf("want ErrDisabled, got %v", err)
	}
}
