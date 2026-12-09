package atlana

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/atlana-ai-hq/atlana-basalto/internal/store"
)

var now = time.Date(2026, 12, 8, 10, 30, 15, 500, time.UTC)

// Fixtures in testdata/atlana were captured from `atlana hook dispatch`
// (atlana v0.1.18) with a hook that saves its stdin.
func fixture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "..", "testdata", "atlana", name+".json"))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestCapturedClaudeEvents(t *testing.T) {
	recs, err := Normalize(fixture(t, "claude-prompt_submit"), now)
	if err != nil || len(recs) != 1 || recs[0].Kind != "prompt" || recs[0].Text != "use sqlite with WAL" || recs[0].SessionExt != "c-1" || recs[0].Agent != "claude" {
		t.Fatalf("prompt %+v %v", recs, err)
	}
	recs, _ = Normalize(fixture(t, "claude-post_tool"), now)
	if len(recs) != 1 || recs[0].Kind != "file_touch" || recs[0].Text != "/p/internal/a.go" || recs[0].Files[0].Op != "edit" || recs[0].ToolName != "Edit" {
		t.Fatalf("file %+v", recs)
	}
	recs, _ = Normalize(fixture(t, "claude-post_tool_failure"), now)
	if len(recs) != 1 || recs[0].Kind != "error" || recs[0].Error.ExitCode == nil || *recs[0].Error.ExitCode != 1 || recs[0].ToolName != "Bash" {
		t.Fatalf("error %+v", recs)
	}
	recs, _ = Normalize(fixture(t, "claude-session_end"), now)
	if len(recs) != 1 || recs[0].Kind != "session_end" {
		t.Fatalf("end %+v", recs)
	}
}

func TestCapturedAntigravityEvents(t *testing.T) {
	recs, err := Normalize(fixture(t, "antigravity-post_tool"), now)
	if err != nil || len(recs) != 1 || recs[0].Agent != "antigravity" || recs[0].SessionExt != "g-7" || recs[0].Text != "/q/main.go" || recs[0].ToolName != "edit_file" {
		t.Fatalf("%+v %v", recs, err)
	}
	if recs, _ := Normalize(fixture(t, "antigravity-session_start"), now); len(recs) != 1 || recs[0].Kind != "session_start" {
		t.Fatalf("%+v", recs)
	}
}

// Cursor fixtures are normalized Atlana events (agent=cursor) as Station ADR 0023
// emits them. Cursor often omits timestamps; the recorder stamps (ADR 13 / errors-edge-cases).
func TestCapturedCursorEvents(t *testing.T) {
	cases := []struct {
		name  string
		kind  string
		check func(*testing.T, []store.Record)
	}{
		{"cursor-session_start", "session_start", func(t *testing.T, recs []store.Record) {
			if recs[0].Agent != "cursor" || recs[0].SessionExt != "conv-1" {
				t.Fatalf("%+v", recs[0])
			}
		}},
		{"cursor-prompt_submit", "prompt", func(t *testing.T, recs []store.Record) {
			if recs[0].Text != "add cursor hooks to the pack" || recs[0].TS != now.Format(time.RFC3339Nano) {
				t.Fatalf("stamp/prompt %+v", recs[0])
			}
		}},
		{"cursor-post_tool", "file_touch", func(t *testing.T, recs []store.Record) {
			if recs[0].Files[0].Op != "write" || recs[0].ToolName != "Write" || !strings.HasSuffix(recs[0].Text, "atlana.yaml") {
				t.Fatalf("%+v", recs[0])
			}
		}},
		{"cursor-post_tool_failure", "error", func(t *testing.T, recs []store.Record) {
			if recs[0].Error == nil || recs[0].Error.Message != "Command timed out after 30s" || recs[0].ToolName != "Shell" {
				t.Fatalf("%+v", recs[0])
			}
		}},
	}
	for _, c := range cases {
		recs, err := Normalize(fixture(t, c.name), now)
		if err != nil || len(recs) != 1 || recs[0].Kind != c.kind {
			t.Fatalf("%s: %+v %v", c.name, recs, err)
		}
		c.check(t, recs)
	}
	// stop (and Cursor afterAgentResponse, which Station does not map) store nothing.
	if recs, err := Normalize(fixture(t, "cursor-stop"), now); err != nil || len(recs) != 0 {
		t.Fatalf("stop must not record: %+v %v", recs, err)
	}
	if recs, err := Normalize([]byte(`{"event":"afterAgentResponse","agent":"cursor","prompt":"long agent reply","session_id":"conv-1"}`), now); err != nil || len(recs) != 0 {
		t.Fatalf("unmapped afterAgentResponse must not record: %+v %v", recs, err)
	}
}

func TestMissingSessionTimestampAndSkips(t *testing.T) {
	recs, _ := Normalize([]byte(`{"event":"prompt_submit","agent":"codex","prompt":"hi","cwd":"/w"}`), now)
	if recs[0].SessionExt != "codex:/w:2026-12-08" || recs[0].TS != now.Format(time.RFC3339Nano) || !strings.Contains(recs[0].Payload, `"ordinal":"2026-12-08T10:30:15Z"`) {
		t.Fatalf("grouping/stamp: %+v", recs[0])
	}
	recs, _ = Normalize([]byte(`{"event":"prompt_submit","agent":"x","prompt":"hi","session_id":"s","ts":"2026-12-01T09:00:00Z"}`), now)
	if recs[0].TS != "2026-12-01T09:00:00Z" {
		t.Errorf("agent ts not used: %s", recs[0].TS)
	}
	for _, in := range []string{
		`{"event":"pre_tool","agent":"claude","session_id":"s"}`,
		`{"event":"stop","agent":"claude","session_id":"s"}`,
		`{"event":"post_tool","agent":"claude","tool":"shell","command":"ls","session_id":"s"}`,
		`{"event":"post_tool","agent":"claude","tool":"edit","session_id":"s"}`,
		`{"event":"prompt_submit","agent":"claude","session_id":"s"}`,
	} {
		if recs, err := Normalize([]byte(in), now); err != nil || len(recs) != 0 {
			t.Errorf("%s: %+v %v", in, recs, err)
		}
	}
	for _, in := range []string{`not json`, `{"agent":"claude"}`, `{"event":"stop"}`} {
		if _, err := Normalize([]byte(in), now); !errors.Is(err, ErrMalformed) {
			t.Errorf("%s: %v", in, err)
		}
	}
}
