package procedure

import "testing"

// Messages are shaped like real ones from the private US-10 corpus (shortened).
func TestSignature(t *testing.T) {
	cases := []struct{ name, msg, want string }{
		{"guardrail: file not read", "<tool_use_error>File has not been read yet. Read it first before writing to it.</tool_use_error>", ""},
		{"guardrail: auto mode", "Permission for this action was denied by the Claude Code auto mode classifier. Reason: [Merge Without Review].", ""},
		{"output only (grep listing)", "Exit code 1\nFOUND: .claude.json\nFOUND: .cursor/mcp.json", ""},
		{"exit code only", "Exit code 137", ""},
		{"go build groups by package", "Exit code 1\n# github.com/atlana-ai-hq/atlana-moons/internal/tui\n# [github.com/atlana-ai-hq/atlana-moons/internal/tui]\nvet: internal/tui/tui_test.go:73:2: undefined: x", "go build github.com/atlana-ai-hq/atlana-moons/internal/tui"},
		{"go import cycle, same package", "Exit code 1\npackage github.com/atlana-ai-hq/atlana-moons/internal/tui\n\timports github.com/atlana-ai-hq/atlana-moons/internal/cli from live_test.go", "go build github.com/atlana-ai-hq/atlana-moons/internal/tui"},
		{"traceback uses the last exception line", "Exit code 1\nTraceback (most recent call last):\n  File \"<stdin>\", line 2, in <module>\njson.decoder.JSONDecodeError: Expecting value: line 1 column 1 (char 0)", "json.decoder.jsondecodeerror: expecting value: line N column N (char N)"},
		{"station hook dispatch", "PreToolUse:Bash hook error: ['/home/u/go/bin/atlana' hook dispatch --agent claude --event pre_tool --dir '/x']: boom", "hook error: atlana hook dispatch"},
		{"first error line after output", "Exit code 1\n0.13.2\nls: /Users/u/x: No such file or directory", "ls: /users/u/x: no such file or directory"},
		{"code printed by grep is not an error", "Exit code 1\n12:func hooks(dir string) ([]manifest.Hook, error) {\n13:\tt.Fatal(\"x\")", ""},
		{"go: line", "Exit code 1\nexported 803 events\ngo: no go files listed", "go: no go files listed"},
		{"zsh glob", "Exit code 1\n(eval):1: no matches found: */atlana.yaml", "(eval):N: no matches found: */atlana.yaml"},
		{"hex and digits normalized", "Exit code 1\nerror: commit 42524b4be24f3a91 failed at step 3", "error: commit <hex> failed at step N"},
	}
	for _, c := range cases {
		if got := Signature(c.msg); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
		if Signature(c.msg) != Signature(c.msg) {
			t.Errorf("%s: not deterministic", c.name)
		}
	}
}

func TestGuardrailOnlyFirstLine(t *testing.T) {
	// A real error that mentions a guardrail phrase later is still an error.
	if Guardrail("Exit code 1\nerror: x\nPermission for this action was denied") {
		t.Error("guardrail must match the first line only")
	}
}
