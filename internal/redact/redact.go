// Package redact removes secrets from text before it reaches disk (ADR 5).
// It is best effort: callers also cap size and keep files 0600.
package redact

import (
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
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
}

// Order matters: whole blocks and specific token shapes run before the
// generic assignment rule, which skips values that are already redacted.
var rules = []rule{
	{"pem_private_key", regexp.MustCompile(`-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----[\s\S]*?-----END [A-Z0-9 ]*PRIVATE KEY-----`), 0},
	{"github_token", regexp.MustCompile(`\b(?:gh[pousr]_[A-Za-z0-9]{36,255}|github_pat_[A-Za-z0-9_]{22,255})\b`), 0},
	{"aws_access_key_id", regexp.MustCompile(`\b(?:AKIA|ASIA)[0-9A-Z]{16}\b`), 0},
	{"jwt", regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{8,}\.eyJ[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}`), 0},
	{"bearer_token", regexp.MustCompile(`(?i)\bbearer\s+([A-Za-z0-9._~+/=-]{16,})`), 1},
	{"url_credentials", regexp.MustCompile(`\b[a-zA-Z][a-zA-Z0-9+.-]*://[^/\s:@]+:([^/\s@]+)@`), 1},
	{"secret_assignment", regexp.MustCompile(
		`(?:\b[A-Z0-9_]*(?:KEY|TOKEN|SECRET|PASSWORD|PASSWD)[A-Z0-9_]*|\b(?:[a-z0-9]+_)*(?:apikey|key|token|secret|password|passwd))\b["']?\s*[:=]\s*("[^"\n]{6,}"|'[^'\n]{6,}'|[^\s"',;]{6,})`), 1},
}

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
			if lo < 0 || strings.Contains(m[lo:hi], "[REDACTED:") {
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
	if base == ".env" || strings.HasPrefix(base, ".env.") {
		return true
	}
	if deniedNames[base] || deniedExt[filepath.Ext(base)] {
		return true
	}
	return strings.Contains(filepath.ToSlash(p), "/.ssh/")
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
