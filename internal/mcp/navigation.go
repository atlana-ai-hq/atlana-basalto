package mcp

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/atlana-ai-hq/atlana-basalto/internal/redact"
	"github.com/atlana-ai-hq/atlana-basalto/internal/store"
)

const (
	DefaultSessions = 10
	CapSessions     = 50
)

func init() {
	tools = append(tools,
		tool{
			name:        "recent_sessions",
			description: "List the most recent sessions in scope, newest first, with title and counts. Use session_summary or read for one of them.",
			schema: obj(map[string]any{
				"project":    str("Only sessions whose project path is or is under this path"),
				"agent":      str("Only this agent, e.g. claude or moon:ui"),
				"limit":      num(fmt.Sprintf("Max sessions (default %d, max %d)", DefaultSessions, CapSessions)),
				"max_tokens": num(fmt.Sprintf("Token budget (default %d, max %d)", DefaultMaxTokens, CapMaxTokens)),
			}),
			run: runRecentSessions,
		},
		tool{
			name:        "session_summary",
			description: "Short deterministic summary of one session (no LLM): title, first prompt, last decision, counts, most touched files and errors.",
			schema: obj(map[string]any{
				"session": num("Session id (the part before ':' in a citation)"),
				"cite":    str("A session:seq citation; summarizes its session"),
			}),
			run: runSessionSummary,
		},
	)
	sortTools()
}

// toolOrder fixes tools/list order whatever the init order of files.
var toolOrder = map[string]int{"search": 0, "read": 1, "recent_sessions": 2, "session_summary": 3, "facts": 4}

func sortTools() {
	sort.SliceStable(tools, func(i, j int) bool { return toolOrder[tools[i].name] < toolOrder[tools[j].name] })
}

// titleSQL is a session's title. A digest from an older builder may hold a
// piece of a secret, cut so that no rule matches it, so the event it came
// from is used until the digest is rebuilt.
var titleSQL = fmt.Sprintf(`coalesce(CASE WHEN d.builder_version = %d THEN d.title
	  ELSE (SELECT text FROM events WHERE session_id = s.id AND kind IN ('prompt', 'decision') ORDER BY kind DESC, seq LIMIT 1) END, '')`,
	store.DigestBuilderVersion)

type recentArgs struct {
	Project   string `json:"project"`
	Agent     string `json:"agent"`
	Limit     int    `json:"limit"`
	MaxTokens int    `json:"max_tokens"`
}

func runRecentSessions(ctx context.Context, s *Server, raw json.RawMessage) (string, error) {
	var a recentArgs
	if err := decode(raw, &a); err != nil {
		return "", err
	}
	if s.Store == nil {
		return header("No sessions: " + errNoHistory.Error() + "."), nil
	}
	a.Project = recordedPath(a.Project)
	limit := clamp(a.Limit, DefaultSessions, CapSessions)
	in, args := s.Scope.SQL()
	q := `SELECT s.id, s.agent, coalesce(s.project_path, ''), s.started_at, coalesce(s.ended_at, ''),
	        ` + titleSQL + `, coalesce(d.n_events, 0), coalesce(d.n_files, 0), coalesce(d.n_errors, 0),
	        coalesce(d.built_at, s.started_at) AS last_at
	      FROM sessions s LEFT JOIN session_digests d ON d.session_id = s.id
	      WHERE s.namespace IN (` + in + `)`
	if a.Project != "" {
		q += ` AND (s.project_path = ? OR s.project_path LIKE ? ESCAPE '\')`
		args = append(args, a.Project, likePrefix(strings.TrimSuffix(a.Project, "/")+"/"))
	}
	if a.Agent != "" {
		q += ` AND s.agent = ?`
		args = append(args, a.Agent)
	}
	q += ` ORDER BY last_at DESC, s.id DESC LIMIT ?`
	args = append(args, limit+1)
	rows, err := s.Store.DB.QueryContext(ctx, q, args...)
	if err != nil {
		return "", fmt.Errorf("recent_sessions failed: %v", err)
	}
	defer rows.Close()
	var lines []string
	for rows.Next() {
		var id int64
		var agent, proj, started, ended, title, lastAt string
		var nEv, nFiles, nErr int
		if err := rows.Scan(&id, &agent, &proj, &started, &ended, &title, &nEv, &nFiles, &nErr, &lastAt); err != nil {
			return "", err
		}
		state := "open"
		if ended != "" {
			state = "ended"
		}
		if title == "" {
			title = "(no prompt)"
		}
		lines = append(lines, fmt.Sprintf("\n[session %d] %s · last activity %s · %s · %s · %s\n%s\n%d events · %d files · %d errors",
			id, started, lastAt, state, field(agent, maxField), field(proj, maxField), field(title, maxField), nEv, nFiles, nErr))
	}
	if err := rows.Err(); err != nil {
		return "", err
	}
	if len(lines) == 0 {
		return header("No sessions in scope."), nil
	}
	more := len(lines) > limit
	if more {
		lines = lines[:limit]
	}
	b := newBudget(clamp(a.MaxTokens, DefaultMaxTokens, CapMaxTokens), header("Recent sessions (newest first):"))
	shown := 0
	for _, l := range lines {
		if !b.add(l) {
			break
		}
		shown++
	}
	switch {
	case shown < len(lines):
		b.note(fmt.Sprintf("\n(%d more sessions omitted by the token budget; raise max_tokens up to %d.)", len(lines)-shown, CapMaxTokens))
	case more:
		b.note(fmt.Sprintf("\n(More sessions exist; raise limit up to %d or filter by project/agent.)", CapSessions))
	}
	return b.String(), nil
}

type summaryArgs struct {
	Session int64  `json:"session"`
	Cite    string `json:"cite"`
}

func runSessionSummary(ctx context.Context, s *Server, raw json.RawMessage) (string, error) {
	var a summaryArgs
	if err := decode(raw, &a); err != nil {
		return "", err
	}
	if a.Cite != "" {
		n, _, ok := parseCite(a.Cite)
		if !ok {
			return "", errors.New("cite: use session:seq, e.g. 12:5")
		}
		a.Session = n
	}
	if a.Session <= 0 {
		return "", errors.New("give session or cite")
	}
	if s.Store == nil {
		return "", errNotFound
	}
	db := s.Store.DB
	in, nsArgs := s.Scope.SQL()
	var agent, proj, started, ended string
	err := db.QueryRowContext(ctx, `SELECT agent, coalesce(project_path, ''), started_at, coalesce(ended_at, '') FROM sessions
		WHERE id = ? AND namespace IN (`+in+`)`, append([]any{a.Session}, nsArgs...)...).Scan(&agent, &proj, &started, &ended)
	if errors.Is(err, sql.ErrNoRows) {
		return "", errNotFound
	}
	if err != nil {
		return "", err
	}
	d, ok, err := store.LoadDigest(ctx, db, a.Session)
	if err != nil {
		return "", err
	}
	if !ok { // stale or missing (DB not reopened for writing since an upgrade): compute, don't store
		if d, err = store.BuildDigest(ctx, db, a.Session); err != nil {
			return "", err
		}
	}
	files, err := topList(ctx, db, `SELECT path || ' (' || group_concat(DISTINCT op) || ')' FROM files WHERE session_id = ?
		GROUP BY path ORDER BY count(*) DESC, path LIMIT 5`, a.Session)
	if err != nil {
		return "", err
	}
	errs, err := topErrors(ctx, db, a.Session)
	if err != nil {
		return "", err
	}
	ended = orDash(ended)
	lines := []string{
		fmt.Sprintf("Session %d · %s · %s", a.Session, field(agent, maxField), orDash(field(proj, maxField))),
		fmt.Sprintf("Started %s · ended %s · last activity %s", started, ended, orDash(d.BuiltAt)),
		fmt.Sprintf("Title: %s", orDash(field(d.Title, maxField))),
		fmt.Sprintf("Counts: %d events · %d files · %d errors", d.NEvents, d.NFiles, d.NErrors),
		fmt.Sprintf("First prompt: %s", orDash(field(d.FirstPrompt, maxField))),
		fmt.Sprintf("Last decision: %s", orDash(field(d.LastDecision, maxField))),
	}
	if len(files) > 0 {
		lines = append(lines, "Most touched files: "+strings.Join(files, "; "))
	}
	if len(errs) > 0 {
		lines = append(lines, "Errors: "+strings.Join(errs, "; "))
	}
	lines = append(lines, fmt.Sprintf("Use read with session=%d to see the events.", a.Session))
	return header(lines...), nil
}

func topList(ctx context.Context, db *sql.DB, q string, sid int64) ([]string, error) {
	rows, err := db.QueryContext(ctx, q, sid)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			return nil, err
		}
		out = append(out, field(s, maxField))
	}
	return out, rows.Err()
}

// topErrors lists the session's most frequent errors. A signature is
// lower-cased and cut, which can hide a secret's shape, so when the message
// it came from isn't clean the redacted message is shown instead.
func topErrors(ctx context.Context, db *sql.DB, sid int64) ([]string, error) {
	rows, err := db.QueryContext(ctx, `SELECT signature, max(message), count(*) FROM errors WHERE session_id = ?
		GROUP BY signature ORDER BY count(*) DESC, signature LIMIT 3`, sid)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var sig, msg string
		var n int
		if err := rows.Scan(&sig, &msg, &n); err != nil {
			return nil, err
		}
		if clean := redact.Display(msg); clean != msg {
			sig = clean
		}
		out = append(out, fmt.Sprintf("%s ×%d", field(sig, 160), n))
	}
	return out, rows.Err()
}

func orDash(s string) string {
	if s == "" {
		return "—"
	}
	return s
}
