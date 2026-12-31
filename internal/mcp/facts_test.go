package mcp

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/atlana-ai-hq/atlana-basalto/internal/recorder"
)

// factsWorld: brand.color set blue then teal in shared; db.engine in
// moon:ui; brand.font in shared; one unkeyed decision.
func factsWorld(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "b.db")
	tick := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	dec := func(ns, session, key, text string) {
		rc := recorder.New(path, ns)
		rc.Now = func() time.Time { tick = tick.Add(time.Minute); return tick }
		if _, err := rc.RecordDecision(ctx, "claude", session, "", key, text); err != nil {
			t.Fatal(err)
		}
	}
	dec("shared", "s1", "Brand Color", "Brand color is blue")
	dec("moon:ui", "m1", "db.engine", "Use SQLite")
	dec("shared", "s2", "brand.color", "Brand color is teal")
	dec("shared", "s2", "brand.font", "Font is Inter")
	dec("shared", "s2", "", "Ship on Fridays only")
	return path
}

func TestFactsSupersession(t *testing.T) {
	path := factsWorld(t)
	text, isErr := call(t, server(t, path, "shared", ""), "facts", map[string]any{})
	if isErr || !strings.HasPrefix(text, Untrusted) {
		t.Fatalf("not labeled untrusted: %s", text)
	}
	// Most recently changed first; teal is current and blue is history.
	font, color := strings.Index(text, "- brand.font: "), strings.Index(text, "- brand.color: ")
	if font < 0 || color < 0 || font > color {
		t.Fatalf("order: %s", text)
	}
	cur := text[color:]
	if !strings.Contains(strings.SplitN(cur, "\n", 2)[0], "teal") || !strings.Contains(cur, "replaced [") || !strings.Contains(cur, "blue") {
		t.Fatalf("supersession: %s", text)
	}
	if strings.Contains(text, "Fridays") || strings.Contains(text, "SQLite") {
		t.Fatalf("unkeyed or out-of-scope decision listed: %s", text)
	}
	// Key filter (normalized, prefix by whole segment) and no history.
	only, _ := call(t, server(t, path, "shared", ""), "facts", map[string]any{"key": "Brand Color", "history": false})
	if !strings.Contains(only, "teal") || strings.Contains(only, "font") || strings.Contains(only, "blue") {
		t.Fatalf("key filter: %s", only)
	}
	if none, _ := call(t, server(t, path, "shared", ""), "facts", map[string]any{"key": "bran"}); !strings.Contains(none, "No facts under key bran") {
		t.Fatalf("prefix must match whole segments: %s", none)
	}
}

func TestFactsScope(t *testing.T) {
	path := factsWorld(t)
	moon, _ := call(t, server(t, path, "moon:ui", ""), "facts", map[string]any{})
	if !strings.Contains(moon, "SQLite") || strings.Contains(moon, "teal") {
		t.Fatalf("moon scope: %s", moon)
	}
	both, _ := call(t, server(t, path, "moon:ui", "shared"), "facts", map[string]any{})
	if !strings.Contains(both, "db.engine (moon:ui)") || !strings.Contains(both, "brand.color (shared)") {
		t.Fatalf("namespaces shown when scope mixes them: %s", both)
	}
	empty, _ := call(t, server(t, path, "moon:zzz", ""), "facts", map[string]any{})
	if !strings.Contains(empty, "No facts in scope") {
		t.Fatalf("empty scope: %s", empty)
	}
}

func TestFactsBudgetAndLimit(t *testing.T) {
	path := factsWorld(t)
	one, _ := call(t, server(t, path, "shared", ""), "facts", map[string]any{"limit": 1})
	if strings.Count(one, "\n- ") != 1 {
		t.Fatalf("limit 1: %s", one)
	}
	small, _ := call(t, server(t, path, "shared", ""), "facts", map[string]any{"max_tokens": 1})
	if Tokens(small) > Tokens(header(""))+80 {
		t.Fatalf("budget ignored: %d tokens", Tokens(small))
	}
}

func TestBriefShowsCurrentFacts(t *testing.T) {
	b, err := server(t, factsWorld(t), "shared", "").Brief(ctx, "", 600)
	if err != nil {
		t.Fatal(err)
	}
	i := strings.Index(b, "Current facts")
	if i < 0 {
		t.Fatalf("no facts section: %s", b)
	}
	facts := strings.SplitN(b[i:], "\n\n", 2)[0]
	if !strings.Contains(facts, "teal") || strings.Contains(facts, "blue") {
		t.Fatalf("facts section: %s", b)
	}
	// Unkeyed decisions stay under Last decisions; keyed ones don't repeat there.
	last := b[strings.Index(b, "Last decisions:"):]
	if !strings.Contains(last, "Fridays") || strings.Contains(strings.SplitN(last, "\n\n", 2)[0], "teal") {
		t.Fatalf("last decisions: %s", b)
	}
}
