package mcp

import (
	"context"
	"fmt"
	"regexp"
	"strings"

	"github.com/atlana-ai-hq/atlana-basalto/internal/redact"
)

// exitPrefix is Claude Code's "Exit code N" first line; the brief drops it.
var exitPrefix = regexp.MustCompile(`^(?i)exit code -?\d+\s*`)

// DefaultBriefTokens is the brief's budget (PRD addendum F9).
const DefaultBriefTokens = 600

// Brief is working memory for the start of a session: current facts, the
// last unkeyed decisions,
// the latest distinct errors and the most recent sessions in scope,
// preferring project (a folder) when given. It is deterministic (no LLM, no
// clock: the same database gives the same brief), cited, labeled untrusted
// and kept within maxTokens. Empty when there is nothing in scope.
func (s *Server) Brief(ctx context.Context, project string, maxTokens int) (string, error) {
	if s.Store == nil {
		return "", nil
	}
	maxTokens = clamp(maxTokens, DefaultBriefTokens, CapMaxTokens)
	in, scopeArgs := s.Scope.SQL()
	where := `s.namespace IN (` + in + `)`
	args := append([]any{}, scopeArgs...)
	order := ""
	project = recordedPath(project)
	if project != "" {
		// Sessions in the project (or under it) first, then everything else.
		order = `(s.project_path = ? OR s.project_path LIKE ? ESCAPE '\') DESC, `
		args = append(args, project, likePrefix(strings.TrimSuffix(project, "/")+"/"))
	}
	section := func(title, q string, n int) ([]string, error) {
		rows, err := s.Store.DB.QueryContext(ctx, q, append(append([]any{}, args...), n)...)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		var out []string
		for rows.Next() {
			var sid, seq int64
			var ts, text string
			if err := rows.Scan(&sid, &seq, &ts, &text); err != nil {
				return nil, err
			}
			text = exitPrefix.ReplaceAllString(redact.Display(text), "")
			out = append(out, fmt.Sprintf("- [%d:%d] %s %s", sid, seq, ts[:min(len(ts), 10)], oneLine(text, 200)))
		}
		if len(out) > 0 {
			out = append([]string{"\n" + title}, out...)
		}
		return out, rows.Err()
	}
	// The project filter's placeholders come after the scope's, as written.
	q := func(kind, extra string) string {
		return `SELECT e.session_id, e.seq, e.ts, e.text FROM events e JOIN sessions s ON s.id = e.session_id
		        WHERE ` + where + ` AND e.kind = '` + kind + `'` + extra + `
		        ORDER BY ` + order + `e.ts DESC, e.id DESC LIMIT ?`
	}
	// Keyed decisions show as facts (current value only); the rest stay here.
	decisions, err := section("Last decisions:", q("decision", ` AND json_extract(e.payload, '$.fact') IS NULL`), 5)
	if err != nil {
		return "", err
	}
	fs, err := s.loadFacts(ctx, "", briefFacts)
	if err != nil {
		return "", err
	}
	var facts []string
	if len(fs) > 0 {
		facts = append(facts, "\nCurrent facts (newest decision per key; the facts tool shows history):")
		for _, f := range fs {
			facts = append(facts, f.line(multiNS(fs)))
		}
	}
	// One line per error signature: its latest occurrence.
	errorsQ := `SELECT e.session_id, e.seq, e.ts, e.text FROM events e JOIN sessions s ON s.id = e.session_id
	            JOIN errors r ON r.event_id = e.id
	            WHERE ` + where + ` AND e.id = (SELECT max(e2.id) FROM events e2 JOIN errors r2 ON r2.event_id = e2.id
	                JOIN sessions s2 ON s2.id = e2.session_id WHERE r2.signature = r.signature AND s2.namespace = s.namespace)
	            ORDER BY ` + order + `e.ts DESC, e.id DESC LIMIT ?`
	errs, err := section("Recent errors:", errorsQ, 5)
	if err != nil {
		return "", err
	}
	sessionsQ := `SELECT s.id, 1, coalesce(d.built_at, s.started_at), coalesce(nullif(` + titleSQL + `, ''), '(no prompt)')
	              FROM sessions s LEFT JOIN session_digests d ON d.session_id = s.id
	              WHERE ` + where + `
	              ORDER BY ` + order + `coalesce(d.built_at, s.started_at) DESC, s.id DESC LIMIT ?`
	sessions, err := section("Recent sessions:", sessionsQ, 5)
	if err != nil {
		return "", err
	}
	if len(facts)+len(decisions)+len(errs)+len(sessions) == 0 {
		return "", nil
	}
	b := newBudget(maxTokens, header("Brief of recent work (Basalto working memory). Use search and read for details; cite session:seq."))
	for _, part := range [][]string{facts, decisions, errs, sessions} {
		for _, line := range part {
			if !b.add(line) {
				break
			}
		}
	}
	return b.String(), nil
}

func oneLine(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}
