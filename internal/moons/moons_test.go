package moons

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/atlana-ai-hq/atlana-basalto/internal/store"
)

var ctx = context.Background()

// copyRoot copies the fixture root so tests can append to its logs.
func copyRoot(t *testing.T) string {
	t.Helper()
	dst := filepath.Join(t.TempDir(), ".moons")
	src := filepath.Join("..", "..", "testdata", "moons", "root")
	err := filepath.Walk(src, func(p string, fi os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, p)
		if fi.IsDir() {
			return os.MkdirAll(filepath.Join(dst, rel), 0o700)
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(dst, rel), b, 0o600)
	})
	if err != nil {
		t.Fatal(err)
	}
	return dst
}

func newImporter(t *testing.T) *Importer {
	return &Importer{DBPath: filepath.Join(t.TempDir(), "b", "basalto.db")}
}

type row struct{ ns, session, kind, text string }

func rows(t *testing.T, im *Importer) []row {
	t.Helper()
	st, err := store.Open(ctx, im.DBPath)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	rs, err := st.DB.Query(`SELECT s.namespace, s.external_id, e.kind, e.text FROM events e
		JOIN sessions s ON s.id = e.session_id ORDER BY e.ts, e.id`)
	if err != nil {
		t.Fatal(err)
	}
	defer rs.Close()
	var out []row
	for rs.Next() {
		var r row
		rs.Scan(&r.ns, &r.session, &r.kind, &r.text)
		out = append(out, r)
	}
	return out
}

func mustImport(t *testing.T, im *Importer, root string) Report {
	t.Helper()
	rep, err := im.Import(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	return rep
}

func TestImportMapsKindsAndNamespaces(t *testing.T) {
	root, im := copyRoot(t), newImporter(t)
	rep := mustImport(t, im, root)
	got := rows(t, im)
	want := []row{
		{"moon:iso", "s-iso", "prompt", "decidimos usar SQLite com WAL"},
		{"moon:iso", "s-iso", "prompt", "decidimos usar SQLite com WAL"}, // typed twice: kept twice
		{"moon:iso", "s-iso", "prompt", "erro no deploy: token=[REDACTED:secret_assignment]"},
		{"moon-ui", "s-c", "prompt", "custom namespace prompt"},
		{"shared", "s-shr", "prompt", "shared moon prompt"},
		{"moon:iso", "channel:build", "decision", "canal: decisão de manter FTS5"},
		{"shared", "group:g1", "decision", "grupo decidiu adiar Cursor"},
	}
	if len(got) != len(want) {
		t.Fatalf("got %d rows:\n%v", len(got), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("row %d = %v, want %v", i, got[i], want[i])
		}
	}
	if rep.Imported != len(want) {
		t.Errorf("report imported %d", rep.Imported)
	}
	all := ""
	for _, r := range got {
		all += r.text + "\n"
	}
	for _, never := range []string{"ASSISTANT-REPLY", "COMPACTION", "turn cancelled", "OFF-", "NOMEM", "GOAL-", "MESSAGE-", "FUTURE-"} {
		if strings.Contains(all, never) {
			t.Errorf("imported %q", never)
		}
	}
}

func TestUnknownVersionWarnsWithoutText(t *testing.T) {
	rep := mustImport(t, newImporter(t), copyRoot(t))
	var unknown int
	for _, w := range rep.Warnings {
		if strings.Contains(w, "unknown v 9") || strings.Contains(w, "unknown v 2") {
			unknown++
		}
		if strings.Contains(w, "FUTURE") || strings.Contains(w, "not json") {
			t.Errorf("warning leaks line content: %s", w)
		}
	}
	if unknown != 2 {
		t.Fatalf("unknown-version warnings = %d: %v", unknown, rep.Warnings)
	}
}

func TestSecondRunImportsNothingAndAppendsOnlyNew(t *testing.T) {
	root, im := copyRoot(t), newImporter(t)
	first := mustImport(t, im, root)
	second := mustImport(t, im, root)
	if second.Lines != 0 || second.Imported != 0 {
		t.Fatalf("second run: %+v", second)
	}
	n := len(rows(t, im))
	log := filepath.Join(root, "state", "moons", "iso", "log.jsonl")
	f, _ := os.OpenFile(log, os.O_APPEND|os.O_WRONLY, 0)
	f.WriteString(`{"v":1,"ts":"2026-12-05T00:00:00Z","session_id":"s-iso","role":"user","text":"new line"}` + "\n")
	f.WriteString(`{"v":1,"ts":"2026-12-05T00:00:01Z","session_id":"s-iso","role":"user","text":"partial`) // no newline yet
	f.Close()
	third := mustImport(t, im, root)
	if third.Lines != 1 || third.Imported != 1 {
		t.Fatalf("third run: %+v (first %+v)", third, first)
	}
	if got := len(rows(t, im)); got != n+1 {
		t.Fatalf("rows %d, want %d", got, n+1)
	}
	// Finishing the partial line imports it on the next run.
	f, _ = os.OpenFile(log, os.O_APPEND|os.O_WRONLY, 0)
	f.WriteString(` line"}` + "\n")
	f.Close()
	if r := mustImport(t, im, root); r.Imported != 1 {
		t.Fatalf("partial line: %+v", r)
	}
}

func TestTruncatedOrRotatedFileResetsWithoutDuplicates(t *testing.T) {
	root, im := copyRoot(t), newImporter(t)
	mustImport(t, im, root)
	n := len(rows(t, im))
	log := filepath.Join(root, "state", "moons", "shr", "log.jsonl")
	// Rotation: a new, shorter file with one old line and one new line.
	os.WriteFile(log, []byte(`{"v":1,"ts":"2026-12-06T00:00:00Z","session_id":"s-shr","role":"user","text":"after rotation"}`+"\n"), 0o600)
	rep := mustImport(t, im, root)
	if rep.Imported != 1 {
		t.Fatalf("after rotation: %+v", rep)
	}
	found := false
	for _, w := range rep.Warnings {
		found = found || strings.Contains(w, "reading it again")
	}
	if !found {
		t.Errorf("no reset warning: %v", rep.Warnings)
	}
	// Re-reading the whole old log after a reset adds no duplicates.
	iso := filepath.Join(root, "state", "moons", "iso", "log.jsonl")
	b, _ := os.ReadFile(iso)
	os.WriteFile(iso, nil, 0o600)
	mustImport(t, im, root) // offset > size: reset to 0
	os.WriteFile(iso, b, 0o600)
	rep = mustImport(t, im, root)
	if rep.Imported != 0 || rep.Duplicates != 3 {
		t.Fatalf("re-read old log: %+v", rep)
	}
	if got := len(rows(t, im)); got != n+1 {
		t.Fatalf("rows %d, want %d", got, n+1)
	}
}

func TestMemoryModes(t *testing.T) {
	cases := []struct {
		m    Moon
		want string
		bad  bool
	}{
		{Moon{Name: "a"}, "", false},
		{Moon{Name: "a", Memory: &Memory{Mode: "off"}}, "", false},
		{Moon{Name: "a", Memory: &Memory{Mode: "shared"}}, "shared", false},
		{Moon{Name: "a", Memory: &Memory{Mode: "isolated"}}, "moon:a", false},
		{Moon{Name: "a", Memory: &Memory{Mode: "isolated", Namespace: "moon-ui"}}, "moon-ui", false},
		{Moon{Name: "a", Memory: &Memory{Mode: "isolated", Namespace: "shared"}}, "", true},
		{Moon{Name: "a", Memory: &Memory{Mode: "isolated", Namespace: "Bad NS"}}, "", true},
		{Moon{Name: "a", Memory: &Memory{Mode: "weird"}}, "", true},
	}
	for _, c := range cases {
		got, err := c.m.WriteNamespace()
		if (err != nil) != c.bad || got != c.want {
			t.Errorf("%+v: got %q, %v", c.m.Memory, got, err)
		}
	}
}

func TestMissingRootIsEmpty(t *testing.T) {
	rep := mustImport(t, newImporter(t), filepath.Join(t.TempDir(), "none"))
	if rep.Lines != 0 {
		t.Fatalf("%+v", rep)
	}
}

func TestRetentionDaysFromMoonYAML(t *testing.T) {
	im := newImporter(t)
	mustImport(t, im, copyRoot(t))
	st, err := store.Open(ctx, im.DBPath)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	for ns, want := range map[string]int{"moon:iso": 30, "shared": 90, "moon-ui": 90} {
		if d, _ := st.RetentionDays(ctx, ns); d != want {
			t.Errorf("%s retention = %d, want %d", ns, d, want)
		}
	}
}
