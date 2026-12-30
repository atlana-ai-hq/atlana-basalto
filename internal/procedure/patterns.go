package procedure

import (
	"context"
	"database/sql"
	"fmt"
	"sort"
	"strings"

	"github.com/atlana-ai-hq/atlana-basalto/internal/redact"
)

// Ref cites one event.
type Ref struct {
	Session, Seq int64
	TS, Text     string
}

func (r Ref) String() string { return fmt.Sprintf("%d:%d", r.Session, r.Seq) }

// Fix is one session's fix for an error: the files edited (not read) after the last
// occurrence of the error, up to the user's next prompt (their next request).
type Fix struct {
	Session int64
	Project string
	Error   Ref   // the last occurrence in the session
	Edits   []Ref // file_touch events (Text is the path), in order
}

// Files returns the distinct paths the fix edited, in order.
func (f Fix) Files() []string {
	var out []string
	seen := map[string]bool{}
	for _, e := range f.Edits {
		if !seen[e.Text] {
			seen[e.Text] = true
			out = append(out, e.Text)
		}
	}
	return out
}

// Pattern is one signature fixed in several sessions with shared files.
type Pattern struct {
	Signature string
	Fixes     []Fix    // one per session, oldest first
	Shared    []string // paths edited by at least two of the fixes, most shared first
	Unfixed   int      // sessions where the error had no fix
}

// Options are the detection thresholds.
type Options struct {
	MinSessions int // fixed in at least this many sessions (default 2)
	MinShared   int // at least this many paths shared by two or more fixes (default 1)
}

func (o Options) norm() Options {
	if o.MinSessions < 2 {
		o.MinSessions = 2
	}
	if o.MinShared < 1 {
		o.MinShared = 1
	}
	return o
}

type ev struct {
	session      int64
	seq          int64
	ts, kind     string
	text, msg    string
	project, sig string
}

// Find reads errors, prompts and file edits in the namespaces scopeIn
// (placeholders, from scope.SQL) and returns the patterns, most sessions
// first. It only reads and uses no model.
func Find(ctx context.Context, db *sql.DB, scopeIn string, scopeArgs []any, o Options) ([]Pattern, error) {
	o = o.norm()
	fixes, unfixed, err := Fixes(ctx, db, scopeIn, scopeArgs)
	if err != nil {
		return nil, err
	}
	var out []Pattern
	for sig, fs := range fixes {
		if len(fs) < o.MinSessions {
			continue
		}
		shared := sharedFiles(fs)
		if len(shared) < o.MinShared {
			continue
		}
		out = append(out, Pattern{Signature: sig, Fixes: fs, Shared: shared, Unfixed: unfixed[sig]})
	}
	sort.Slice(out, func(i, j int) bool {
		if len(out[i].Fixes) != len(out[j].Fixes) {
			return len(out[i].Fixes) > len(out[j].Fixes)
		}
		return out[i].Signature < out[j].Signature
	})
	return out, nil
}

// Fixes returns every session's fix per signature (oldest first) and, per
// signature, how many sessions had the error with no edit after it. Find
// builds patterns from it; it also explains why a repeat is not a pattern.
func Fixes(ctx context.Context, db *sql.DB, scopeIn string, scopeArgs []any) (map[string][]Fix, map[string]int, error) {
	rows, err := db.QueryContext(ctx, `SELECT e.session_id, e.seq, e.ts, e.kind, e.text,
		coalesce(r.message, ''), coalesce(s.project_path, '')
		FROM events e JOIN sessions s ON s.id = e.session_id
		LEFT JOIN errors r ON r.event_id = e.id
		WHERE s.namespace IN (`+scopeIn+`) AND (e.kind IN ('error', 'prompt')
		  OR (e.kind = 'file_touch' AND EXISTS (SELECT 1 FROM files f WHERE f.event_id = e.id AND f.op IN ('edit', 'write', 'delete'))))
		ORDER BY e.session_id, e.seq`, scopeArgs...)
	if err != nil {
		return nil, nil, err
	}
	bySession := map[int64][]ev{}
	var order []int64
	for rows.Next() {
		var e ev
		if err := rows.Scan(&e.session, &e.seq, &e.ts, &e.kind, &e.text, &e.msg, &e.project); err != nil {
			rows.Close()
			return nil, nil, err
		}
		// Drafts are files people share: no secret an older row still holds,
		// and no path that breaks out of its line.
		e.msg, e.text, e.project = redact.Display(e.msg), line(e.text), line(e.project)
		if e.kind == "error" {
			if e.sig = Signature(e.msg); e.sig == "" {
				continue
			}
		}
		if _, ok := bySession[e.session]; !ok {
			order = append(order, e.session)
		}
		bySession[e.session] = append(bySession[e.session], e)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}
	fixes := map[string][]Fix{}
	unfixed := map[string]int{}
	for _, sid := range order {
		for sig, f := range sessionFixes(bySession[sid]) {
			if len(f.Edits) == 0 {
				unfixed[sig]++
				continue
			}
			fixes[sig] = append(fixes[sig], f)
		}
	}
	for _, fs := range fixes {
		sort.Slice(fs, func(i, j int) bool { return fs[i].Error.TS < fs[j].Error.TS })
	}
	return fixes, unfixed, nil
}

func line(s string) string {
	return strings.NewReplacer("\n", " ", "\t", " ", "`", "'").Replace(redact.Display(s))
}

// sessionFixes returns, per signature, the fix after its last occurrence.
func sessionFixes(evs []ev) map[string]Fix {
	last := map[string]int{}
	for i, e := range evs {
		if e.kind == "error" {
			last[e.sig] = i
		}
	}
	out := map[string]Fix{}
	for sig, i := range last {
		e := evs[i]
		f := Fix{Session: e.session, Project: e.project, Error: Ref{e.session, e.seq, e.ts, firstLine(e.msg)}}
		for _, n := range evs[i+1:] {
			if n.kind == "prompt" {
				break
			}
			if n.kind == "file_touch" {
				f.Edits = append(f.Edits, Ref{n.session, n.seq, n.ts, n.text})
			}
		}
		out[sig] = f
	}
	return out
}

func sharedFiles(fs []Fix) []string {
	n := map[string]int{}
	for _, f := range fs {
		for _, p := range f.Files() {
			n[p]++
		}
	}
	var out []string
	for p, c := range n {
		if c >= 2 {
			out = append(out, p)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if n[out[i]] != n[out[j]] {
			return n[out[i]] > n[out[j]]
		}
		return out[i] < out[j]
	})
	return out
}

func firstLine(s string) string {
	for _, l := range strings.Split(s, "\n") {
		if l = strings.TrimSpace(l); l != "" && !reExit.MatchString(l) {
			return l
		}
	}
	return strings.TrimSpace(s)
}
