package ai

import (
	"regexp"
	"strings"
)

const redactedMark = "[redacted]"

// secretPatterns find things that look like credentials in free text: API
// keys, tokens, private keys and passwords inside URLs or key=value pairs.
var secretPatterns = []*regexp.Regexp{
	regexp.MustCompile(`-----BEGIN [A-Z ]*PRIVATE KEY-----[\s\S]*?(-----END [A-Z ]*PRIVATE KEY-----|$)`),
	regexp.MustCompile(`sk-ant-[A-Za-z0-9_\-]{10,}`),
	regexp.MustCompile(`\bsk-[A-Za-z0-9_\-]{20,}`),
	regexp.MustCompile(`\bAIza[0-9A-Za-z_\-]{30,}`),
	regexp.MustCompile(`\b(?:AKIA|ASIA)[0-9A-Z]{16}\b`),
	regexp.MustCompile(`\b(?:ghp|gho|ghs|github_pat)_[A-Za-z0-9_]{20,}`),
	regexp.MustCompile(`\bxox[abprs]-[A-Za-z0-9\-]{10,}`),
	regexp.MustCompile(`\beyJ[A-Za-z0-9_\-]{8,}\.[A-Za-z0-9_\-]{8,}\.[A-Za-z0-9_\-]{8,}`),
	regexp.MustCompile(`(?i)\bbearer\s+[A-Za-z0-9._~+/=\-]{16,}`),
	regexp.MustCompile(`://[^/\s:@]+:[^/\s@]+@`),
	regexp.MustCompile(`(?i)\b(?:password|passwd|pwd|secret|api[_-]?key|token)\s*[=:]\s*['"]?[^\s'",;]{6,}`),
}

// Redact removes anything that looks like a credential from s and says how
// many places it changed. Every piece of text that goes to a model, into the
// "what was sent" record or into the chat store passes through it.
func Redact(s string) (string, int) {
	n := 0
	for _, re := range secretPatterns {
		s = re.ReplaceAllStringFunc(s, func(m string) string {
			n++
			// keep the shape of "key=value" and URL forms so SQL stays readable
			if strings.HasPrefix(m, "://") {
				return "://" + redactedMark + "@"
			}
			if i := strings.IndexAny(m, "=:"); i > 0 && !strings.HasPrefix(m, "-----") && !strings.HasPrefix(strings.ToLower(m), "bearer") {
				return m[:i+1] + " " + redactedMark
			}
			return redactedMark
		})
	}
	return s, n
}

// scrub removes known secret values (such as the provider's own API key) and
// then credential-looking text. Used on text that comes back from a provider
// before it reaches an error message or a log.
func scrub(s string, known ...string) string {
	for _, k := range known {
		if len(k) >= 8 {
			s = strings.ReplaceAll(s, k, redactedMark)
		}
	}
	s, _ = Redact(s)
	return s
}
