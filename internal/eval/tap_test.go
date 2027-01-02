package eval

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTapPassesEverythingAndSavesCalls(t *testing.T) {
	in := `{"id":1,"method":"initialize"}
{"id":2,"method":"tools/call","params":{"name":"search","arguments":{"query":"a","related":["b"]}}}
not json
{"id":3,"method":"tools/call","params":{"name":"facts"}}`
	log := filepath.Join(t.TempDir(), "calls.jsonl")
	var out, errw bytes.Buffer
	if err := Tap(ctx, log, []string{"cat"}, strings.NewReader(in), &out, &errw); err != nil || out.String() != in {
		t.Fatalf("%v: %q", err, out.String())
	}
	calls, err := readCalls(log)
	if err != nil || len(calls) != 2 || calls[0].Tool != "search" || !calls[0].Related() || calls[1].Tool != "facts" || calls[1].Related() {
		t.Fatalf("%v %+v", err, calls)
	}
	if calls, err := readCalls(filepath.Join(t.TempDir(), "none")); err != nil || calls != nil {
		t.Errorf("%v %v", calls, err)
	}
	if err := os.WriteFile(log, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := readCalls(log); err == nil {
		t.Error("a broken log must not pass for no calls")
	}
	if err := Tap(ctx, log, []string{"false"}, strings.NewReader(""), &out, &errw); err == nil {
		t.Error("the server's failure is hidden")
	}
}

func TestBeforeRunsTheEarlierBinary(t *testing.T) {
	c := CodexCLI{Basalto: "new", Before: "old", Tap: "ev", WorkDir: "/w"}
	for cond, want := range map[Condition]string{
		Memory: `mcp_servers.basalto.args=["tap","--log","/w/calls.jsonl","--","new","mcp"`,
		Before: `mcp_servers.basalto.args=["tap","--log","/w/calls.jsonl","--","old","mcp"`,
	} {
		if got := strings.Join(c.Args(cond), " "); !strings.Contains(got, want) {
			t.Errorf("%s: %s", cond, got)
		}
	}
	if got := strings.Join(c.Args(Pasted), " "); strings.Contains(got, "basalto") {
		t.Errorf("pasted has tools: %s", got)
	}
}

func TestReportShowsSearchesAndBefore(t *testing.T) {
	q := Question{ID: "q1", Kind: "planted", Planted: []string{"x"}}
	u := Usage{Calls: []Call{{"search", []byte(`{"query":"a|b","related":["c"]}`)}, {"search", []byte(`{"query":"d"}`)}}}
	rs := []Result{{Question: q, Condition: Memory, Verdict: Correct, Usage: u}, {Question: q, Condition: Before, Verdict: Wrong}, {Question: q, Condition: Pasted, Verdict: Correct}}
	out := Report(ReportInfo{}, rs)
	for _, want := range []string{"| - | memory | 2 | 2 | 1 |", `a\|b`, "1 points with memory, 0 with the earlier memory: memory is more accurate", "1 points with memory, 1 pasted: no clear"} {
		if !strings.Contains(out, want) {
			t.Errorf("no %q in\n%s", want, out)
		}
	}
}
