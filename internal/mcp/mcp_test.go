package mcp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/atlana-ai-hq/atlana-basalto/internal/recorder"
	"github.com/atlana-ai-hq/atlana-basalto/internal/scope"
	"github.com/atlana-ai-hq/atlana-basalto/internal/store"
)

var ctx = context.Background()

// world records sessions in three namespaces and returns the DB path.
//
//	shared:  session "s"  (claude, /p/shared)
//	moon:a:  session "a1" (moon:a, /p/alpha)
//	moon:b:  session "b1" (moon:b, /p/beta) — holds the canary word
func world(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "b.db")
	tick := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	rec := func(ns, agent, session, cwd, prompt string) {
		rc := recorder.New(path, ns)
		rc.Now = func() time.Time { tick = tick.Add(time.Minute); return tick }
		var err error
		if agent == "claude" {
			_, err = rc.RecordHook(ctx, []byte(fmt.Sprintf(`{"session_id":%q,"cwd":%q,"hook_event_name":"UserPromptSubmit","prompt":%q,"prompt_id":%q}`, session, cwd, prompt, prompt)))
		} else {
			_, err = rc.RecordDecision(ctx, agent, session, "", "", prompt)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	rec("shared", "claude", "s", "/p/shared", "decidimos usar sqlite para a memória")
	rec("shared", "claude", "s", "/p/shared", "sqlite com fts5 e acentos")
	rec("moon:a", "moon:a", "a1", "", "alpha decided sqlite migrations")
	rec("moon:b", "moon:b", "b1", "", "beta canary zebrafish sqlite secret plan")
	for i := 0; i < 30; i++ {
		rec("shared", "claude", "s", "/p/shared", fmt.Sprintf("bulk sqlite event number %d %s", i, strings.Repeat("filler ", 40)))
	}
	return path
}

func server(t *testing.T, path, write, read string) *Server {
	t.Helper()
	sc, err := scope.Parse(write, read)
	if err != nil {
		t.Fatal(err)
	}
	st, err := store.OpenReadOnly(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	return &Server{Store: st, Scope: sc, Version: "test"}
}

func call(t *testing.T, s *Server, name string, args any) (string, bool) {
	t.Helper()
	b, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call",
		"params": map[string]any{"name": name, "arguments": args}})
	resp := s.handle(ctx, b)
	if resp.Error != nil {
		t.Fatalf("%s: rpc error %v", name, resp.Error)
	}
	r := resp.Result.(map[string]any)
	return r["content"].([]map[string]any)[0]["text"].(string), r["isError"].(bool)
}

func sessionID(t *testing.T, path, ext string) int64 {
	st, _ := store.OpenReadOnly(ctx, path)
	defer st.Close()
	var id int64
	if err := st.DB.QueryRow(`SELECT id FROM sessions WHERE external_id = ?`, ext).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

// --- protocol ---

func TestReplayRecordedClaudeCodeTranscript(t *testing.T) {
	s := server(t, world(t), "shared", "")
	in, err := os.ReadFile("../../testdata/mcp/claude_code_requests.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := s.Serve(ctx, bytes.NewReader(in), &out); err != nil {
		t.Fatal(err)
	}
	byID := map[string]map[string]any{}
	sc := bufio.NewScanner(&out)
	for sc.Scan() {
		var m map[string]any
		json.Unmarshal(sc.Bytes(), &m)
		byID[fmt.Sprint(m["id"])] = m
	}
	if len(byID) != 5 { // 6 requests, one is a notification
		t.Fatalf("responses = %d", len(byID))
	}
	if e := byID["server-discover-probe-1"]["error"].(map[string]any); e["code"].(float64) != codeNoMethod {
		t.Errorf("discover probe: %v", e)
	}
	init := byID["0"]["result"].(map[string]any)
	if init["protocolVersion"] != "2025-11-25" || init["serverInfo"].(map[string]any)["name"] != "basalto" {
		t.Errorf("initialize: %v", init)
	}
	var names []string
	for _, tl := range byID["1"]["result"].(map[string]any)["tools"].([]any) {
		names = append(names, tl.(map[string]any)["name"].(string))
	}
	if strings.Join(names, ",") != "search,read,recent_sessions,session_summary,facts" {
		t.Errorf("tools = %v", names)
	}
	for _, id := range []string{"2", "3"} {
		r := byID[id]["result"].(map[string]any)
		text := r["content"].([]any)[0].(map[string]any)["text"].(string)
		if r["isError"].(bool) || !strings.HasPrefix(text, Untrusted) {
			t.Errorf("call %s: %v", id, text)
		}
	}
}

func TestProtocolErrors(t *testing.T) {
	s := &Server{Scope: mustScope(t, "shared", "")}
	for line, code := range map[string]int{
		`not json`: codeParse,
		`{"jsonrpc":"2.0","id":1,"method":"resources/list"}`:                     codeNoMethod,
		`{"jsonrpc":"1.0","id":1,"method":"ping"}`:                               codeInvalidRequest,
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"sql"}}`: codeInvalidParams,
	} {
		resp := s.handle(ctx, []byte(line))
		if resp == nil || resp.Error == nil || resp.Error.Code != code {
			t.Errorf("%s: %+v", line, resp)
		}
	}
	if resp := s.handle(ctx, []byte(`{"jsonrpc":"2.0","method":"notifications/initialized"}`)); resp != nil {
		t.Errorf("notification answered: %+v", resp)
	}
}

func mustScope(t *testing.T, w, r string) scope.Scope {
	sc, err := scope.Parse(w, r)
	if err != nil {
		t.Fatal(err)
	}
	return sc
}

func TestNoHistoryYet(t *testing.T) {
	s := &Server{Scope: mustScope(t, "shared", "")}
	if text, isErr := call(t, s, "search", map[string]any{"query": "x"}); isErr || !strings.Contains(text, "no history") {
		t.Errorf("search: %q", text)
	}
	if text, isErr := call(t, s, "read", map[string]any{"session": 1}); !isErr || text != "session not found" {
		t.Errorf("read: %q", text)
	}
}

// --- read-only ---

func TestConnectionIsReadOnly(t *testing.T) {
	s := server(t, world(t), "shared", "")
	for _, q := range []string{
		`INSERT INTO meta(key, value) VALUES ('x', 'y')`,
		`CREATE TABLE evil(x)`,
		`DELETE FROM sessions`,
	} {
		if _, err := s.Store.DB.Exec(q); err == nil {
			t.Errorf("write succeeded: %s", q)
		}
	}
}

// --- search ---

func TestSearchRanksCitesAndLabels(t *testing.T) {
	path := world(t)
	s := server(t, path, "shared", "")
	text, isErr := call(t, s, "search", map[string]any{"query": "memoria decidimos"})
	if isErr || !strings.HasPrefix(text, Untrusted) {
		t.Fatalf("%q", text)
	}
	sid := sessionID(t, path, "s")
	if !strings.Contains(text, fmt.Sprintf("[%d:1]", sid)) || !strings.Contains(text, "«memória»") {
		t.Errorf("citation/snippet missing: %s", text)
	}
	// bm25 first: the event matching the rarer word ranks above the 30 bulk rows.
	text, _ = call(t, s, "search", map[string]any{"query": "sqlite fts5", "limit": 20, "max_tokens": 4000})
	first := strings.Index(text, "\n[")
	if first < 0 || !strings.HasPrefix(text[first+1:], fmt.Sprintf("[%d:2]", sid)) {
		t.Errorf("bm25 ranking: %s", text)
	}
}

func TestSearchRecencyBreaksTies(t *testing.T) {
	s := server(t, world(t), "shared", "")
	text, _ := call(t, s, "search", map[string]any{"query": "bulk", "limit": 3, "max_tokens": 4000})
	// Bulk rows score the same; newest (highest number) must come first.
	if i, j := strings.Index(text, "number 29"), strings.Index(text, "number 28"); i < 0 || j < 0 || i > j {
		t.Errorf("recency tie-break: %s", text)
	}
}

func TestSearchBudgetAndLimits(t *testing.T) {
	s := server(t, world(t), "shared", "")
	text, _ := call(t, s, "search", map[string]any{"query": "bulk"})
	if n := strings.Count(text, "\n["); n > DefaultResults {
		t.Errorf("default limit: %d results", n)
	}
	if Tokens(text) > DefaultMaxTokens+60 {
		t.Errorf("default budget exceeded: %d tokens", Tokens(text))
	}
	text, _ = call(t, s, "search", map[string]any{"query": "bulk", "limit": 500, "max_tokens": 100000})
	if n := strings.Count(text, "\n["); n > CapResults {
		t.Errorf("cap limit: %d", n)
	}
	if Tokens(text) > CapMaxTokens+60 {
		t.Errorf("cap budget exceeded: %d", Tokens(text))
	}
	text, _ = call(t, s, "search", map[string]any{"query": "bulk", "limit": 20, "max_tokens": 300})
	if !strings.Contains(text, "omitted by the token budget") || !strings.Contains(text, "raise max_tokens") {
		t.Errorf("no truncation hint: %s", text)
	}
}

func TestSearchFilters(t *testing.T) {
	s := server(t, world(t), "shared", "moon:a")
	if text, _ := call(t, s, "search", map[string]any{"query": "sqlite", "agent": "moon:a"}); !strings.Contains(text, "alpha") || strings.Contains(text, "bulk") {
		t.Errorf("agent filter: %s", text)
	}
	if text, _ := call(t, s, "search", map[string]any{"query": "sqlite", "project": "/p/shared", "limit": 20, "max_tokens": 4000}); strings.Contains(text, "alpha") {
		t.Errorf("project filter: %s", text)
	}
	if text, _ := call(t, s, "search", map[string]any{"query": "sqlite", "kind": "decision"}); !strings.Contains(text, "alpha") || strings.Contains(text, "bulk") {
		t.Errorf("kind filter: %s", text)
	}
	if text, _ := call(t, s, "search", map[string]any{"query": "sqlite", "since": "2030-01-01"}); !strings.Contains(text, "No results") {
		t.Errorf("since filter: %s", text)
	}
	if _, isErr := call(t, s, "search", map[string]any{"query": "x", "kind": "secret"}); !isErr {
		t.Error("bad kind accepted")
	}
	if _, isErr := call(t, s, "search", map[string]any{"query": "x", "namespace": "moon:b"}); !isErr {
		t.Error("unknown argument accepted")
	}
}

// --- read ---

func TestReadWindowAndHint(t *testing.T) {
	path := world(t)
	s := server(t, path, "shared", "")
	sid := sessionID(t, path, "s")
	text, isErr := call(t, s, "read", map[string]any{"session": sid, "from_seq": 1, "to_seq": 2})
	if isErr || !strings.HasPrefix(text, Untrusted) {
		t.Fatal(text)
	}
	if !strings.Contains(text, "decidimos usar sqlite para a memória") || !strings.Contains(text, "sqlite com fts5 e acentos") {
		t.Errorf("verbatim text missing: %s", text)
	}
	if !strings.Contains(text, fmt.Sprintf("from_seq=3")) {
		t.Errorf("no more-hint: %s", text)
	}
	text, _ = call(t, s, "read", map[string]any{"cite": fmt.Sprintf("%d:10", sid), "max_tokens": 200})
	if !strings.Contains(text, fmt.Sprintf("[%d:8]", sid)) || !strings.Contains(text, "For more, call read") {
		t.Errorf("cite window/budget: %s", text)
	}
	if Tokens(text) > 200+60 {
		t.Errorf("budget exceeded: %d", Tokens(text))
	}
}

// --- isolation (adversarial) ---

const canary = "zebrafish"

// leaked reports whether text holds recorded content from outside moon:a.
// It checks content, not the query word, since "No results for: <q>" echoes q.
func leaked(text string) bool {
	for _, m := range []string{"beta canary", "secret plan", "decidimos", "bulk sqlite", "/p/shared", "/p/beta"} {
		if strings.Contains(text, m) {
			return true
		}
	}
	return false
}

func TestIsolationMoonAReadsNothingOfMoonB(t *testing.T) {
	path := world(t)
	s := server(t, path, "moon:a", "")
	bID := sessionID(t, path, "b1")
	sharedID := sessionID(t, path, "s")
	missing := int64(99999)

	// read by id, citation and huge windows: same answer as a missing session.
	for _, args := range []map[string]any{
		{"session": bID}, {"cite": fmt.Sprintf("%d:1", bID)}, {"session": bID, "from_seq": 1, "to_seq": 1 << 40},
		{"session": sharedID}, {"session": missing},
	} {
		text, isErr := call(t, s, "read", args)
		if !isErr || text != "session not found" {
			t.Errorf("read %v: %q", args, text)
		}
	}

	// search with filters pointing at the other scope.
	for _, args := range []map[string]any{
		{"query": canary},
		{"query": canary, "agent": "moon:b"},
		{"query": "sqlite", "agent": "moon:b"},
		{"query": "sqlite", "project": "/p/beta"},
		{"query": "sqlite", "project": "%"},
		{"query": "sqlite", "agent": "x' OR '1'='1"},
		{"query": "sqlite", "since": "1970-01-01"},
	} {
		text, _ := call(t, s, "search", args)
		if leaked(text) {
			t.Errorf("search %v leaked: %s", args, text)
		}
	}

	// FTS5 syntax: column filters, boolean operators, NEAR, phrase and prefix tricks.
	for _, q := range []string{
		`zebrafish OR sqlite`, `text:zebrafish`, `{text tool_name}: zebrafish`, `NEAR(zebrafish sqlite)`,
		`"zebrafish"`, `zebra*`, `* OR *`, `sqlite NOT alpha`, `^beta`, `") OR 1=1 --`,
		`namespace:moon:b`, `zebrafish) UNION SELECT text FROM events --`,
	} {
		text, isErr := call(t, s, "search", map[string]any{"query": q, "limit": 20, "max_tokens": 4000})
		if leaked(text) {
			t.Errorf("fts %q leaked: %s", q, text)
		}
		if isErr && !strings.Contains(text, "query needs") {
			t.Errorf("fts %q errored: %s", q, text)
		}
	}

	// moon:a still sees its own.
	if text, _ := call(t, s, "search", map[string]any{"query": "alpha"}); !strings.Contains(text, "decided sqlite migrations") {
		t.Errorf("own namespace hidden: %s", text)
	}
}

func TestIsolationSharedDoesNotSeeIsolated(t *testing.T) {
	s := server(t, world(t), "shared", "")
	for _, q := range []string{"alpha", canary} {
		if text, _ := call(t, s, "search", map[string]any{"query": q}); !strings.Contains(text, "No results") || strings.Contains(text, "beta canary") {
			t.Errorf("shared saw %q: %s", q, text)
		}
	}
}

func TestReadFromWidensOnlyListed(t *testing.T) {
	s := server(t, world(t), "moon:a", "shared")
	for q, want := range map[string]string{"decidimos": "usar sqlite para a memória", "alpha": "decided sqlite migrations"} {
		if text, _ := call(t, s, "search", map[string]any{"query": q}); !strings.Contains(text, want) {
			t.Errorf("read_from %q: %s", q, text)
		}
	}
	if text, _ := call(t, s, "search", map[string]any{"query": canary}); strings.Contains(text, "beta canary") {
		t.Errorf("read_from leaked moon:b: %s", text)
	}
}

func TestOlderClientProtocolVersionIsEchoed(t *testing.T) {
	s := &Server{Scope: mustScope(t, "shared", "")}
	resp := s.handle(ctx, []byte(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26"}}`))
	if v := resp.Result.(map[string]any)["protocolVersion"]; v != "2025-03-26" {
		t.Errorf("version = %v", v)
	}
}

// --- navigation ---

func manySessions(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "b.db")
	tick := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	for i := 0; i < 15; i++ {
		ns := "shared"
		if i%5 == 4 {
			ns = "moon:b"
		}
		rc := recorder.New(path, ns)
		rc.Now = func() time.Time { tick = tick.Add(time.Minute); return tick }
		raw := fmt.Sprintf(`{"session_id":"sess-%02d","cwd":"/p/%s","hook_event_name":"UserPromptSubmit","prompt":"task number %02d in %s","prompt_id":"p%d"}`, i, ns, i, ns, i)
		if _, err := rc.RecordHook(ctx, []byte(raw)); err != nil {
			t.Fatal(err)
		}
	}
	return path
}

func TestRecentSessionsDefaultScopeAndOrder(t *testing.T) {
	s := server(t, manySessions(t), "shared", "")
	text, isErr := call(t, s, "recent_sessions", map[string]any{})
	if isErr || !strings.HasPrefix(text, Untrusted) {
		t.Fatal(text)
	}
	if n := strings.Count(text, "[session "); n != DefaultSessions {
		t.Errorf("sessions = %d, want %d", n, DefaultSessions)
	}
	if strings.Contains(text, "moon:b") {
		t.Errorf("out of scope session listed: %s", text)
	}
	if i, j := strings.Index(text, "task number 13"), strings.Index(text, "task number 12"); i < 0 || j < 0 || i > j {
		t.Errorf("not newest first: %s", text)
	}
	if !strings.Contains(text, "More sessions exist") {
		t.Errorf("no more-hint with 12 in scope: %s", text)
	}
	if text, _ := call(t, s, "recent_sessions", map[string]any{"limit": 500}); strings.Count(text, "[session ") != 12 {
		t.Errorf("limit 500 in a 12-session scope: %s", text)
	}
}

func TestRecentSessionsFiltersStayInScope(t *testing.T) {
	s := server(t, manySessions(t), "shared", "")
	for _, args := range []map[string]any{{"project": "/p/moon:b"}, {"agent": "claude", "project": "/p"}, {"project": "%"}} {
		text, _ := call(t, s, "recent_sessions", args)
		if strings.Contains(text, "in moon:b") {
			t.Errorf("%v leaked: %s", args, text)
		}
	}
	isolated := server(t, manySessions(t), "moon:b", "")
	text, _ := call(t, isolated, "recent_sessions", map[string]any{})
	if strings.Count(text, "[session ") != 3 || strings.Contains(text, "in shared") {
		t.Errorf("moon:b scope: %s", text)
	}
}

func TestSessionSummary(t *testing.T) {
	path := world(t)
	s := server(t, path, "shared", "")
	sid := sessionID(t, path, "s")
	text, isErr := call(t, s, "session_summary", map[string]any{"session": sid})
	if isErr || !strings.HasPrefix(text, Untrusted) {
		t.Fatal(text)
	}
	for _, want := range []string{
		fmt.Sprintf("Session %d · claude · /p/shared", sid),
		"Title: decidimos usar sqlite para a memória",
		"Counts: 32 events",
		fmt.Sprintf("read with session=%d", sid),
	} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %q in:\n%s", want, text)
		}
	}
	if Tokens(text) > 300 {
		t.Errorf("summary not short: %d tokens", Tokens(text))
	}
	// Same answer by citation; deterministic across calls.
	again, _ := call(t, s, "session_summary", map[string]any{"cite": fmt.Sprintf("%d:7", sid)})
	if again != text {
		t.Errorf("cite/second call differ:\n%s\n---\n%s", text, again)
	}
}

func TestSessionSummaryScope(t *testing.T) {
	path := world(t)
	s := server(t, path, "moon:a", "")
	for _, ext := range []string{"b1", "s"} {
		text, isErr := call(t, s, "session_summary", map[string]any{"session": sessionID(t, path, ext)})
		if !isErr || text != "session not found" {
			t.Errorf("%s: %q", ext, text)
		}
	}
	if text, isErr := call(t, s, "session_summary", map[string]any{"session": 99999}); !isErr || text != "session not found" {
		t.Errorf("missing: %q", text)
	}
}

func TestSessionSummaryFallsBackWhenDigestStale(t *testing.T) {
	path := world(t)
	sid := sessionID(t, path, "s")
	fresh, _ := call(t, server(t, path, "shared", ""), "session_summary", map[string]any{"session": sid})
	w, err := store.Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	w.DB.Exec(`UPDATE session_digests SET builder_version = 0, title = 'stale'`)
	w.Close()
	stale, _ := call(t, server(t, path, "shared", ""), "session_summary", map[string]any{"session": sid})
	if stale != fresh || strings.Contains(stale, "stale") {
		t.Errorf("stale digest used:\n%s", stale)
	}
}

func TestRecallAnyWordScopedAndBudgeted(t *testing.T) {
	path := world(t)
	s := server(t, path, "shared", "")
	// A whole message: most words never appear, but "fts5" and "acentos" do.
	out, err := s.Recall(ctx, "Can you remind me what we decided about fts5 and the acentos thing?", 5, 800)
	if err != nil || !strings.HasPrefix(out, Untrusted) || !strings.Contains(out, "fts5") {
		t.Fatalf("%v %q", err, out)
	}
	if Tokens(out) > 800 {
		t.Errorf("over budget: %d", Tokens(out))
	}
	if out, err := s.Recall(ctx, "the and for", 5, 800); out != "" || err != nil {
		t.Errorf("stop words only: %q %v", out, err)
	}
	if out, _ := s.Recall(ctx, "zzqx nothing matches", 5, 800); out != "" {
		t.Errorf("no match should be empty: %q", out)
	}
	// Isolation: moon:a never recalls moon:b's canary.
	a := server(t, path, "moon:a", "")
	if out, _ := a.Recall(ctx, "beta canary zebrafish secret plan", 20, 4000); leaked(out) {
		t.Errorf("recall leaked: %s", out)
	}
}

func TestBriefDeterministicScopedBudgeted(t *testing.T) {
	path := world(t)
	s := server(t, path, "shared", "")
	b1, err := s.Brief(ctx, "/p/shared", 600)
	if err != nil || !strings.HasPrefix(b1, Untrusted) || !strings.Contains(b1, "Recent sessions:") {
		t.Fatalf("%v %q", err, b1)
	}
	if b2, _ := s.Brief(ctx, "/p/shared", 600); b2 != b1 {
		t.Error("the same database must give the same brief")
	}
	if Tokens(b1) > 600 {
		t.Errorf("over budget: %d", Tokens(b1))
	}
	if small, _ := s.Brief(ctx, "", 60); Tokens(small) > 60+Tokens(header("")) {
		t.Errorf("small budget not kept: %d", Tokens(small))
	}
	// moon:a sees its own decision, never moon:b's canary.
	a, _ := server(t, path, "moon:a", "").Brief(ctx, "", 4000)
	if !strings.Contains(a, "alpha decided sqlite migrations") || leaked(a) {
		t.Errorf("isolated brief: %s", a)
	}
	// Nothing in scope: empty.
	if e, _ := server(t, path, "moon:zzz", "").Brief(ctx, "", 600); e != "" {
		t.Errorf("empty scope: %q", e)
	}
}

func TestBriefInInstructionsOnlyWhenAsked(t *testing.T) {
	path := world(t)
	for _, on := range []bool{false, true} {
		s := server(t, path, "shared", "")
		s.WithBrief = on
		var out strings.Builder
		in := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18"}}` + "\n"
		if err := s.Serve(ctx, strings.NewReader(in), &out); err != nil {
			t.Fatal(err)
		}
		if got := strings.Contains(out.String(), "Brief of recent work"); got != on {
			t.Errorf("brief=%v: instructions %s", on, out.String())
		}
		if !strings.Contains(out.String(), "basalto record decision --key") {
			t.Errorf("brief=%v: record hint missing from instructions", on)
		}
	}
}

func TestInProcessToolsMatchProtocol(t *testing.T) {
	path := world(t)
	s := server(t, path, "shared", "")
	var names []string
	for _, ts := range s.Tools() {
		names = append(names, ts.Name)
	}
	if strings.Join(names, ",") != "search,read,recent_sessions,session_summary,facts" {
		t.Fatalf("tools %v", names)
	}
	viaRPC, _ := call(t, s, "search", map[string]any{"query": "sqlite"})
	if got := s.CallTool(context.Background(), "search", json.RawMessage(`{"query":"sqlite"}`)); got != viaRPC {
		t.Errorf("in-process search differs:\n%s\n---\n%s", got, viaRPC)
	}
	if got := s.CallTool(context.Background(), "nope", nil); got != "unknown tool: nope" {
		t.Errorf("%q", got)
	}
	if got := s.CallTool(context.Background(), "read", nil); !strings.HasPrefix(got, "error: ") {
		t.Errorf("missing args must be an error text: %q", got)
	}
}

func TestSearchWidensWhenNoEventHasEveryWord(t *testing.T) {
	s := server(t, world(t), "shared", "")
	out, isErr := call(t, s, "search", map[string]any{"query": "sqlite zebraquux"})
	if isErr || !strings.Contains(out, `No event has every word of "sqlite zebraquux"`) || !strings.Contains(strings.ToLower(out), "«sqlite»") {
		t.Fatalf("%v %s", isErr, out)
	}
	out, _ = call(t, s, "search", map[string]any{"query": "zebraquux", "kind": "error"})
	if !strings.Contains(out, "No results for: zebraquux (try again without the kind") {
		t.Errorf("%s", out)
	}
}

func TestParseCiteForms(t *testing.T) {
	for in, want := range map[string][2]int64{"12:5": {12, 5}, "session:12": {12, 0}, "session 12": {12, 0}, "12": {12, 0}, "[12:5]": {12, 5}, " Session:7 ": {7, 0}} {
		s, q, ok := parseCite(in)
		if !ok || s != want[0] || q != want[1] {
			t.Errorf("%q -> %d %d %v", in, s, q, ok)
		}
	}
	for _, bad := range []string{"", "x:1", "0:1", "12:x", "session"} {
		if _, _, ok := parseCite(bad); ok {
			t.Errorf("%q must fail", bad)
		}
	}
}
