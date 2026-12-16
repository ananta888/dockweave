package rag

import (
	"regexp"
	"strings"
)

// PII/secret redaction modes.
const (
	PIIModeOff    = "off"
	PIIModeRedact = "redact"
	PIIModeBlock  = "block"
)

type redactRule struct {
	name string
	re   *regexp.Regexp
}

var defaultRedactRules = []redactRule{
	{"private_key", regexp.MustCompile(`(?s)-----BEGIN [A-Z ]*PRIVATE KEY-----.*?-----END [A-Z ]*PRIVATE KEY-----`)},
	{"email", regexp.MustCompile(`[A-Za-z0-9._%+\-]+@[A-Za-z0-9.\-]+\.[A-Za-z]{2,}`)},
	{"iban", regexp.MustCompile(`\b[A-Z]{2}[0-9]{2}(?:[ ]?[A-Z0-9]{4}){3,7}(?:[ ]?[A-Z0-9]{1,4})?\b`)},
	{"api_key", regexp.MustCompile(`\b(?:sk-[A-Za-z0-9_-]{16,}|gh[pousr]_[A-Za-z0-9]{20,}|AKIA[0-9A-Z]{16}|xox[baprs]-[A-Za-z0-9-]{12,})`)},
	{"jwt", regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}\b`)},
	{"bearer", regexp.MustCompile(`(?i)\bBearer\s+[A-Za-z0-9._\-]{12,}`)},
	{"credential_assignment", regexp.MustCompile(`(?i)\b(password|passwort|secret|token|api[_\-]?key)\s*[:=]\s*["']?[^\s"'` + "`" + `]{4,}`)},
}

// ValidPIIMode reports whether mode is a supported redaction mode.
func ValidPIIMode(mode string) bool {
	switch mode {
	case "", PIIModeOff, PIIModeRedact, PIIModeBlock:
		return true
	}
	return false
}

// RedactText applies the configured PII/secret mode. For mode "block" it
// reports matched=true and returns the input unchanged; the caller must skip
// the document/chunk. No secret values are returned in errors/audit.
func RedactText(text, mode string) (string, bool) {
	switch mode {
	case "", PIIModeOff:
		return text, false
	case PIIModeBlock:
		for _, r := range defaultRedactRules {
			if r.re.MatchString(text) {
				return text, true
			}
		}
		return text, false
	case PIIModeRedact:
		out := text
		matched := false
		for _, r := range defaultRedactRules {
			if r.re.MatchString(out) {
				matched = true
				out = r.re.ReplaceAllStringFunc(out, func(m string) string {
					if r.name == "credential_assignment" {
						// preserve the key name, redact the value
						if i := strings.IndexAny(m, ":="); i >= 0 {
							return m[:i+1] + " [REDACTED]"
						}
					}
					return "[REDACTED:" + r.name + "]"
				})
			}
		}
		return out, matched
	}
	return text, false
}
