package procedure

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/atlana-ai-hq/atlana-basalto/internal/store"
)

var ctx = context.Background()

const buildErr = "Exit code 1\n# github.com/x/app/internal/db\ninternal/db/db.go:9:2: undefined: Conn"

// fixture writes sessions as (namespace, session, events) where each event
// is "prompt:text", "error:message", "edit:path" or "read:path".
func fixture(t *testing.T, sessions ...[]string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "b.db")
	st, err := store.Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	tick := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	for _, s := range sessions {
		ns, sid := s[0], s[1]
		for i, e := range s[2:] {
			tick = tick.Add(time.Minute)
			kind, text, _ := strings.Cut(e, ":")
			r := store.Record{Namespace: ns, Agent: "claude", Source: "hook", SessionExt: sid, ProjectPath: "/p",
				TS: tick.Format(time.RFC3339), Text: text, DedupeKey: sid + string(rune('a'+i))}
			switch kind {
			case "prompt":
				r.Kind = "prompt"
			case "error":
				r.Kind, r.Text = "error", firstLine(text)
				r.Error = &store.ErrorInfo{Signature: "x", Message: text}
			case "edit", "read":
				op := map[string]string{"edit": "edit", "read": "read"}[kind]
				r.Kind, r.Files = "file_touch", []store.File{{Path: text, Op: op}}
			}
			if _, err := st.Insert(ctx, r); err != nil {
				t.Fatal(err)
			}
		}
	}
	return path
}

func find(t *testing.T, path string, ns []any, o Options) []Pattern {
	t.Helper()
	st, err := store.OpenReadOnly(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	in := strings.TrimSuffix(strings.Repeat("?,", len(ns)), ",")
	ps, err := Find(ctx, st.DB, in, ns, o)
	if err != nil {
		t.Fatal(err)
	}
	return ps
}

func TestPatternFound(t *testing.T) {
	path := fixture(t,
		[]string{"shared", "s1", "prompt:build it", "error:" + buildErr, "read:/p/README.md", "edit:/p/internal/db/db.go", "edit:/p/go.mod", "prompt:next thing", "edit:/p/unrelated.go"},
		[]string{"shared", "s2", "prompt:build again", "error:" + buildErr, "error:" + buildErr, "edit:/p/internal/db/db.go"},
		[]string{"shared", "s3", "prompt:try", "error:" + buildErr, "prompt:never mind"},
	)
	ps := find(t, path, []any{"shared"}, Options{})
	if len(ps) != 1 {
		t.Fatalf("patterns: %+v", ps)
	}
	p := ps[0]
	if p.Signature != "go build github.com/x/app/internal/db" || len(p.Fixes) != 2 || p.Unfixed != 1 {
		t.Fatalf("pattern: %+v", p)
	}
	if strings.Join(p.Shared, ",") != "/p/internal/db/db.go" {
		t.Errorf("shared: %v", p.Shared)
	}
	// Reads don't count; edits stop at the next prompt; the fix follows the last occurrence.
	if f := strings.Join(p.Fixes[0].Files(), ","); f != "/p/internal/db/db.go,/p/go.mod" {
		t.Errorf("s1 fix: %s", f)
	}
	if p.Fixes[1].Error.Seq != 3 {
		t.Errorf("s2 fix should follow the last occurrence: %+v", p.Fixes[1].Error)
	}
}

func TestNoPattern(t *testing.T) {
	path := fixture(t,
		// Different files each time: no shared fix.
		[]string{"shared", "s1", "error:" + buildErr, "edit:/p/a.go"},
		[]string{"shared", "s2", "error:" + buildErr, "edit:/p/b.go"},
		// Guardrails and plain command output never count.
		[]string{"shared", "s3", "error:<tool_use_error>File has not been read yet.</tool_use_error>", "edit:/p/a.go"},
		[]string{"shared", "s4", "error:<tool_use_error>File has not been read yet.</tool_use_error>", "edit:/p/a.go"},
		[]string{"shared", "s5", "error:Exit code 1\nFOUND: x", "edit:/p/a.go"},
		[]string{"shared", "s6", "error:Exit code 1\nFOUND: x", "edit:/p/a.go"},
	)
	if ps := find(t, path, []any{"shared"}, Options{}); len(ps) != 0 {
		t.Fatalf("want none: %+v", ps)
	}
}

func TestThresholdsAndScope(t *testing.T) {
	s := func(ns, id string) []string {
		return []string{ns, id, "error:" + buildErr, "edit:/p/internal/db/db.go"}
	}
	path := fixture(t, s("shared", "s1"), s("shared", "s2"), s("moon:ui", "m1"))
	if ps := find(t, path, []any{"shared"}, Options{MinSessions: 3}); len(ps) != 0 {
		t.Errorf("min sessions 3 in shared: %+v", ps)
	}
	if ps := find(t, path, []any{"shared", "moon:ui"}, Options{MinSessions: 3}); len(ps) != 1 {
		t.Errorf("min sessions 3 across both namespaces: %+v", ps)
	}
	if ps := find(t, path, []any{"moon:ui"}, Options{}); len(ps) != 0 {
		t.Errorf("one session in moon:ui is not a pattern: %+v", ps)
	}
	if ps := find(t, path, []any{"shared"}, Options{MinShared: 2}); len(ps) != 0 {
		t.Errorf("min shared 2: %+v", ps)
	}
}

func TestDraft(t *testing.T) {
	path := fixture(t,
		[]string{"shared", "s1", "error:" + buildErr, "edit:/p/internal/db/db.go"},
		[]string{"shared", "s2", "error:" + buildErr, "edit:/p/internal/db/db.go"},
	)
	p := find(t, path, []any{"shared"}, Options{})[0]
	dir := t.TempDir()
	file, err := WriteDraft(dir, p)
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(dir, "fix-go-build-x-app-internal-db", "SKILL.md"); file != want {
		t.Errorf("path %s, want %s", file, want)
	}
	b, _ := os.ReadFile(file)
	body := string(b)
	for _, want := range []string{"---\nname: fix-go-build-x-app-internal-db\ndescription: \"Use when", "never installs", "untrusted", "`/p/internal/db/db.go`", "[1:1]", "[2:1]"} {
		if !strings.Contains(body, want) {
			t.Errorf("draft missing %q:\n%s", want, body)
		}
	}
	if _, err := WriteDraft(dir, p); err == nil || !strings.Contains(err.Error(), "not overwriting") {
		t.Errorf("second write must refuse: %v", err)
	}
}
