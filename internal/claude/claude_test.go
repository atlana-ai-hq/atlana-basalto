package claude

import (
	"os"
	"strings"
	"testing"
	"time"
)

var now = time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)

func fixture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile("../../testdata/claude/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestFixturesMapToKinds(t *testing.T) {
	cases := []struct {
		file, kind, tool, text string
	}{
		{"session_start.json", "session_start", "", "startup"},
		{"session_end.json", "session_end", "", "other"},
		{"user_prompt_submit.json", "prompt", "", "Do exactly these steps: 1) Read notes.txt. 2) Edit notes.txt replacing hello with olá. 3) Write a new file b.txt containing 'x'. 4) Run the bash command: ls does-not-exist. Then reply 'done'."},
		{"post_tool_use_read.json", "file_touch", "Read", "/home/user/project/notes.txt"},
		{"post_tool_use_edit.json", "file_touch", "Edit", "/home/user/project/notes.txt"},
		{"post_tool_use_write.json", "file_touch", "Write", "/home/user/project/b.txt"},
		{"post_tool_use_failure.json", "error", "Bash", "Exit code 1\nls: does-not-exist: No such file or directory"},
	}
	for _, c := range cases {
		recs, err := Normalize(fixture(t, c.file), now)
		if err != nil || len(recs) != 1 {
			t.Fatalf("%s: %v %v", c.file, recs, err)
		}
		r := recs[0]
		if r.Kind != c.kind || r.ToolName != c.tool || r.Text != c.text {
			t.Errorf("%s: got kind=%q tool=%q text=%q", c.file, r.Kind, r.ToolName, r.Text)
		}
		if r.Agent != "claude" || r.SessionExt != "00000000-0000-4000-8000-000000000001" ||
			r.ProjectPath != "/home/user/project" || r.TS != "2026-12-07T10:00:00Z" {
			t.Errorf("%s: session fields %+v", c.file, r)
		}
	}
}

func TestFileTouchMetadata(t *testing.T) {
	for file, op := range map[string]string{"post_tool_use_read.json": "read", "post_tool_use_edit.json": "edit", "post_tool_use_write.json": "write"} {
		recs, _ := Normalize(fixture(t, file), now)
		f := recs[0].Files
		if len(f) != 1 || f[0].Op != op {
			t.Errorf("%s: files = %+v", file, f)
		}
		if !strings.Contains(recs[0].Payload, `"tool_use_id":"toolu_`) || !strings.Contains(recs[0].Payload, `"prompt_id"`) {
			t.Errorf("%s: payload = %s", file, recs[0].Payload)
		}
	}
}

func TestErrorMetadata(t *testing.T) {
	recs, _ := Normalize(fixture(t, "post_tool_use_failure.json"), now)
	e := recs[0].Error
	if e == nil || e.ToolName != "Bash" || e.ExitCode == nil || *e.ExitCode != 1 {
		t.Fatalf("error = %+v", e)
	}
}

func TestStopIsNotRecorded(t *testing.T) {
	if recs, err := Normalize(fixture(t, "stop.json"), now); err != nil || len(recs) != 0 {
		t.Errorf("stop: %v %v", recs, err)
	}
}

func TestToolOutputDropped(t *testing.T) {
	raw := []byte(`{"session_id":"s","hook_event_name":"PostToolUse","tool_name":"Read",
		"tool_input":{"file_path":"/p/a.go"},"tool_response":{"content":"SECRET FILE BODY"}}`)
	recs, err := Normalize(raw, now)
	if err != nil || len(recs) != 1 {
		t.Fatal(recs, err)
	}
	r := recs[0]
	for _, s := range []string{r.Text, r.Payload} {
		if strings.Contains(s, "SECRET FILE BODY") {
			t.Errorf("tool output kept: %q", s)
		}
	}
}

func TestNonFileToolsIgnored(t *testing.T) {
	raw := []byte(`{"session_id":"s","hook_event_name":"PostToolUse","tool_name":"Bash","tool_input":{"command":"ls"}}`)
	if recs, _ := Normalize(raw, now); len(recs) != 0 {
		t.Errorf("bash success recorded: %v", recs)
	}
}

func TestMalformed(t *testing.T) {
	for _, raw := range []string{"", "not json", `{"hook_event_name":"Stop"}`, `[1,2]`} {
		if _, err := Normalize([]byte(raw), now); err == nil {
			t.Errorf("%q: want error", raw)
		}
	}
}
