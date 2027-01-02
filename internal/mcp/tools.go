package mcp

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode"
)

type tool struct {
	name, description string
	schema            map[string]any
	run               func(ctx context.Context, s *Server, args json.RawMessage) (string, error)
}

var tools []tool

func init() {
	tools = append(tools, []tool{
		{
			name: "search",
			description: "Full-text search over past prompts, decisions, touched files and errors in scope. " +
				"Returns the decisions about your words, then ranked snippets, each cited as session:seq; use read to see the surrounding events. " +
				"It matches words, not meanings: always pass related words too, since the history may say it differently.",
			schema: obj(map[string]any{
				"query": str("Words to find. Events with any of them match; accents, case and word endings are ignored"),
				"related": map[string]any{"type": "array", "items": map[string]any{"type": "string"},
					"description": "3 to 8 other words the history may use for the same thing: synonyms, broader and narrower terms, technical names. For \"terrain heights\": [\"elevation\", \"altitude\", \"DEM\"]"},
				"project":    str("Only sessions whose project path is or is under this path"),
				"agent":      str("Only this agent, e.g. claude or moon:ui"),
				"kind":       map[string]any{"type": "string", "enum": kinds},
				"since":      str("Only events at or after this date/time (RFC 3339 or YYYY-MM-DD)"),
				"limit":      num(fmt.Sprintf("Max results (default %d, max %d)", DefaultResults, CapResults)),
				"max_tokens": num(fmt.Sprintf("Token budget (default %d, max %d)", DefaultMaxTokens, CapMaxTokens)),
			}, "query"),
			run: runSearch,
		},
		{
			name:        "read",
			description: "Read a window of one session's events, as recorded, from_seq..to_seq. Pass a citation from search as `cite` (session:seq) or `session` plus seqs.",
			schema: obj(map[string]any{
				"cite":       str("A session:seq citation; reads a window around it"),
				"session":    num("Session id (the part before ':' in a citation)"),
				"from_seq":   num("First seq (default 1, or a few before the cited seq)"),
				"to_seq":     num(fmt.Sprintf("Last seq (default from_seq + %d)", DefaultReadSpan-1)),
				"max_tokens": num(fmt.Sprintf("Token budget (default %d, max %d)", DefaultMaxTokens, CapMaxTokens)),
			}),
			run: runRead,
		},
	}...)
	sortTools()
}

var kinds = []string{"prompt", "decision", "error", "file_touch", "session_start", "session_end"}

func obj(props map[string]any, required ...string) map[string]any {
	m := map[string]any{"type": "object", "properties": props, "additionalProperties": false}
	if len(required) > 0 {
		m["required"] = required
	}
	return m
}
func str(d string) map[string]any { return map[string]any{"type": "string", "description": d} }
func num(d string) map[string]any { return map[string]any{"type": "integer", "description": d} }

func findTool(name string) (tool, bool) {
	for _, t := range tools {
		if t.name == name {
			return t, true
		}
	}
	return tool{}, false
}

func decode(args json.RawMessage, v any) error {
	dec := json.NewDecoder(strings.NewReader(string(args)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return fmt.Errorf("invalid arguments: %v", err)
	}
	return nil
}

// errNoHistory is returned while nothing has been recorded yet.
var errNoHistory = errors.New("no history recorded yet")

// anyWordQuery ORs the distinct words of 3+ characters (up to 16), for
// recalling from a whole user message; bm25 ranks the matches.
func anyWordQuery(q string) string {
	words := strings.FieldsFunc(strings.ToLower(q), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '_' })
	var out []string
	seen := map[string]bool{}
	for _, w := range words {
		if len([]rune(w)) < 3 || seen[w] || stopWords[w] {
			continue
		}
		seen[w] = true
		out = append(out, `"`+w+`"`)
		if len(out) == 16 {
			break
		}
	}
	return strings.Join(out, " OR ")
}

var stopWords = map[string]bool{}

func init() {
	for _, w := range strings.Fields("the and for with that this from what was were are you your can could would should how why when where which who has have had not but all any our out use did does about into then than them they there these those will just com para que com uma por como mais isso esse essa ele ela nao sim pode fazer") {
		stopWords[w] = true
	}
}

// Recall searches the scope for snippets related to a whole message (any of
// its words), for clients that can't call tools: Moons adds the result to a
// chat-only model's system prompt. The output is labeled untrusted, like
// every tool result. An empty string means nothing matched.
//
// terms (US-13) are search words the caller's model wrote for the message:
// synonyms and the words the history likely uses. They come first, so they
// survive the 16-word cap, and the message's own words fill the rest. With
// no terms, recall is the US-8 any-word search.
func (s *Server) Recall(ctx context.Context, message string, limit, maxTokens int, terms ...string) (string, error) {
	if t := strings.Join(terms, " "); strings.TrimSpace(t) != "" {
		message = t + " " + message
	}
	if anyWordQuery(message) == "" {
		return "", nil
	}
	b, _ := json.Marshal(map[string]any{"query": message, "limit": limit, "max_tokens": maxTokens})
	var a searchArgs
	if err := decode(b, &a); err != nil {
		return "", err
	}
	a.recall = true
	out, err := runSearchArgs(ctx, s, a)
	if err != nil || strings.HasPrefix(out, header("No results")) {
		return "", err
	}
	return out, nil
}

func parseSince(s string) (string, error) {
	for _, layout := range []string{time.RFC3339Nano, "2006-01-02"} {
		if t, err := time.Parse(layout, s); err == nil {
			return t.UTC().Format(time.RFC3339Nano), nil
		}
	}
	return "", fmt.Errorf("since: use RFC 3339 or YYYY-MM-DD")
}

func header(lines ...string) string { return Untrusted + "\n" + strings.Join(lines, "\n") }

type searchArgs struct {
	Query     string   `json:"query"`
	Related   []string `json:"related"`
	Project   string   `json:"project"`
	Agent     string   `json:"agent"`
	Kind      string   `json:"kind"`
	Since     string   `json:"since"`
	Limit     int      `json:"limit"`
	MaxTokens int      `json:"max_tokens"`

	recall bool // from Recall: a whole message, without the list of decisions
}

func runSearch(ctx context.Context, s *Server, raw json.RawMessage) (string, error) {
	var a searchArgs
	if err := decode(raw, &a); err != nil {
		return "", err
	}
	return runSearchArgs(ctx, s, a)
}

func runSearchArgs(ctx context.Context, s *Server, a searchArgs) (string, error) {
	a.Project = recordedPath(a.Project)
	terms := searchTerms(a.Query, a.Related)
	match := matchAny(terms)
	if a.recall {
		match = anyWordQuery(a.Query)
	}
	if match == "" {
		return "", errors.New("query needs at least one word")
	}
	if s.Store == nil {
		return header("No results: " + errNoHistory.Error() + "."), nil
	}
	var decisions []fact
	var replaced map[[2]int64]cite
	if !a.recall {
		var err error
		if replaced, err = s.replacedBy(ctx); err != nil {
			return "", fmt.Errorf("search failed: %v", err)
		}
		if decisions, err = s.decisionsFor(ctx, a, terms); err != nil {
			return "", fmt.Errorf("search failed: %v", err)
		}
	}
	limit := clamp(a.Limit, DefaultResults, CapResults)
	maxTok := clamp(a.MaxTokens, DefaultMaxTokens, CapMaxTokens)

	in, args := s.Scope.SQL()
	q := `SELECT s.id, e.seq, e.ts, e.kind, s.agent, coalesce(s.project_path, ''),
	        snippet(events_fts, 0, '«', '»', '…', 24), e.text
	      FROM events_fts
	      JOIN events e ON e.id = events_fts.rowid
	      JOIN sessions s ON s.id = e.session_id
	      WHERE events_fts MATCH ? AND s.namespace IN (` + in + `)`
	args = append([]any{match}, args...)
	if a.Project != "" {
		q += ` AND (s.project_path = ? OR s.project_path LIKE ? ESCAPE '\')`
		args = append(args, a.Project, likePrefix(strings.TrimSuffix(a.Project, "/")+"/"))
	}
	if a.Agent != "" {
		q += ` AND s.agent = ?`
		args = append(args, a.Agent)
	}
	if a.Kind != "" {
		if !contains(kinds, a.Kind) {
			return "", fmt.Errorf("kind: one of %s", strings.Join(kinds, ", "))
		}
		q += ` AND e.kind = ?`
		args = append(args, a.Kind)
	}
	if a.Since != "" {
		since, err := parseSince(a.Since)
		if err != nil {
			return "", err
		}
		q += ` AND e.ts >= ?`
		args = append(args, since)
	}
	q += ` ORDER BY bm25(events_fts), e.ts DESC LIMIT ?`
	// The decisions count toward the limit, and aren't repeated as events. One
	// extra event tells whether more exist.
	events := max(limit-len(decisions), 1)
	args = append(args, events+len(decisions)+1)
	listed := map[[2]int64]bool{}
	for _, d := range decisions {
		listed[[2]int64{d.Current.Session, d.Current.Seq}] = true
	}

	rows, err := s.Store.DB.QueryContext(ctx, q, args...)
	if err != nil {
		return "", fmt.Errorf("search failed: %v", err)
	}
	defer rows.Close()
	type hit struct {
		sid, seq                       int64
		ts, kind, agent, proj, snippet string
	}
	var hits []hit
	for rows.Next() {
		var h hit
		var text string
		if err := rows.Scan(&h.sid, &h.seq, &h.ts, &h.kind, &h.agent, &h.proj, &h.snippet, &text); err != nil {
			return "", err
		}
		if listed[[2]int64{h.sid, h.seq}] {
			continue
		}
		if by, ok := replaced[[2]int64{h.sid, h.seq}]; ok {
			h.kind += fmt.Sprintf(" (replaced by [%d:%d])", by.Session, by.Seq)
		}
		h.snippet = snippet(h.snippet, text)
		h.agent, h.proj = field(h.agent, maxField), field(h.proj, maxField)
		hits = append(hits, h)
	}
	if err := rows.Err(); err != nil {
		return "", err
	}
	more := len(hits) > events
	if more {
		hits = hits[:events]
	}
	if len(hits) == 0 {
		if len(decisions) > 0 {
			b := newBudget(maxTok, header(fmt.Sprintf("No other event matches %q.", echo(a.Query))))
			b.addDecisions(decisions)
			return b.String(), nil
		}
		msg := "No results for: " + echo(a.Query)
		if a.Kind != "" || a.Agent != "" || a.Project != "" || a.Since != "" {
			msg += " (try again without the kind, agent, project or since filters)"
		}
		if len(a.Related) == 0 && !a.recall {
			msg += " (try again with related words: the history may say it differently)"
		}
		return header(msg), nil
	}
	b := newBudget(maxTok, header(fmt.Sprintf("Results for %q (best match first; an event may have only some of the words):", echo(a.Query))))
	if b.addDecisions(decisions) {
		b.add("\nEvents:")
	}
	shown := 0
	for _, h := range hits {
		entry := fmt.Sprintf("\n[%d:%d] %s · %s · %s · %s\n%s", h.sid, h.seq, h.ts, h.kind, h.agent, h.proj, h.snippet)
		if !b.add(entry) {
			break
		}
		shown++
	}
	switch {
	case shown < len(hits):
		b.note(fmt.Sprintf("\n(%d more results omitted by the token budget; raise max_tokens up to %d or narrow the query.)", len(hits)-shown, CapMaxTokens))
	case more:
		b.note(fmt.Sprintf("\n(More results exist; raise limit up to %d or narrow the query.)", CapResults))
	}
	b.note("\nUse read with cite=\"session:seq\" to see the events around a result.")
	return b.String(), nil
}

// addDecisions lists decisions, as many as fit, and reports whether
// any did. The caller's own words stay above, in the header.
func (b *budget) addDecisions(fs []fact) bool {
	l, title := labels(fs), "\nCurrent decisions about these words, newest first (what was decided; anything else may only quote or claim it. One with no key may have been replaced by a newer one):\n"
	for i, f := range fs {
		if !b.add(title + f.line(l)) {
			return i > 0
		}
		title = ""
	}
	return len(fs) > 0
}

// echo repeats the caller's own words, kept short: a pasted query must not
// spend the reply's budget.
func echo(q string) string { return oneLine(q, 80) }

type readArgs struct {
	Cite      string `json:"cite"`
	Session   int64  `json:"session"`
	FromSeq   int64  `json:"from_seq"`
	ToSeq     int64  `json:"to_seq"`
	MaxTokens int    `json:"max_tokens"`
}

// errNotFound is the same for a missing session and an out-of-scope one,
// so a caller cannot learn that a session exists outside its scope.
var errNotFound = errors.New("session not found")

func runRead(ctx context.Context, s *Server, raw json.RawMessage) (string, error) {
	var a readArgs
	if err := decode(raw, &a); err != nil {
		return "", err
	}
	if a.Cite != "" {
		n1, n2, ok := parseCite(a.Cite)
		if !ok {
			return "", errors.New("cite: use session:seq, e.g. 12:5")
		}
		a.Session = n1
		if a.FromSeq == 0 && n2 > 0 {
			a.FromSeq = max(1, n2-2)
		}
	}
	if a.Session <= 0 {
		return "", errors.New("give cite or session")
	}
	if a.FromSeq <= 0 {
		a.FromSeq = 1
	}
	if a.ToSeq <= 0 {
		a.ToSeq = a.FromSeq + DefaultReadSpan - 1
	}
	if a.ToSeq < a.FromSeq {
		return "", errors.New("to_seq must be >= from_seq")
	}
	if s.Store == nil {
		return "", errNotFound
	}
	maxTok := clamp(a.MaxTokens, DefaultMaxTokens, CapMaxTokens)

	in, nsArgs := s.Scope.SQL()
	var agent, proj, started string
	err := s.Store.DB.QueryRowContext(ctx, `SELECT agent, coalesce(project_path, ''), started_at FROM sessions
		WHERE id = ? AND namespace IN (`+in+`)`, append([]any{a.Session}, nsArgs...)...).Scan(&agent, &proj, &started)
	if errors.Is(err, sql.ErrNoRows) {
		return "", errNotFound
	}
	if err != nil {
		return "", err
	}
	var last int64
	s.Store.DB.QueryRowContext(ctx, `SELECT coalesce(max(seq), 0) FROM events WHERE session_id = ?`, a.Session).Scan(&last)

	rows, err := s.Store.DB.QueryContext(ctx, `SELECT seq, ts, kind, coalesce(tool_name, ''), text, truncated
		FROM events WHERE session_id = ? AND seq BETWEEN ? AND ? ORDER BY seq`, a.Session, a.FromSeq, a.ToSeq)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	b := newBudget(maxTok, header(fmt.Sprintf("Session %d · %s · %s · started %s · %d events", a.Session, field(agent, maxField), field(proj, maxField), started, last)))
	var lastShown int64
	var tooBig bool
	for rows.Next() {
		var seq int64
		var ts, kind, toolName, text string
		var truncated bool
		if err := rows.Scan(&seq, &ts, &kind, &toolName, &text, &truncated); err != nil {
			return "", err
		}
		label := kind
		if toolName != "" {
			label += " (" + field(toolName, maxField) + ")"
		}
		if truncated {
			label += " [truncated at record time]"
		}
		entry := fmt.Sprintf("\n[%d:%d] %s · %s\n%s", a.Session, seq, ts, label, body(text))
		if !b.add(entry) {
			if tooBig = lastShown == 0; tooBig {
				// Not even the first event fits: show its start, so a long
				// event isn't reported as missing.
				if room := b.room() - 1; room > 0 {
					b.note(string([]rune(entry)[:room]) + "…")
				}
				lastShown = seq
			}
			break
		}
		lastShown = seq
	}
	if err := rows.Err(); err != nil {
		return "", err
	}
	if tooBig {
		b.note(fmt.Sprintf("\nEvent %d was cut to fit max_tokens; raise it up to %d. The next event is from_seq=%d of %d.", lastShown, CapMaxTokens, lastShown+1, last))
	} else if lastShown == 0 {
		b.note(fmt.Sprintf("\nNo events in seq %d..%d (session has %d).", a.FromSeq, a.ToSeq, last))
	} else if lastShown < last {
		b.note(fmt.Sprintf("\nShowing seq %d..%d of %d. For more, call read with session=%d from_seq=%d (or raise max_tokens up to %d).",
			a.FromSeq, lastShown, last, a.Session, lastShown+1, CapMaxTokens))
	}
	return b.String(), nil
}

func likePrefix(p string) string {
	r := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return r.Replace(p) + "%"
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// parseCite reads "12:5" (session 12, seq 5) and, for small models that
// copy the placeholder (US-13), "session:12", "session 12", "12" and
// "[12:5]"; seq is 0 when not given.
func parseCite(c string) (session, seq int64, ok bool) {
	c = strings.TrimSpace(strings.Trim(strings.TrimSpace(c), "[]"))
	c = strings.TrimSpace(strings.TrimPrefix(strings.TrimPrefix(strings.ToLower(c), "session"), ":"))
	sid, sq, hasSeq := strings.Cut(c, ":")
	n1, err := strconv.ParseInt(strings.TrimSpace(sid), 10, 64)
	if err != nil || n1 <= 0 {
		return 0, 0, false
	}
	if !hasSeq {
		return n1, 0, true
	}
	n2, err := strconv.ParseInt(strings.TrimSpace(sq), 10, 64)
	if err != nil || n2 < 0 {
		return 0, 0, false
	}
	return n1, n2, true
}
