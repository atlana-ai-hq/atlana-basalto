package mcp

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/atlana-ai-hq/atlana-basalto/internal/recorder"
)

// projectsWorld has two projects, /p/shop and /p/blog, that use the same
// key, a rule for every project, and decisions from before ADR 20. Those
// joined the latest session, so its folder says nothing: they show everywhere.
func projectsWorld(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "b.db")
	tick := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	rc := recorder.New(path, "shared")
	rc.Now = func() time.Time { tick = tick.Add(time.Minute); return tick }
	dec := func(session, project, key, text string) {
		if res, err := rc.RecordDecision(ctx, "claude", session, project, key, text); err != nil || res.Inserted != 1 {
			t.Fatal(text, res, err)
		}
	}
	for s, dir := range map[string]string{"old-shop": "/p/shop/src", "old-blog": "/p/blog"} {
		if _, err := rc.RecordHook(ctx, []byte(fmt.Sprintf(`{"session_id":%q,"cwd":%q,"hook_event_name":"UserPromptSubmit","prompt":"hi","prompt_id":"1"}`, s, dir))); err != nil {
			t.Fatal(err)
		}
	}
	dec("old-blog", "", "old.blog", "Old blog rule")
	dec("no-folder", "", "old.none", "Old rule without a folder")
	dec("s", "/p/shop", "test.runner", "Shop uses vitest")
	dec("s", "/p/shop", "test.runner", "Shop uses node test")
	dec("s", "/p/blog", "test.runner", "Blog uses jest")
	dec("s", recorder.Global, "language", "Write docs in English")
	dec("s", "/p/shop", "language", "Shop docs in Portuguese")
	dec("s", "/p/blog", "", "Blog ships on Fridays")
	dec("s", "/p/blog", "blog.only", "Blog has comments")
	dec("s", "/p/shop", "", "Shop ships on Mondays")
	return path
}

func TestFactsBelongToAProject(t *testing.T) {
	path := projectsWorld(t)
	s := server(t, path, "shared", "")
	s.Project = "/p/shop"
	shop, _ := call(t, s, "facts", map[string]any{})
	for _, want := range []string{"node test", "replaced [", "vitest", "Shop docs in Portuguese", "overrides the value for every project: [", "Write docs in English",
		"Old rule without a folder", "Old blog rule", "(Other projects have 2 more; pass all_projects to see them.)"} {
		if !strings.Contains(shop, want) {
			t.Errorf("shop: no %q in:\n%s", want, shop)
		}
	}
	for _, no := range []string{"jest", "/p/blog", "(/p/shop)"} {
		if strings.Contains(shop, no) {
			t.Errorf("shop shows %q:\n%s", no, shop)
		}
	}
	if strings.Contains(shop, "- language (every project)") {
		t.Errorf("the overridden global value has a line of its own:\n%s", shop)
	}
	// Another project, asked by its folder: the global value applies there.
	blog, _ := call(t, s, "facts", map[string]any{"project": "/p/blog"})
	if !strings.Contains(blog, "Blog uses jest") || !strings.Contains(blog, "Old blog rule") || strings.Contains(blog, "Shop") ||
		!strings.Contains(blog, "- language (every project): ") {
		t.Errorf("blog:\n%s", blog)
	}
	// Every project, by request or when the server's folder says nothing.
	all, _ := call(t, s, "facts", map[string]any{"all_projects": true})
	s.Project = "/"
	unknown, _ := call(t, s, "facts", map[string]any{})
	for name, text := range map[string]string{"all": all, "unknown": unknown} {
		for _, want := range []string{"- test.runner (/p/shop): ", "- test.runner (/p/blog): ", "- language (every project): ", "- old.blog (every project): "} {
			if !strings.Contains(text, want) {
				t.Errorf("%s: no %q in:\n%s", name, want, text)
			}
		}
	}
	// A key only the others have says where to look.
	s.Project = "/p/shop"
	if none, _ := call(t, s, "facts", map[string]any{"key": "blog.only"}); !strings.Contains(none, "Other projects have 1; pass all_projects") {
		t.Errorf("hidden key: %s", none)
	}
}

func TestBriefBelongsToAProject(t *testing.T) {
	path := projectsWorld(t)
	// Many newer global facts don't crowd out the project's own.
	rc := recorder.New(path, "shared")
	for i := range 2 * briefFacts {
		if _, err := rc.RecordDecision(ctx, "claude", "s", recorder.Global, fmt.Sprintf("g%d", i), fmt.Sprintf("global %d", i)); err != nil {
			t.Fatal(err)
		}
	}
	b, err := server(t, path, "shared", "").Brief(ctx, "/p/shop", 2000)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"node test", "Shop docs in Portuguese", "Shop ships on Mondays"} {
		if !strings.Contains(b, want) {
			t.Errorf("no %q in:\n%s", want, b)
		}
	}
	for _, no := range []string{"Blog uses", "Blog ships", "Blog has"} {
		if strings.Contains(b, no) {
			t.Errorf("shows %q:\n%s", no, b)
		}
	}
	all, _ := server(t, path, "shared", "").Brief(ctx, "", 2000)
	if !strings.Contains(all, "Blog ships on Fridays") || !strings.Contains(all, "Shop ships on Mondays") {
		t.Errorf("no project:\n%s", all)
	}
}
