// Package fixtures guards the Claude Code hook payload fixtures in testdata/claude.
package fixtures

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestClaudeFixtures(t *testing.T) {
	want := map[string]bool{"SessionStart": false, "SessionEnd": false, "UserPromptSubmit": false, "PostToolUse": false, "Stop": false}
	files, _ := filepath.Glob("../../testdata/claude/*.json")
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		var p map[string]any
		if err := json.Unmarshal(b, &p); err != nil {
			t.Fatalf("%s: %v", f, err)
		}
		if _, ok := p["tool_response"]; ok {
			t.Errorf("%s: tool output body must not be stored", f)
		}
		ev, _ := p["hook_event_name"].(string)
		want[ev] = true
	}
	for ev, seen := range want {
		if !seen {
			t.Errorf("missing fixture for %s", ev)
		}
	}
}
