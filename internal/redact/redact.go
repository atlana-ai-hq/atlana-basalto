// Package redact removes secrets from text before it reaches disk (ADR 5).
// It is best effort: callers also cap size and keep files 0600.
package redact

import (
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Hit is one audit entry: which rule fired and how often. It never holds the value.
type Hit struct {
	Rule  string
	Count int
}

type rule struct {
	name string
	re   *regexp.Regexp
	// group is the submatch index holding the secret; 0 means the whole match.
	group int
	// ok, when set, must accept the value before it is redacted.
	ok func(value string) bool
}

// Order matters: whole blocks and specific token shapes run before the
// generic assignment rule, which skips values that are already redacted.
var rules = []rule{
	{"pem_private_key", regexp.MustCompile(`-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----[\s\S]*?-----END [A-Z0-9 ]*PRIVATE KEY-----`), 0, nil},
	// A key block cut before its END line (output is often truncated).
	{"pem_private_key", regexp.MustCompile(`-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----(?:\s|\\[nr])*(?:[A-Za-z0-9+/=]{16,}(?:\s|\\[nr])*)+`), 0, nil},
	{"github_token", regexp.MustCompile(`(?:gh[pousr]_[A-Za-z0-9]{36,255}|github_pat_[A-Za-z0-9_]{22,255})\b`), 0, nil},
	{"aws_access_key_id", regexp.MustCompile(`\b(?:AKIA|ASIA)[0-9A-Z]{16}\b`), 0, nil},
	// Other vendors' prefixes: Anthropic, OpenAI, OpenRouter, Slack, Google, GitLab, Stripe, npm.
	{"vendor_token", regexp.MustCompile(`(?:\b|_)(?:sk-(?:ant|proj|svcacct|admin|or)-[A-Za-z0-9_-]{20,}|sk-[A-Za-z0-9]{32,}|xox[a-z]-[A-Za-z0-9-]{10,}|xapp-[A-Za-z0-9-]{10,}|AIza[A-Za-z0-9_-]{35}|glpat-[A-Za-z0-9_-]{20,}|[sr]k_(?:live|test)_[A-Za-z0-9]{16,}|npm_[A-Za-z0-9]{36})`), 0, nil},
	{"jwt", regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{8,}\.eyJ[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}`), 0, nil},
	{"bearer_token", regexp.MustCompile(`(?i)\bbearer\s+([A-Za-z0-9._~+/=-]{16,})`), 1, nil},
	{"basic_auth", regexp.MustCompile(`(?i)\bauthorization\\?["']?\s*[:=]\s*\\?["']?basic\s+([A-Za-z0-9+/=]{8,})`), 1, nil},
	{"basic_auth", regexp.MustCompile(`\bcurl\b[^\n]*?\s(?:-u|--user)[ =]["']?[^\s:"']+:([^\s"']{4,})`), 1, nil},
	{"url_credentials", regexp.MustCompile(`\b[a-zA-Z][a-zA-Z0-9+.-]*://[^/\s:@\[]*:([^/\s@]+)@`), 1, nil},
	{"url_credentials", regexp.MustCompile(`\bhttps?://([^/\s:@]{16,})@`), 1, nil}, // a token as the user name
	// Only values with a digit, so "use --token instead" stays readable.
	{"secret_flag", regexp.MustCompile(`--[a-z-]*(?:password|passwd|token|secret|api-?key)\s+("[^"\n]{6,}"|'[^'\n]{6,}'|[^\s"'-][^\s"']{5,})`), 1, hasDigit},
	{"secret_assignment", regexp.MustCompile(
		`(?:\b[A-Z0-9_]*(?:KEY|TOKEN|SECRET|PASSWORD|PASSWD)[A-Z0-9_]*` + // OPENAI_API_KEY
			`|\b(?:[a-z0-9]+_)*(?:apikey|key|token|secret|password|passwd|passphrase|senha)` + // client_secret
			`|\b(?:Password|Passphrase|Secret|Token|Senha|Api[ -]?Key)` +
			// camelCase, only names that mean a credential: queryKey and pageToken stay.
			`|\b(?:api|access|secret|private|auth|client|refresh|session|signing|encryption)(?:Access)?(?:Key|Token|Secret)` +
			`|\b[a-z][A-Za-z0-9]*(?:Password|Passwd|Secret))` +
			// The name and value may be in escaped JSON: \"password\":\"…\".
			`\b(?:\\?["'])?\s*[:=]\s*(\\?"[^"\n]{6,}"|'[^'\n]{6,}'|[^\s"',;]{6,})`), 1, nil},
}

func hasDigit(s string) bool { return strings.ContainsAny(s, "0123456789") }

// Placeholder returns the marker that replaces a value caught by rule.
func Placeholder(rule string) string { return "[REDACTED:" + rule + "]" }

// Text redacts s and returns the result plus one Hit per rule that fired.
func Text(s string) (string, []Hit) {
	var hits []Hit
	for _, r := range rules {
		n := 0
		s = r.re.ReplaceAllStringFunc(s, func(m string) string {
			if r.group == 0 {
				n++
				return Placeholder(r.name)
			}
			sub := r.re.FindStringSubmatchIndex(m)
			lo, hi := sub[2*r.group], sub[2*r.group+1]
			if lo < 0 || strings.Contains(m[lo:hi], "[REDACTED:") || (r.ok != nil && !r.ok(m[lo:hi])) {
				return m
			}
			n++
			return m[:lo] + Placeholder(r.name) + m[hi:]
		})
		if n > 0 {
			hits = append(hits, Hit{r.name, n})
		}
	}
	return s, hits
}

var deniedNames = map[string]bool{
	".npmrc": true, ".pypirc": true, ".netrc": true, ".git-credentials": true,
	"credentials": true, "credentials.json": true,
	"id_rsa": true, "id_dsa": true, "id_ecdsa": true, "id_ed25519": true,
}

var deniedExt = map[string]bool{".pem": true, ".key": true, ".p12": true, ".pfx": true}

// DeniedPath reports whether p is a secrets file: Basalto records only its
// path, never content or messages derived from it.
func DeniedPath(p string) bool {
	base := strings.ToLower(filepath.Base(p))
	if base == ".env" || base == ".envrc" || strings.HasPrefix(base, ".env.") || filepath.Ext(base) == ".env" {
		return true
	}
	if deniedNames[base] || deniedExt[filepath.Ext(base)] {
		return true
	}
	return strings.Contains("/"+filepath.ToSlash(p), "/.ssh/")
}

// DeniedMessage replaces an error message about a secrets file: a failed
// edit quotes the text it looked for.
const DeniedMessage = "[message not recorded: secrets file]"

// Display prepares recorded text for output. It redacts again, so rows
// written before a rule existed don't leave with the secret, and drops what
// could hide or restyle text: control characters (terminal escapes), bidi
// overrides and invisible tag characters. Newlines and tabs stay.
func Display(s string) string {
	s, _ = Text(s)
	return strings.Map(func(r rune) rune {
		switch {
		case r == '\n' || r == '\t':
			return r
		case unicode.IsControl(r), r >= 0x202A && r <= 0x202E, r >= 0x2066 && r <= 0x2069, r >= 0xE0000 && r <= 0xE007F:
			return -1
		}
		return r
	}, s)
}

// MaxBytes is the per-event text cap (tech spec: 8 KB, an assumption to tune).
const MaxBytes = 8 * 1024

// Cap keeps the head and tail of s when it exceeds MaxBytes and reports truncation.
func Cap(s string) (string, bool) {
	if len(s) <= MaxBytes {
		return s, false
	}
	marker := fmt.Sprintf("\n…[truncated %d bytes]…\n", len(s)-MaxBytes)
	keep := (MaxBytes - len(marker)) / 2
	head, tail := s[:keep], s[len(s)-keep:]
	for !utf8.ValidString(head) {
		head = head[:len(head)-1]
	}
	for !utf8.ValidString(tail) {
		tail = tail[1:]
	}
	return head + marker + tail, true
}
