package eval

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/atlana-ai-hq/atlana-basalto/internal/mcp"
	"github.com/atlana-ai-hq/atlana-basalto/internal/store"
)

// How often search finds the record with the answer, without a model (US-15).
// qwen3:8b wrote the searches from the questions alone; it never saw the
// histories. The matching was chosen with these questions, so this guards
// against a step back. It says nothing about other questions.
func TestSearchFindsTheRecord(t *testing.T) {
	raw, err := os.ReadFile(repo("eval/unseen/searches.json"))
	if err != nil {
		t.Fatal(err)
	}
	var searches map[string]struct {
		Query   string   `json:"query"`
		Related []string `json:"related"`
	}
	if err := json.Unmarshal(raw, &searches); err != nil {
		t.Fatal(err)
	}
	with, without, asked, tokens := 0, 0, 0, 0
	for n := 1; n <= 2; n++ {
		recs, err := LoadCorpus(repo(fmt.Sprintf("eval/unseen/corpus-%d.jsonl", n)))
		if err != nil {
			t.Fatal(err)
		}
		qs, err := LoadQuestions(repo(fmt.Sprintf("eval/unseen/questions-%d.yaml", n)))
		if err != nil {
			t.Fatal(err)
		}
		db := filepath.Join(t.TempDir(), "d", "b.db")
		if err := InstallCorpus(ctx, db, recs); err != nil {
			t.Fatal(err)
		}
		st, err := store.OpenReadOnly(ctx, db)
		if err != nil {
			t.Fatal(err)
		}
		srv, closeSrv, err := ToolServerFor(ctx, db)
		if err != nil {
			t.Fatal(err)
		}
		for _, q := range qs {
			s, ok := searches[q.ID]
			if !ok {
				t.Fatalf("%s has no search", q.ID)
			}
			if q.Kind == "abstain" {
				continue
			}
			var sid, seq int64
			if err := st.DB.QueryRow(`SELECT session_id, seq FROM events WHERE instr(text, ?) > 0`, q.Source).Scan(&sid, &seq); err != nil {
				t.Fatalf("%s: %v", q.ID, err)
			}
			cite := fmt.Sprintf("[%d:%d]", sid, seq)
			found := func(args map[string]any) bool {
				b, _ := json.Marshal(args)
				out := srv.CallTool(ctx, "search", b)
				if !strings.HasPrefix(out, mcp.Untrusted) {
					t.Fatalf("%s: %s", q.ID, out)
				}
				if args["related"] != nil {
					tokens += mcp.Tokens(out)
				}
				return strings.Contains(strings.ReplaceAll(out, "(replaced by "+cite, ""), cite)
			}
			asked++
			if found(map[string]any{"query": s.Query, "related": s.Related}) {
				with++
			} else {
				t.Logf("%s: not found with related words", q.ID)
			}
			if found(map[string]any{"query": s.Query}) {
				without++
			} else {
				t.Logf("%s: not found without", q.ID)
			}
		}
		closeSrv()
		st.Close()
	}
	t.Logf("of %d records, search found %d with related words and %d without; %d tokens a search", asked, with, without, tokens/asked)
	if asked != 36 || with < 32 || without <= 23 {
		t.Errorf("found %d and %d of %d, want at least 32 with related words and more than 23, what v0.5.0 found, without", with, without, asked)
	}
}
