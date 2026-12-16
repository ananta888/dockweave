package rag

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestEvalHarnessBaseline(t *testing.T) {
	base := filepath.Join("testdata", "eval")
	fx, err := LoadEvalFixture(filepath.Join(base, "questions.json"))
	if err != nil {
		t.Fatal(err)
	}
	rep, err := RunEval(context.Background(), EvalConfig{
		CorpusDir: filepath.Join(base, "corpus"),
		Questions: fx.Questions,
		TopK:      3,
		Mode:      "lexical",
		Thresholds: EvalThresholds{
			RecallAtK: 0.9, MRR: 0.8, NDCG: 0.8, CitationPrecision: 0.4, NoAnswerAccuracy: 1.0,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !rep.Passed {
		t.Fatalf("eval did not pass baseline: %+v failures=%v", rep.Metrics, rep.Failures)
	}
	if rep.Metrics.Answerable != 6 || rep.Metrics.NoAnswer != 1 {
		t.Fatalf("unexpected question counts: %+v", rep.Metrics)
	}
	if rep.Metrics.RecallAtK < 0.9 || rep.Metrics.MRR < 0.8 || rep.Metrics.NDCG < 0.8 {
		t.Fatalf("quality below baseline: %+v", rep.Metrics)
	}
	// Every returned context must contain the untrusted-data envelope.
	for _, qr := range rep.Results {
		if !qr.ContextContainsEnvelope {
			t.Errorf("%s: context missing untrusted envelope", qr.ID)
		}
	}
	// A stricter threshold must fail in the machine-readable report.
	bad, err := RunEval(context.Background(), EvalConfig{
		CorpusDir: filepath.Join(base, "corpus"), Questions: fx.Questions,
		TopK: 1, Mode: "lexical", Thresholds: EvalThresholds{RecallAtK: 2.0},
	})
	if err != nil {
		t.Fatal(err)
	}
	if bad.Passed || len(bad.Failures) == 0 {
		t.Fatal("impossible threshold did not fail")
	}
}

func TestEvalRedactionExcludesSecrets(t *testing.T) {
	dir := t.TempDir()
	corpus := filepath.Join(dir, "corpus")
	if err := os.MkdirAll(corpus, 0o755); err != nil {
		t.Fatal(err)
	}
	email := "max." + "mustermann@example.org"
	password := "Passwort: " + "super" + "geheim123"
	token := "sk-" + "abcdefghijklmnopqrstuvwxyz"
	if err := os.WriteFile(filepath.Join(corpus, "secret.md"), []byte("Kontakt "+email+" "+password+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(corpus, ".env"), []byte("API_KEY="+token+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	rep, err := RunEval(context.Background(), EvalConfig{
		CorpusDir: corpus, PIIMode: PIIModeRedact, Mode: "lexical",
		Questions: []EvalQuestion{{ID: "q", Query: "Kontakt Passwort", ExpectedPaths: []string{"secret.md"}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if rep.Metrics.RecallAtK <= 0 {
		t.Fatalf("redacted document should still be searchable: %+v", rep.Metrics)
	}
	// Verify the indexed chunks do not contain secrets. Re-run with a fresh
	// service via direct scan to inspect chunk contents.
	svc, err := NewService(Config{Enabled: true, Root: filepath.Join(dir, "rag"), Backend: "embedded", AllowUnencrypted: true, PIIMode: PIIModeRedact, RateLimitPerMin: 0})
	if err != nil {
		t.Fatal(err)
	}
	defer svc.Close()
	ctx := context.Background()
	if _, err := svc.CreateCollection(ctx, CreateCollectionRequest{Name: "c"}, "t"); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.AddSource(ctx, "c", AddSourceRequest{Name: "c", Path: corpus}, "t"); err != nil {
		t.Fatal(err)
	}
	job, err := svc.StartIndexJob(ctx, "c", "t")
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		j, _ := svc.GetJob(ctx, job.ID)
		if j != nil && (j.Status == "succeeded" || j.Status == "failed") {
			if j.Status != "succeeded" {
				t.Fatalf("index failed: %s", j.Error)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("timeout")
		}
		time.Sleep(10 * time.Millisecond)
	}
	chunks, err := svc.store.ListChunks(ctx, mustGetCollectionID(ctx, svc, "c"))
	if err != nil {
		t.Fatal(err)
	}
	for _, ch := range chunks {
		if containsAny(ch.Text, email, password, token) {
			t.Fatalf("secret leaked into chunk: %s", ch.Text)
		}
		if !containsAny(ch.Text, "[REDACTED") {
			t.Fatalf("expected redaction marker in: %s", ch.Text)
		}
	}
}

func containsAny(s string, subs ...string) bool {
	for _, sub := range subs {
		if len(sub) > 0 && len(s) >= len(sub) {
			for i := 0; i+len(sub) <= len(s); i++ {
				if s[i:i+len(sub)] == sub {
					return true
				}
			}
		}
	}
	return false
}
