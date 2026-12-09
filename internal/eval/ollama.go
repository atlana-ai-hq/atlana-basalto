package eval

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/atlana-ai-hq/atlana-basalto/internal/mcp"
	"github.com/atlana-ai-hq/atlana-basalto/internal/scope"
	"github.com/atlana-ai-hq/atlana-basalto/internal/store"
)

// Ollama answers with a local model through Ollama's /api/chat (no tokens
// billed). It is chat-only, like Moons' API drivers: under Memory it gets
// snippets from Recall in the prompt instead of tools, which is how Moons
// gives chat-only models their memory (US-8). NumCtx is the context window:
// a pasted history longer than it is cut by Ollama, as it would be in use.
type Ollama struct {
	URL     string // default http://127.0.0.1:11434
	Model   string // e.g. qwen3:8b
	NumCtx  int    // default 8192
	Recall  func(ctx context.Context, question, terms string) (string, error)
	Rewrite bool // US-13: ask the model for search terms before recall
	// Tools, when set, replaces recall under Memory: the model calls
	// Basalto's search and read through Ollama's tool calling (US-13).
	Tools   ToolServer
	HTTP    *http.Client
	Timeout time.Duration
}

func (o Ollama) Ask(ctx context.Context, cond Condition, prompt string) (string, Usage, error) {
	if cond == Memory && o.Tools != nil {
		return o.askWithTools(ctx, prompt)
	}
	if cond == Memory {
		q := prompt
		if i := strings.LastIndex(prompt, "Question: "); i >= 0 {
			q = prompt[i+len("Question: "):]
		}
		var terms string
		var pre Usage
		if o.Rewrite {
			// Fails open: without terms, recall uses the question's words.
			terms, pre, _ = o.chat(ctx, RewritePrompt+q, 60)
		}
		mem := ""
		if o.Recall != nil {
			var err error
			if mem, err = o.Recall(ctx, q, terms); err != nil {
				return "", Usage{}, fmt.Errorf("recall: %v", err)
			}
		}
		prompt = instructions + "\n\n<memory>\n" + mem + "\n</memory>\n\nQuestion: " + q
		ans, u, err := o.chat(ctx, prompt, 0)
		u.InputTokens += pre.InputTokens
		u.OutputTokens += pre.OutputTokens
		u.Latency += pre.Latency
		return ans, u, err
	}
	return o.chat(ctx, prompt, 0)
}

// RewritePrompt asks a chat-only model for search words (US-13).
const RewritePrompt = "Write search keywords to find the answer to this question in a log of my past coding sessions (my prompts, error messages and file paths). Give 8 to 12 single words, space-separated, nothing else: the exact words the log would likely contain, synonyms, other spellings (US and UK), technical names, and Portuguese equivalents.\n\nQuestion: "

// chat sends one prompt; maxOut > 0 caps the reply (without it, qwen3 kept
// writing search terms until the timeout in the first US-13 run).
func (o Ollama) chat(ctx context.Context, prompt string, maxOut int) (string, Usage, error) {
	m, u, err := o.call(ctx, []ollamaMsg{{Role: "user", Content: prompt}}, nil, maxOut)
	return strings.TrimSpace(m.Content), u, err
}

type ollamaMsg struct {
	Role      string           `json:"role"`
	Content   string           `json:"content"`
	ToolName  string           `json:"tool_name,omitempty"`
	ToolCalls []ollamaToolCall `json:"tool_calls,omitempty"`
}

type ollamaToolCall struct {
	Function struct {
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
	} `json:"function"`
}

// call is one /api/chat request; maxOut > 0 caps the reply.
func (o Ollama) call(ctx context.Context, msgs []ollamaMsg, tools []map[string]any, maxOut int) (ollamaMsg, Usage, error) {
	url := o.URL
	if url == "" {
		url = "http://127.0.0.1:11434"
	}
	numCtx := o.NumCtx
	if numCtx <= 0 {
		numCtx = 8192
	}
	opts := map[string]any{"num_ctx": numCtx, "temperature": 0}
	if maxOut > 0 {
		opts["num_predict"] = maxOut
	}
	payload := map[string]any{"model": o.Model, "stream": false, "think": false, "messages": msgs, "options": opts}
	if len(tools) > 0 {
		payload["tools"] = tools
	}
	body, _ := json.Marshal(payload)
	if o.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, o.Timeout)
		defer cancel()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url+"/api/chat", bytes.NewReader(body))
	if err != nil {
		return ollamaMsg{}, Usage{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	hc := o.HTTP
	if hc == nil {
		hc = http.DefaultClient
	}
	start := time.Now()
	resp, err := hc.Do(req)
	u := Usage{Latency: time.Since(start)}
	if err != nil {
		return ollamaMsg{}, u, err
	}
	defer resp.Body.Close()
	var r struct {
		Message         ollamaMsg `json:"message"`
		PromptEvalCount int       `json:"prompt_eval_count"`
		EvalCount       int       `json:"eval_count"`
		Error           string    `json:"error"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&r); err != nil {
		return ollamaMsg{}, u, fmt.Errorf("ollama: %v", err)
	}
	u.Latency = time.Since(start)
	if resp.StatusCode != http.StatusOK || r.Error != "" {
		return ollamaMsg{}, u, fmt.Errorf("ollama: %d %s", resp.StatusCode, r.Error)
	}
	u.InputTokens, u.OutputTokens = r.PromptEvalCount, r.EvalCount
	return r.Message, u, nil
}

// MaxToolRounds caps the tool-calling loop of one answer.
const MaxToolRounds = 6

// askWithTools lets the model call Basalto's tools through Ollama's tool
// calling (US-13), the way Claude and Codex use the MCP server: search, read,
// search again, then answer.
func (o Ollama) askWithTools(ctx context.Context, prompt string) (string, Usage, error) {
	var specs []map[string]any
	for _, t := range o.Tools.Tools() {
		specs = append(specs, map[string]any{"type": "function", "function": map[string]any{
			"name": t.Name, "description": t.Description, "parameters": t.Schema}})
	}
	msgs := []ollamaMsg{{Role: "user", Content: prompt}}
	var total Usage
	for round := 0; ; round++ {
		tools := specs
		if round == MaxToolRounds {
			tools = nil // last round: answer with what was found
		}
		m, u, err := o.call(ctx, msgs, tools, 0)
		total.InputTokens += u.InputTokens
		total.OutputTokens += u.OutputTokens
		total.Latency += u.Latency
		if err != nil {
			return "", total, err
		}
		if len(m.ToolCalls) == 0 {
			return strings.TrimSpace(m.Content), total, nil
		}
		msgs = append(msgs, m)
		for _, c := range m.ToolCalls {
			out := o.Tools.CallTool(ctx, c.Function.Name, c.Function.Arguments)
			if os.Getenv("BASALTO_EVAL_DEBUG") != "" {
				fmt.Fprintf(os.Stderr, "tool %s %s -> %d chars: %.200q\n", c.Function.Name, c.Function.Arguments, len(out), out)
			}
			msgs = append(msgs, ollamaMsg{Role: "tool", ToolName: c.Function.Name, Content: out})
		}
	}
}

// RecallFunc opens the eval DB read-only and returns basalto recall over the
// shared scope (8 snippets, 1500 tokens), for chat-only models.
func RecallFunc(ctx context.Context, dbPath string) (func(ctx context.Context, q, terms string) (string, error), func(), error) {
	st, err := store.OpenReadOnly(ctx, dbPath)
	if err != nil {
		return nil, nil, err
	}
	sc, err := scope.Parse(scope.Shared, "")
	if err != nil {
		st.Close()
		return nil, nil, err
	}
	srv := &mcp.Server{Store: st, Scope: sc}
	return func(ctx context.Context, q, terms string) (string, error) {
		return srv.Recall(ctx, q, 8, 1500, terms)
	}, func() { st.Close() }, nil
}

// ToolServer is the in-process Basalto MCP server (mcp.Server).
type ToolServer interface {
	Tools() []mcp.ToolSpec
	CallTool(ctx context.Context, name string, args json.RawMessage) string
}

// ToolServerFor opens the eval DB read-only as a tool server over the
// shared scope.
func ToolServerFor(ctx context.Context, dbPath string) (ToolServer, func(), error) {
	st, err := store.OpenReadOnly(ctx, dbPath)
	if err != nil {
		return nil, nil, err
	}
	sc, err := scope.Parse(scope.Shared, "")
	if err != nil {
		st.Close()
		return nil, nil, err
	}
	return &mcp.Server{Store: st, Scope: sc}, func() { st.Close() }, nil
}
