package eval

import (
	"bufio"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/atlana-ai-hq/atlana-basalto/internal/store"
)

// ExportCorpus writes every stored event of the DB at dbPath as one
// store.Record per line, already redacted and capped, in (session, seq) order.
func ExportCorpus(ctx context.Context, dbPath string, w io.Writer) (int, error) {
	st, err := store.OpenReadOnly(ctx, dbPath)
	if err != nil {
		return 0, err
	}
	defer st.Close()
	rows, err := st.DB.QueryContext(ctx, `
		SELECT e.id, s.namespace, s.agent, s.source, s.external_id, coalesce(s.project_path, ''),
		       e.ts, e.kind, coalesce(e.tool_name, ''), e.text, coalesce(e.payload, ''), e.truncated, e.dedupe_key
		FROM events e JOIN sessions s ON s.id = e.session_id
		ORDER BY s.started_at, s.id, e.seq`)
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	n := 0
	for rows.Next() {
		var id int64
		var r store.Record
		if err := rows.Scan(&id, &r.Namespace, &r.Agent, &r.Source, &r.SessionExt, &r.ProjectPath,
			&r.TS, &r.Kind, &r.ToolName, &r.Text, &r.Payload, &r.Truncated, &r.DedupeKey); err != nil {
			return n, err
		}
		if err := children(ctx, st.DB, id, &r); err != nil {
			return n, err
		}
		if err := enc.Encode(r); err != nil {
			return n, err
		}
		n++
	}
	return n, rows.Err()
}

func children(ctx context.Context, db *sql.DB, id int64, r *store.Record) error {
	rows, err := db.QueryContext(ctx, `SELECT path, op FROM files WHERE event_id = ?`, id)
	if err != nil {
		return err
	}
	for rows.Next() {
		var f store.File
		rows.Scan(&f.Path, &f.Op)
		r.Files = append(r.Files, f)
	}
	rows.Close()
	var e store.ErrorInfo
	var code sql.NullInt64
	err = db.QueryRowContext(ctx, `SELECT coalesce(tool_name, ''), exit_code, signature, message FROM errors WHERE event_id = ?`, id).
		Scan(&e.ToolName, &code, &e.Signature, &e.Message)
	if err == nil {
		if code.Valid {
			c := int(code.Int64)
			e.ExitCode = &c
		}
		r.Error = &e
	} else if err != sql.ErrNoRows {
		return err
	}
	rows, err = db.QueryContext(ctx, `SELECT field, rule, count FROM redactions WHERE event_id = ?`, id)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var x store.Redaction
		rows.Scan(&x.Field, &x.Rule, &x.Count)
		r.Redactions = append(r.Redactions, x)
	}
	return nil
}

// LoadCorpus reads records written by ExportCorpus.
func LoadCorpus(path string) ([]store.Record, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var out []store.Record
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 16<<20)
	for line := 1; sc.Scan(); line++ {
		var r store.Record
		if err := json.Unmarshal(sc.Bytes(), &r); err != nil {
			return nil, fmt.Errorf("%s:%d: %w", path, line, err)
		}
		out = append(out, r)
	}
	return out, sc.Err()
}

// WriteCorpus writes records as LoadCorpus reads them.
func WriteCorpus(w io.Writer, recs []store.Record) error {
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	for _, r := range recs {
		if err := enc.Encode(r); err != nil {
			return err
		}
	}
	return nil
}

// InstallCorpus inserts records into a fresh DB at dbPath (the memory condition).
func InstallCorpus(ctx context.Context, dbPath string, recs []store.Record) error {
	st, err := store.Open(ctx, dbPath)
	if err != nil {
		return err
	}
	defer st.Close()
	for _, r := range recs {
		if _, err := st.Insert(ctx, r); err != nil {
			return err
		}
	}
	return nil
}

// RenderContext is the whole corpus as text, the "pasted context" condition:
// what a person would paste to give the model the same history.
func RenderContext(recs []store.Record) string {
	var b strings.Builder
	session := ""
	seq := 0
	for _, r := range recs {
		if r.SessionExt != session {
			session, seq = r.SessionExt, 0
			fmt.Fprintf(&b, "\n## Session %s (%s)\n", short(session), r.ProjectPath)
		}
		seq++
		text := strings.ReplaceAll(strings.TrimSpace(r.Text), "\n", "\n    ")
		fmt.Fprintf(&b, "[%s:%d %s %s] %s\n", short(session), seq, r.TS[:min(len(r.TS), 16)], r.Kind, text)
	}
	return b.String()
}

func short(id string) string { return id[:min(len(id), 8)] }
