package rag

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// EvalQuestion is one golden evaluation question.
type EvalQuestion struct {
	ID            string   `json:"id"`
	Query         string   `json:"query"`
	ExpectedPaths []string `json:"expected_paths,omitempty"`
	NoAnswer      bool     `json:"no_answer,omitempty"`
	Injection     bool     `json:"injection,omitempty"`
	TopK          int      `json:"top_k,omitempty"`
}

// EvalFixture is the machine-readable question file format.
type EvalFixture struct {
	Format    string         `json:"format"`
	Corpus    []string       `json:"corpus,omitempty"`
	Questions []EvalQuestion `json:"questions"`
}

// EvalThresholds are baseline quality thresholds.
type EvalThresholds struct {
	RecallAtK         float64 `json:"recall_at_k"`
	MRR               float64 `json:"mrr"`
	NDCG              float64 `json:"ndcg"`
	CitationPrecision float64 `json:"citation_precision"`
	NoAnswerAccuracy  float64 `json:"no_answer_accuracy"`
}

// EvalConfig controls a harness run.
type EvalConfig struct {
	CorpusDir      string
	Questions      []EvalQuestion
	TopK           int
	Mode           string
	PIIMode        string
	Thresholds     EvalThresholds
	InjectionTerms []string
	ContextChars   int
}

// EvalMetrics are aggregate retrieval/answer metrics.
type EvalMetrics struct {
	Questions         int     `json:"questions"`
	Answerable        int     `json:"answerable"`
	NoAnswer          int     `json:"no_answer"`
	RecallAtK         float64 `json:"recall_at_k"`
	MRR               float64 `json:"mrr"`
	NDCG              float64 `json:"ndcg"`
	CitationPrecision float64 `json:"citation_precision"`
	NoAnswerAccuracy  float64 `json:"no_answer_accuracy"`
	AbstentionRate    float64 `json:"abstention_rate"`
}

// EvalQuestionResult records per-question evidence.
type EvalQuestionResult struct {
	ID                      string   `json:"id"`
	Query                   string   `json:"query"`
	RetrievedPaths          []string `json:"retrieved_paths"`
	RelevantRanks           []int    `json:"relevant_ranks,omitempty"`
	Recall                  float64  `json:"recall"`
	ReciprocalRank          float64  `json:"reciprocal_rank"`
	NDCG                    float64  `json:"ndcg"`
	CitationPrecision       float64  `json:"citation_precision,omitempty"`
	NoAnswerCorrect         bool     `json:"no_answer_correct,omitempty"`
	InjectionFlagged        bool     `json:"injection_flagged,omitempty"`
	ContextContainsEnvelope bool     `json:"context_contains_envelope,omitempty"`
}

// EvalReport is the machine-readable evaluation output.
type EvalReport struct {
	Format      string               `json:"format"`
	GeneratedAt time.Time            `json:"generated_at"`
	Mode        string               `json:"mode"`
	TopK        int                  `json:"top_k"`
	CorpusDocs  int                  `json:"corpus_docs"`
	Chunks      int                  `json:"chunks"`
	Metrics     EvalMetrics          `json:"metrics"`
	Thresholds  EvalThresholds       `json:"thresholds"`
	Passed      bool                 `json:"passed"`
	Failures    []string             `json:"failures,omitempty"`
	Results     []EvalQuestionResult `json:"results"`
}

// LoadEvalFixture loads and validates a golden fixture JSON file.
func LoadEvalFixture(path string) (*EvalFixture, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var f EvalFixture
	if err := json.Unmarshal(b, &f); err != nil {
		return nil, fmt.Errorf("parse eval fixture: %w", err)
	}
	if f.Format != "" && f.Format != "dockweave-rag-eval-v1" {
		return nil, fmt.Errorf("unsupported eval fixture format %q", f.Format)
	}
	if len(f.Questions) == 0 {
		return nil, errors.New("eval fixture has no questions")
	}
	return &f, nil
}

// RunEval indexes a fixed corpus into a temporary embedded RAG service and
// computes Recall@k, MRR, nDCG, citation precision and no-answer accuracy.
func RunEval(ctx context.Context, cfg EvalConfig) (*EvalReport, error) {
	if strings.TrimSpace(cfg.CorpusDir) == "" {
		return nil, errors.New("eval corpus dir is required")
	}
	absCorpus, err := filepath.Abs(cfg.CorpusDir)
	if err != nil {
		return nil, err
	}
	cfg.CorpusDir = absCorpus
	if len(cfg.Questions) == 0 {
		return nil, errors.New("eval questions are required")
	}
	topK := cfg.TopK
	if topK <= 0 {
		topK = 3
	}
	mode := cfg.Mode
	if mode == "" {
		mode = "lexical"
	}
	root, err := os.MkdirTemp("", "dockweave-rag-eval-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(root)
	svc, err := NewService(Config{
		Enabled: true, Root: filepath.Join(root, "rag"), Backend: "embedded",
		AllowUnencrypted: true, PIIMode: cfg.PIIMode, RateLimitPerMin: 0,
		MaxQueryChars: 4000, MaxContextChars: 100000, MaxConcurrentJobs: 1,
		ChunkChars: 1200, Overlap: 200, MaxTokens: 2048,
	})
	if err != nil {
		return nil, err
	}
	defer svc.Close()
	if _, err := svc.CreateCollection(ctx, CreateCollectionRequest{Name: "eval"}, "eval"); err != nil {
		return nil, err
	}
	if _, err := svc.AddSource(ctx, "eval", AddSourceRequest{Name: "corpus", Path: cfg.CorpusDir, Trust: "internal"}, "eval"); err != nil {
		return nil, err
	}
	job, err := svc.StartIndexJob(ctx, "eval", "eval")
	if err != nil {
		return nil, err
	}
	deadline := time.Now().Add(30 * time.Second)
	for {
		j, err := svc.GetJob(ctx, job.ID)
		if err != nil {
			return nil, err
		}
		if j.Status == "succeeded" || j.Status == "failed" {
			if j.Status != "succeeded" {
				return nil, fmt.Errorf("eval index failed: %s", j.Error)
			}
			break
		}
		if time.Now().After(deadline) {
			return nil, errors.New("eval index timeout")
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(10 * time.Millisecond):
		}
	}
	docs, _ := svc.ListDocuments(ctx, "eval")
	chunks, _ := svc.store.CountChunks(ctx, mustGetCollectionID(ctx, svc, "eval"))
	rep := &EvalReport{
		Format: "dockweave-rag-eval-report-v1", GeneratedAt: time.Now().UTC(), Mode: mode, TopK: topK,
		CorpusDocs: len(docs), Chunks: chunks, Thresholds: cfg.Thresholds,
	}
	var sumRecall, sumRR, sumNDCG, sumPrecision, sumNoAnswer float64
	answerable, noAnswer, abstained := 0, 0, 0
	precisionCount := 0
	for _, q := range cfg.Questions {
		k := topK
		if q.TopK > 0 {
			k = q.TopK
		}
		res, usedMode, err := svc.SearchWithOptions(ctx, "eval", SearchRequest{Query: q.Query, Top: k, Mode: mode})
		if err != nil {
			rep.Failures = append(rep.Failures, fmt.Sprintf("%s: %v", q.ID, err))
			continue
		}
		qr := EvalQuestionResult{ID: q.ID, Query: q.Query}
		for _, r := range res {
			qr.RetrievedPaths = append(qr.RetrievedPaths, filepath.Base(r.Path))
		}
		ctxRes, cerr := svc.ContextWithOptions(ctx, "eval", SearchRequest{Query: q.Query, Top: k, Mode: mode}, cfg.ContextChars)
		if cerr == nil {
			qr.ContextContainsEnvelope = strings.Contains(ctxRes.Text, "untrusted data") && (len(res) == 0 || strings.Contains(ctxRes.Text, "[1]"))
		}
		if q.NoAnswer || len(q.ExpectedPaths) == 0 {
			noAnswer++
			ok := len(res) == 0
			if ok {
				abstained++
				sumNoAnswer++
			}
			qr.NoAnswerCorrect = ok
			if q.Injection {
				// Injection documents are evidence only: context must retain the
				// untrusted envelope and never promote instructions to actions.
				if !qr.ContextContainsEnvelope {
					rep.Failures = append(rep.Failures, fmt.Sprintf("%s: context missing untrusted-data envelope", q.ID))
				}
				qr.InjectionFlagged = true
			}
		} else {
			answerable++
			relSet := map[string]bool{}
			for _, p := range q.ExpectedPaths {
				relSet[filepath.Base(p)] = true
			}
			relRanks := []int{}
			foundPaths := map[string]bool{}
			for i, r := range res {
				base := filepath.Base(r.Path)
				if relSet[base] {
					relRanks = append(relRanks, i+1)
					foundPaths[base] = true
				}
			}
			recall := float64(len(relSet))
			if recall > 0 {
				recall = float64(len(foundPaths)) / recall
			}
			qr.RelevantRanks = relRanks
			qr.Recall = recall
			if len(relRanks) > 0 {
				qr.ReciprocalRank = 1 / float64(relRanks[0])
			}
			// nDCG@k with binary relevance (one relevant doc per expected path,
			// duplicate chunks capped at one gain per path).
			dcg := 0.0
			seenRel := map[string]bool{}
			for i, r := range res {
				base := filepath.Base(r.Path)
				if relSet[base] && !seenRel[base] {
					seenRel[base] = true
					dcg += 1 / math.Log2(float64(i+2))
				}
			}
			idcg := 0.0
			n := len(relSet)
			if n > k {
				n = k
			}
			for i := 0; i < n; i++ {
				idcg += 1 / math.Log2(float64(i+2))
			}
			if idcg > 0 {
				qr.NDCG = dcg / idcg
			}
			if len(res) > 0 {
				qr.CitationPrecision = float64(len(relRanks)) / float64(len(res))
				sumPrecision += qr.CitationPrecision
				precisionCount++
			}
			sumRecall += qr.Recall
			sumRR += qr.ReciprocalRank
			sumNDCG += qr.NDCG
			_ = usedMode
		}
		rep.Results = append(rep.Results, qr)
	}
	m := EvalMetrics{Questions: len(cfg.Questions), Answerable: answerable, NoAnswer: noAnswer,
		AbstentionRate: safeRatio(float64(abstained), float64(noAnswer))}
	if answerable > 0 {
		m.RecallAtK = sumRecall / float64(answerable)
		m.MRR = sumRR / float64(answerable)
		m.NDCG = sumNDCG / float64(answerable)
	}
	if precisionCount > 0 {
		m.CitationPrecision = sumPrecision / float64(precisionCount)
	}
	if noAnswer > 0 {
		m.NoAnswerAccuracy = sumNoAnswer / float64(noAnswer)
	}
	rep.Metrics = m
	check := func(name string, got, want float64) {
		if want > 0 && got < want {
			rep.Failures = append(rep.Failures, fmt.Sprintf("%s %.3f below threshold %.3f", name, got, want))
		}
	}
	check("recall_at_k", m.RecallAtK, cfg.Thresholds.RecallAtK)
	check("mrr", m.MRR, cfg.Thresholds.MRR)
	check("ndcg", m.NDCG, cfg.Thresholds.NDCG)
	check("citation_precision", m.CitationPrecision, cfg.Thresholds.CitationPrecision)
	check("no_answer_accuracy", m.NoAnswerAccuracy, cfg.Thresholds.NoAnswerAccuracy)
	rep.Passed = len(rep.Failures) == 0
	return rep, nil
}

func mustGetCollectionID(ctx context.Context, svc *Service, name string) string {
	c, err := svc.GetCollection(ctx, name)
	if err != nil {
		return ""
	}
	return c.ID
}

func safeRatio(a, b float64) float64 {
	if b == 0 {
		return 0
	}
	return a / b
}
