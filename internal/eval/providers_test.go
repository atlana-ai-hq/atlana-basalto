package eval

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/atlana-ai-hq/atlana-basalto/internal/mcp"
	"time"
)

func TestCodexCLIArgsAndParsing(t *testing.T) {
	dir := t.TempDir()
	argsOut := filepath.Join(dir, "args")
	fake := filepath.Join(dir, "codex")
	os.WriteFile(fake, []byte("#!/bin/sh\nprintf '%s\\n' \"$@\" > "+argsOut+"\ncat > /dev/null\n"+
		`echo '{"type":"thread.started","thread_id":"t"}'`+"\n"+
		`echo '{"type":"item.completed","item":{"type":"reasoning","text":"thinking"}}'`+"\n"+
		`echo '{"type":"item.completed","item":{"type":"agent_message","text":"teal"}}'`+"\n"+
		`echo '{"type":"turn.completed","usage":{"input_tokens":120,"cached_input_tokens":100,"output_tokens":9}}'`+"\n"), 0o755)
	c := CodexCLI{Bin: fake, Model: "small", Basalto: "/bin/basalto", DBPath: "/tmp/x.db", WorkDir: dir}
	ans, u, err := c.Ask(ctx, Memory, "q")
	if err != nil || ans != "teal" || u.InputTokens != 120 || u.OutputTokens != 9 {
		t.Fatalf("%q %+v %v", ans, u, err)
	}
	b, _ := os.ReadFile(argsOut)
	for _, want := range []string{"exec\n", "--json\n", "--ignore-user-config\n", `approval_policy="never"`, `default_tools_approval_mode="approve"`, "--ephemeral\n", "read-only\n", "-m\nsmall\n", `mcp_servers.basalto.command="/bin/basalto"`, `mcp_servers.basalto.env={BASALTO_DB="/tmp/x.db"}`} {
		if !strings.Contains(string(b), want) {
			t.Errorf("memory args miss %q:\n%s", want, b)
		}
	}
	if _, _, err := c.Ask(ctx, Pasted, "q"); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(argsOut); strings.Contains(string(b), "mcp_servers") {
		t.Errorf("pasted must get no MCP:\n%s", b)
	}
	// A failed turn is an error.
	os.WriteFile(fake, []byte("#!/bin/sh\ncat > /dev/null\necho '{\"type\":\"turn.failed\",\"error\":{\"message\":\"model not found\"}}'\n"), 0o755)
	if _, _, err := c.Ask(ctx, Pasted, "q"); err == nil || !strings.Contains(err.Error(), "model not found") {
		t.Errorf("want failure, got %v", err)
	}
}

func TestOllamaPastedAndRecall(t *testing.T) {
	var got []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Model    string
			Messages []struct{ Content string }
			Options  map[string]any
		}
		json.NewDecoder(r.Body).Decode(&body)
		got = append(got, body.Messages[0].Content)
		if body.Options["num_ctx"].(float64) != 4096 || body.Model != "qwen3:8b" {
			t.Errorf("request %+v", body)
		}
		json.NewEncoder(w).Encode(map[string]any{"message": map[string]string{"content": " teal "}, "prompt_eval_count": 300, "eval_count": 4})
	}))
	defer srv.Close()
	o := Ollama{URL: srv.URL, Model: "qwen3:8b", NumCtx: 4096, Recall: func(_ context.Context, q, _ string) (string, error) {
		return "[3:1] we picked teal for " + q, nil
	}}
	q := Question{Question: "Which colour?"}
	ans, u, err := o.Ask(ctx, Memory, Prompt(Memory, q, ""))
	if err != nil || ans != "teal" || u.InputTokens != 300 || u.OutputTokens != 4 {
		t.Fatalf("%q %+v %v", ans, u, err)
	}
	if !strings.Contains(got[0], "<memory>\n[3:1] we picked teal for Which colour?\n</memory>") || strings.Contains(got[0], "basalto tools") {
		t.Errorf("memory prompt: %q", got[0])
	}
	if _, _, err := o.Ask(ctx, Pasted, Prompt(Pasted, q, "HISTORY")); err != nil || !strings.Contains(got[1], "HISTORY") || strings.Contains(got[1], "<memory>") {
		t.Errorf("pasted prompt: %q %v", got[1], err)
	}
}

func TestMultiProviderDecide(t *testing.T) {
	mk := func(p string, c Condition, v Verdict, tok int) Result {
		return Result{Provider: p, Condition: c, Verdict: v, Usage: Usage{InputTokens: tok, Latency: time.Second}}
	}
	rs := []Result{
		mk("claude:h", Memory, Correct, 10), mk("claude:h", Pasted, Correct, 100),
		mk("ollama:q", Memory, Correct, 10), mk("ollama:q", Pasted, Wrong, 100),
	}
	if o := Decide(Summarize(rs), time.Millisecond); !o.Pass || !strings.Contains(strings.Join(o.Reasons, "\n"), "ollama:q: accuracy: memory 100% >= pasted 0%") {
		t.Fatalf("%+v", o)
	}
	rs = append(rs, mk("codex:s", Memory, Wrong, 10), mk("codex:s", Pasted, Correct, 100))
	if o := Decide(Summarize(rs), time.Millisecond); o.Pass {
		t.Fatal("one provider failing must fail the run")
	}
	rep := Report(ReportInfo{HookP95: time.Millisecond}, rs)
	if !strings.Contains(rep, "| ollama:q | pasted | 0% |") || !strings.Contains(rep, "NO-GO") {
		t.Errorf("report:\n%s", rep)
	}
}

func TestRecallFuncOnInstalledCorpus(t *testing.T) {
	recs, err := LoadCorpus(privateCorpus(t, "corpus.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	db := filepath.Join(t.TempDir(), "d", "b.db")
	if err := InstallCorpus(ctx, db, recs); err != nil {
		t.Fatal(err)
	}
	recall, done, err := RecallFunc(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	defer done()
	// Words that appear in the history are found. (Paraphrases such as
	// "colours" for "color" are not: whole-message recall is weaker than a
	// model searching with tools, which US-10 measures.)
	out, err := recall(ctx, "What error did moons show with budget_exceeded when a session went over its token budget?", "")
	if err != nil || !strings.Contains(out, "5679") {
		t.Fatalf("recall should find the budget error: %v %.300q", err, out)
	}
	// US-13: terms find a paraphrased question that the message alone misses.
	alone, _ := recall(ctx, "Which colours did I choose for the moons brand?", "")
	with, _ := recall(ctx, "Which colours did I choose for the moons brand?", "color colors palette hex brand main secondary tertiary")
	if strings.Contains(strings.ToLower(alone), "7398cd") || !strings.Contains(strings.ToLower(with), "7398cd") {
		t.Errorf("terms should find the colours: alone=%v with=%v", strings.Contains(alone, "7398"), strings.Contains(with, "7398"))
	}
}

func TestFreshTokensDecide(t *testing.T) {
	r := func(c Condition, in, cached int) Result {
		return Result{Provider: "codex:s", Condition: c, Verdict: Correct, Usage: Usage{InputTokens: in, CachedTokens: cached, OutputTokens: 10, Latency: time.Second}}
	}
	// Memory reads more in total but most of it from the cache.
	rs := []Result{r(Memory, 190000, 170000), r(Pasted, 100000, 40000)}
	o := Decide(Summarize(rs), time.Millisecond)
	if !o.Pass || !strings.Contains(strings.Join(o.Reasons, "\n"), "fresh tokens: memory 20010 < pasted 60010") {
		t.Fatalf("%+v", o)
	}
	if rep := Report(ReportInfo{HookP95: time.Millisecond}, rs); !strings.Contains(rep, "| 190000 | 170000 | 20000 | 10 |") {
		t.Errorf("report:\n%s", rep)
	}
	// Saved results round-trip through JSON.
	b, _ := json.Marshal(Saved{Info: ReportInfo{Model: "m"}, Results: rs})
	var sv Saved
	if err := json.Unmarshal(b, &sv); err != nil || sv.Results[0].Usage.CachedTokens != 170000 || sv.Info.Model != "m" {
		t.Fatalf("%v %+v", err, sv)
	}
}

func TestOllamaRewriteThenRecall(t *testing.T) {
	var prompts []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct{ Messages []struct{ Content string } }
		json.NewDecoder(r.Body).Decode(&body)
		prompts = append(prompts, body.Messages[0].Content)
		reply := "teal"
		if strings.HasPrefix(body.Messages[0].Content, RewritePrompt) {
			reply = "color palette hex"
		}
		json.NewEncoder(w).Encode(map[string]any{"message": map[string]string{"content": reply}, "prompt_eval_count": 100, "eval_count": 5})
	}))
	defer srv.Close()
	var gotTerms string
	o := Ollama{URL: srv.URL, Model: "m", Rewrite: true, Recall: func(_ context.Context, q, terms string) (string, error) {
		gotTerms = terms
		return "[3:1] teal", nil
	}}
	ans, u, err := o.Ask(ctx, Memory, Prompt(Memory, Question{Question: "Which colour?"}, ""))
	if err != nil || ans != "teal" || gotTerms != "color palette hex" || len(prompts) != 2 || u.InputTokens != 200 || u.OutputTokens != 10 {
		t.Fatalf("ans=%q terms=%q calls=%d usage=%+v err=%v", ans, gotTerms, len(prompts), u, err)
	}
	// A failed rewrite still answers, with no terms.
	o.URL = "http://127.0.0.1:1"
	o.Recall = func(_ context.Context, q, terms string) (string, error) { gotTerms = terms; return "", nil }
	o.Ask(ctx, Memory, Prompt(Memory, Question{Question: "Which colour?"}, ""))
	if gotTerms != "" {
		t.Errorf("failed rewrite must give no terms: %q", gotTerms)
	}
}

type fakeTools struct{ calls []string }

func (f *fakeTools) Tools() []mcp.ToolSpec {
	return []mcp.ToolSpec{{Name: "search", Description: "d", Schema: map[string]any{"type": "object"}}}
}
func (f *fakeTools) CallTool(_ context.Context, name string, args json.RawMessage) string {
	f.calls = append(f.calls, name+" "+string(args))
	return "[3:1] we picked teal"
}

func TestOllamaToolLoop(t *testing.T) {
	round := 0
	var last []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Messages []map[string]any
			Tools    []any
		}
		json.NewDecoder(r.Body).Decode(&body)
		last = body.Messages
		round++
		msg := map[string]any{"role": "assistant", "content": "teal"}
		if round == 1 {
			if len(body.Tools) != 1 {
				t.Errorf("tools not sent: %v", body.Tools)
			}
			msg = map[string]any{"role": "assistant", "content": "", "tool_calls": []any{
				map[string]any{"function": map[string]any{"name": "search", "arguments": map[string]any{"query": "colour"}}}}}
		}
		json.NewEncoder(w).Encode(map[string]any{"message": msg, "prompt_eval_count": 100, "eval_count": 5})
	}))
	defer srv.Close()
	ft := &fakeTools{}
	o := Ollama{URL: srv.URL, Model: "m", Tools: ft}
	ans, u, err := o.Ask(ctx, Memory, "Which colour?")
	if err != nil || ans != "teal" || round != 2 || u.InputTokens != 200 {
		t.Fatalf("ans=%q rounds=%d usage=%+v err=%v", ans, round, u, err)
	}
	if len(ft.calls) != 1 || ft.calls[0] != `search {"query":"colour"}` {
		t.Errorf("calls %v", ft.calls)
	}
	if n := len(last); n != 3 || last[2]["role"] != "tool" || last[2]["tool_name"] != "search" || last[2]["content"] != "[3:1] we picked teal" {
		t.Errorf("tool result not sent back: %v", last)
	}
}
