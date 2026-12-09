// Package doctor checks a Basalto log's health: residual secrets, file
// permissions, schema version and spool backlog. Findings never carry the
// secret value, only where it is and which rule matched.
package doctor

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	"github.com/atlana-ai-hq/atlana-basalto/internal/redact"
	"github.com/atlana-ai-hq/atlana-basalto/internal/store"
)

// Finding is one problem doctor found.
type Finding struct {
	Check  string // secret, permissions, schema, spool, integrity
	Detail string
}

func (f Finding) String() string { return f.Check + ": " + f.Detail }

// Run checks the DB at dbPath and its spool dir (next to it). A missing DB
// is not a finding: nothing has been recorded yet.
func Run(ctx context.Context, dbPath string) ([]Finding, error) {
	var out []Finding
	if _, err := os.Stat(dbPath); os.IsNotExist(err) {
		return nil, nil
	}
	out = append(out, permissions(dbPath)...)
	out = append(out, spool(filepath.Join(filepath.Dir(dbPath), "spool"))...)

	st, err := store.OpenReadOnly(ctx, dbPath)
	if err != nil {
		return out, err
	}
	defer st.Close()
	if v, err := st.SchemaVersion(ctx); err != nil {
		return out, err
	} else if want := store.LatestSchemaVersion(); v != want {
		out = append(out, Finding{"schema", fmt.Sprintf("schema_version %d, binary expects %d (run any write command to migrate)", v, want)})
	}
	sec, err := secrets(ctx, st)
	if err != nil {
		return out, err
	}
	out = append(out, sec...)
	if err := st.CheckIntegrity(ctx); err != nil {
		out = append(out, Finding{"integrity", err.Error()})
	}
	return out, nil
}

func permissions(dbPath string) []Finding {
	var out []Finding
	check := func(p string, want os.FileMode) {
		fi, err := os.Stat(p)
		if err != nil {
			return
		}
		if got := fi.Mode().Perm(); got&0o077 != 0 {
			out = append(out, Finding{"permissions", fmt.Sprintf("%s is %04o, want %04o", p, got, want)})
		}
	}
	check(filepath.Dir(dbPath), 0o700)
	for _, suffix := range []string{"", "-wal", "-shm"} {
		check(dbPath+suffix, 0o600)
	}
	return out
}

func spool(dir string) []Finding {
	var out []Finding
	pending, _ := filepath.Glob(filepath.Join(dir, "*.json"))
	if n := len(pending); n > 0 {
		out = append(out, Finding{"spool", fmt.Sprintf("%d spooled batch(es) waiting in %s; the next record drains them", n, dir)})
	}
	bad, _ := filepath.Glob(filepath.Join(dir, "*.bad"))
	if n := len(bad); n > 0 {
		out = append(out, Finding{"spool", fmt.Sprintf("%d unreadable spool file(s) (*.bad) in %s", n, dir)})
	}
	return out
}

// secrets rescans stored text with the current redaction rules, so a rule
// added after recording still flags old rows.
func secrets(ctx context.Context, st *store.Store) ([]Finding, error) {
	rows, err := st.DB.QueryContext(ctx, `
		SELECT 'event', id, 'text', text FROM events
		UNION ALL SELECT 'event', id, 'payload', payload FROM events WHERE payload IS NOT NULL
		UNION ALL SELECT 'error', id, 'message', message FROM errors
		UNION ALL SELECT 'session', id, 'title', title FROM sessions WHERE title IS NOT NULL`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Finding
	for rows.Next() {
		var table, field, text string
		var id int64
		if err := rows.Scan(&table, &id, &field, &text); err != nil {
			return nil, err
		}
		_, hits := redact.Text(text)
		for _, h := range hits {
			out = append(out, Finding{"secret", fmt.Sprintf("%s %d %s matches rule %s (%d)", table, id, field, h.Rule, h.Count)})
		}
	}
	return out, rows.Err()
}
