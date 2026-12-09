package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func run(args ...string) (int, string, string) {
	var out, errb bytes.Buffer
	code := Run(args, strings.NewReader(""), &out, &errb)
	return code, out.String(), errb.String()
}

func TestHelpListsAllCommands(t *testing.T) {
	code, out, _ := run("--help")
	if code != ExitOK {
		t.Fatalf("exit %d", code)
	}
	for _, n := range []string{"record", "import", "mcp", "doctor", "purge"} {
		if !strings.Contains(out, n) {
			t.Errorf("help missing %q", n)
		}
	}
}

func TestUnknownCommandExitsNonZeroWithUsage(t *testing.T) {
	code, _, errOut := run("nope")
	if code == ExitOK {
		t.Fatal("want non-zero exit")
	}
	if !strings.Contains(errOut, "Usage:") {
		t.Errorf("stderr missing usage: %q", errOut)
	}
}

func TestNoArgsExitsNonZero(t *testing.T) {
	if code, _, _ := run(); code == ExitOK {
		t.Fatal("want non-zero exit")
	}
}

func TestMain(m *testing.M) {
	dir, _ := os.MkdirTemp("", "basalto-cli")
	os.Setenv("BASALTO_DB", filepath.Join(dir, "basalto.db"))
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

func TestImportNeedsSource(t *testing.T) {
	if code, _, errOut := run("import"); code != ExitUsage || !strings.Contains(errOut, "import moons") {
		t.Fatalf("import: %d %q", code, errOut)
	}
}

func TestRecordNeverExits2(t *testing.T) {
	if code, _, _ := run("record"); code == 2 {
		t.Fatal("record must never exit 2")
	}
}

func TestRecordMalformedExitsZeroAndWritesNothing(t *testing.T) {
	var out, errb bytes.Buffer
	if code := Run([]string{"record"}, strings.NewReader("{broken"), &out, &errb); code != ExitOK {
		t.Fatalf("exit %d", code)
	}
	if _, err := os.Stat(os.Getenv("BASALTO_DB")); !os.IsNotExist(err) {
		t.Error("db written for malformed payload")
	}
}

func TestRecordDecisionCommand(t *testing.T) {
	var out, errb bytes.Buffer
	code := Run([]string{"record", "decision", "--session", "s1", "Use", "FTS5"}, strings.NewReader(""), &out, &errb)
	if code != ExitOK || !strings.Contains(out.String(), "decision recorded") {
		t.Fatalf("exit %d out %q err %q", code, out.String(), errb.String())
	}
	// No --session (Cursor, Codex): joins the latest session; --key is stored.
	out.Reset()
	if code := Run([]string{"record", "decision", "--key", "Search Engine", "FTS5", "first"}, strings.NewReader(""), &out, &errb); code != ExitOK || !strings.Contains(out.String(), "decision recorded") {
		t.Errorf("no session: exit %d out %q err %q", code, out.String(), errb.String())
	}
	t.Setenv("BASALTO_DB", filepath.Join(t.TempDir(), "empty.db"))
	if code := Run([]string{"record", "decision", "x"}, strings.NewReader(""), &out, &errb); code == 2 || code == ExitOK {
		t.Errorf("no session on an empty log: exit %d", code)
	}
}

func TestRecallCommand(t *testing.T) {
	db := filepath.Join(t.TempDir(), "x", "b.db")
	t.Setenv("BASALTO_DB", db)
	var out, errb bytes.Buffer
	// No database yet: silent, exit 0.
	if code := Run([]string{"recall", "anything"}, strings.NewReader(""), &out, &errb); code != 0 || out.Len() != 0 {
		t.Fatalf("no db: %d %q %q", code, out.String(), errb.String())
	}
	if code := Run([]string{"record", "decision", "--session", "s1", "we", "picked", "zebrafish", "storage"}, strings.NewReader(""), &out, &errb); code != 0 {
		t.Fatalf("record: %d %s", code, errb.String())
	}
	out.Reset()
	if code := Run([]string{"recall"}, strings.NewReader("which storage did we pick for zebrafish?"), &out, &errb); code != 0 || !strings.Contains(out.String(), "zebrafish") {
		t.Fatalf("recall stdin: %d %q %q", code, out.String(), errb.String())
	}
	out.Reset()
	if code := Run([]string{"recall", "--write", "moon:a", "zebrafish"}, strings.NewReader(""), &out, &errb); code != 0 || out.Len() != 0 {
		t.Fatalf("isolated moon must not recall shared: %q", out.String())
	}
}

func TestRecordAtlanaInput(t *testing.T) {
	db := filepath.Join(t.TempDir(), "x", "b.db")
	t.Setenv("BASALTO_DB", db)
	var out, errb bytes.Buffer
	ev := `{"event":"prompt_submit","agent":"antigravity","prompt":"pick zebrafish storage","cwd":"/q","session_id":"g-1","ts":"2026-12-08T10:00:00Z"}`
	for i := 0; i < 2; i++ { // a re-delivered event collapses
		if code := Run([]string{"record", "--input", "atlana"}, strings.NewReader(ev), &out, &errb); code != 0 {
			t.Fatalf("exit %d: %s", code, errb.String())
		}
	}
	for _, bad := range []string{"not json", `{"event":"x"}`} { // fails open, silently
		errb.Reset()
		if code := Run([]string{"record", "--input=atlana"}, strings.NewReader(bad), &out, &errb); code != 0 || errb.Len() != 0 {
			t.Fatalf("%q: %d %q", bad, code, errb.String())
		}
	}
	out.Reset()
	Run([]string{"recall", "zebrafish"}, strings.NewReader(""), &out, &errb)
	if strings.Count(out.String(), "pick «zebrafish» storage") != 1 || strings.Contains(out.String(), "[1:2]") {
		t.Fatalf("want one recorded prompt: %s", out.String())
	}
}

func TestBriefCommand(t *testing.T) {
	t.Setenv("BASALTO_DB", filepath.Join(t.TempDir(), "x", "b.db"))
	var out, errb bytes.Buffer
	if code := Run([]string{"brief"}, strings.NewReader(""), &out, &errb); code != 0 || out.Len() != 0 {
		t.Fatalf("no db: %d %q %q", code, out.String(), errb.String())
	}
	Run([]string{"record", "decision", "--session", "s1", "we", "chose", "zebrafish"}, strings.NewReader(""), &out, &errb)
	out.Reset()
	if code := Run([]string{"brief", "--max-tokens", "300"}, strings.NewReader(""), &out, &errb); code != 0 || !strings.Contains(out.String(), "Last decisions:") || !strings.Contains(out.String(), "zebrafish") {
		t.Fatalf("brief: %d %q %q", code, out.String(), errb.String())
	}
	out.Reset()
	if Run([]string{"brief", "--write", "moon:x"}, strings.NewReader(""), &out, &errb); out.Len() != 0 {
		t.Fatalf("isolated scope must not see shared: %q", out.String())
	}
}

func TestSuggestCommand(t *testing.T) {
	t.Setenv("BASALTO_DB", filepath.Join(t.TempDir(), "none", "b.db"))
	var out, errb bytes.Buffer
	if code := Run([]string{"suggest"}, strings.NewReader(""), &out, &errb); code != ExitOK || !strings.Contains(out.String(), "No history yet") {
		t.Fatalf("no db: %d %q %q", code, out.String(), errb.String())
	}
	if code := Run([]string{"suggest", "--draft", "1"}, strings.NewReader(""), &out, &errb); code != ExitUsage {
		t.Errorf("--draft without --out: exit %d", code)
	}
	// A recorded log with no repeats: says so, labeled untrusted.
	t.Setenv("BASALTO_DB", filepath.Join(t.TempDir(), "b.db"))
	Run([]string{"record", "decision", "--session", "s1", "x"}, strings.NewReader(""), &out, &errb)
	out.Reset()
	if code := Run([]string{"suggest"}, strings.NewReader(""), &out, &errb); code != ExitOK || !strings.Contains(out.String(), "No repeated error") || !strings.Contains(out.String(), "untrusted") {
		t.Fatalf("empty: %d %q", code, out.String())
	}
	if code := Run([]string{"suggest", "--draft", "1", "--out", t.TempDir()}, strings.NewReader(""), &out, &errb); code != ExitUsage {
		t.Errorf("draft of a missing pattern: exit %d", code)
	}
}
