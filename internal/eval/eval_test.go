package eval

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/atlana-ai-hq/atlana-basalto/internal/store"
)

var ctx = context.Background()

func repo(p string) string { return filepath.Join("..", "..", p) }

// privateCorpus is a real-session file (corpus or question set) kept out of the public repo
// (eval/private, gitignored). Tests that need it skip without it.
func privateCorpus(t *testing.T, name string) string {
	t.Helper()
	p := repo("eval/private/" + name)
	if _, err := os.Stat(p); err != nil {
		t.Skipf("%s not present (private corpus, not in the public repo)", p)
	}
	return p
}

func TestScoreExactPartialWrong(t *testing.T) {
	q := Question{Expect: [][]string{{"7398cd"}, {"7b73cd"}, {"73c5cd"}}}
	for ans, want := range map[string]Verdict{
		"Main `#7398CD`, secondary #7B73CD and tertiary #73c5cd.":   Correct,
		"The main colour was #7398cd; I don't remember the others.": Partial,
		"Blue and purple.": Wrong,
		"":                 Wrong,
	} {
		if got := Score(q, ans); got != want {
			t.Errorf("%q: %s, want %s", ans, got, want)
		}
	}
}

func TestScoreIgnoresAccentsAndNeedsWholeWords(t *testing.T) {
	if Score(Question{Expect: [][]string{{"decisao"}}}, "A DECISÃO foi essa") != Correct {
		t.Error("accents and case should be ignored")
	}
	q := Question{Expect: [][]string{{"3", "three"}, {"separate"}}}
	if got := Score(q, "it used 3000 tokens, kept separate"); got != Partial {
		t.Errorf("3 must not match 3000: %s", got)
	}
	if got := Score(Question{Expect: [][]string{{"go"}}}, "MongoDB"); got != Wrong {
		t.Errorf("go must not match mongo: %s", got)
	}
	if got := Score(Question{Expect: [][]string{{".moons/moons/plan-keeper/moon.yaml"}}}, "at `.moons/moons/plan-keeper/moon.yaml`."); got != Correct {
		t.Errorf("paths with punctuation around: %s", got)
	}
}

func TestQuestionSet(t *testing.T) {
	qs, err := LoadQuestions(privateCorpus(t, "questions.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if len(qs) != 20 {
		t.Fatalf("%d questions, want 20", len(qs))
	}
	kinds := map[string]int{}
	for _, q := range qs {
		kinds[q.Kind]++
	}
	if kinds["decision"] == 0 || kinds["error"] == 0 || kinds["file"] == 0 {
		t.Fatalf("questions must cover decisions, errors and files: %v", kinds)
	}
	// Every answer is grounded: the source event exists in the corpus and
	// holds at least one expected keyword group.
	recs, err := LoadCorpus(privateCorpus(t, "corpus.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	events := map[string]string{}
	seq := map[string]int{}
	for _, r := range recs {
		s := short(r.SessionExt)
		seq[s]++
		events[s+":"+itoa(seq[s])] = r.Text
	}
	for _, q := range qs {
		text, ok := events[q.Source]
		if !ok {
			t.Errorf("%s: source %s not in the corpus", q.ID, q.Source)
			continue
		}
		if Score(q, text) == Wrong {
			t.Errorf("%s: source %s doesn't support the answer: %.120q", q.ID, q.Source, text)
		}
	}
}

func itoa(n int) string { b, _ := json.Marshal(n); return string(b) }

func TestCorpusIsRedacted(t *testing.T) {
	b, err := os.ReadFile(privateCorpus(t, "corpus.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	for _, leak := range []string{"ghp_", "github_pat_", "AKIA", "-----BEGIN", "sk-ant-"} {
		if strings.Contains(string(b), leak) {
			t.Errorf("corpus contains %q", leak)
		}
	}
}

func TestTranscriptToHookPayloads(t *testing.T) {
	lines := []string{
		`{"type":"user","sessionId":"s1","cwd":"/p","timestamp":"2026-12-01T10:00:00Z","promptId":"p1","message":{"content":"use SQLite with WAL"}}`,
		`{"type":"user","sessionId":"s1","timestamp":"2026-12-01T10:00:01Z","message":{"content":"<command-name>/clear</command-name>"}}`,
		`{"type":"user","sessionId":"s1","timestamp":"2026-12-01T10:00:01Z","isMeta":true,"message":{"content":"injected"}}`,
		`{"type":"user","sessionId":"s1","timestamp":"2026-12-01T10:00:01Z","isSidechain":true,"message":{"content":"subagent prompt"}}`,
		`{"type":"assistant","sessionId":"s1","timestamp":"2026-12-01T10:00:02Z","message":{"content":[{"type":"text","text":"ASSISTANT"},{"type":"tool_use","id":"t1","name":"Edit","input":{"file_path":"/p/a.go"}},{"type":"tool_use","id":"t2","name":"Bash","input":{"command":"go test"}}]}}`,
		`{"type":"user","sessionId":"s1","timestamp":"2026-12-01T10:00:03Z","message":{"content":[{"type":"tool_result","tool_use_id":"t1","content":"ok"},{"type":"tool_result","tool_use_id":"t2","is_error":true,"content":[{"type":"text","text":"Exit code 1\nFAIL"}]}]}}`,
		`not json`,
	}
	evs, err := Transcript(strings.NewReader(strings.Join(lines, "\n")))
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, e := range evs {
		var p map[string]any
		json.Unmarshal(e.Payload, &p)
		got = append(got, p["hook_event_name"].(string))
	}
	if strings.Join(got, ",") != "UserPromptSubmit,PostToolUse,PostToolUseFailure" {
		t.Fatalf("events %v", got)
	}
	if !strings.Contains(string(evs[0].Payload), `"prompt_id":"p1"`) || !strings.Contains(string(evs[2].Payload), "Exit code 1") {
		t.Fatalf("payloads %s / %s", evs[0].Payload, evs[2].Payload)
	}
	if !evs[0].TS.Equal(time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)) {
		t.Errorf("ts %v", evs[0].TS)
	}
	for _, e := range evs {
		if strings.Contains(string(e.Payload), "ASSISTANT") || strings.Contains(string(e.Payload), "subagent") {
			t.Errorf("leaked %s", e.Payload)
		}
	}
}

func TestBuildExportInstallRoundTrip(t *testing.T) {
	dir := t.TempDir()
	tr := filepath.Join(dir, "s.jsonl")
	os.WriteFile(tr, []byte(`{"type":"user","sessionId":"s1","cwd":"/p","timestamp":"2026-12-01T10:00:00Z","promptId":"p1","message":{"content":"decidimos usar SQLite; token=abcdef123456"}}`+"\n"), 0o600)
	db := filepath.Join(dir, "a", "b.db")
	if res, err := BuildCorpus(ctx, db, []string{dir}); err != nil || res.Inserted != 1 {
		t.Fatalf("%+v %v", res, err)
	}
	out := filepath.Join(dir, "corpus.jsonl")
	f, _ := os.Create(out)
	if n, err := ExportCorpus(ctx, db, f); err != nil || n != 1 {
		t.Fatalf("export %d %v", n, err)
	}
	f.Close()
	recs, err := LoadCorpus(out)
	if err != nil || len(recs) != 1 || !strings.Contains(recs[0].Text, "[REDACTED:") || len(recs[0].Redactions) != 1 {
		t.Fatalf("%+v %v", recs, err)
	}
	db2 := filepath.Join(dir, "c", "b.db")
	if err := InstallCorpus(ctx, db2, recs); err != nil {
		t.Fatal(err)
	}
	st, _ := store.OpenReadOnly(ctx, db2)
	defer st.Close()
	var n int
	st.DB.QueryRow(`SELECT count(*) FROM events_fts WHERE events_fts MATCH 'decidimos'`).Scan(&n)
	if n != 1 {
		t.Fatalf("installed corpus not searchable: %d", n)
	}
	if ctxText := RenderContext(recs); !strings.Contains(ctxText, "[s1:1 2026-12-01T10:00 prompt] decidimos") {
		t.Fatalf("render: %s", ctxText)
	}
}

type fakeModel struct {
	answers map[Condition]map[string]string
}

func (f fakeModel) Ask(_ context.Context, cond Condition, prompt string) (string, Usage, error) {
	for q, a := range f.answers[cond] {
		if strings.Contains(prompt, q) {
			if a == "ERR" {
				return "", Usage{}, errors.New("boom")
			}
			return a, Usage{InputTokens: len(prompt) / 4, OutputTokens: 10, Latency: time.Second}, nil
		}
	}
	return "unknown", Usage{InputTokens: len(prompt) / 4, OutputTokens: 1, Latency: time.Second}, nil
}

func TestRunSummarizeDecideAndReport(t *testing.T) {
	qs := []Question{
		{ID: "a", Kind: "decision", Question: "Colour?", Expect: [][]string{{"teal"}}},
		{ID: "b", Kind: "error", Question: "Error?", Expect: [][]string{{"422"}, {"target_commitish"}}},
	}
	pasted := strings.Repeat("history line\n", 2000)
	m := fakeModel{answers: map[Condition]map[string]string{
		Memory: {"Colour?": "teal", "Error?": "HTTP 422, target_commitish invalid"},
		Pasted: {"Colour?": "teal", "Error?": "ERR"},
	}}
	rs := Run(ctx, m, qs, pasted, Memory, Pasted)
	if len(rs) != 4 || rs[3].Err == "" || rs[3].Verdict != Wrong {
		t.Fatalf("results %+v", rs)
	}
	if !strings.Contains(Prompt(Pasted, qs[0], pasted), "<history>") || strings.Contains(Prompt(Memory, qs[0], pasted), "<history>") {
		t.Fatal("only pasted gets the history")
	}
	ss := Summarize(rs)
	if ss[0].Accuracy != 1 || ss[1].Accuracy != 0.5 || ss[0].InputTokens >= ss[1].InputTokens {
		t.Fatalf("summary %+v", ss)
	}
	if o := Decide(ss, 8*time.Millisecond); !o.Pass {
		t.Fatalf("should pass: %v", o.Reasons)
	}
	if o := Decide(ss, 80*time.Millisecond); o.Pass {
		t.Fatal("hook p95 over 50 ms must fail")
	}
	if o := Decide(ss, 0); o.Pass {
		t.Fatal("unmeasured hook p95 must fail")
	}
	rep := Report(ReportInfo{Model: "fake", Date: "2026-12-08", CorpusEvents: 2, HookP95: 8 * time.Millisecond}, rs)
	for _, want := range []string{"## Outcome: GO", "| memory | 100% |", "| pasted | 50% |", "error: boom", "Hook latency p95: 8.0 ms"} {
		if !strings.Contains(rep, want) {
			t.Errorf("report misses %q:\n%s", want, rep)
		}
	}
	// Worse memory accuracy is a NO-GO.
	m.answers[Memory]["Colour?"] = "blue"
	m.answers[Memory]["Error?"] = "blue"
	if rep := Report(ReportInfo{HookP95: time.Millisecond}, Run(ctx, m, qs, pasted, Memory, Pasted)); !strings.Contains(rep, "NO-GO") {
		t.Error("lower memory accuracy should be NO-GO")
	}
}

func TestClaudeCLIArgsAndParsing(t *testing.T) {
	dir := t.TempDir()
	argsOut := filepath.Join(dir, "args")
	fake := filepath.Join(dir, "claude")
	os.WriteFile(fake, []byte("#!/bin/sh\nprintf '%s\\n' \"$@\" > "+argsOut+"\ncat > /dev/null\n"+
		`echo '{"result":"teal","is_error":false,"usage":{"input_tokens":10,"cache_creation_input_tokens":5,"cache_read_input_tokens":100,"output_tokens":7}}'`+"\n"), 0o755)
	c := ClaudeCLI{Bin: fake, Model: "m", Basalto: "/bin/basalto", DBPath: "/tmp/x.db", WorkDir: dir}
	ans, u, err := c.Ask(ctx, Memory, "q")
	if err != nil || ans != "teal" || u.InputTokens != 115 || u.OutputTokens != 7 {
		t.Fatalf("%q %+v %v", ans, u, err)
	}
	args, _ := os.ReadFile(argsOut)
	got := string(args)
	for _, want := range []string{"-p\n", "--strict-mcp-config\n", "--tools\n\n", "--mcp-config\n", "mcp__basalto__search", "--model\nm\n", "--setting-sources\nproject\n"} {
		if !strings.Contains(got, want) {
			t.Errorf("memory args miss %q:\n%s", want, got)
		}
	}
	cfg, _ := os.ReadFile(filepath.Join(dir, "basalto-mcp.json"))
	if !strings.Contains(string(cfg), `"BASALTO_DB":"/tmp/x.db"`) || !strings.Contains(string(cfg), `"--read","shared"`) {
		t.Errorf("mcp config %s", cfg)
	}
	if _, _, err := c.Ask(ctx, Pasted, "q"); err != nil {
		t.Fatal(err)
	}
	args, _ = os.ReadFile(argsOut)
	if strings.Contains(string(args), "--mcp-config") || !strings.Contains(string(args), "--tools\n\n") {
		t.Errorf("pasted must get no MCP and no tools:\n%s", args)
	}
}

// US-10: the harder set is grounded in corpus v2; abstain questions have no
// source and their answer must not be in the corpus.
func TestQuestionSetV2(t *testing.T) {
	qs, err := LoadQuestions(privateCorpus(t, "questions-v2.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	recs, err := LoadCorpus(privateCorpus(t, "corpus-v2.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	events := map[string]string{}
	seq := map[string]int{}
	var all strings.Builder
	for _, r := range recs {
		s := short(r.SessionExt)
		seq[s]++
		events[s+":"+itoa(seq[s])] = r.Text
		all.WriteString(strings.ToLower(r.Text) + "\n")
	}
	kinds := map[string]int{}
	for _, q := range qs {
		kinds[q.Kind]++
		if q.Kind == "abstain" {
			if q.Source != "none" || Score(q, "unknown") != Correct {
				t.Errorf("%s: abstain needs source none and to accept unknown", q.ID)
			}
			continue
		}
		text, ok := events[q.Source]
		if !ok {
			t.Errorf("%s: source %s not in corpus v2", q.ID, q.Source)
			continue
		}
		if Score(q, text) == Wrong {
			t.Errorf("%s: source %s doesn't support the answer: %.160q", q.ID, q.Source, text)
		}
	}
	if len(qs) != 19 {
		t.Errorf("%d questions, want 19", len(qs))
	}
	for _, k := range []string{"paraphrase", "temporal", "multihop", "abstain", "superseded"} {
		if kinds[k] == 0 {
			t.Errorf("no %s questions: %v", k, kinds)
		}
	}
	if strings.Contains(all.String(), "kubernetes cluster") {
		t.Error("h12 must not be answerable")
	}
}

// TestQuestionSetFacts grounds the US-11 set: every source is a keyed
// decision that supports the answer, and the facts tool over the installed
// corpus gives exactly the expected current value for each key.
func TestQuestionSetFacts(t *testing.T) {
	qs, err := LoadQuestions(repo("eval/questions-facts.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	recs, err := LoadCorpus(repo("eval/corpus-facts.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	byCite := map[string]store.Record{}
	seq := map[string]int{}
	for _, r := range recs {
		s := short(r.SessionExt)
		seq[s]++
		byCite[s+":"+itoa(seq[s])] = r
	}
	db := filepath.Join(t.TempDir(), "b.db")
	if err := InstallCorpus(context.Background(), db, recs); err != nil {
		t.Fatal(err)
	}
	srv, closeSrv, err := ToolServerFor(context.Background(), db)
	if err != nil {
		t.Fatal(err)
	}
	defer closeSrv()
	facts := srv.CallTool(context.Background(), "facts", json.RawMessage(`{"history":false}`))
	for _, q := range qs {
		if q.Kind == "abstain" {
			if q.Source != "none" || Score(q, "unknown") != Correct {
				t.Errorf("%s: abstain needs source none and to accept unknown", q.ID)
			}
			continue
		}
		r, ok := byCite[q.Source]
		if !ok || r.Kind != "decision" || !strings.Contains(r.Payload, `"fact"`) {
			t.Errorf("%s: source %s is not a keyed decision", q.ID, q.Source)
			continue
		}
		expectOnly := Question{Expect: q.Expect}
		if Score(expectOnly, r.Text) != Correct {
			t.Errorf("%s: source doesn't support the answer: %q", q.ID, r.Text)
		}
		// The fact line for this key must carry the current value and cite the source.
		var key struct{ Fact string }
		json.Unmarshal([]byte(r.Payload), &key)
		line := ""
		for _, l := range strings.Split(facts, "\n") {
			if strings.HasPrefix(l, "- "+key.Fact+":") {
				line = l
			}
		}
		if Score(expectOnly, line) != Correct {
			t.Errorf("%s: facts line for %s = %q", q.ID, key.Fact, line)
		}
	}
	if len(qs) != 6 {
		t.Errorf("%d questions, want 6", len(qs))
	}
}

func TestRescoreAndNoFacts(t *testing.T) {
	rs := []Result{{Question: Question{ID: "f01"}, Answer: "Postgres, after SQLite", Verdict: Wrong}}
	if err := Rescore(rs, []Question{{ID: "f01", Expect: [][]string{{"postgres"}}}}); err != nil || rs[0].Verdict != Correct {
		t.Errorf("rescore: %v %v", rs[0].Verdict, err)
	}
	if err := Rescore(rs, nil); err == nil {
		t.Error("rescore must fail on an unknown question id")
	}
	with := strings.Join(ClaudeCLI{}.Args(Memory, "cfg"), " ")
	without := strings.Join(ClaudeCLI{NoFacts: true}.Args(Memory, "cfg"), " ")
	if !strings.Contains(with, FactsTool) || strings.Contains(with, "--disallowedTools") {
		t.Errorf("with facts: %s", with)
	}
	if !strings.Contains(without, "--disallowedTools "+FactsTool) || strings.Contains(without, "session_summary,"+FactsTool) {
		t.Errorf("no facts: %s", without)
	}
}
