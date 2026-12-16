package rag

import (
	"archive/zip"
	"bytes"
	"encoding/csv"
	"encoding/xml"
	"errors"
	"fmt"
	"html"
	"io"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
)

var allowedSuffixes = map[string]bool{
	".md": true, ".markdown": true, ".txt": true, ".rst": true, ".json": true,
	".jsonl": true, ".yaml": true, ".yml": true, ".toml": true, ".csv": true,
	".tsv": true, ".py": true, ".go": true, ".js": true, ".ts": true, ".tsx": true,
	".jsx": true, ".sh": true, ".html": true, ".htm": true, ".css": true,
	".sql": true, ".xml": true, ".ini": true, ".cfg": true, ".docx": true,
	".pdf": true,
}

func isSkippedFile(name string) bool {
	lower := strings.ToLower(name)
	if strings.HasPrefix(name, ".") {
		return true
	}
	if lower == ".env" || strings.HasPrefix(lower, ".env.") || lower == ".ds_store" {
		return true
	}
	for _, suf := range []string{".pem", ".key", ".p12", ".pfx", ".crt"} {
		if strings.HasSuffix(lower, suf) {
			return true
		}
	}
	return false
}

// ExtractText extracts text from a supported file. Missing optional tools
// (e.g. pdftotext) return a clear error instead of silently dropping content.
func ExtractText(path string, data []byte, maxBytes int64) (string, int, error) {
	if int64(len(data)) > maxBytes {
		return "", 0, fmt.Errorf("file exceeds size limit (%d bytes)", maxBytes)
	}
	if bytes.IndexByte(data, 0) >= 0 && !strings.EqualFold(filepath.Ext(path), ".pdf") && !strings.EqualFold(filepath.Ext(path), ".docx") {
		return "", 0, nil
	}
	ext := strings.ToLower(filepath.Ext(path))
	switch ext {
	case ".pdf":
		if _, err := exec.LookPath("pdftotext"); err != nil {
			return "", 0, errors.New("pdf extraction unavailable: install pdftotext or skip PDFs")
		}
		cmd := exec.Command("pdftotext", "-layout", path, "-")
		out, err := cmd.Output()
		if err != nil {
			return "", 0, fmt.Errorf("pdftotext: %w", err)
		}
		text := string(out)
		pages := strings.Count(text, "\f") + 1
		return text, pages, nil
	case ".docx":
		text, err := extractDocx(data)
		return text, 0, err
	case ".html", ".htm":
		return stripHTML(string(data)), 0, nil
	case ".csv", ".tsv":
		return normalizeCSV(data, ext == ".tsv"), 0, nil
	default:
		if !allowedSuffixes[ext] {
			return "", 0, nil
		}
		return string(data), 0, nil
	}
}

func extractDocx(data []byte) (string, error) {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return "", fmt.Errorf("docx zip: %w", err)
	}
	for _, f := range zr.File {
		if f.Name != "word/document.xml" {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			return "", err
		}
		defer rc.Close()
		dec := xml.NewDecoder(io.LimitReader(rc, 64<<20))
		var b strings.Builder
		inText := false
		for {
			tok, err := dec.Token()
			if err == io.EOF {
				break
			}
			if err != nil {
				return "", fmt.Errorf("docx xml: %w", err)
			}
			switch t := tok.(type) {
			case xml.StartElement:
				if t.Name.Local == "t" {
					inText = true
				}
				if t.Name.Local == "p" {
					b.WriteByte('\n')
				}
			case xml.EndElement:
				if t.Name.Local == "t" {
					inText = false
				}
			case xml.CharData:
				if inText {
					b.Write(t)
				}
			}
		}
		return strings.TrimSpace(b.String()), nil
	}
	return "", errors.New("docx: word/document.xml missing")
}

var htmlTagRe = regexp.MustCompile(`(?s)<script[^>]*>.*?</script>|<style[^>]*>.*?</style>|<[^>]+>`)

func stripHTML(s string) string {
	s = htmlTagRe.ReplaceAllString(s, " ")
	return strings.TrimSpace(html.UnescapeString(s))
}

func normalizeCSV(data []byte, tsv bool) string {
	sep := ','
	if tsv {
		sep = '\t'
	}
	r := csv.NewReader(bytes.NewReader(data))
	r.Comma = sep
	r.FieldsPerRecord = -1
	rows, err := r.ReadAll()
	if err != nil {
		return string(data)
	}
	var b strings.Builder
	for i, row := range rows {
		if i > 50000 {
			break
		}
		b.WriteString(strings.Join(row, " | "))
		b.WriteByte('\n')
	}
	return strings.TrimSpace(b.String())
}
