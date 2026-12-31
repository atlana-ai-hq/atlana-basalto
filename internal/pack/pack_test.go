// Package pack tests the basalto-memory Atlana pack end to end: validate,
// install into a fake HOME, fire a real hook through atlana's dispatcher,
// and uninstall back to the starting state. It needs the atlana binary
// ($ATLANA_BIN or on PATH); BASALTO_REQUIRE_ATLANA=1 (set in CI) turns a
// missing binary into a failure instead of a skip.
package pack

import (
	"bytes"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"flag"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	_ "modernc.org/sqlite"
)

var update = flag.Bool("update", false, "rewrite the golden install plan")

var events = map[string]string{ // canonical → Claude Code
	"session_start": "SessionStart", "prompt_submit": "UserPromptSubmit", "post_tool": "PostToolUse",
	"post_tool_failure": "PostToolUseFailure", "stop": "Stop", "session_end": "SessionEnd",
}

func repoRoot() string {
	_, f, _, _ := runtime.Caller(0)
	return filepath.Join(filepath.Dir(f), "..", "..")
}

type env struct {
	t       *testing.T
	atlana  string
	home    string
	pack    string
	pathEnv string
}

func setup(t *testing.T) *env {
	t.Helper()
	atlana := os.Getenv("ATLANA_BIN")
	if atlana == "" {
		atlana, _ = exec.LookPath("station")
		if atlana == "" {
			atlana, _ = exec.LookPath("atlana")
		}
	}
	if atlana == "" {
		if os.Getenv("BASALTO_REQUIRE_ATLANA") != "" {
			t.Fatal("station binary not found ($ATLANA_BIN or PATH)")
		}
		t.Skip("station not installed")
	}
	root := repoRoot()
	bin := t.TempDir()
	build := exec.Command("go", "build", "-o", filepath.Join(bin, "basalto"), "./cmd/basalto")
	build.Dir = root
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build basalto: %v\n%s", err, out)
	}
	home := filepath.Join(t.TempDir(), "home")
	os.MkdirAll(filepath.Join(home, ".claude"), 0o700)
	// A user who already has settings and another MCP server: both must survive byte for byte.
	os.WriteFile(filepath.Join(home, ".claude", "settings.json"), []byte(`{
  "theme": "dark",
  "hooks": {
    "PreToolUse": [
      {
        "hooks": [
          {
            "command": "my-guard",
            "type": "command"
          }
        ],
        "matcher": "Bash"
      }
    ]
  }
}
`), 0o600)
	os.WriteFile(filepath.Join(home, ".claude.json"), []byte(`{
  "mcpServers": {
    "other": {
      "args": [],
      "command": "other-server"
    }
  }
}
`), 0o600)
	return &env{t: t, atlana: atlana, home: home, pack: filepath.Join(root, "pack", "basalto-memory"),
		pathEnv: bin + string(os.PathListSeparator) + filepath.Dir(atlana) + string(os.PathListSeparator) + "/usr/bin:/bin"}
}

func (e *env) environ() []string {
	return []string{"HOME=" + e.home, "XDG_CONFIG_HOME=" + filepath.Join(e.home, ".config"), "PATH=" + e.pathEnv,
		"BASALTO_DB=" + filepath.Join(e.home, ".basalto", "basalto.db")}
}

func (e *env) run(stdin []byte, name string, args ...string) string {
	e.t.Helper()
	cmd := exec.Command(name, args...)
	cmd.Env = e.environ()
	cmd.Dir = e.home
	cmd.Stdin = bytes.NewReader(stdin)
	out, err := cmd.CombinedOutput()
	if err != nil {
		e.t.Fatalf("%s %v: %v\n%s", name, args, err, out)
	}
	return string(out)
}

func (e *env) atl(args ...string) string { return e.run(nil, e.atlana, args...) }

// snapshot hashes every file under HOME except the Basalto DB folder.
func (e *env) snapshot() map[string]string {
	e.t.Helper()
	out := map[string]string{}
	filepath.WalkDir(e.home, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, _ := filepath.Rel(e.home, p)
		if strings.HasPrefix(rel, ".basalto"+string(filepath.Separator)) {
			return nil
		}
		b, _ := os.ReadFile(p)
		sum := sha256.Sum256(b)
		out[rel] = hex.EncodeToString(sum[:])
		return nil
	})
	return out
}

func TestValidate(t *testing.T) {
	e := setup(t)
	if out := e.atl("validate", e.pack); !strings.Contains(out, "ok") {
		t.Fatalf("validate: %s", out)
	}
}

func TestInstallPlanGolden(t *testing.T) {
	e := setup(t)
	plan := e.atl("install", e.pack, "--agent", "claude", "--scope", "user", "--only", "hooks,mcp", "--dry-run")
	plan = strings.ReplaceAll(plan, e.home, "$HOME")
	golden := filepath.Join(repoRoot(), "testdata", "pack", "install-plan.golden")
	if *update {
		os.WriteFile(golden, []byte(plan), 0o644)
	}
	want, err := os.ReadFile(golden)
	if err != nil {
		t.Fatal(err)
	}
	if plan != string(want) {
		t.Fatalf("install plan changed (go test ./internal/pack -update):\n%s", plan)
	}
	for _, native := range events {
		if !strings.Contains(plan, "settings.json → "+native) {
			t.Errorf("plan misses %s", native)
		}
	}
	if !strings.Contains(plan, ".claude.json → basalto") {
		t.Error("plan misses the MCP registration")
	}
	// Claude's plan must not mention Cursor; Cursor hooks are a separate --agent install
	// owned by Station (TestCursorInstallPlan), not written by this pack.
	if strings.Contains(plan, "cursor") || strings.Contains(plan, "hooks.json") {
		t.Error("the claude install plan must not touch Cursor hooks.json")
	}
}

func TestInstallRecordUninstallRoundTrip(t *testing.T) {
	e := setup(t)
	before := e.snapshot()
	e.atl("install", e.pack, "--agent", "claude", "--scope", "user", "--only", "hooks,mcp", "--yes")

	// Hooks go through the dispatcher, one per event.
	var settings struct {
		Hooks map[string][]struct {
			Hooks []struct{ Command string } `json:"hooks"`
		} `json:"hooks"`
	}
	b, _ := os.ReadFile(filepath.Join(e.home, ".claude", "settings.json"))
	if err := json.Unmarshal(b, &settings); err != nil {
		t.Fatalf("settings.json: %v\n%s", err, b)
	}
	commands := map[string]string{}
	for canon, native := range events {
		items := settings.Hooks[native]
		if len(items) != 1 || len(items[0].Hooks) != 1 || !strings.Contains(items[0].Hooks[0].Command, "hook dispatch --agent claude --event "+canon+" ") {
			t.Fatalf("%s entry: %+v", native, items)
		}
		commands[native] = items[0].Hooks[0].Command
	}
	// MCP registration with the shared scope.
	var cj struct {
		MCPServers map[string]struct {
			Command string   `json:"command"`
			Args    []string `json:"args"`
		} `json:"mcpServers"`
	}
	b, _ = os.ReadFile(filepath.Join(e.home, ".claude.json"))
	json.Unmarshal(b, &cj)
	if s := cj.MCPServers["basalto"]; s.Command != "basalto" || strings.Join(s.Args, " ") != "mcp --write shared --read shared" {
		t.Fatalf("mcp registration: %+v", cj.MCPServers)
	}
	// The lock records both modules.
	lock, _ := os.ReadFile(filepath.Join(e.home, ".config", "atlana", "atlana.lock"))
	for _, want := range []string{"basalto-memory", "hooks", "mcp"} {
		if !bytes.Contains(lock, []byte(want)) {
			t.Fatalf("lock without %s:\n%s", want, lock)
		}
	}

	// Fire real Claude Code payloads through the installed dispatcher.
	fixtures := map[string]string{"SessionStart": "session_start.json", "UserPromptSubmit": "user_prompt_submit.json",
		"PostToolUse": "post_tool_use_edit.json", "PostToolUseFailure": "post_tool_use_failure.json",
		"Stop": "stop.json", "SessionEnd": "session_end.json"}
	for _, native := range []string{"SessionStart", "UserPromptSubmit", "PostToolUse", "PostToolUseFailure", "Stop", "SessionEnd"} {
		payload, err := os.ReadFile(filepath.Join(repoRoot(), "testdata", "claude", fixtures[native]))
		if err != nil {
			t.Fatal(err)
		}
		e.run(payload, "/bin/sh", "-c", commands[native])
	}
	db, err := sql.Open("sqlite", "file:"+filepath.Join(e.home, ".basalto", "basalto.db")+"?mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	kinds := map[string]bool{}
	rows, err := db.Query(`SELECT DISTINCT kind FROM events`)
	if err != nil {
		t.Fatalf("no DB written through the hooks: %v", err)
	}
	for rows.Next() {
		var k string
		rows.Scan(&k)
		kinds[k] = true
	}
	rows.Close()
	for _, k := range []string{"session_start", "prompt", "file_touch", "error", "session_end"} {
		if !kinds[k] {
			t.Errorf("no %s event recorded through the dispatcher (got %v)", k, kinds)
		}
	}

	e.atl("uninstall", "basalto-memory", "--scope", "user", "--yes")
	after := e.snapshot()
	// Station's own state stays: the lock, empty of this pack, and since
	// v0.1.29 its backup and the file processes lock (Station ADR 0025).
	for _, f := range []string{"atlana.lock", ".atlana.lock.bak", ".atlana.lock.lck"} {
		delete(after, filepath.Join(".config", "atlana", f))
	}
	if out := e.atl("status"); strings.Contains(out, "basalto-memory") {
		t.Errorf("station still lists the pack:\n%s", out)
	}
	lock, _ = os.ReadFile(filepath.Join(e.home, ".config", "atlana", "atlana.lock"))
	if bytes.Contains(lock, []byte("basalto-memory")) {
		t.Fatalf("lock still lists the pack:\n%s", lock)
	}
	for f, h := range after {
		if before[f] != h {
			b, _ := os.ReadFile(filepath.Join(e.home, f))
			t.Errorf("uninstall left a change in %s:\n%s", f, b)
		}
	}
	for f := range before {
		if _, ok := after[f]; !ok {
			t.Errorf("uninstall removed %s", f)
		}
	}
	if _, err := os.Stat(filepath.Join(e.home, ".basalto", "basalto.db")); err != nil {
		t.Errorf("the DB must stay after uninstall: %v", err)
	}
}

// On a HOME with no Claude config at all, uninstall must leave no config behind.
func TestRoundTripOnFreshHome(t *testing.T) {
	e := setup(t)
	os.Remove(filepath.Join(e.home, ".claude", "settings.json"))
	os.Remove(filepath.Join(e.home, ".claude.json"))
	e.atl("install", e.pack, "--agent", "claude", "--scope", "user", "--only", "hooks,mcp", "--yes")
	e.atl("uninstall", "basalto-memory", "--scope", "user", "--yes")
	for _, f := range []string{filepath.Join(".claude", "settings.json"), ".claude.json"} {
		if b, err := os.ReadFile(filepath.Join(e.home, f)); err == nil {
			t.Errorf("%s left behind:\n%s", f, b)
		}
	}
}

// Antigravity gets the same pack through the normalized input: its tool and
// session-start hooks are wired, and events it lacks are skipped with a note.
func TestAntigravityInstallPlan(t *testing.T) {
	e := setup(t)
	plan := e.atl("install", e.pack, "--agent", "antigravity", "--scope", "user", "--only", "hooks,mcp", "--dry-run")
	for _, want := range []string{"record-tool", "record-session-start", "basalto"} {
		if !strings.Contains(plan, want) {
			t.Errorf("antigravity plan misses %q:\n%s", want, plan)
		}
	}
	if strings.Contains(plan, "raw payload") {
		t.Errorf("no hook should use raw input:\n%s", plan)
	}
}

// Codex hooks need Station ≥ v0.1.20 (hooks in .codex/hooks.json).
func TestCodexInstallPlan(t *testing.T) {
	e := setup(t)
	plan := e.atl("install", e.pack, "--agent", "codex", "--scope", "user", "--only", "hooks,mcp", "--dry-run")
	for _, want := range []string{".codex/hooks.json → UserPromptSubmit", ".codex/hooks.json → PostToolUse", "record-prompt", "basalto"} {
		if !strings.Contains(plan, want) {
			t.Errorf("codex plan misses %q:\n%s", want, plan)
		}
	}
	if !strings.Contains(plan, "post_tool_failure event of the hook record-tool-failure doesn't exist") {
		t.Errorf("codex has no failure event; the plan should say so:\n%s", plan)
	}
}

// Cursor hooks need Station ≥ v0.1.21 (ADR 0023: .cursor/hooks.json, version 1).
// The pack still does not write hooks.json itself — Station's adapter does.
func TestCursorInstallPlan(t *testing.T) {
	e := setup(t)
	plan := e.atl("install", e.pack, "--agent", "cursor", "--scope", "user", "--only", "hooks,mcp", "--dry-run")
	for _, want := range []string{
		".cursor/hooks.json → beforeSubmitPrompt",
		".cursor/hooks.json → postToolUse",
		".cursor/hooks.json → sessionStart",
		"record-prompt",
		"basalto",
	} {
		if !strings.Contains(plan, want) {
			t.Errorf("cursor plan misses %q:\n%s", want, plan)
		}
	}
	if strings.Contains(plan, "raw payload") {
		t.Errorf("no hook should use raw input:\n%s", plan)
	}
}
