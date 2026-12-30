package store

import (
	"fmt"
	"path/filepath"
	"testing"
)

func record(t *testing.T, s *Store, ext, kind, text string, files ...string) {
	t.Helper()
	r := Record{Namespace: "shared", Agent: "claude", Source: "hook", SessionExt: ext, ProjectPath: "/p",
		TS: fmt.Sprintf("2026-12-07T00:00:%02dZ", len(text)%60), Kind: kind, Text: text, DedupeKey: kind + text}
	for _, f := range files {
		r.Files = append(r.Files, File{Path: f, Op: "edit"})
	}
	if kind == "error" {
		r.Error = &ErrorInfo{Signature: "boom", Message: text}
	}
	if _, err := s.Insert(ctx, r); err != nil {
		t.Fatal(err)
	}
}

func sessionEvents(t *testing.T, s *Store) {
	record(t, s, "x", "session_start", "startup")
	record(t, s, "x", "prompt", "Migrate the store to WAL\nwith more details on the second line")
	record(t, s, "x", "file_touch", "/p/a.go", "/p/a.go")
	record(t, s, "x", "file_touch", "/p/a.go again", "/p/a.go")
	record(t, s, "x", "file_touch", "/p/b.go", "/p/b.go")
	record(t, s, "x", "error", "exit 1")
	record(t, s, "x", "decision", "Use WAL with busy_timeout 50 ms")
	record(t, s, "x", "decision", "Keep the spool next to the DB")
}

func digestOf(t *testing.T, s *Store) Digest {
	t.Helper()
	var sid int64
	s.DB.QueryRow(`SELECT id FROM sessions WHERE external_id = 'x'`).Scan(&sid)
	d, ok, err := LoadDigest(ctx, s.DB, sid)
	if err != nil || !ok {
		t.Fatalf("digest: ok=%v err=%v", ok, err)
	}
	return d
}

func TestDigestContent(t *testing.T) {
	s := newStore(t)
	sessionEvents(t, s)
	d := digestOf(t, s)
	want := Digest{SessionID: d.SessionID, Title: "Migrate the store to WAL",
		FirstPrompt: "Migrate the store to WAL\nwith more details on the second line",
		NEvents:     8, NFiles: 2, NErrors: 1, LastDecision: "Keep the spool next to the DB",
		BuiltAt: d.BuiltAt, Version: DigestBuilderVersion}
	if d != want {
		t.Errorf("digest\n got %+v\nwant %+v", d, want)
	}
}

func TestDigestIsDeterministic(t *testing.T) {
	a, b := newStore(t), newStore(t)
	sessionEvents(t, a)
	sessionEvents(t, b)
	if da, db := digestOf(t, a), digestOf(t, b); da != db {
		t.Errorf("same events, different digests:\n%+v\n%+v", da, db)
	}
	// Rebuilding gives the same result too.
	before := digestOf(t, a)
	a.DB.Exec(`UPDATE session_digests SET builder_version = 0`)
	a.RebuildDigests(ctx)
	if after := digestOf(t, a); after != before {
		t.Errorf("rebuild changed digest:\n%+v\n%+v", before, after)
	}
}

func TestRebuildAfterBuilderVersionBump(t *testing.T) {
	path := filepath.Join(t.TempDir(), "b.db")
	s := open(t, path)
	sessionEvents(t, s)
	record(t, s, "y", "prompt", "another session")
	// Simulate digests written by an older builder, with stale content.
	s.DB.Exec(`UPDATE session_digests SET builder_version = 0, title = 'stale', n_events = -1`)
	s.Close()

	s2 := open(t, path) // Open rebuilds stale digests
	var stale int
	s2.DB.QueryRow(`SELECT count(*) FROM session_digests WHERE builder_version <> ? OR title = 'stale' OR n_events < 0`, DigestBuilderVersion).Scan(&stale)
	if stale != 0 {
		t.Errorf("%d digests not rebuilt", stale)
	}
	var n int
	s2.DB.QueryRow(`SELECT count(*) FROM session_digests`).Scan(&n)
	if n != 2 {
		t.Errorf("digests = %d, want 2", n)
	}
	if rebuilt, _ := s2.RebuildDigests(ctx); rebuilt != 0 {
		t.Errorf("second rebuild did %d", rebuilt)
	}
}

func TestMissingDigestIsBuiltOnOpen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "b.db")
	s := open(t, path)
	sessionEvents(t, s)
	s.DB.Exec(`DELETE FROM session_digests`)
	s.Close()
	digestOf(t, open(t, path))
}

// Open runs inside hooks, so one call rebuilds a bounded batch and later
// calls finish the job.
func TestRebuildDigestsInBatches(t *testing.T) {
	s, err := Open(ctx, filepath.Join(t.TempDir(), "b.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err := s.DB.Exec(`WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < ?)
		INSERT INTO sessions(namespace, agent, source, external_id, started_at) SELECT 'shared', 'a', 'hook', i, '2026' FROM n`, rebuildBatch+5); err != nil {
		t.Fatal(err)
	}
	for _, want := range []int{rebuildBatch, 5, 0} {
		if n, err := s.RebuildDigests(ctx); err != nil || n != want {
			t.Fatalf("rebuilt %d (%v), want %d", n, err, want)
		}
	}
}
