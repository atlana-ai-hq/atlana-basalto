package store

import (
	"database/sql"
	"testing"
	"time"
)

var purgeNow = time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC)

// seedAged inserts a session in ns whose events are age days before purgeNow,
// with a file, an error and a redaction so child cleanup is exercised.
func seedAged(t *testing.T, s *Store, ns, ext string, age int) {
	t.Helper()
	ts := purgeNow.AddDate(0, 0, -age).Format(time.RFC3339Nano)
	code := 1
	for i, kind := range []string{"prompt", "error"} {
		r := Record{Namespace: ns, Agent: "claude", Source: "hook", SessionExt: ext, TS: ts,
			Kind: kind, Text: ext + " purgeword " + kind, DedupeKey: ext + kind}
		if i == 0 {
			r.Files = []File{{Path: "/p/" + ext, Op: "read"}}
			r.Redactions = []Redaction{{Field: "text", Rule: "jwt", Count: 1}}
		} else {
			r.ToolName = "Bash"
			r.Error = &ErrorInfo{ToolName: "Bash", ExitCode: &code, Signature: "sig", Message: "boom"}
		}
		if _, err := s.Insert(ctx, r); err != nil {
			t.Fatal(err)
		}
	}
}

func sessionsIn(t *testing.T, s *Store) map[string]bool {
	t.Helper()
	rows, err := s.DB.Query(`SELECT external_id FROM sessions`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	got := map[string]bool{}
	for rows.Next() {
		var e string
		rows.Scan(&e)
		got[e] = true
	}
	return got
}

func mustIntegrity(t *testing.T, s *Store) {
	t.Helper()
	if err := s.CheckIntegrity(ctx); err != nil {
		t.Fatal(err)
	}
	// FTS5's own check compares the index with the events content table.
	if _, err := s.DB.Exec(`INSERT INTO events_fts(events_fts) VALUES ('integrity-check')`); err != nil {
		t.Fatalf("fts integrity-check: %v", err)
	}
}

func TestRetentionDefaultAndOverride(t *testing.T) {
	s := newStore(t)
	if d, _ := s.RetentionDays(ctx, "shared"); d != 90 {
		t.Fatalf("default = %d, want 90", d)
	}
	if err := s.SetRetention(ctx, "moon:a", 7); err != nil {
		t.Fatal(err)
	}
	if d, _ := s.RetentionDays(ctx, "moon:a"); d != 7 {
		t.Fatalf("moon:a = %d", d)
	}
	if d, _ := s.RetentionDays(ctx, "moon:b"); d != 90 {
		t.Fatalf("override leaked to moon:b: %d", d)
	}
	if err := s.SetRetention(ctx, "", 30); err != nil {
		t.Fatal(err)
	}
	if d, _ := s.RetentionDays(ctx, "shared"); d != 30 {
		t.Fatalf("global = %d", d)
	}
	if s.SetRetention(ctx, "x", 0) == nil {
		t.Fatal("0 days accepted")
	}
}

func TestPurgeDefaultRetention(t *testing.T) {
	s := newStore(t)
	seedAged(t, s, "shared", "old", 91)
	seedAged(t, s, "shared", "new", 89)
	res, err := s.Purge(ctx, PurgeOptions{Now: purgeNow})
	if err != nil {
		t.Fatal(err)
	}
	if res.Sessions != 1 || res.Events != 2 {
		t.Fatalf("result %+v", res)
	}
	got := sessionsIn(t, s)
	if got["old"] || !got["new"] {
		t.Fatalf("sessions left: %v", got)
	}
	if n := ftsHits(t, s, "old"); n != 0 {
		t.Fatalf("FTS still finds purged text: %d", n)
	}
	if n := ftsHits(t, s, "purgeword"); n != 2 {
		t.Fatalf("FTS lost kept text: %d", n)
	}
	mustIntegrity(t, s)
	var leftovers int
	s.DB.QueryRow(`SELECT (SELECT count(*) FROM files) + (SELECT count(*) FROM errors) +
		(SELECT count(*) FROM redactions) + (SELECT count(*) FROM session_digests)`).Scan(&leftovers)
	if leftovers != 4 { // one of each for the kept session
		t.Fatalf("child rows = %d, want 4", leftovers)
	}
}

func TestPurgeOverrideShorterAndLonger(t *testing.T) {
	s := newStore(t)
	s.SetRetention(ctx, "moon:short", 10)
	s.SetRetention(ctx, "moon:long", 365)
	seedAged(t, s, "moon:short", "short-15", 15) // past 10: purged
	seedAged(t, s, "moon:short", "short-5", 5)
	seedAged(t, s, "moon:long", "long-200", 200) // past default, within 365: kept
	seedAged(t, s, "moon:long", "long-400", 400)
	seedAged(t, s, "shared", "shared-100", 100)
	if _, err := s.Purge(ctx, PurgeOptions{Now: purgeNow}); err != nil {
		t.Fatal(err)
	}
	got := sessionsIn(t, s)
	for ext, want := range map[string]bool{"short-15": false, "short-5": true, "long-200": true, "long-400": false, "shared-100": false} {
		if got[ext] != want {
			t.Errorf("%s kept=%v, want %v", ext, got[ext], want)
		}
	}
	mustIntegrity(t, s)
}

func TestPurgeNamespaceOnly(t *testing.T) {
	s := newStore(t)
	seedAged(t, s, "moon:x", "x-old", 120)
	seedAged(t, s, "moon:x", "x-new", 1)
	seedAged(t, s, "moon:y", "y-old", 120)
	if _, err := s.Purge(ctx, PurgeOptions{Namespace: "moon:x", Now: purgeNow}); err != nil {
		t.Fatal(err)
	}
	got := sessionsIn(t, s)
	if got["x-old"] || !got["x-new"] || !got["y-old"] {
		t.Fatalf("after namespace purge: %v", got)
	}
	if _, err := s.Purge(ctx, PurgeOptions{Namespace: "moon:x", All: true, Now: purgeNow}); err != nil {
		t.Fatal(err)
	}
	got = sessionsIn(t, s)
	if got["x-new"] || !got["y-old"] {
		t.Fatalf("after --all: %v", got)
	}
	mustIntegrity(t, s)
	if _, err := s.Purge(ctx, PurgeOptions{All: true}); err == nil {
		t.Fatal("--all without namespace accepted")
	}
}

func TestPurgeKeepsImmutabilityAfterwards(t *testing.T) {
	s := newStore(t)
	seedAged(t, s, "shared", "a", 1)
	if _, err := s.Purge(ctx, PurgeOptions{Now: purgeNow}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB.Exec(`DELETE FROM events`); !IsImmutable(err) {
		t.Fatalf("delete after purge: %v", err)
	}
}

func TestCheckIntegrityCatchesOrphanFTSRow(t *testing.T) {
	s := newStore(t)
	seedAged(t, s, "shared", "a", 1)
	// Drop the trigger so a maintenance delete leaves the FTS row behind.
	s.DB.Exec(`DROP TRIGGER events_fts_ad`)
	s.Maintenance(ctx, func(tx *sql.Tx) error {
		_, err := tx.Exec(`DELETE FROM redactions; DELETE FROM files; DELETE FROM errors; DELETE FROM session_digests; DELETE FROM events`)
		return err
	})
	if err := s.CheckIntegrity(ctx); err == nil {
		t.Fatal("orphan FTS rows not detected")
	}
}
