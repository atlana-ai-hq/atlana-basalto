package recorder

import (
	"bytes"
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	_ "modernc.org/sqlite"
)

var ctx = context.Background()

const ghToken = "ghp_" + "abcdefghijklmnopqrstuvwxyzABCDEFGHIJ"

func newRec(t *testing.T) *Recorder {
	t.Helper()
	rc := New(filepath.Join(t.TempDir(), "basalto", "basalto.db"), "")
	tick := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	rc.Now = func() time.Time { tick = tick.Add(time.Second); return tick }
	return rc
}

func fixture(t *testing.T, name string) []byte {
	b, err := os.ReadFile("../../testdata/claude/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func count(t *testing.T, rc *Recorder, q string, args ...any) int {
	t.Helper()
	db, err := sql.Open("sqlite", rc.DBPath)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var n int
	if err := db.QueryRow(q, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func prompt(session, text string) []byte {
	return []byte(`{"session_id":"` + session + `","cwd":"/p","hook_event_name":"UserPromptSubmit","prompt":` + quote(text) + `}`)
}

func quote(s string) string {
	b := bytes.ReplaceAll([]byte(s), []byte(`\`), []byte(`\\`))
	b = bytes.ReplaceAll(b, []byte(`"`), []byte(`\"`))
	b = bytes.ReplaceAll(b, []byte("\n"), []byte(`\n`))
	return `"` + string(b) + `"`
}

func TestMalformedWritesNothing(t *testing.T) {
	rc := newRec(t)
	if _, err := rc.RecordHook(ctx, []byte("{nope")); err == nil {
		t.Fatal("want error")
	}
	if _, err := os.Stat(rc.DBPath); !os.IsNotExist(err) {
		t.Errorf("db created for malformed payload: %v", err)
	}
	if _, err := os.Stat(rc.SpoolDir); !os.IsNotExist(err) {
		t.Errorf("spool created for malformed payload")
	}
}

func TestAllFixturesEndToEnd(t *testing.T) {
	rc := newRec(t)
	for _, f := range []string{"session_start.json", "user_prompt_submit.json", "post_tool_use_read.json", "post_tool_use_edit.json", "post_tool_use_write.json", "post_tool_use_failure.json", "stop.json", "session_end.json"} {
		if _, err := rc.RecordHook(ctx, fixture(t, f)); err != nil {
			t.Fatalf("%s: %v", f, err)
		}
	}
	if n := count(t, rc, `SELECT count(*) FROM events`); n != 7 {
		t.Errorf("events = %d, want 7 (stop is not recorded)", n)
	}
	if n := count(t, rc, `SELECT count(*) FROM files`); n != 3 {
		t.Errorf("files = %d", n)
	}
	if n := count(t, rc, `SELECT count(*) FROM errors WHERE tool_name = 'Bash' AND exit_code = 1
		AND signature = 'ls: does-not-exist: no such file or directory'`); n != 1 {
		t.Errorf("errors = %d", n)
	}
	if n := count(t, rc, `SELECT count(*) FROM sessions WHERE ended_at IS NOT NULL`); n != 1 {
		t.Errorf("session not ended")
	}
	if n := count(t, rc, `SELECT count(*) FROM events WHERE seq BETWEEN 1 AND 7`); n != 7 {
		t.Errorf("seqs not 1..7")
	}
}

func TestDuplicateYieldsOneEventAndSharedSession(t *testing.T) {
	rc := newRec(t)
	raw := fixture(t, "user_prompt_submit.json")
	rc.RecordHook(ctx, raw)
	res, err := rc.RecordHook(ctx, raw)
	if err != nil || res.Duplicates != 1 {
		t.Fatalf("second: %+v %v", res, err)
	}
	if n := count(t, rc, `SELECT count(*) FROM events`); n != 1 {
		t.Errorf("events = %d", n)
	}
	if n := count(t, rc, `SELECT count(*) FROM sessions WHERE namespace = 'shared' AND agent = 'claude'
		AND external_id = '00000000-0000-4000-8000-000000000001' AND project_path = '/home/user/project'`); n != 1 {
		t.Errorf("session row missing")
	}
}

func TestSamePromptTwiceWithDifferentPromptIDsKeepsBoth(t *testing.T) {
	rc := newRec(t)
	for _, id := range []string{"p1", "p2", "p2"} {
		rc.RecordHook(ctx, []byte(`{"session_id":"s1","prompt_id":"`+id+`","hook_event_name":"UserPromptSubmit","prompt":"run the tests"}`))
	}
	if n := count(t, rc, `SELECT count(*) FROM events`); n != 2 {
		t.Errorf("events = %d, want 2 (p2 re-delivered once)", n)
	}
}

func TestNamespaceOverride(t *testing.T) {
	rc := newRec(t)
	rc.Namespace = "moon:ui"
	rc.RecordHook(ctx, prompt("s1", "hello"))
	if n := count(t, rc, `SELECT count(*) FROM sessions WHERE namespace = 'moon:ui'`); n != 1 {
		t.Error("namespace not applied")
	}
}

func TestRedactionBeforeInsert(t *testing.T) {
	rc := newRec(t)
	rc.RecordHook(ctx, prompt("s1", "use GITHUB_TOKEN="+ghToken+" please"))
	rc.RecordHook(ctx, []byte(`{"session_id":"s1","hook_event_name":"PostToolUseFailure","tool_name":"Bash",
		"error":"Exit code 128\nfatal: could not read from https://celo:`+ghToken+`@github.com/x"}`))
	if n := count(t, rc, `SELECT count(*) FROM redactions WHERE rule = 'github_token' AND count = 1`); n != 3 {
		t.Errorf("redaction audit rows = %d, want 3 (prompt text, error text, error.message)", n)
	}
	// The value must be nowhere on disk: DB, WAL, or spool.
	files, _ := filepath.Glob(filepath.Join(filepath.Dir(rc.DBPath), "*"))
	for _, f := range files {
		b, _ := os.ReadFile(f)
		if bytes.Contains(b, []byte(ghToken)) {
			t.Errorf("secret on disk in %s", filepath.Base(f))
		}
	}
}

func TestLargeEventTruncated(t *testing.T) {
	rc := newRec(t)
	rc.RecordHook(ctx, prompt("s1", strings.Repeat("a", 20000)))
	if n := count(t, rc, `SELECT count(*) FROM events WHERE truncated = 1 AND length(text) <= 8192`); n != 1 {
		t.Error("not truncated")
	}
}

// lock holds a write lock on the DB until the returned func is called.
func lock(t *testing.T, path string) func() {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(`BEGIN IMMEDIATE`); err != nil {
		t.Fatal(err)
	}
	return func() { db.Exec(`ROLLBACK`); db.Close() }
}

func TestLockSpoolDrain(t *testing.T) {
	rc := newRec(t)
	rc.RecordHook(ctx, prompt("s1", "first")) // creates the DB
	unlock := lock(t, rc.DBPath)

	start := time.Now()
	for _, p := range []string{"second", "third"} {
		res, err := rc.RecordHook(ctx, prompt("s1", p))
		if err != nil || res.Spooled != 1 {
			t.Fatalf("%s: %+v %v", p, res, err)
		}
	}
	if d := time.Since(start); d > time.Second {
		t.Errorf("spooling took %v", d)
	}
	spooled, _ := filepath.Glob(filepath.Join(rc.SpoolDir, "*.json"))
	if len(spooled) != 2 {
		t.Fatalf("spool files = %d", len(spooled))
	}
	for _, f := range spooled {
		if fi, _ := os.Stat(f); fi.Mode().Perm() != 0o600 {
			t.Errorf("%s mode %o", f, fi.Mode().Perm())
		}
	}
	unlock()

	res, err := rc.RecordHook(ctx, prompt("s1", "fourth"))
	if err != nil || res.Drained != 2 || res.Inserted != 1 {
		t.Fatalf("drain: %+v %v", res, err)
	}
	if left, _ := filepath.Glob(filepath.Join(rc.SpoolDir, "*")); len(left) != 0 {
		t.Errorf("spool not empty: %v", left)
	}
	db, _ := sql.Open("sqlite", rc.DBPath)
	defer db.Close()
	rows, _ := db.Query(`SELECT text FROM events ORDER BY seq`)
	var got []string
	for rows.Next() {
		var s string
		rows.Scan(&s)
		got = append(got, s)
	}
	if strings.Join(got, ",") != "first,second,third,fourth" {
		t.Errorf("order = %v", got)
	}
}

func TestDecision(t *testing.T) {
	rc := newRec(t)
	res, err := rc.RecordDecision(ctx, "claude", "s1", "", "", "Use FTS5 before embeddings")
	if err != nil || res.Inserted != 1 {
		t.Fatal(res, err)
	}
	if n := count(t, rc, `SELECT count(*) FROM events e JOIN sessions s ON s.id = e.session_id
		WHERE e.kind = 'decision' AND s.external_id = 's1' AND s.namespace = 'shared'`); n != 1 {
		t.Error("decision missing")
	}
	if _, err := newRec(t).RecordDecision(ctx, "claude", "", "", "", "x"); err == nil {
		t.Error("want error without session on an empty log")
	}
	if _, err := rc.RecordDecision(ctx, "claude", "s1", "", "", "  "); err == nil {
		t.Error("want error without text")
	}
}

func TestKeyedDecision(t *testing.T) {
	rc := newRec(t)
	if _, err := rc.RecordDecision(ctx, "claude", "s1", "", " Brand  Color ", "teal, token ghp_abcdefghijklmnopqrstuvwxyz0123456789"); err != nil {
		t.Fatal(err)
	}
	if n := count(t, rc, `SELECT count(*) FROM events WHERE kind = 'decision'
		AND json_extract(payload, '$.fact') = 'brand.color' AND text NOT LIKE '%ghp_%'`); n != 1 {
		t.Error("key not normalized into the payload, or secret not redacted")
	}
	// No --session: joins the session with the latest event (Cursor, Codex).
	if _, err := rc.RecordHook(ctx, []byte(`{"hook_event_name":"UserPromptSubmit","session_id":"s2","prompt":"hi","cwd":"/p"}`)); err != nil {
		t.Fatal(err)
	}
	if _, err := rc.RecordDecision(ctx, "ignored", "", "", "", "use pnpm"); err != nil {
		t.Fatal(err)
	}
	if n := count(t, rc, `SELECT count(*) FROM events e JOIN sessions s ON s.id = e.session_id
		WHERE e.kind = 'decision' AND s.external_id = 's2' AND s.agent = 'claude'
		AND json_extract(e.payload, '$.fact') IS NULL`); n != 1 {
		t.Error("unkeyed decision without session should join s2")
	}
}

func TestNormalizeKey(t *testing.T) {
	for in, want := range map[string]string{"Brand Color": "brand.color", "db/engine": "db.engine", " a..b ": "a.b", "": ""} {
		if got := NormalizeKey(in); got != want {
			t.Errorf("NormalizeKey(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestSignatureSkipsExitCodeLine(t *testing.T) {
	if got := Signature("Exit code 1\nls: x: No such file"); got != "ls: x: no such file" {
		t.Errorf("got %q", got)
	}
	if got := Signature("Exit code 2"); got != "exit code N" {
		t.Errorf("only exit line: got %q", got)
	}
}

func TestSignature(t *testing.T) {
	a := Signature("open /tmp/x123: no such file (pid 4567)\nmore")
	b := Signature("open /tmp/x999: no such file (pid 1)")
	if a != b {
		t.Errorf("%q != %q", a, b)
	}
}
