// Package doctor checks a Basalto log's health: residual secrets, file
// permissions, schema version and spool backlog. Findings never carry the
// secret value, only where it is and which rule matched.
package doctor

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	"github.com/atlana-ai-hq/atlana-basalto/internal/recorder"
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
// is not a finding by itself: nothing has been recorded yet, unless batches
// wait in the spool because the DB couldn't be created.
func Run(ctx context.Context, dbPath string) ([]Finding, error) {
	spoolDir := filepath.Join(filepath.Dir(dbPath), "spool")
	_, err := os.Stat(dbPath)
	missing := os.IsNotExist(err)
	if st, err := recorder.ReadSpool(spoolDir); missing && err == nil && st == (recorder.SpoolState{}) {
		return nil, nil
	}
	out := append(permissions(dbPath), spool(spoolDir)...)
	if missing {
		return out, nil
	}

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

// permissions checks every place recorded text is stored. Symlinks are
// followed: what matters is who can read the real file. SQLite puts -wal and
// -shm next to the real database, so a linked one has two folders to check.
func permissions(dbPath string) []Finding {
	var out []Finding
	seen := map[string]bool{}
	check := func(p string, want os.FileMode) {
		real, err := filepath.EvalSymlinks(p)
		if err != nil || seen[real] {
			return // missing: nothing stored there
		}
		seen[real] = true
		fi, err := os.Stat(real)
		if err != nil {
			return
		}
		if got := fi.Mode().Perm(); got&0o077 != 0 {
			where := p
			if real != p && isLink(p) {
				where = fmt.Sprintf("%s (link to %s)", p, real)
			}
			out = append(out, Finding{"permissions", fmt.Sprintf("%s is %04o, want %04o", where, got, want)})
		}
	}
	dir := filepath.Dir(dbPath)
	check(dir, 0o700)
	real := dbPath
	if r, err := filepath.EvalSymlinks(dbPath); err == nil {
		real = r
	}
	if isLink(dbPath) {
		check(filepath.Dir(real), 0o700)
	}
	check(dbPath, 0o600)
	for _, suffix := range []string{"-wal", "-shm"} {
		check(real+suffix, 0o600)
	}
	spoolDir := filepath.Join(dir, "spool")
	check(spoolDir, 0o700)
	entries, _ := os.ReadDir(spoolDir)
	for _, e := range entries {
		check(filepath.Join(spoolDir, e.Name()), 0o600)
	}
	return out
}

func isLink(p string) bool {
	fi, err := os.Lstat(p)
	return err == nil && fi.Mode()&os.ModeSymlink != 0
}

// spool reports the backlog. Files in use right now are not a problem.
func spool(dir string) []Finding {
	st, err := recorder.ReadSpool(dir)
	if err != nil {
		return []Finding{{"spool", err.Error()}}
	}
	var out []Finding
	if n := st.Waiting; n > 0 {
		out = append(out, Finding{"spool", fmt.Sprintf("%d spooled batch(es) waiting in %s; the next record drains them", n, dir)})
	}
	if n := st.Interrupted; n > 0 {
		out = append(out, Finding{"spool", fmt.Sprintf("%d interrupted batch(es) in %s; the next record recovers them", n, dir)})
	}
	if n := st.Bad; n > 0 {
		out = append(out, Finding{"spool", fmt.Sprintf("%d unreadable spool file(s) (*.bad) in %s", n, dir)})
	}
	return out
}

// secrets rescans stored text with the current redaction rules, so a rule
// added after recording still flags old rows.
func secrets(ctx context.Context, st *store.Store) ([]Finding, error) {
	rows, err := st.DB.QueryContext(ctx, `
		SELECT session_id, seq, 'text', text FROM events
		UNION ALL SELECT session_id, seq, 'payload', payload FROM events WHERE payload IS NOT NULL
		UNION ALL SELECT session_id, seq, 'tool_name', tool_name FROM events WHERE tool_name IS NOT NULL
		UNION ALL SELECT e.session_id, e.seq, 'error message', r.message FROM errors r JOIN events e ON e.id = r.event_id
		UNION ALL SELECT id, 0, 'external_id', external_id FROM sessions
		UNION ALL SELECT id, 0, 'project_path', project_path FROM sessions WHERE project_path IS NOT NULL
		UNION ALL SELECT id, 0, 'title', title FROM sessions WHERE title IS NOT NULL`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Finding
	for rows.Next() {
		var at store.Target
		var field, text string
		if err := rows.Scan(&at.Session, &at.Seq, &field, &text); err != nil {
			return nil, err
		}
		_, hits := redact.Text(text)
		for _, h := range hits {
			out = append(out, Finding{"secret", fmt.Sprintf("%s %s matches rule %s (%d); rotate it, then run: basalto purge %s",
				at, field, h.Rule, h.Count, at.Flag())})
		}
	}
	return out, rows.Err()
}
