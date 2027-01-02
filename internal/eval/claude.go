package eval

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// ClaudeCLI answers through `claude -p`, isolated from the user's own
// settings: it runs in an empty folder with project settings only, so no
// user hooks, CLAUDE.md or MCP servers leak in. Memory gets only the Basalto
// MCP server (read-only, scoped to shared) on the eval DB; Pasted gets none.
type ClaudeCLI struct {
	Bin     string // default "claude"
	Model   string // e.g. claude-sonnet-5-5
	Basalto string // basalto binary for the MCP server; default "basalto"
	Before  string // the earlier binary, for the Before condition
	Tap     string // the basalto-eval binary, to save the tool calls; "" doesn't
	DBPath  string // the eval DB (InstallCorpus)
	WorkDir string // an empty folder
	Timeout time.Duration
	NoFacts bool // memory without the facts tool (US-11 baseline)
}

// FactsTool is left out by ClaudeCLI.NoFacts.
const FactsTool = "mcp__basalto__facts"

// MemoryTools are the Basalto tools the memory condition may call.
var MemoryTools = []string{"mcp__basalto__search", "mcp__basalto__read", "mcp__basalto__recent_sessions", "mcp__basalto__session_summary", "mcp__basalto__facts"}

// Args returns the claude arguments for a condition (exported for tests).
func (c ClaudeCLI) Args(cond Condition, mcpConfig string) []string {
	// --tools "": no built-in tools in either condition, so the model can't
	// read transcripts from disk; memory only has the Basalto tools.
	args := []string{"-p", "--output-format", "json", "--setting-sources", "project", "--strict-mcp-config", "--tools", ""}
	if c.Model != "" {
		args = append(args, "--model", c.Model)
	}
	if cond != Pasted {
		tools := MemoryTools
		if c.NoFacts {
			tools = slices.DeleteFunc(slices.Clone(tools), func(t string) bool { return t == FactsTool })
			args = append(args, "--disallowedTools", FactsTool)
		}
		args = append(args, "--mcp-config", mcpConfig, "--allowedTools", strings.Join(tools, ","))
	}
	return args
}

func (c ClaudeCLI) mcpConfig(cond Condition) (string, error) {
	srv := server(cond, c.Basalto, c.Before, c.Tap, filepath.Join(c.WorkDir, callsFile))
	cfg := map[string]any{"mcpServers": map[string]any{"basalto": map[string]any{
		"command": srv[0], "args": srv[1:],
		"env": map[string]string{"BASALTO_DB": c.DBPath},
	}}}
	b, _ := json.Marshal(cfg)
	path := filepath.Join(c.WorkDir, "basalto-mcp.json")
	return path, os.WriteFile(path, b, 0o600)
}

type claudeJSON struct {
	Result  string  `json:"result"`
	IsError bool    `json:"is_error"`
	Cost    float64 `json:"total_cost_usd"`
	Usage   struct {
		InputTokens              int `json:"input_tokens"`
		CacheCreationInputTokens int `json:"cache_creation_input_tokens"`
		CacheReadInputTokens     int `json:"cache_read_input_tokens"`
		OutputTokens             int `json:"output_tokens"`
	} `json:"usage"`
}

// Ask runs one prompt; the prompt goes on stdin (the pasted one is large).
func (c ClaudeCLI) Ask(ctx context.Context, cond Condition, prompt string) (string, Usage, error) {
	bin := c.Bin
	if bin == "" {
		bin = "claude"
	}
	calls := filepath.Join(c.WorkDir, callsFile)
	os.Remove(calls)
	cfg, err := c.mcpConfig(cond)
	if err != nil {
		return "", Usage{}, err
	}
	if c.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, c.Timeout)
		defer cancel()
	}
	cmd := exec.CommandContext(ctx, bin, c.Args(cond, cfg)...)
	cmd.Dir = c.WorkDir
	cmd.Stdin = strings.NewReader(prompt)
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	start := time.Now()
	err = cmd.Run()
	u := Usage{Latency: time.Since(start)}
	if err != nil {
		return "", u, fmt.Errorf("claude: %v: %s", err, strings.TrimSpace(errb.String()))
	}
	var r claudeJSON
	if err := json.Unmarshal(out.Bytes(), &r); err != nil {
		return "", u, fmt.Errorf("claude output: %v", err)
	}
	u.InputTokens = r.Usage.InputTokens + r.Usage.CacheCreationInputTokens + r.Usage.CacheReadInputTokens
	u.CachedTokens = r.Usage.CacheReadInputTokens
	u.OutputTokens = r.Usage.OutputTokens
	u.CostUSD = r.Cost
	if u.Calls, err = readCalls(calls); err != nil {
		return "", u, err
	}
	if r.IsError {
		return r.Result, u, fmt.Errorf("claude reported an error: %s", r.Result)
	}
	return r.Result, u, nil
}
