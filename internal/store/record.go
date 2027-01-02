package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
)

// Record is one normalized, already-redacted event plus the session it
// belongs to and its child rows. It is also the spool format.
type Record struct {
	Namespace   string      `json:"namespace"`
	Agent       string      `json:"agent"`
	Source      string      `json:"source"`
	SessionExt  string      `json:"session"`
	ProjectPath string      `json:"project_path,omitempty"`
	TS          string      `json:"ts"`
	Kind        string      `json:"kind"`
	ToolName    string      `json:"tool_name,omitempty"`
	Text        string      `json:"text"`
	Payload     string      `json:"payload,omitempty"`
	Truncated   bool        `json:"truncated,omitempty"`
	DedupeKey   string      `json:"dedupe_key"`
	Files       []File      `json:"files,omitempty"`
	Error       *ErrorInfo  `json:"error,omitempty"`
	Redactions  []Redaction `json:"redactions,omitempty"`
}

// File is a path an event touched.
type File struct {
	Path string `json:"path"`
	Op   string `json:"op"`
}

// ErrorInfo describes an error event.
type ErrorInfo struct {
	ToolName  string `json:"tool_name,omitempty"`
	ExitCode  *int   `json:"exit_code,omitempty"`
	Signature string `json:"signature"`
	Message   string `json:"message"`
}

// Redaction is an audit row: rule and count, never the value.
type Redaction struct {
	Field string `json:"field"`
	Rule  string `json:"rule"`
	Count int    `json:"count"`
}

// Insert writes r in one IMMEDIATE transaction: upserts the session, then
// appends the event with the next seq. A record whose dedupe_key already
// exists in the session is skipped and Insert returns inserted=false.
func (s *Store) Insert(ctx context.Context, r Record) (inserted bool, err error) {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()

	var sid int64
	// The id skips the numbers of purged sessions (ADR 23).
	err = tx.QueryRowContext(ctx, `INSERT INTO sessions(id, namespace, agent, source, external_id, project_path, started_at)
		VALUES (1 + max(coalesce((SELECT max(id) FROM sessions), 0),
		                coalesce((SELECT CAST(value AS INTEGER) FROM meta WHERE key = '`+lastSessionKey+`'), 0)),
		        ?, ?, ?, ?, nullif(?, ''), ?)
		ON CONFLICT(namespace, agent, external_id) DO UPDATE SET
		  project_path = coalesce(sessions.project_path, excluded.project_path)
		RETURNING id`,
		r.Namespace, r.Agent, r.Source, r.SessionExt, r.ProjectPath, r.TS).Scan(&sid)
	if err != nil {
		return false, err
	}
	if r.Kind == "session_end" {
		if _, err := tx.ExecContext(ctx, `UPDATE sessions SET ended_at = ? WHERE id = ?`, r.TS, sid); err != nil {
			return false, err
		}
	}

	seq, err := nextSeq(ctx, tx, sid)
	if err != nil {
		return false, err
	}
	var eid int64
	err = tx.QueryRowContext(ctx, `INSERT INTO events(session_id, seq, ts, kind, tool_name, text, payload, truncated, dedupe_key)
		VALUES (?, ?, ?, ?, nullif(?, ''), ?, nullif(?, ''), ?, ?)
		ON CONFLICT(session_id, dedupe_key) DO NOTHING
		RETURNING id`,
		sid, seq, r.TS, r.Kind, r.ToolName, r.Text, r.Payload, r.Truncated, r.DedupeKey).Scan(&eid)
	if errors.Is(err, sql.ErrNoRows) {
		return false, tx.Commit() // duplicate; session upsert is harmless
	}
	if err != nil {
		return false, err
	}
	for _, f := range r.Files {
		if _, err := tx.ExecContext(ctx, `INSERT INTO files(event_id, session_id, path, op) VALUES (?, ?, ?, ?)`, eid, sid, f.Path, f.Op); err != nil {
			return false, err
		}
	}
	if e := r.Error; e != nil {
		if _, err := tx.ExecContext(ctx, `INSERT INTO errors(event_id, session_id, tool_name, exit_code, signature, message)
			VALUES (?, ?, nullif(?, ''), ?, ?, ?)`, eid, sid, e.ToolName, e.ExitCode, e.Signature, e.Message); err != nil {
			return false, err
		}
	}
	for _, rd := range r.Redactions {
		if _, err := tx.ExecContext(ctx, `INSERT INTO redactions(event_id, field, rule, count) VALUES (?, ?, ?, ?)`, eid, rd.Field, rd.Rule, rd.Count); err != nil {
			return false, err
		}
	}
	if err := saveDigest(ctx, tx, sid); err != nil {
		return false, err
	}
	return true, tx.Commit()
}

// IsBusy reports whether err means the database is locked by another writer.
func IsBusy(err error) bool {
	if err == nil {
		return false
	}
	m := err.Error()
	return strings.Contains(m, "SQLITE_BUSY") || strings.Contains(m, "database is locked") || strings.Contains(m, "SQLITE_LOCKED")
}

// LatestSession returns the agent and external id of the session in ns with
// the most recent event, for callers that don't know their own session (a
// decision recorded from Cursor or Codex). ok is false when ns is empty.
func (s *Store) LatestSession(ctx context.Context, ns string) (agent, ext string, ok bool, err error) {
	err = s.DB.QueryRowContext(ctx, `SELECT s.agent, s.external_id FROM events e
		JOIN sessions s ON s.id = e.session_id WHERE s.namespace = ?
		ORDER BY e.ts DESC, e.id DESC LIMIT 1`, ns).Scan(&agent, &ext)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", false, nil
	}
	return agent, ext, err == nil, err
}
