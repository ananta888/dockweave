package rag

import (
	"strings"
	"testing"

	"github.com/ananta888/dockweave/internal/model"
)

func benchText() string {
	var b strings.Builder
	for i := 0; i < 200; i++ {
		b.WriteString("# Abschnitt\n\nDie Versicherungsvertrag Kündigung Frist nach § 616 BGB und Az. 5 Sa 108/23 ist dokumentiert. writeOpenCode foo_bar.\n")
	}
	return b.String()
}

func BenchmarkChunkDocument(b *testing.B) {
	text := benchText()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		chunks := ChunkDocumentWithOptions("col", "src", "doc", "/bench.md", text, chunkOptions{MaxChars: 1200, Overlap: 200, MaxTokens: 2048, Kind: "markdown"})
		if len(chunks) == 0 {
			b.Fatal("no chunks")
		}
	}
}

func BenchmarkAnalyzerTokens(b *testing.B) {
	text := benchText()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = DefaultAnalyzer.Tokens(text)
	}
}

func benchChunks(n int) []*model.RAGChunk {
	out := make([]*model.RAGChunk, n)
	for i := 0; i < n; i++ {
		out[i] = &model.RAGChunk{
			ID: "chk", Path: "/doc.md", Text: "Die Versicherung Kündigung Frist § 616 BGB writeOpenCode foo_bar " + strings.Repeat("vertrag ", 20+i%10),
		}
	}
	return out
}

func BenchmarkBM25Search1000Chunks(b *testing.B) {
	chunks := benchChunks(1000)
	q := DefaultAnalyzer.Tokens("Versicherung Kündigung Frist § 616 BGB")
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		scores := bm25ScoresWithAnalyzer(chunks, q, DefaultAnalyzer)
		if len(scores) != len(chunks) {
			b.Fatal("bad scores")
		}
	}
}

func BenchmarkCosine256(b *testing.B) {
	a := make([]float64, 256)
	c := make([]float64, 256)
	for i := range a {
		a[i], c[i] = float64(i+1), float64(i%7+1)
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = cosine(a, c)
	}
}
