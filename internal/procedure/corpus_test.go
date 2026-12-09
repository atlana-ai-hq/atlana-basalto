package procedure

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/atlana-ai-hq/atlana-basalto/internal/eval"
	"github.com/atlana-ai-hq/atlana-basalto/internal/store"
)

// TestCorpusGrouping runs the pattern signature over the real US-10 corpus:
// the known real repeats group across sessions and no guardrail survives.
func TestCorpusGrouping(t *testing.T) {
	f, err := os.Open(privateCorpus(t))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 16<<20)
	sessions := map[string]map[string]bool{}
	for sc.Scan() {
		var r struct {
			Session string
			Kind    string
			Error   *struct{ Message string }
		}
		if err := json.Unmarshal(sc.Bytes(), &r); err != nil {
			t.Fatal(err)
		}
		if r.Kind != "error" || r.Error == nil {
			continue
		}
		s := Signature(r.Error.Message)
		if s == "" {
			continue
		}
		for _, bad := range []string{"tool_use_error", "permission for this action", "func ", "t.fatal"} {
			if strings.Contains(s, bad) {
				t.Errorf("noise kept as a signature: %q", s)
			}
		}
		if sessions[s] == nil {
			sessions[s] = map[string]bool{}
		}
		sessions[s][r.Session] = true
	}
	for _, want := range []string{"hook error: atlana hook dispatch", "go build github.com/atlana-ai-hq/atlana-moons/internal/tui"} {
		if n := len(sessions[want]); n < 2 {
			t.Errorf("%q in %d session(s), want ≥ 2", want, n)
		}
	}
}

// TestCorpusPatterns pins what US-12 finds on the real US-10 corpus (see
// eval/report-us12-suggest.md): the real repeats are each fixed by file
// edits in fewer than two sessions, so there is no pattern yet.
func TestCorpusPatterns(t *testing.T) {
	recs, err := eval.LoadCorpus(privateCorpus(t))
	if err != nil {
		t.Fatal(err)
	}
	db := filepath.Join(t.TempDir(), "b.db")
	if err := eval.InstallCorpus(ctx, db, recs); err != nil {
		t.Fatal(err)
	}
	st, err := store.OpenReadOnly(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	fixes, unfixed, err := Fixes(ctx, st.DB, "?", []any{"shared"})
	if err != nil {
		t.Fatal(err)
	}
	for sig, want := range map[string][2]int{ // {fixed sessions, unfixed sessions}
		"hook error: atlana hook dispatch":                                        {1, 1},
		"go build github.com/atlana-ai-hq/atlana-moons/internal/tui":              {1, 1},
		"json.decoder.jsondecodeerror: expecting value: line N column N (char N)": {0, 2},
	} {
		if got := [2]int{len(fixes[sig]), unfixed[sig]}; got != want {
			t.Errorf("%s: fixed/unfixed = %v, want %v", sig, got, want)
		}
	}
	ps, err := Find(ctx, st.DB, "?", []any{"shared"}, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if len(ps) != 0 {
		t.Errorf("patterns on the corpus changed; update the report: %+v", ps)
	}
}

// privateCorpus is the real US-10 corpus, kept out of the public repo.
func privateCorpus(t *testing.T) string {
	t.Helper()
	p := "../../eval/private/corpus-v2.jsonl"
	if _, err := os.Stat(p); err != nil {
		t.Skip("eval/private/corpus-v2.jsonl not present (private corpus, not in the public repo)")
	}
	return p
}
