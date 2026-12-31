package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestDecisionsStayInTheirProject goes through the commands, as an agent
// does: the folder it runs in decides.
func TestDecisionsStayInTheirProject(t *testing.T) {
	top := t.TempDir()
	t.Setenv("HOME", filepath.Join(top, "home"))
	t.Setenv("BASALTO_DB", filepath.Join(top, "b.db"))
	run := func(dir string, args ...string) string {
		t.Helper()
		dir = filepath.Join(top, dir)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		t.Chdir(dir)
		var out, errb bytes.Buffer
		in := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"facts","arguments":{}}}` + "\n"
		if code := Run(args, strings.NewReader(in), &out, &errb); code != ExitOK {
			t.Fatalf("%v: exit %d %s", args, code, errb.String())
		}
		return out.String()
	}
	rec := func(dir string, args ...string) string {
		return run(dir, append([]string{"record", "decision", "--session", "s"}, args...)...)
	}
	for _, r := range []string{"shop", "blog"} {
		if err := os.MkdirAll(filepath.Join(top, r, ".git"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if got := rec("shop/src", "--key", "tests", "same words"); got != "decision recorded for shop\n" {
		t.Errorf("%q", got)
	}
	// The same words in another project, or for all, are another decision.
	if got := rec("blog", "--key", "tests", "same words"); got != "decision recorded for blog\n" {
		t.Errorf("%q", got)
	}
	if got := rec("blog", "--key", "tests", "same words"); got != "decision already recorded\n" {
		t.Errorf("%q", got)
	}
	rec("blog", "--key", "blog.only", "blog secret plan")
	if got := rec("blog", "--global", "--key", "lang", "English everywhere"); got != "decision recorded for every project\n" {
		t.Errorf("%q", got)
	}
	rec("blog", "--project", "../shop", "--key", "from.blog", "decided elsewhere")
	for _, cmd := range [][]string{{"brief"}, {"brief", "--project", "."}, {"mcp"}, {"mcp", "--brief"}} {
		got := run("shop/src", cmd...)
		if !strings.Contains(got, "English everywhere") || !strings.Contains(got, "decided elsewhere") || strings.Contains(got, "blog secret plan") {
			t.Errorf("%v in shop: %s", cmd, got)
		}
	}
	if got := rec("home", "--key", "k", "from home"); got != "decision recorded for every project (this folder has no project)\n" {
		t.Errorf("%q", got)
	}
	// The home folder says nothing about a project.
	if got := run("home", "mcp"); !strings.Contains(got, "blog secret plan") {
		t.Errorf("mcp at home: %s", got)
	}
}
