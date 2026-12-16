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
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

var allowedSuffixes = map[string]bool{
	".md": true, ".markdown": true, ".txt": true, ".rst": true, ".json": true,
	".jsonl": true, ".yaml": true, ".yml": true, ".toml": true, ".csv": true,
	".tsv": true, ".py": true, ".go": true, ".js": true, ".ts": true, ".tsx": true,
	".jsx": true, ".sh": true, ".html": true, ".htm": true, ".css": true,
	".sql": true, ".xml": true, ".ini": true, ".cfg": true, ".docx": true,
	".xlsx": true, ".pptx": true, ".pdf": true,
}

var imageSuffixes = map[string]bool{
	".png": true, ".jpg": true, ".jpeg": true, ".tif": true, ".tiff": true,
}

// ExtractOptions controls optional extractors.
type ExtractOptions struct {
	MaxBytes   int64
	OCREnabled bool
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
	// Typical credential/secret files.
	for _, base := range []string{"id_rsa", "id_ed25519", "id_dsa", "id_ecdsa", "credentials", "credentials.json", "secrets.json", ".netrc", ".npmrc", ".pypirc"} {
		if lower == base {
			return true
		}
	}
	return false
}

// ExtractText extracts text from a supported file. Missing optional tools
// (e.g. pdftotext) return a clear error instead of silently dropping content.
func ExtractText(path string, data []byte, maxBytes int64) (string, int, error) {
	return ExtractTextWithOptions(path, data, ExtractOptions{MaxBytes: maxBytes})
}

// ExtractTextWithOptions extracts text and page/slide count. OCR is strictly
// opt-in and reports a clear diagnostic when optional tools are missing.
func ExtractTextWithOptions(path string, data []byte, opts ExtractOptions) (string, int, error) {
	maxBytes := opts.MaxBytes
	if maxBytes <= 0 {
		maxBytes = 2 << 20
	}
	if int64(len(data)) > maxBytes {
		return "", 0, fmt.Errorf("file exceeds size limit (%d bytes)", maxBytes)
	}
	ext := strings.ToLower(filepath.Ext(path))
	if bytes.IndexByte(data, 0) >= 0 && ext != ".pdf" && ext != ".docx" && ext != ".xlsx" && ext != ".pptx" && !imageSuffixes[ext] {
		return "", 0, nil
	}
	switch ext {
	case ".pdf":
		return extractPDF(path, opts.OCREnabled)
	case ".docx":
		text, err := extractDocx(data)
		return text, 0, err
	case ".xlsx":
		text, err := extractXLSX(data)
		return text, 0, err
	case ".pptx":
		text, slides, err := extractPPTX(data)
		return text, slides, err
	case ".html", ".htm":
		return stripHTML(string(data)), 0, nil
	case ".csv", ".tsv":
		return normalizeCSV(data, ext == ".tsv"), 0, nil
	default:
		if imageSuffixes[ext] {
			if !opts.OCREnabled {
				return "", 0, nil
			}
			return ocrImage(path)
		}
		if !allowedSuffixes[ext] {
			return "", 0, nil
		}
		return string(data), 0, nil
	}
}

func extractPDF(path string, ocr bool) (string, int, error) {
	if _, err := exec.LookPath("pdftotext"); err != nil {
		if !ocr {
			return "", 0, errors.New("pdf extraction unavailable: install pdftotext or enable RAG_OCR_ENABLED with pdftoppm+tesseract")
		}
		return ocrPDF(path)
	}
	cmd := exec.Command("pdftotext", "-layout", path, "-")
	out, err := cmd.Output()
	if err != nil {
		return "", 0, fmt.Errorf("pdftotext: %w", err)
	}
	text := string(out)
	pages := strings.Count(text, "\f") + 1
	if ocr && len(strings.TrimSpace(strings.ReplaceAll(text, "\f", ""))) < 32 {
		if ocrText, opages, oerr := ocrPDF(path); oerr == nil && strings.TrimSpace(ocrText) != "" {
			if opages > 0 {
				pages = opages
			}
			text = ocrText
		} else if oerr != nil {
			return "", 0, fmt.Errorf("pdf has no text layer and OCR failed: %w", oerr)
		}
	}
	return text, pages, nil
}

func ocrPDF(path string) (string, int, error) {
	for _, tool := range []string{"pdftoppm", "tesseract"} {
		if _, err := exec.LookPath(tool); err != nil {
			return "", 0, fmt.Errorf("OCR unavailable: %s not found", tool)
		}
	}
	dir, err := os.MkdirTemp("", "dockweave-ocr-*")
	if err != nil {
		return "", 0, err
	}
	defer os.RemoveAll(dir)
	prefix := filepath.Join(dir, "page")
	if out, err := exec.Command("pdftoppm", "-png", "-r", "200", path, prefix).CombinedOutput(); err != nil {
		return "", 0, fmt.Errorf("pdftoppm: %v: %s", err, truncate(string(out), 160))
	}
	matches, _ := filepath.Glob(prefix + "*.png")
	sort.Strings(matches)
	var b strings.Builder
	for _, img := range matches {
		out, err := exec.Command("tesseract", img, "stdout", "--psm", "6").Output()
		if err != nil {
			return "", 0, fmt.Errorf("tesseract: %w", err)
		}
		b.Write(out)
		b.WriteString("\n\f\n")
	}
	text := strings.TrimSpace(b.String())
	if len(matches) == 0 {
		return "", 0, errors.New("OCR produced no pages")
	}
	return text, len(matches), nil
}

func ocrImage(path string) (string, int, error) {
	if _, err := exec.LookPath("tesseract"); err != nil {
		return "", 0, errors.New("OCR unavailable: tesseract not found")
	}
	out, err := exec.Command("tesseract", path, "stdout", "--psm", "6").Output()
	if err != nil {
		return "", 0, fmt.Errorf("tesseract: %w", err)
	}
	return strings.TrimSpace(string(out)), 1, nil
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
				if t.Name.Local == "tab" {
					b.WriteByte('\t')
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

// extractXLSX reads shared strings and worksheet cells from an OOXML workbook.
func extractXLSX(data []byte) (string, error) {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return "", fmt.Errorf("xlsx zip: %w", err)
	}
	var shared []string
	var sheets []string
	for _, f := range zr.File {
		switch {
		case f.Name == "xl/sharedStrings.xml":
			rc, err := f.Open()
			if err != nil {
				return "", err
			}
			dec := xml.NewDecoder(io.LimitReader(rc, 64<<20))
			var cur strings.Builder
			inSI, inT := false, false
			for {
				tok, err := dec.Token()
				if err == io.EOF {
					break
				}
				if err != nil {
					rc.Close()
					return "", fmt.Errorf("xlsx sharedStrings: %w", err)
				}
				switch t := tok.(type) {
				case xml.StartElement:
					if t.Name.Local == "si" {
						inSI = true
						cur.Reset()
					} else if t.Name.Local == "t" && inSI {
						inT = true
					}
				case xml.EndElement:
					if t.Name.Local == "si" && inSI {
						shared = append(shared, cur.String())
						inSI = false
					} else if t.Name.Local == "t" {
						inT = false
					}
				case xml.CharData:
					if inT {
						cur.Write(t)
					}
				}
			}
			rc.Close()
		case strings.HasPrefix(f.Name, "xl/worksheets/sheet") && strings.HasSuffix(f.Name, ".xml"):
			sheets = append(sheets, f.Name)
		}
	}
	sort.Strings(sheets)
	var b strings.Builder
	for si, name := range sheets {
		f := findZipFile(zr, name)
		if f == nil {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			continue
		}
		dec := xml.NewDecoder(io.LimitReader(rc, 64<<20))
		var row []string
		fmt.Fprintf(&b, "## Sheet %d\n", si+1)
		for {
			tok, err := dec.Token()
			if err == io.EOF {
				break
			}
			if err != nil {
				break
			}
			switch t := tok.(type) {
			case xml.StartElement:
				if t.Name.Local == "row" {
					row = row[:0]
				}
				if t.Name.Local == "c" {
					typ := ""
					for _, a := range t.Attr {
						if a.Name.Local == "t" {
							typ = a.Value
						}
					}
					cell, err := readXMLText(dec, "c")
					if err != nil {
						continue
					}
					if typ == "s" {
						if idx, err := strconv.Atoi(strings.TrimSpace(cell)); err == nil && idx >= 0 && idx < len(shared) {
							cell = shared[idx]
						}
					}
					if strings.TrimSpace(cell) != "" {
						row = append(row, cell)
					}
				}
			case xml.EndElement:
				if t.Name.Local == "row" {
					if len(row) > 0 {
						b.WriteString(strings.Join(row, " | "))
						b.WriteByte('\n')
					}
				}
			}
		}
		rc.Close()
	}
	return strings.TrimSpace(b.String()), nil
}

// extractPPTX reads text runs from ppt/slides/slideN.xml in slide order.
func extractPPTX(data []byte) (string, int, error) {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return "", 0, fmt.Errorf("pptx zip: %w", err)
	}
	var slides []string
	for _, f := range zr.File {
		if strings.HasPrefix(f.Name, "ppt/slides/slide") && strings.HasSuffix(f.Name, ".xml") {
			slides = append(slides, f.Name)
		}
	}
	sort.Slice(slides, func(i, j int) bool {
		return slideNum(slides[i]) < slideNum(slides[j])
	})
	var b strings.Builder
	for i, name := range slides {
		f := findZipFile(zr, name)
		if f == nil {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			continue
		}
		dec := xml.NewDecoder(io.LimitReader(rc, 32<<20))
		fmt.Fprintf(&b, "## Slide %d\n", i+1)
		inText := false
		for {
			tok, err := dec.Token()
			if err == io.EOF {
				break
			}
			if err != nil {
				break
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
		rc.Close()
		b.WriteString("\n\n")
	}
	return strings.TrimSpace(b.String()), len(slides), nil
}

func findZipFile(zr *zip.Reader, name string) *zip.File {
	for _, f := range zr.File {
		if f.Name == name {
			return f
		}
	}
	return nil
}

func slideNum(name string) int {
	base := filepath.Base(name)
	base = strings.TrimSuffix(strings.TrimPrefix(base, "slide"), ".xml")
	n, _ := strconv.Atoi(base)
	return n
}

// readXMLText reads character data until the matching end element.
func readXMLText(dec *xml.Decoder, endLocal string) (string, error) {
	var b strings.Builder
	depth := 0
	for {
		tok, err := dec.Token()
		if err != nil {
			return "", err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			if t.Name.Local == "v" || t.Name.Local == "t" {
				depth++
			}
		case xml.EndElement:
			if t.Name.Local == endLocal && depth == 0 {
				return b.String(), nil
			}
			if (t.Name.Local == "v" || t.Name.Local == "t") && depth > 0 {
				depth--
			}
		case xml.CharData:
			if depth >= 0 {
				b.Write(t)
			}
		}
	}
}

var htmlTagRe = regexp.MustCompile(`(?s)<script[^>]*>.*?</script>|<style[^>]*>.*?</style>|<[^>]+>`)

func stripHTML(s string) string {
	s = htmlTagRe.ReplaceAllString(s, " ")
	// Keep block boundaries readable for chunking.
	s = strings.ReplaceAll(s, "</p>", "\n")
	s = strings.ReplaceAll(s, "</tr>", "\n")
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
