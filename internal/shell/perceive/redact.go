package perceive

import "regexp"

// redactionPatterns cover whole secret spans that the detection regexes only
// need to identify. They run before the detector patterns so a leaked suffix
// cannot survive redaction.
var redactionPatterns = []*regexp.Regexp{
	regexp.MustCompile(`(?s)-----BEGIN [A-Z ]*PRIVATE KEY-----.*?(?:-----END [A-Z ]*PRIVATE KEY-----|$)`),
	regexp.MustCompile(`(?i)"?(password|passwd|secret|token|api[_-]?key)"?\s*[:=]\s*(?:"[^"\r\n]*"|'[^'\r\n]*'|\S+)`),
	regexp.MustCompile(`(?i)(postgres|postgresql|mysql|mongodb|redis|amqp)://[^\s]*@[^\s]+`),
}

// RedactSensitive replaces credential-shaped secret and email-shaped PII spans
// with [REDACTED]. It reuses the ingest detector patterns and adds full-span
// redaction for PEM blocks, quoted assignments and credentialed URLs; it is
// deterministic and never reads I/O.
func RedactSensitive(text string) string {
	redacted := text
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
