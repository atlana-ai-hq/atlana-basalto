package eval

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// CodexCLI answers through `codex exec --json` (OpenAI models), read-only,
// ephemeral, in an empty folder, without the user's Codex config (no
// plugins or other MCP servers). Memory passes the Basalto MCP server with
// -c overrides, its tools pre-approved: `codex exec` cannot ask, and cancels
// any call that needs approval (seen in the first US-10 run). Pasted passes
// no MCP. Codex keeps its own read-only shell, so
// the prompt tells it to use only the history given or the basalto tools.
type CodexCLI struct {
	Bin     string // default "codex"
	Model   string // e.g. a small GPT model
	Basalto string // default "basalto"
	Before  string // see ClaudeCLI
	Tap     string // see ClaudeCLI
	DBPath  string
	WorkDir string
	Timeout time.Duration
}

// Args returns the codex arguments for a condition (exported for tests).
func (c CodexCLI) Args(cond Condition) []string {
	args := []string{"exec", "--json", "--ignore-user-config", "--skip-git-repo-check", "--ephemeral", "-s", "read-only", "-C", c.WorkDir,
		"-c", `approval_policy="never"`}
	if c.Model != "" {
		args = append(args, "-m", c.Model)
	}
	if cond != Pasted {
		srv := server(cond, c.Basalto, c.Before, c.Tap, filepath.Join(c.WorkDir, callsFile))
		list, _ := json.Marshal(srv[1:])
		args = append(args,
			"-c", `mcp_servers.basalto.default_tools_approval_mode="approve"`,
			"-c", "mcp_servers.basalto.command="+toml(srv[0]),
			"-c", "mcp_servers.basalto.args="+string(list),
			"-c", "mcp_servers.basalto.env={BASALTO_DB="+toml(c.DBPath)+"}")
	}
	return append(args, "-")
}

func toml(s string) string { b, _ := json.Marshal(s); return string(b) }

// Ask runs one prompt on stdin and reads the NDJSON events.
func (c CodexCLI) Ask(ctx context.Context, cond Condition, prompt string) (string, Usage, error) {
	bin := c.Bin
	if bin == "" {
		bin = "codex"
	}
	if c.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, c.Timeout)
		defer cancel()
	}
	calls := filepath.Join(c.WorkDir, callsFile)
	os.Remove(calls)
	cmd := exec.CommandContext(ctx, bin, c.Args(cond)...)
	cmd.Stdin = strings.NewReader(prompt + "\n\nDo not run shell commands or read files: answer only from the history given here or the basalto tools.")
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	start := time.Now()
	runErr := cmd.Run()
	u := Usage{Latency: time.Since(start)}
	var answer []string
	var failure string
	sc := bufio.NewScanner(&out)
	sc.Buffer(make([]byte, 64*1024), 16*1024*1024)
	for sc.Scan() {
		var l struct {
			Type string `json:"type"`
			Item *struct {
				Type, Text string
			} `json:"item"`
			Message string `json:"message"`
			Error   *struct {
				Message string `json:"message"`
			} `json:"error"`
			Usage *struct {
				Input  int `json:"input_tokens"` // includes cached input
				Cached int `json:"cached_input_tokens"`
				Output int `json:"output_tokens"`
			} `json:"usage"`
		}
		if json.Unmarshal(sc.Bytes(), &l) != nil {
			continue
		}
		switch l.Type {
		case "item.completed":
			if l.Item != nil && l.Item.Type == "agent_message" && l.Item.Text != "" {
				answer = append(answer, l.Item.Text)
			}
		case "turn.completed":
			if l.Usage != nil {
				u.InputTokens += l.Usage.Input
				u.CachedTokens += l.Usage.Cached
				u.OutputTokens += l.Usage.Output
			}
		case "turn.failed", "error":
			failure = l.Message
			if l.Error != nil {
				failure = l.Error.Message
			}
		}
	}
	switch {
	case failure != "":
		return "", u, fmt.Errorf("codex: %s", failure)
	case runErr != nil:
		return "", u, fmt.Errorf("codex: %v: %s", runErr, strings.TrimSpace(errb.String()))
	}
	var err error
	if u.Calls, err = readCalls(calls); err != nil {
		return "", u, err
	}
	return strings.Join(answer, "\n\n"), u, nil
}
