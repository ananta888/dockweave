package rag

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
	"unicode"

	"github.com/ananta888/dockweave/internal/model"
)

// AnalyzerVersion is stored with collections/chunks by callers; bump it when
// tokenization/normalization semantics change.
const AnalyzerVersion = "2"

var (
	paragraphRe = regexp.MustCompile(`§\s*\d+[a-z]?(?:\s+[a-zäöü]{1,12})?`)
	caseNoRe    = regexp.MustCompile(`\b\d{1,3}\s+[a-z]{1,4}\s+\d+/\d+\b`)
	codeIdentRe = regexp.MustCompile(`\b[A-Za-z][A-Za-z0-9]*(?:_[A-Za-z0-9]+)+\b|\b[a-z]+[A-Z][A-Za-z0-9]*\b`)
)

// Analyzer normalizes German/Unicode text consistently for indexing and
// querying. Compound/prefix matching is handled by BM25; analyzer tokens keep
// legal references and code identifiers distinct.
type Analyzer struct {
	Stopwords map[string]bool
}

// NewAnalyzer builds an analyzer with optional additional stopwords.
func NewAnalyzer(extra []string) *Analyzer {
	stops := make(map[string]bool, len(stopwords)+len(extra))
	for k, v := range stopwords {
		if v {
			stops[k] = true
		}
	}
	for _, w := range extra {
		w = normalizeWord(w)
		if w != "" {
			stops[w] = true
		}
	}
	return &Analyzer{Stopwords: stops}
}

// DefaultAnalyzer is used by package-level helpers and tests.
var DefaultAnalyzer = NewAnalyzer(nil)

// Tokenize splits text into normalized lowercase Unicode word tokens (and
// distinct legal/code composite tokens).
func Tokenize(s string) []string { return DefaultAnalyzer.Tokens(s) }

func normalizeWord(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		switch r {
		case 'ß':
			b.WriteString("ss")
		case 'ä':
			b.WriteString("ae")
		case 'ö':
			b.WriteString("oe")
		case 'ü':
			b.WriteString("ue")
		default:
			if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '/' {
				b.WriteRune(r)
			}
		}
	}
	return b.String()
}

func foldRune(r rune) string {
	r = unicode.ToLower(r)
	switch r {
	case 'ß':
		return "ss"
	case 'ä':
		return "ae"
	case 'ö':
		return "oe"
	case 'ü':
		return "ue"
	}
	if unicode.IsLetter(r) || unicode.IsDigit(r) {
		return string(r)
	}
	return ""
}

// Tokens returns analyzer tokens. It emits regular (folded) word tokens plus
// composite references for paragraphs/case numbers/code identifiers so they
// remain distinguishable.
func (a *Analyzer) Tokens(s string) []string {
	if a == nil {
		a = DefaultAnalyzer
	}
	lower := strings.ToLower(s)
	var out []string
	seen := map[string]bool{}
	add := func(tok string) {
		if tok == "" || seen[tok] {
			return
		}
		if len([]rune(tok)) < 2 || a.Stopwords[tok] {
			return
		}
		seen[tok] = true
		out = append(out, tok)
	}
	// Composite tokens first (also sliced into regular tokens below).
	for _, m := range paragraphRe.FindAllString(lower, -1) {
		f := normalizeWord(strings.ReplaceAll(m, " ", ""))
		add(f)
	}
	for _, m := range caseNoRe.FindAllString(lower, -1) {
		f := normalizeWord(strings.ReplaceAll(m, " ", ""))
		add(f)
	}
	for _, m := range codeIdentRe.FindAllString(s, -1) {
		add(strings.ToLower(m))
	}
	var b strings.Builder
	flush := func() {
		if b.Len() == 0 {
			return
		}
		tok := b.String()
		b.Reset()
		add(tok)
	}
	for _, r := range s {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			if r == 'ß' || r == 'ä' || r == 'ö' || r == 'ü' || r == 'Ä' || r == 'Ö' || r == 'Ü' {
				b.WriteString(foldRune(r))
				continue
			}
			b.WriteString(foldRune(r))
		} else {
			flush()
		}
	}
	flush()
	return out
}

var stopwords = map[string]bool{
	"der": true, "die": true, "das": true, "den": true, "dem": true, "des": true,
	"ein": true, "eine": true, "einer": true, "eines": true, "und": true, "oder": true,
	"in": true, "im": true, "ist": true, "sind": true, "mit": true, "von": true,
	"zu": true, "zur": true, "zum": true, "fuer": true, "für": true, "auf": true, "als": true,
	"nicht": true, "auch": true, "sich": true, "dass": true, "the": true, "and": true,
	"for": true, "with": true, "from": true, "this": true, "that": true, "are": true,
	"of": true, "to": true, "on": true, "or": true, "by": true, "it": true, "at": true,
}

type chunkOptions struct {
	MaxChars  int
	Overlap   int
	MaxTokens int
	Kind      string
	Trust     string
}

// ChunkDocument creates overlapping line-based chunks with stable IDs and
// line spans (kept for package compatibility).
func ChunkDocument(collectionID, sourceID, documentID, path, text string, maxChars, overlap int, kind string) []*model.RAGChunk {
	return chunkDocument(collectionID, sourceID, documentID, path, text, chunkOptions{MaxChars: maxChars, Overlap: overlap, Kind: kind})
}

// ChunkDocumentWithOptions creates deterministic, token/char bounded chunks.
// Markdown headings, fenced code blocks, form-feed pages and line spans are
// preserved in chunk metadata where possible.
func ChunkDocumentWithOptions(collectionID, sourceID, documentID, path, text string, opts chunkOptions) []*model.RAGChunk {
	return chunkDocument(collectionID, sourceID, documentID, path, text, opts)
}

func approxTokens(s string) int {
	// Conservative word/punctuation proxy; avoids tokenizer allocation and
	// leaves headroom for model tokenizers.
	n := len(strings.Fields(s))
	if n == 0 && strings.TrimSpace(s) != "" {
		return 1
	}
	return n + n/8
}

func splitRunes(s string, max int) []string {
	r := []rune(s)
	if max <= 0 || len(r) <= max {
		return []string{s}
	}
	var out []string
	for len(r) > max {
		out = append(out, string(r[:max]))
		r = r[max:]
	}
	if len(r) > 0 {
		out = append(out, string(r))
	}
	return out
}

func chunkDocument(collectionID, sourceID, documentID, path, text string, opts chunkOptions) []*model.RAGChunk {
	maxChars := opts.MaxChars
	if maxChars < 100 {
		maxChars = 1200
	}
	overlap := opts.Overlap
	if overlap < 0 || overlap >= maxChars {
		overlap = maxChars / 6
	}
	maxTokens := opts.MaxTokens
	if maxTokens > 0 && maxTokens < 32 {
		maxTokens = 32
	}
	lines := strings.Split(text, "\n")
	var out []*model.RAGChunk
	var buf []string
	var bufTokens int
	startLine, lastLine := 0, 0
	page, lastPage := 1, 1
	heading := ""
	section := ""
	inFence := false
	emit := func() {
		if len(buf) == 0 {
			return
		}
		body := strings.TrimSpace(strings.Join(buf, "\n"))
		if body != "" {
			h := sha256.Sum256([]byte(fmt.Sprintf("%s\x00%s\x00%d\x00%d\x00%s", collectionID, path, startLine, lastLine, body)))
			out = append(out, &model.RAGChunk{
				ID:           "chk_" + hex.EncodeToString(h[:12]),
				CollectionID: collectionID,
				DocumentID:   documentID,
				SourceID:     sourceID,
				Path:         path,
				StartLine:    startLine,
				EndLine:      lastLine,
				Page:         lastPage,
				Heading:      heading,
				Section:      section,
				Kind:         opts.Kind,
				Trust:        opts.Trust,
				Text:         body,
			})
		}
		kept := make([]string, 0)
		used, keptTok := 0, 0
		for i := len(buf) - 1; i >= 0; i-- {
			ln := buf[i]
			tl := approxTokens(ln)
			if len(kept) > 0 && used+len(ln)+1 > overlap {
				break
			}
			if len(kept) > 0 && maxTokens > 0 && keptTok+tl > maxTokens/4 {
				break
			}
			if len(kept) == 0 && len(ln)+1 > overlap && overlap > 0 {
				if len(ln) > overlap*4 {
					break
				}
			}
			kept = append([]string{ln}, kept...)
			used += len(ln) + 1
			keptTok += tl
		}
		buf = kept
		bufTokens = keptTok
		if len(buf) > 0 {
			startLine = lastLine - len(buf) + 1
			if startLine < 1 {
				startLine = 1
			}
		}
	}
	wouldOverflow := func(piece string) bool {
		candidateChars := len(piece) + 1
		candidateTokens := approxTokens(piece)
		for _, b := range buf {
			candidateChars += len(b) + 1
			candidateTokens += approxTokens(b)
		}
		if len(buf) == 0 {
			return false
		}
		if candidateChars > maxChars {
			return true
		}
		return maxTokens > 0 && candidateTokens > maxTokens
	}
	for i, line := range lines {
		lineno := i + 1
		lastPage = page
		page += strings.Count(line, "\f")
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~") {
			inFence = !inFence
		}
		if strings.HasPrefix(trimmed, "#") {
			heading = trimmed
			if section == "" {
				section = heading
			}
		}
		pieces := splitRunes(line, maxChars)
		for _, piece := range pieces {
			if wouldOverflow(piece) {
				// Avoid splitting inside a fenced code block unless it grows
				// beyond 2x the configured chunk size.
				if !inFence || len(buf) > 0 && strings.Join(buf, "\n")+piece == "" {
					emit()
				} else if !inFence {
					emit()
				} else {
					buffered := 0
					for _, b := range buf {
						buffered += len(b) + 1
					}
					if buffered+len(piece) > 2*maxChars {
						emit()
					}
				}
			}
			if len(buf) == 0 {
				startLine = lineno
				lastPage = page
				if heading != "" {
					section = heading
				}
			}
			buf = append(buf, piece)
			bufTokens += approxTokens(piece)
			lastLine = lineno
		}
	}
	_ = bufTokens
	emit()
	return out
}

func extractKind(path string) string {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".md", ".markdown":
		return "markdown"
	case ".py", ".go", ".js", ".ts", ".tsx", ".jsx", ".sh", ".sql", ".json", ".yaml", ".yml", ".toml":
		return "code"
	case ".html", ".htm":
		return "html"
	case ".csv", ".tsv", ".xlsx":
		return "table"
	case ".pdf", ".docx", ".pptx":
		return "document"
	default:
		return "text"
	}
}
