package rag

import (
	"crypto/sha256"
	"encoding/hex"
	"path/filepath"
	"strings"
	"unicode"

	"github.com/ananta888/dockweave/internal/model"
)

// Tokenize splits text into normalized lowercase Unicode word tokens.
func Tokenize(s string) []string {
	var b strings.Builder
	var out []string
	flush := func() {
		if b.Len() == 0 {
			return
		}
		tok := b.String()
		b.Reset()
		if len([]rune(tok)) < 2 || stopwords[tok] {
			return
		}
		out = append(out, tok)
	}
	for _, r := range strings.ToLower(s) {
		if r == 'ß' {
			r = 's'
		}
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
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
	"zu": true, "zur": true, "zum": true, "für": true, "auf": true, "als": true,
	"nicht": true, "auch": true, "sich": true, "dass": true, "the": true, "and": true,
	"for": true, "with": true, "from": true, "this": true, "that": true, "are": true,
	"of": true, "to": true, "on": true, "or": true, "by": true, "it": true, "at": true,
}

type chunkOptions struct {
	MaxChars int
	Overlap  int
	Kind     string
}

// ChunkDocument creates overlapping line-based chunks with stable IDs and
// line spans. Headings (# ...) are recorded for markdown-like documents.
func ChunkDocument(collectionID, sourceID, documentID, path, text string, maxChars, overlap int, kind string) []*model.RAGChunk {
	if maxChars < 100 {
		maxChars = 1200
	}
	if overlap < 0 || overlap >= maxChars {
		overlap = maxChars / 6
	}
	lines := strings.Split(text, "\n")
	var out []*model.RAGChunk
	var buf []string
	startLine, lastLine := 0, 0
	heading := ""
	headingPath := ""
	emit := func() {
		if len(buf) == 0 {
			return
		}
		body := strings.TrimSpace(strings.Join(buf, "\n"))
		if body != "" {
			h := sha256.Sum256([]byte(collectionID + "\x00" + path + "\x00" + body))
			out = append(out, &model.RAGChunk{
				ID:           "chk_" + hex.EncodeToString(h[:12]),
				CollectionID: collectionID,
				DocumentID:   documentID,
				SourceID:     sourceID,
				Path:         path,
				StartLine:    startLine,
				EndLine:      lastLine,
				Heading:      headingPath,
				Kind:         kind,
				Text:         body,
			})
		}
		kept := make([]string, 0)
		used := 0
		for i := len(buf) - 1; i >= 0; i-- {
			ln := buf[i]
			if len(kept) > 0 && used+len(ln)+1 > overlap {
				break
			}
			if len(kept) == 0 && len(ln)+1 > overlap && overlap > 0 {
				// always allow one short line for context, but not huge lines
				if len(ln) > overlap*4 {
					break
				}
			}
			kept = append([]string{ln}, kept...)
			used += len(ln) + 1
		}
		buf = kept
		if len(buf) > 0 {
			startLine = lastLine - len(buf) + 1
			if startLine < 1 {
				startLine = 1
			}
		}
	}
	for i, line := range lines {
		lineno := i + 1
		if strings.HasPrefix(strings.TrimSpace(line), "#") {
			heading = strings.TrimSpace(line)
			if headingPath == "" {
				headingPath = heading
			} else if strings.Count(headingPath, "#") < strings.Count(heading, "#") {
				headingPath = heading
			}
		}
		pieces := []string{line}
		if len(line) > maxChars {
			pieces = nil
			for len(line) > maxChars {
				pieces = append(pieces, line[:maxChars])
				line = line[maxChars:]
			}
			if line != "" {
				pieces = append(pieces, line)
			}
		}
		for _, piece := range pieces {
			candidate := len(piece) + 1
			for _, b := range buf {
				candidate += len(b) + 1
			}
			if len(buf) > 0 && candidate > maxChars {
				emit()
			}
			if len(buf) == 0 {
				startLine = lineno
				if heading != "" {
					headingPath = heading
				}
			}
			buf = append(buf, piece)
			lastLine = lineno
		}
	}
	emit()
	return out
}

func extractKind(path string) string {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".md", ".markdown":
		return "markdown"
	case ".py", ".go", ".js", ".ts", ".tsx", ".jsx", ".sh", ".sql":
		return "code"
	default:
		return "text"
	}
}
