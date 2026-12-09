package cli

import (
	"bytes"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
)

// mcpCall runs `basalto mcp` with args over stdio and returns the text of a
// tools/call response, the way a moon's MCP client would.
func mcpCall(t *testing.T, args []string, tool string, params map[string]any) string {
	t.Helper()
	var in bytes.Buffer
	for _, m := range []map[string]any{
		{"jsonrpc": "2.0", "id": 1, "method": "initialize", "params": map[string]any{"protocolVersion": "2025-11-25", "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "moons", "version": "test"}}},
		{"jsonrpc": "2.0", "method": "notifications/initialized"},
		{"jsonrpc": "2.0", "id": 2, "method": "tools/call", "params": map[string]any{"name": tool, "arguments": params}},
	} {
		b, _ := json.Marshal(m)
		in.Write(append(b, '\n'))
	}
	var out, errb bytes.Buffer
	if code := Run(append([]string{"mcp"}, args...), &in, &out, &errb); code != ExitOK {
		t.Fatalf("mcp %v: exit %d: %s", args, code, errb.String())
	}
	for _, line := range strings.Split(out.String(), "\n") {
		var resp struct {
			ID     int `json:"id"`
			Result struct {
				Content []struct{ Text string } `json:"content"`
			} `json:"result"`
		}
		if json.Unmarshal([]byte(line), &resp) == nil && resp.ID == 2 && len(resp.Result.Content) > 0 {
			return resp.Result.Content[0].Text
		}
	}
	t.Fatalf("no tools/call response:\n%s", out.String())
	return ""
}

// US-4 merge gate: after `basalto import moons`, each moon's MCP server (the
// arguments atlana-moons derives from its memory block) returns only what
// that moon may read; an isolated moon never sees another moon's memory.
func TestImportedMemoryIsolationEndToEnd(t *testing.T) {
	root := filepath.Join("..", "..", "testdata", "moons", "root")
	if code, out, errOut := run("import", "moons", "--root", root); code != ExitOK {
		t.Fatalf("import: %d %s %s", code, out, errOut)
	}
	// Phrases from the fixtures, one per namespace (see testdata/moons/README.md).
	content := map[string]string{
		"moon:iso": "decidimos usar SQLite",
		"moon-ui":  "custom namespace prompt",
		"shared":   "shared moon prompt",
	}
	// The flags atlana-moons' MemoryServer gives each fixture moon.
	moons := map[string]struct {
		args  []string
		reads []string
	}{
		"iso (isolated, read_from shared)": {[]string{"--write", "moon:iso", "--read", "moon:iso,shared"}, []string{"moon:iso", "shared"}},
		"custom (isolated, moon-ui)":       {[]string{"--write", "moon-ui", "--read", "moon-ui"}, []string{"moon-ui"}},
		"shr (shared)":                     {[]string{"--write", "shared", "--read", "shared"}, []string{"shared"}},
	}
	for name, m := range moons {
		t.Run(name, func(t *testing.T) {
			readable := map[string]bool{}
			for _, ns := range m.reads {
				readable[ns] = true
			}
			var seen strings.Builder
			for _, q := range []string{"decidimos", "custom", "prompt", "shared"} {
				seen.WriteString(mcpCall(t, m.args, "search", map[string]any{"query": q, "limit": 20}))
			}
			seen.WriteString(mcpCall(t, m.args, "recent_sessions", map[string]any{"limit": 50}))
			got := seen.String()
			for ns, phrase := range content {
				if has := strings.Contains(got, phrase); has != readable[ns] {
					t.Errorf("%s content (%q) visible=%v, want %v", ns, phrase, has, readable[ns])
				}
			}
			for _, never := range []string{"OFF-", "NOMEM", "ASSISTANT-REPLY", "COMPACTION"} {
				if strings.Contains(got, never) {
					t.Errorf("sees %q, which must never be imported", never)
				}
			}
		})
	}
}
