package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"unicode/utf8"

	"github.com/atlana-ai-hq/atlana-basalto/internal/redact"
)

// DigestBuilderVersion is bumped whenever Build changes; Open then
// rebuilds every digest (ADR 7: derived, rebuildable, never the source).
const DigestBuilderVersion = 2 // 2: redacts before clipping

// Digest is the deterministic summary of one session (no LLM).
type Digest struct {
	SessionID    int64
	Title        string
	FirstPrompt  string
	NEvents      int
	NFiles       int
	NErrors      int
	LastDecision string
	BuiltAt      string // ts of the session's last event, so equal events give equal digests
	Version      int
}

type querier interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

type execer interface {
	querier
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

// BuildDigest computes the digest of session sid from its events only.
// It only reads, so the read-only MCP server can use it as a fallback.
func BuildDigest(ctx context.Context, q querier, sid int64) (Digest, error) {
	d := Digest{SessionID: sid, Version: DigestBuilderVersion}
	var first, last sql.NullString
	err := q.QueryRowContext(ctx, `SELECT
		  (SELECT text FROM events WHERE session_id = ?1 AND kind = 'prompt' ORDER BY seq LIMIT 1),
		  (SELECT text FROM events WHERE session_id = ?1 AND kind = 'decision' ORDER BY seq DESC LIMIT 1),
		  (SELECT count(*) FROM events WHERE session_id = ?1),
		  (SELECT count(DISTINCT path) FROM files WHERE session_id = ?1),
		  (SELECT count(*) FROM errors WHERE session_id = ?1),
		  (SELECT coalesce(max(ts), '') FROM events WHERE session_id = ?1)`, sid).
		Scan(&first, &last, &d.NEvents, &d.NFiles, &d.NErrors, &d.BuiltAt)
	if err != nil {
		return d, err
	}
	// Clipping can cut a secret so that no rule matches it any more: redact
	// first. New rows are already redacted; this covers older ones.
	first.String, last.String = redact.Display(first.String), redact.Display(last.String)
	d.FirstPrompt = clip(first.String, 300)
	d.LastDecision = clip(last.String, 300)
	d.Title = clip(firstLine(first.String), 80)
	if d.Title == "" {
		d.Title = clip(firstLine(last.String), 80)
	}
	return d, nil
}

func saveDigest(ctx context.Context, x execer, sid int64) error {
	d, err := BuildDigest(ctx, x, sid)
	if err != nil {
		return err
	}
	_, err = x.ExecContext(ctx, `INSERT INTO session_digests(session_id, title, first_prompt, n_events, n_files, n_errors, last_decision, built_at, builder_version)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(session_id) DO UPDATE SET title = excluded.title, first_prompt = excluded.first_prompt,
		  n_events = excluded.n_events, n_files = excluded.n_files, n_errors = excluded.n_errors,
		  last_decision = excluded.last_decision, built_at = excluded.built_at, builder_version = excluded.builder_version`,
		d.SessionID, d.Title, d.FirstPrompt, d.NEvents, d.NFiles, d.NErrors, d.LastDecision, d.BuiltAt, d.Version)
	return err
}

// LoadDigest reads the stored digest of sid; ok is false when none is current.
func LoadDigest(ctx context.Context, q querier, sid int64) (d Digest, ok bool, err error) {
	err = q.QueryRowContext(ctx, `SELECT session_id, coalesce(title, ''), coalesce(first_prompt, ''), n_events, n_files, n_errors,
		coalesce(last_decision, ''), coalesce(built_at, ''), builder_version FROM session_digests WHERE session_id = ?`, sid).
		Scan(&d.SessionID, &d.Title, &d.FirstPrompt, &d.NEvents, &d.NFiles, &d.NErrors, &d.LastDecision, &d.BuiltAt, &d.Version)
	if errors.Is(err, sql.ErrNoRows) {
		return d, false, nil
	}
	return d, err == nil && d.Version == DigestBuilderVersion, err
}

// rebuildBatch bounds what one RebuildDigests call does. Open runs it inside
// hooks, which stop after 2 seconds: a big log is rebuilt over several opens
// instead of failing on each one.
const rebuildBatch = 50

// RebuildDigests regenerates digests that are missing or from another builder
// version, newest sessions first, at most rebuildBatch per call. It returns
// how many it rebuilt. Readers don't trust a stale digest meanwhile.
func (s *Store) RebuildDigests(ctx context.Context) (int, error) {
	stale, err := s.staleDigests(ctx)
	if err != nil || !stale {
		return 0, err
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	rows, err := tx.QueryContext(ctx, `SELECT s.id FROM sessions s LEFT JOIN session_digests d ON d.session_id = s.id
		WHERE d.session_id IS NULL OR d.builder_version <> ? ORDER BY s.id DESC LIMIT ?`, DigestBuilderVersion, rebuildBatch)
	if err != nil {
		return 0, err
	}
	var ids []int64
	for rows.Next() {
		var id int64
		rows.Scan(&id)
		ids = append(ids, id)
	}
	rows.Close()
	for _, id := range ids {
		if err := saveDigest(ctx, tx, id); err != nil {
			return 0, err
		}
	}
	return len(ids), tx.Commit()
}

// staleDigests only reads, so Open stays off the write lock when digests are current.
func (s *Store) staleDigests(ctx context.Context) (bool, error) {
	var stale bool
	err := s.DB.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM sessions s LEFT JOIN session_digests d ON d.session_id = s.id
		WHERE d.session_id IS NULL OR d.builder_version <> ?)`, DigestBuilderVersion).Scan(&stale)
	return stale, err
}

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	return strings.TrimSpace(s)
}

func clip(s string, n int) string {
	s = strings.TrimSpace(s)
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	r := []rune(s)
	return strings.TrimSpace(string(r[:n-1])) + "…"
}
