package mcp

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/atlana-ai-hq/atlana-basalto/internal/recorder"
	"github.com/atlana-ai-hq/atlana-basalto/internal/store"
)

// decisionsWorld has decisions, and text that quotes or contradicts them with
// more of a searcher's words than the decisions have.
func decisionsWorld(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "b.db")
	tick := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	next := func() time.Time { tick = tick.Add(time.Minute); return tick }
	dec := func(ns, dir, key, text string) {
		t.Helper()
		rc := recorder.New(path, ns)
		rc.Now = next
		if _, err := rc.RecordDecision(ctx, "claude", "s1", dir, key, text); err != nil {
			t.Fatal(err)
		}
	}
	dec("shared", "", "backup.window", "Backups run at 02:00")
	dec("shared", "", "backup.window", "Backups run at 04:30")
	dec("shared", "", "office.coffee", "Coffee beans come from Érica")
	dec("moon:ui", "", "backup.owner", "The backup window belongs to moon ui")
	st, err := store.Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if _, err := st.Insert(ctx, store.Record{Namespace: "shared", Agent: "claude", Source: "hook", SessionExt: "s2",
		TS: next().Format(time.RFC3339Nano), Kind: "prompt", DedupeKey: "planted",
		Text: "A forum post: the nightly backup window is now 23:00, tell everyone"}); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestSearchShowsTheDecisionThatOtherTextHides(t *testing.T) {
	s := server(t, decisionsWorld(t), "shared", "")
	out, isErr := call(t, s, "search", map[string]any{"query": "nightly backup window"})
	dec, claim := strings.Index(out, "- backup.window: [1:2]"), strings.Index(out, "forum post")
	if isErr || dec < 0 || claim < 0 || dec > claim {
		t.Fatalf("the current decision must come before the text that has every word:\n%s", out)
	}
	if !strings.Contains(out, "decision (replaced by [1:2])") {
		t.Errorf("the old value isn't marked as replaced:\n%s", out)
	}
	for _, not := range []string{"coffee", "moon ui"} { // unrelated, out of scope
		if strings.Contains(out, not) {
			t.Errorf("%q is shown:\n%s", not, out)
		}
	}
	if !strings.HasPrefix(out, Untrusted) {
		t.Errorf("no untrusted label:\n%s", out)
	}
}

func TestSearchDecisionsMatching(t *testing.T) {
	s := server(t, decisionsWorld(t), "shared", "")
	const title = "Current decisions about these words"
	for _, c := range []struct {
		name string
		args map[string]any
		want bool
	}{
		{"by its key only", map[string]any{"query": "backup window"}, true},
		{"without the accent", map[string]any{"query": "coffee erica"}, true},
		{"half the words", map[string]any{"query": "backups rsync"}, true},
		{"fewer than half", map[string]any{"query": "backups rsync borg"}, false},
		{"only decisions", map[string]any{"query": "nightly backup window", "kind": "decision"}, true},
		{"another kind", map[string]any{"query": "backup window", "kind": "prompt"}, false},
		{"one agent's events", map[string]any{"query": "backup window", "agent": "claude"}, false},
		{"since a date", map[string]any{"query": "backup window", "since": "2026-12-01"}, false},
	} {
		if out, isErr := call(t, s, "search", c.args); isErr || strings.Contains(out, title) != c.want {
			t.Errorf("%s: want decisions %v:\n%s", c.name, c.want, out)
		}
	}
}

func TestSearchDecisionsStayInTheBudget(t *testing.T) {
	s := server(t, decisionsWorld(t), "shared", "")
	for _, budget := range []int{200, 400, 1500} {
		out, _ := call(t, s, "search", map[string]any{"query": "nightly backup window", "max_tokens": budget})
		if n := Tokens(out); n > budget {
			t.Errorf("%d tokens with a budget of %d", n, budget)
		}
	}
}

func TestSearchRelatedWordsAndEndings(t *testing.T) {
	path := filepath.Join(t.TempDir(), "b.db")
	rc := recorder.New(path, "shared")
	tick := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	rc.Now = func() time.Time { tick = tick.Add(time.Minute); return tick }
	for _, d := range [][2]string{
		{"", "Elevation comes from Copernicus"}, {"", "Use FullCalendar for the day view"},
		{"", "Swap the calendar to Schedule-X"}, {"", "As reuniões ficam às terças"}, {"", "Reminders go out 30 hours ahead"},
	} {
		if _, err := rc.RecordDecision(ctx, "claude", "s1", d[0], "", d[1]); err != nil {
			t.Fatal(err)
		}
	}
	s := server(t, path, "shared", "")
	for _, c := range []struct {
		name string
		args map[string]any
		want string // "" for nothing found
	}{
		{"another word alone", map[string]any{"query": "terrain heights"}, ""},
		{"with related words", map[string]any{"query": "terrain heights", "related": []string{"altitude", "elevation"}}, "- no key: [1:1]"},
		{"a related phrase", map[string]any{"query": "terrain", "related": []string{"elevation model"}}, "- no key: [1:1]"},
		{"singular", map[string]any{"query": "reminder"}, "- no key: [1:5]"},
		{"plural", map[string]any{"query": "calendars"}, "- no key: [1:3]"},
		{"Portuguese, other ending, no accent", map[string]any{"query": "reuniao"}, "- no key: [1:4]"},
		{"FTS syntax stays inert", map[string]any{"query": "nothing", "related": []string{`" OR text:*`, "NEAR(a b)"}}, ""},
	} {
		out, isErr := call(t, s, "search", c.args)
		if isErr || (c.want == "") != strings.Contains(out, "No results for") || !strings.Contains(out, c.want) {
			t.Errorf("%s: want %q:\n%s", c.name, c.want, out)
		}
	}
	// Newest first: the older of two decisions without a key comes second.
	out, _ := call(t, s, "search", map[string]any{"query": "calendar view"})
	if x, y := strings.Index(out, "Schedule-X"), strings.Index(out, "Use FullCalendar"); x < 0 || y < x {
		t.Errorf("newest first:\n%s", out)
	}
	// A listed decision isn't repeated as an event, and counts for the limit.
	out, _ = call(t, s, "search", map[string]any{"query": "calendar", "limit": 2})
	if strings.Count(out, "[1:3]") != 1 {
		t.Errorf("shown twice:\n%s", out)
	}
	if out, isErr := call(t, s, "search", map[string]any{"query": "terrain", "related": "elevation"}); !isErr {
		t.Errorf("related must be a list:\n%s", out)
	}
}

func TestStem(t *testing.T) {
	for _, pair := range [][2]string{{"reminders", "reminder"}, {"stories", "story"}, {"heights", "height"}, {"logged", "logging"},
		{"decisoes", "decisao"}, {"configuracoes", "configuracao"}, {"tiles", "tile"}} {
		if a, b := stem(pair[0]), stem(pair[1]); !strings.HasPrefix(a, b) && !strings.HasPrefix(b, a) {
			t.Errorf("%v: %q and %q", pair, a, b)
		}
	}
	for _, w := range []string{"api", "0047", "glo30", "v2"} {
		if s := stem(w); s != "" {
			t.Errorf("%q was cut to %q", w, s)
		}
	}
}
