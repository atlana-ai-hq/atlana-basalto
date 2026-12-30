package mcp

import (
	"regexp"
	"strings"

	"github.com/atlana-ai-hq/atlana-basalto/internal/redact"
)

// Recorded text is hostile input to whoever reads the reply. Everything the
// log returns goes through one of these.

// field shows a recorded value on one line, so it can't start a line of its
// own and pose as another event or as Basalto's own text.
func field(s string, n int) string { return oneLine(redact.Display(s), n) }

// maxField bounds paths, agent and tool names in a reply.
const maxField = 300

// cited matches a line that looks like the start of an event or session.
var cited = regexp.MustCompile(`(?m)^(\s*)\[(\d+:\d+|session \d+)\]`)

// body shows recorded text with its own lines. A line that imitates a
// citation is quoted with "| ": only Basalto starts a line with [n:n].
func body(s string) string {
	s = redact.Display(s)
	s = strings.ReplaceAll(s, Untrusted, "| "+Untrusted)
	return cited.ReplaceAllString(s, "$1| [$2]")
}

// snippet shows a search match. FTS cuts snippets mid-text and marks words
// inside them, which can hide a secret's shape, so when the whole event isn't
// clean its redacted start is shown instead.
func snippet(snip, text string) string {
	if clean := redact.Display(text); clean != text {
		return oneLine(clean, 200)
	}
	return oneLine(snip, 2*redact.MaxBytes)
}

// recordedPath is path as the recorder stores it, for filters.
func recordedPath(path string) string {
	path, _ = redact.Text(path)
	return path
}
