// Package procedure finds repeated error→fix patterns in the log and drafts
// skills from them (US-12, ADR 16). Everything here is derived at read time
// and deterministic; nothing is stored and nothing is installed.
package procedure

import (
	"regexp"
	"strings"
)

// guardrails are messages from the agent itself (its own checks and
// permission system), not failures in the user's work. Never patterns.
var guardrails = []*regexp.Regexp{
	regexp.MustCompile(`(?i)^<tool_use_error>`),
	regexp.MustCompile(`(?i)permission for this action was denied`),
	regexp.MustCompile(`(?i)^file does not exist\. note: your current working directory`),
	regexp.MustCompile(`(?i)^couldn't determine which page this action targets`),
}

var (
	reExit     = regexp.MustCompile(`(?i)^exit (code|status) -?\d+$`)
	reGoPkg    = regexp.MustCompile(`^(?:# |package )(\S+/\S+)$`)
	reTBEnd    = regexp.MustCompile(`^[A-Za-z_][\w.]*(Error|Exception|Exit|Interrupt)\b`)
	reTBStart  = regexp.MustCompile(`(?i)^traceback \(most recent call last\):`)
	reErrorish = regexp.MustCompile(`(?i)\b(error|errors|fail|failed|failure|fatal|panic|cannot|can't|could not|couldn't|unable|denied|not found|no such|undefined|unbound|unexpected|expected|illegal|invalid|missing|not used|no required module|refused|timed out|timeout|no matches found|already exists)\b|^go: `)
	// A hook the user installed (e.g. Station's dispatcher) failed: real,
	// grouped by the hook's command, not its arguments.
	reHookErr = regexp.MustCompile(`(?i)^\w+:\w+ hook error: \[?'?([^' \]]+)'?\s+([\w-]+)?\s*([\w-]+)?`)
	// Lines that are code or prose printed by a command (grep, cat), not errors.
	reCodeLine = regexp.MustCompile(`(\{|\($|^- |^func |^\d+:\s*func |\bt\.(fatal|error)f?\(|^_)`)
	reHex      = regexp.MustCompile(`\b[0-9a-f]{7,64}\b`)
	reDigits   = regexp.MustCompile(`\d+`)
	reSpaces   = regexp.MustCompile(`\s+`)
)

// Guardrail reports whether msg is the agent's own guardrail message.
func Guardrail(msg string) bool {
	first := strings.TrimSpace(msg)
	if i := strings.IndexByte(first, '\n'); i >= 0 {
		first = first[:i]
	}
	for _, re := range guardrails {
		if re.MatchString(first) {
			return true
		}
	}
	return false
}

// Signature is the pattern signature of an error message: the line that
// says what failed, normalized so repeats group. It is "" for guardrails and
// for failures whose output has no line that reads as an error (a grep that
// matched nothing, a listing that exited 1): those are not patterns.
//
//   - Go build output ("# pkg" then file:line errors) groups by package.
//   - A Python traceback uses its final exception line.
//   - Otherwise the first line that reads as an error.
func Signature(msg string) string {
	if Guardrail(msg) {
		return ""
	}
	if m := reHookErr.FindStringSubmatch(strings.TrimSpace(msg)); m != nil {
		name := m[1][strings.LastIndexByte(m[1], '/')+1:]
		return strings.ToLower(strings.TrimSpace("hook error: " + name + " " + m[2] + " " + m[3]))
	}
	var lines []string
	for _, l := range strings.Split(msg, "\n") {
		if l = strings.TrimSpace(l); l != "" && !reExit.MatchString(l) {
			lines = append(lines, l)
		}
	}
	for _, l := range lines {
		if m := reGoPkg.FindStringSubmatch(l); m != nil {
			return "go build " + strings.ToLower(m[1])
		}
	}
	for i, l := range lines {
		if reTBStart.MatchString(l) {
			for _, e := range lines[i+1:] {
				if reTBEnd.MatchString(e) {
					return normalize(e)
				}
			}
		}
	}
	for _, l := range lines {
		if reErrorish.MatchString(l) && !reTBStart.MatchString(l) && !reCodeLine.MatchString(strings.ToLower(l)) {
			return normalize(l)
		}
	}
	return ""
}

func normalize(l string) string {
	l = strings.ToLower(l)
	l = reHex.ReplaceAllString(l, "<hex>")
	l = reDigits.ReplaceAllString(l, "N")
	l = reSpaces.ReplaceAllString(l, " ")
	if r := []rune(l); len(r) > 160 {
		l = string(r[:160])
	}
	return l
}
