// dockweave-rag-eval runs the offline RAG evaluation harness against a golden
// corpus/question fixture and emits a machine-readable JSON report. It never
// performs network calls unless embeddings/Qdrant are explicitly configured
// elsewhere; the default run is fully local/embedded.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/ananta888/dockweave/internal/rag"
)

func main() {
	fixture := flag.String("fixture", "internal/rag/testdata/eval/questions.json", "golden questions JSON")
	corpus := flag.String("corpus", "", "corpus directory override (default: fixture-dir/corpus)")
	topK := flag.Int("top", 3, "top-k results")
	mode := flag.String("mode", "lexical", "search mode (lexical|auto|hybrid|vector)")
	piiMode := flag.String("pii-mode", "off", "PII/secret mode (off|redact|block)")
	minRecall := flag.Float64("min-recall", 0.9, "minimum Recall@k")
	minMRR := flag.Float64("min-mrr", 0.8, "minimum MRR")
	minNDCG := flag.Float64("min-ndcg", 0.8, "minimum nDCG@k")
	minPrec := flag.Float64("min-citation-precision", 0.4, "minimum citation precision")
	minNoAnswer := flag.Float64("min-no-answer", 1.0, "minimum no-answer accuracy")
	outPath := flag.String("out", "", "write report JSON to this file (in addition to stdout)")
	timeout := flag.Duration("timeout", 30*time.Second, "overall timeout")
	flag.Parse()

	fx, err := rag.LoadEvalFixture(*fixture)
	if err != nil {
		fail(err)
	}
	corpusDir := *corpus
	if corpusDir == "" {
		corpusDir = filepath.Join(filepath.Dir(*fixture), "corpus")
	}
	ctx, cancel := context.WithTimeout(context.Background(), *timeout)
	defer cancel()
	rep, err := rag.RunEval(ctx, rag.EvalConfig{
		CorpusDir: corpusDir, Questions: fx.Questions, TopK: *topK, Mode: *mode, PIIMode: *piiMode,
		Thresholds: rag.EvalThresholds{
			RecallAtK: *minRecall, MRR: *minMRR, NDCG: *minNDCG,
			CitationPrecision: *minPrec, NoAnswerAccuracy: *minNoAnswer,
		},
	})
	if err != nil {
		fail(err)
	}
	b, _ := json.MarshalIndent(rep, "", "  ")
	fmt.Println(string(b))
	if *outPath != "" {
		if err := os.WriteFile(*outPath, append(b, '\n'), 0o644); err != nil {
			fail(err)
		}
	}
	if !rep.Passed {
		os.Exit(1)
	}
}

func fail(err error) {
	fmt.Fprintf(os.Stderr, "dockweave-rag-eval: %v\n", err)
	os.Exit(1)
}
