package store

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

const secretWord = "Zqx-Secret-99"

// seedSession records n events; event i says "<ext> word<i>", and each one
// has a file, an error and a redaction.
func seedSession(t *testing.T, s *Store, ext string, from, n int) int64 {
	t.Helper()
	for i := from; i < from+n; i++ {
		r := Record{Namespace: "shared", Agent: "claude", Source: "hook", SessionExt: ext, ProjectPath: "/p/" + ext,
			TS: fmt.Sprintf("2026-12-07T00:00:%02dZ", i), Kind: "prompt", Text: fmt.Sprintf("%s word%d", ext, i),
			DedupeKey: fmt.Sprint(i), Files: []File{{Path: "/f", Op: "read"}},
			Error:      &ErrorInfo{Signature: "sig", Message: "boom"},
			Redactions: []Redaction{{Field: "text", Rule: "jwt", Count: 1}}}
		if _, err := s.Insert(ctx, r); err != nil {
			t.Fatal(err)
		}
	}
	var id int64
	if err := s.DB.QueryRow(`SELECT id FROM sessions WHERE external_id = ?`, ext).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

// dump is every row that holds or describes recorded history.
func dump(t *testing.T, s *Store) map[string]int {
	t.Helper()
	m := map[string]int{}
	for _, tb := range []string{"sessions", "events", "files", "errors", "redactions", "session_digests", "events_fts_docsize", "meta"} {
		var n int
		if err := s.DB.QueryRow(`SELECT count(*) FROM ` + tb).Scan(&n); err != nil {
			t.Fatal(err)
		}
		m[tb] = n
	}
	return m
}

func lastSeq(t *testing.T, s *Store, sid int64) (n int64) {
	t.Helper()
	if err := s.DB.QueryRow(`SELECT coalesce(max(seq), 0) FROM events WHERE session_id = ?`, sid).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestPurgeOneSession(t *testing.T) {
	s := newStore(t)
	a := seedSession(t, s, "aaa", 1, 3)
	seedSession(t, s, "bbb", 1, 2)
	res, err := s.Purge(ctx, PurgeOptions{Targets: []Target{{Session: a}}})
	if err != nil {
		t.Fatal(err)
	}
	if res.Sessions != 1 || res.Events != 3 || len(res.Removed) != 1 || res.Removed[0].Project != "/p/aaa" {
		t.Fatalf("%+v", res)
	}
	if got := sessionsIn(t, s); got["aaa"] || !got["bbb"] {
		t.Fatalf("left: %v", got)
	}
	if ftsHits(t, s, "aaa") != 0 || ftsHits(t, s, "bbb") != 2 {
		t.Fatal("wrong search rows")
	}
	d := dump(t, s)
	if d["files"] != 2 || d["errors"] != 2 || d["redactions"] != 2 || d["session_digests"] != 1 {
		t.Fatalf("child rows: %v", d)
	}
	mustIntegrity(t, s)
}

func TestPurgeOneEventRebuildsTheSummary(t *testing.T) {
	s := newStore(t)
	a := seedSession(t, s, "aaa", 1, 3)
	res, err := s.Purge(ctx, PurgeOptions{Targets: []Target{{a, 1}, {a, 1}}}) // named twice
	if err != nil {
		t.Fatal(err)
	}
	if res.Sessions != 0 || res.Events != 1 || len(res.Removed) != 1 {
		t.Fatalf("%+v", res)
	}
	d, ok, err := LoadDigest(ctx, s.DB, a)
	if err != nil || !ok || d.NEvents != 2 || d.NErrors != 2 || d.Title != "aaa word2" || strings.Contains(d.FirstPrompt, "word1") {
		t.Fatalf("summary still has the removed event: %+v %v %v", d, ok, err)
	}
	if ftsHits(t, s, "word1") != 0 || ftsHits(t, s, "word2") != 1 {
		t.Fatal("wrong search rows")
	}
	if c := dump(t, s); c["files"] != 2 || c["errors"] != 2 || c["redactions"] != 2 {
		t.Fatalf("child rows: %v", c)
	}
	mustIntegrity(t, s)
}

func TestPurgeEventOfAPurgedSessionCountsOnce(t *testing.T) {
	s := newStore(t)
	a := seedSession(t, s, "aaa", 1, 3)
	for _, ts := range [][]Target{{{a, 2}, {Session: a}}, {{Session: a}, {a, 2}}} {
		res, err := s.Purge(ctx, PurgeOptions{Targets: ts, DryRun: true})
		if err != nil || res.Sessions != 1 || res.Events != 3 {
			t.Fatalf("%v: %+v %v", ts, res, err)
		}
	}
}

func TestPurgeIsAllOrNothing(t *testing.T) {
	s := newStore(t)
	a := seedSession(t, s, "aaa", 1, 3)
	before := dump(t, s)
	for _, ts := range [][]Target{{{Session: a}, {Session: 99}}, {{a, 1}, {a, 99}}, {{a, 1}, {99, 1}}} {
		res, err := s.Purge(ctx, PurgeOptions{Targets: ts})
		if err == nil || !strings.Contains(err.Error(), "99") || !reflect.DeepEqual(res, PurgeResult{}) {
			t.Fatalf("%v: %+v %v", ts, res, err)
		}
		if got := dump(t, s); !reflect.DeepEqual(got, before) {
			t.Fatalf("%v changed the log: %v, was %v", ts, got, before)
		}
	}
	if _, err := s.Purge(ctx, PurgeOptions{Namespace: "shared", Targets: []Target{{Session: a}}}); err == nil {
		t.Fatal("a target and a namespace were accepted together")
	}
}

func TestPurgeDryRunChangesNothing(t *testing.T) {
	s := newStore(t)
	a := seedSession(t, s, "aaa", 1, 3)
	seedAged(t, s, "shared", "old", 91)
	before := dump(t, s)
	for name, o := range map[string]PurgeOptions{
		"session":   {Targets: []Target{{Session: a}}},
		"event":     {Targets: []Target{{a, 3}}},
		"retention": {Now: purgeNow},
		"namespace": {Namespace: "shared", All: true},
	} {
		o.DryRun = true
		res, err := s.Purge(ctx, o)
		if err != nil || res.Events == 0 {
			t.Fatalf("%s: %+v %v", name, res, err)
		}
		if got := dump(t, s); !reflect.DeepEqual(got, before) {
			t.Fatalf("%s changed the log: %v, was %v", name, got, before)
		}
	}
	if _, err := s.DB.Exec(`DELETE FROM events`); !IsImmutable(err) {
		t.Fatalf("events aren't protected after a dry run: %v", err)
	}
}

// An old citation must never point to something recorded later.
func TestPurgedNumbersAreNotReused(t *testing.T) {
	s := newStore(t)
	a := seedSession(t, s, "aaa", 1, 3)
	if _, err := s.Purge(ctx, PurgeOptions{Targets: []Target{{a, 3}, {a, 2}}}); err != nil {
		t.Fatal(err)
	}
	seedSession(t, s, "aaa", 4, 1)
	if n := lastSeq(t, s, a); n != 4 {
		t.Fatalf("the next event is %d, want 4", n)
	}
	if _, err := s.Purge(ctx, PurgeOptions{Targets: []Target{{a, 1}}}); err != nil {
		t.Fatal(err)
	}
	if _, seq, err := s.AppendEvent(ctx, Event{SessionID: a, TS: "2026-12-08T00:00:00Z", Kind: "prompt", Text: "x", DedupeKey: "x"}); err != nil || seq != 5 {
		t.Fatalf("seq %d %v, want 5", seq, err)
	}
	b := seedSession(t, s, "bbb", 1, 1)
	if _, err := s.Purge(ctx, PurgeOptions{Targets: []Target{{Session: b}}}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Purge(ctx, PurgeOptions{Targets: []Target{{Session: a}}}); err != nil { // lower: must not lower the mark
		t.Fatal(err)
	}
	// The same live session records again: a new number, so repeating the purge fails.
	if again := seedSession(t, s, "bbb", 2, 1); again <= b {
		t.Fatalf("session number %d used again (%d)", b, again)
	}
	if _, err := s.Purge(ctx, PurgeOptions{Targets: []Target{{Session: b}}}); err == nil {
		t.Fatal("repeating a purge removed something else")
	}
	var left int
	s.DB.QueryRow(`SELECT count(*) FROM meta WHERE key LIKE 'last_purged_seq:%'`).Scan(&left)
	if left != 0 {
		t.Fatalf("%d notes left about sessions that are gone", left)
	}
	// Retention and --all keep numbers too.
	if _, err := s.Purge(ctx, PurgeOptions{Namespace: "shared", All: true}); err != nil {
		t.Fatal(err)
	}
	if c := seedSession(t, s, "ccc", 1, 1); c <= b+1 {
		t.Fatalf("session number %d used again after --all", c)
	}
}

// copies counts text in the database files, in any case: the index stores
// words in lower case.
func copies(t *testing.T, path, text string) (n int) {
	t.Helper()
	for _, suffix := range []string{"", "-wal", "-shm"} {
		b, err := os.ReadFile(path + suffix)
		if err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
		n += bytes.Count(bytes.ToLower(b), []byte(strings.ToLower(text)))
	}
	return n
}

func TestCleanLeavesNoTextInTheFiles(t *testing.T) {
	path := filepath.Join(t.TempDir(), "b", "basalto.db")
	s, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	a := seedSession(t, s, "aaa", 1, 40)
	r := Record{Namespace: "shared", Agent: "claude", Source: "hook", SessionExt: "aaa", TS: "2026-12-07T00:01:00Z", Kind: "error",
		Text: "password " + secretWord, Payload: `{"x":"` + secretWord + `"}`, DedupeKey: "k",
		Files: []File{{Path: "/" + secretWord, Op: "read"}}, Error: &ErrorInfo{Signature: "s", Message: secretWord}}
	if _, err := s.Insert(ctx, r); err != nil {
		t.Fatal(err)
	}
	seedSession(t, s, "bbb", 1, 40)
	reader, err := OpenReadOnly(ctx, path) // an agent's MCP server stays open meanwhile
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	if copies(t, path, secretWord) == 0 || copies(t, path, "zqx") == 0 {
		t.Fatal("the test doesn't see the text before the purge")
	}
	if _, err := s.Purge(ctx, PurgeOptions{Targets: []Target{{a, 41}}}); err != nil {
		t.Fatal(err)
	}
	if err := s.Clean(ctx); err != nil {
		t.Fatal(err)
	}
	if n := copies(t, path, secretWord) + copies(t, path, "zqx"); n != 0 {
		t.Fatalf("%d copies left in the files", n)
	}
	mustIntegrity(t, s)
	if ftsHits(t, s, "bbb") != 40 {
		t.Fatal("the rest of the log was damaged")
	}
	var n int
	if err := reader.DB.QueryRow(`SELECT count(*) FROM events`).Scan(&n); err != nil || n != 80 {
		t.Fatalf("the open reader sees %d events, %v", n, err)
	}
}

func TestCleanSaysWhenAReaderIsInTheWay(t *testing.T) {
	path := filepath.Join(t.TempDir(), "b", "basalto.db")
	s, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	seedSession(t, s, "aaa", 1, 3)
	reader, err := OpenReadOnly(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	rows, err := reader.DB.Query(`SELECT text FROM events`)
	if err != nil {
		t.Fatal(err)
	}
	rows.Next() // holds a snapshot
	if err := s.Clean(ctx); !IsBusy(err) {
		t.Fatalf("Clean with a reader in the way: %v", err)
	}
	rows.Close()
	if err := s.Clean(ctx); err != nil {
		t.Fatalf("Clean again: %v", err)
	}
}

func TestParseTargets(t *testing.T) {
	if g, err := ParseSession("12"); err != nil || g != (Target{Session: 12}) {
		t.Fatal(g, err)
	}
	if g, err := ParseEvent("12:5"); err != nil || g != (Target{12, 5}) || g.Flag() != "--event 12:5" {
		t.Fatal(g, err)
	}
	for _, bad := range []string{"", "0", "-1", "+1", "01", "1:2", "abc", " 1", "1.5", "99999999999999999999"} {
		if _, err := ParseSession(bad); err == nil {
			t.Errorf("session %q accepted", bad)
		}
	}
	for _, bad := range []string{"", "12", "12:", ":5", "12:0", "0:5", "12:5:1", "[12:5]", "12:5-7", "a:b"} {
		if _, err := ParseEvent(bad); err == nil {
			t.Errorf("event %q accepted", bad)
		}
	}
}
