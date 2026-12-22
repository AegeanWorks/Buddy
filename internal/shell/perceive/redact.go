package perceive

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// redactionPatterns cover whole secret spans that the detection regexes only
// need to identify. They run before the detector patterns so a leaked suffix
// cannot survive redaction.
var redactionPatterns = []*regexp.Regexp{
	regexp.MustCompile(`(?s)-----BEGIN [A-Z ]*PRIVATE KEY[ A-Z]*-----.*?(?:-----END [A-Z ]*PRIVATE KEY[ A-Z]*-----|$)`),
	regexp.MustCompile(`(?i)"?(password|passwd|secret|token|api[_-]?key)"?\s*[:=]\s*(?:"(?:[^"\\\r\n]|\\.)*"|"[^\r\n]*|'(?:[^'\\\r\n]|\\.)*'|'[^\r\n]*|\S+)`),
	regexp.MustCompile(`(?i)[a-z][a-z0-9+.-]*://[^\s/@]+@[^\s]+`),
	regexp.MustCompile(`(?i)(postgres|postgresql|mysql|mongodb|redis|amqp)://[^\s]*@[^\s]+`),
}

func normalizeRedactionBytes(b []byte) []byte {
	for _, c := range b {
		if c >= utf8.RuneSelf {
			return []byte(normalizeRedactionInput(string(b)))
		}
	}
	return b
}

func normalizeRedactionInput(text string) string {
	text = strings.ToValidUTF8(text, "")
	var b strings.Builder
	b.Grow(len(text))
	for _, r := range text {
		if unicode.Is(unicode.Cf, r) {
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

// RedactSensitive replaces credential-shaped secret and email-shaped PII spans
// with [REDACTED]. It reuses the ingest detector patterns and adds full-span
// redaction for PEM blocks, quoted assignments and credentialed URLs; it is
// deterministic and never reads I/O.
func RedactSensitive(text string) string {
	redacted := normalizeRedactionInput(text)
	for _, pattern := range redactionPatterns {
		redacted = pattern.ReplaceAllString(redacted, "[REDACTED]")
	}
	for _, pattern := range extraSecretPatterns {
		redacted = pattern.ReplaceAllString(redacted, "[REDACTED]")
	}
	for _, pattern := range secretPatterns {
		redacted = pattern.ReplaceAllString(redacted, "[REDACTED]")
	}
	redacted = piiPattern.ReplaceAllString(redacted, "[REDACTED]")
	return redacted
}
