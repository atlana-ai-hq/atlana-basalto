package recorder

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

// onDisk reports which files next to the DB (and in the spool) hold b.
func onDisk(t *testing.T, rc *Recorder, b string) []string {
	t.Helper()
	var out []string
	filepath.Walk(filepath.Dir(rc.DBPath), func(p string, fi os.FileInfo, err error) error {
		if err == nil && !fi.IsDir() {
			if data, _ := os.ReadFile(p); bytes.Contains(bytes.ToLower(data), bytes.ToLower([]byte(b))) {
				out = append(out, filepath.Base(p))
			}
		}
		return nil
	})
	return out
}

// A secret can sit in any field, not only in the text.
func TestSecretsInMetadataNeverReachDisk(t *testing.T) {
	const dir = `/w/` + ghToken + `/app`
	feed := func(t *testing.T, rc *Recorder) {
		for _, e := range []string{
			`{"session_id":"s-` + ghToken + `","cwd":"` + dir + `","hook_event_name":"PostToolUse","tool_name":"Edit","tool_input":{"file_path":"` + dir + `/a.go"},"tool_use_id":"` + ghToken + `"}`,
			`{"session_id":"s1","cwd":"` + dir + `","hook_event_name":"PostToolUseFailure","tool_name":"mcp__` + ghToken + `","error":"boom"}`,
		} {
			if _, err := rc.RecordHook(ctx, []byte(e)); err != nil {
				t.Fatal(err)
			}
		}
		// No session id: the folder becomes part of it.
		if _, err := rc.RecordAtlana(ctx, []byte(`{"event":"post_tool","agent":"cursor","tool":"edit","path":"b.go","cwd":"`+dir+`","ts":"`+ghToken+`"}`)); err != nil {
			t.Fatal(err)
		}
		if _, err := rc.RecordDecision(ctx, "claude", "s1", "", "x/"+ghToken, "a decision"); err != nil {
			t.Fatal(err)
		}
	}
	t.Run("log", func(t *testing.T) {
		rc := newRec(t)
		feed(t, rc)
		if n := count(t, rc, `SELECT count(*) FROM events`); n != 4 {
			t.Fatalf("events = %d", n)
		}
		if in := onDisk(t, rc, ghToken); len(in) > 0 {
			t.Errorf("secret in %v", in)
		}
		for _, f := range []string{"text", "project_path", "session", "tool_name", "files.path", "payload"} {
			if count(t, rc, `SELECT count(*) FROM redactions WHERE rule = 'github_token' AND field = '`+f+`'`) == 0 {
				t.Errorf("no audit row for %s", f)
			}
		}
	})
	t.Run("spool", func(t *testing.T) {
		rc := newRec(t)
		if _, err := rc.RecordHook(ctx, prompt("s0", "creates the log")); err != nil {
			t.Fatal(err)
		}
		unlock := lock(t, rc.DBPath)
		defer unlock()
		feed(t, rc)
		if files, _ := filepath.Glob(filepath.Join(rc.SpoolDir, "*.json")); len(files) != 4 {
			t.Fatalf("spool files = %d", len(files))
		}
		if in := onDisk(t, rc, ghToken); len(in) > 0 {
			t.Errorf("secret in %v", in)
		}
	})
}

// A failed edit quotes the text it looked for, in any shape.
func TestErrorsAboutSecretsFilesKeepNoMessage(t *testing.T) {
	const value = "plain-canary-value"
	rc := newRec(t)
	for _, e := range []string{
		`{"session_id":"s","hook_event_name":"PostToolUseFailure","tool_name":"Edit","tool_input":{"file_path":"/p/.env"},"tool_use_id":"1","error":"String to replace not found: ` + value + `"}`,
		`{"session_id":"s","hook_event_name":"PostToolUseFailure","tool_name":"Grep","tool_input":{"path":"/p/prod.env"},"tool_use_id":"2","error":"` + value + `"}`,
	} {
		if _, err := rc.RecordHook(ctx, []byte(e)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := rc.RecordAtlana(ctx, []byte(`{"event":"post_tool_failure","agent":"codex","tool":"edit","path":".ssh/config","session_id":"s","error":"`+value+`"}`)); err != nil {
		t.Fatal(err)
	}
	if n := count(t, rc, `SELECT count(*) FROM errors WHERE message LIKE '%not recorded%'`); n != 3 {
		t.Errorf("errors = %d, want 3", n)
	}
	if in := onDisk(t, rc, value); len(in) > 0 {
		t.Errorf("value in %v", in)
	}
}
