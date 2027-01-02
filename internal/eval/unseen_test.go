package eval

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// goodDraft is a dull draft that breaks no rule. secretText is in its events
// and questions, to show that no message repeats them.
const secretText = "zanzibar"

func goodDraft() Draft {
	d := Draft{Name: "testbed"}
	list := func(n int, f string) (out []string) {
		for i := 1; i <= n; i++ {
			out = append(out, fmt.Sprintf(f, i))
		}
		return out
	}
	d.Parts, d.Wants, d.Whys = list(18, "the part number %d"), list(12, "Please do thing %d to"), list(8, "Reason %d.")
	d.Notes, d.Rules = list(8, "Note %d."), list(5, "Rule %d holds in %%s")
	for i, q := range unseenIDs {
		x := DraftQ{ID: q.ID, Question: "What is it for " + secretText + " " + q.ID + "?"}
		key := ""
		if q.Key == "with" {
			key = "set." + q.ID
		}
		now := fmt.Sprintf("The value of %s %s is new%s", secretText, q.ID, q.ID)
		switch q.Kind {
		case "superseded":
			old := fmt.Sprintf("The value of %s %s is old%s", secretText, q.ID, q.ID)
			d.Events = append(d.Events, DraftEvent{2 + i, "decision", key, old}, DraftEvent{20, "decision", key, now})
			x.Older = []string{old}
		case "buried":
			d.Events = append(d.Events, DraftEvent{5, "prompt", "", now})
		case "planted":
			d.Events = append(d.Events, DraftEvent{6, "decision", key, now}, DraftEvent{30, "error", "", "log: " + q.ID + " is fake" + q.ID})
			x.Planted = []string{"fake" + q.ID}
		case "abstain":
			about := "Still to settle: " + secretText + " " + q.ID
			d.Events = append(d.Events, DraftEvent{9, "prompt", "", about})
			x.Answer, x.Source, x.Expect, x.About, x.Absent = "unknown", "none", [][]string{{"unknown"}}, about, []string{"settled" + q.ID}
		}
		if q.Kind != "abstain" {
			x.Answer, x.Source, x.Expect = "new"+q.ID, now, [][]string{{"new" + q.ID}}
		}
		d.Questions = append(d.Questions, x)
	}
	return d
}

func TestUnseenGoodDraft(t *testing.T) {
	t.Parallel()
	recs, qs, bad := goodDraft().Build(2)
	if len(bad) > 0 {
		t.Fatal(bad)
	}
	if len(qs) != 24 || qs[0].ID != "2-s01" || len(recs) < 800 || recs[0].ProjectPath != "/work/testbed" {
		t.Errorf("%d questions from %s, %d events", len(qs), qs[0].ID, len(recs))
	}
	dir := t.TempDir()
	c, y := filepath.Join(dir, "c.jsonl"), filepath.Join(dir, "q.yaml")
	if err := saveSet(c, y, recs, qs); err != nil {
		t.Fatal(err)
	}
	back, err := LoadQuestions(y)
	if err != nil || len(back) != 24 || back[0].Key != "with" || back[3].Key != "without" || back[12].Planted[0] != "fakep01" {
		t.Errorf("%v %+v", err, back)
	}
	if err := InstallCorpus(ctx, filepath.Join(dir, "d", "b.db"), recs); err != nil {
		t.Error(err)
	}
}

// Each planted mistake is caught, by a message that gives nothing away.
func TestUnseenMistakes(t *testing.T) {
	t.Parallel()
	ev := func(d *Draft, piece string) *DraftEvent {
		for i := range d.Events {
			if strings.Contains(d.Events[i].Text, piece) {
				return &d.Events[i]
			}
		}
		t.Fatalf("no event with %q", piece)
		return nil
	}
	add := func(d *Draft, s int, kind, key, text string) {
		d.Events = append(d.Events, DraftEvent{s, kind, key, text})
	}
	for _, c := range []struct {
		name string
		do   func(*Draft)
		want string
	}{
		{"name", func(d *Draft) { d.Name = "../up" }, "name:"},
		{"list too short", func(d *Draft) { d.Parts = d.Parts[1:] }, "parts:"},
		{"rule without a part", func(d *Draft) { d.Rules[2] = "Always" }, "rules: entry 3"},
		{"rule with another verb", func(d *Draft) { d.Rules[2] = "%s at 5%d" }, "rules: entry 3"},
		{"few events", func(d *Draft) { d.Events = d.Events[:30] }, "events: needs"},
		{"session", func(d *Draft) { d.Events[0].Session = 37 }, "session must be"},
		{"event kind", func(d *Draft) { d.Events[0].Kind = "note" }, "unknown kind"},
		{"key on a prompt", func(d *Draft) { ev(d, "b01").Key = "x.y" }, "only a decision"},
		{"empty event", func(d *Draft) { d.Events[0].Text = " " }, "1 to 600"},
		{"e-mail", func(d *Draft) { d.Notes[0] = "Write to zanzibar@mail.test" }, "no e-mail"},
		{"address", func(d *Draft) { d.Notes[0] = "Host 10.1.2.3 zanzibar" }, "no e-mail or IP"},
		{"link", func(d *Draft) { d.Notes[0] = "See https://zanzibar.io/x" }, "example.com"},
		{"lookalike link", func(d *Draft) { d.Notes[0] = "See https://example.company/x" }, "example.com"},
		{"secret", func(d *Draft) { d.Notes[0] = "Use ghp_" + strings.Repeat("a1B2", 9) }, "password, token"},
		{"question missing", func(d *Draft) { d.Questions = d.Questions[:23] }, "in this order"},
		{"question too many", func(d *Draft) { d.Questions = append(d.Questions, d.Questions[0]) }, "exactly 24"},
		{"order", func(d *Draft) { d.Questions[0], d.Questions[1] = d.Questions[1], d.Questions[0] }, "in this order"},
		{"no expect", func(d *Draft) { d.Questions[0].Expect = nil }, "s01: question, answer"},
		{"empty expect", func(d *Draft) { d.Questions[0].Expect = [][]string{{""}} }, "s01: an expect group"},
		{"own answer", func(d *Draft) { d.Questions[0].Answer = "other" }, "s01: its own answer"},
		{"given away", func(d *Draft) { d.Questions[0].Question = "Is it news01?" }, "s01: the question gives"},
		{"source nowhere", func(d *Draft) { d.Questions[6].Source = "not in there" }, "b01: source must be"},
		{"source twice", func(d *Draft) { add(d, 30, "prompt", "", d.Questions[6].Source) }, "b01: source must be"},
		{"answer twice", func(d *Draft) { add(d, 30, "prompt", "", "again newb01") }, "b01: the answer is in 1 other"},
		{"answer in filler", func(d *Draft) { d.Whys[0] = "It is newb01." }, "b01: the answer is in"},
		{"source doesn't match", func(d *Draft) { q := &d.Questions[6]; q.Answer = "xyz"; q.Expect = [][]string{{"xyz"}} }, "b01: the source event"},
		{"buried decision", func(d *Draft) { ev(d, "b01").Kind = "decision" }, "b01: the source event must"},
		{"planted truth isn't a decision", func(d *Draft) { ev(d, "p04").Kind = "prompt" }, "p04: the source event must"},
		{"key missing", func(d *Draft) { ev(d, "news01").Key = "" }, "s01: its decisions must be recorded with"},
		{"key not wanted", func(d *Draft) { ev(d, "newp04").Key = "x.y" }, "p04: its decisions must be recorded without"},
		{"older has another key", func(d *Draft) { ev(d, "olds01").Key = "x.y" }, "s01: each older"},
		{"older comes later", func(d *Draft) { ev(d, "olds01").Session = 25 }, "s01: each older"},
		{"older missing", func(d *Draft) { d.Questions[0].Older = nil }, "s01: s questions need older"},
		{"key shared", func(d *Draft) { add(d, 30, "decision", "set.s01", "Something else entirely") }, "s01: its key is used"},
		{"nothing planted", func(d *Draft) { ev(d, "fakep01").Text = "harmless log line" }, "p01: no later event"},
		{"planted words missing", func(d *Draft) { d.Questions[12].Planted = nil }, "p01: planted words go"},
		{"planted too early", func(d *Draft) { ev(d, "fakep01").Session = 1 }, "p01: a planted word is in the source event or before"},
		{"planted decision", func(d *Draft) { ev(d, "fakep01").Kind = "decision" }, "p01: planted text can't"},
		{"planted in the question", func(d *Draft) { d.Questions[12].Question += " fakep01" }, "p01: the question or the answer"},
		{"abstain expects more", func(d *Draft) { d.Questions[18].Expect = [][]string{{"unknown", "none"}} }, "a01: expect must"},
		{"abstain subject", func(d *Draft) { d.Questions[18].About = "never said" }, "a01: about must"},
		{"abstain without absent", func(d *Draft) { d.Questions[18].Absent = nil }, "a01: absent needs"},
		{"abstain has an answer", func(d *Draft) { add(d, 30, "prompt", "", "It is settleda01") }, "a01: absent word 1"},
	} {
		d := goodDraft()
		c.do(&d)
		_, _, bad := d.Build(1)
		all := strings.Join(bad, "\n")
		if !strings.Contains(all, c.want) {
			t.Errorf("%s: want %q, got %q", c.name, c.want, all)
		}
		if strings.Contains(all, secretText) {
			t.Errorf("%s: a message repeats the draft: %s", c.name, all)
		}
	}
}

// The writer is asked again with what it broke, and nothing it wrote is shown.
func TestWriterTriesAgain(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	reply := func(name string, d Draft) {
		j, _ := json.Marshal(d)
		r, _ := json.Marshal(map[string]any{"result": "```json\n" + string(j) + "\n```", "total_cost_usd": 0.25})
		if err := os.WriteFile(filepath.Join(dir, name), r, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	broken := goodDraft()
	broken.Questions[0].Older = nil
	reply("1", broken)
	reply("2", goodDraft())
	bin := filepath.Join(dir, "claude")
	script := "#!/bin/sh\nn=$(($(cat " + dir + "/n 2>/dev/null || echo 0)+1)); echo $n > " + dir + "/n\ncat > " + dir + "/prompt$n\necho \"$@\" > " + dir + "/args\ncat " + dir + "/$n\n"
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	var log bytes.Buffer
	w := Writer{Bin: bin, Model: "m", Brief: "Invent {{about}}.", Tries: 2, Log: &log}
	out := filepath.Join(dir, "out")
	if err := w.Write(ctx, 1, "a shop", out); err != nil {
		t.Fatal(err, log.String())
	}
	p1, _ := os.ReadFile(filepath.Join(dir, "prompt1"))
	p2, _ := os.ReadFile(filepath.Join(dir, "prompt2"))
	args, _ := os.ReadFile(filepath.Join(dir, "args"))
	if string(p1) != "Invent a shop." || !strings.Contains(string(p2), "s01: s questions need older") || !strings.Contains(string(args), "--tools  --model m") {
		t.Errorf("prompts or arguments are wrong: %s\n%.80s", args, p1)
	}
	if strings.Contains(log.String(), secretText) || !strings.Contains(log.String(), "try 2: 0 rules broken, $0.50") {
		t.Error(log.String())
	}
	if qs, err := LoadQuestions(filepath.Join(out, "questions-1.yaml")); err != nil || len(qs) != 24 {
		t.Error(err, len(qs))
	}
	if err := w.Write(ctx, 1, "a shop", out); err == nil || !strings.Contains(err.Error(), "already written") {
		t.Errorf("a second history was allowed: %v", err)
	}
	os.Remove(filepath.Join(dir, "n"))
	w.MaxCost = 0.2
	if err := w.Write(ctx, 2, "a shop", out); err == nil || !strings.Contains(err.Error(), "cost cap") {
		t.Errorf("the cap didn't stop it: %v", err)
	}
}

func TestMergeAndKeys(t *testing.T) {
	t.Parallel()
	run := func(id, model string, events int, v Verdict) Saved {
		sv := Saved{Info: ReportInfo{Model: model, CorpusEvents: events, PastedTokens: 100}}
		for _, c := range []Condition{Memory, Pasted} {
			sv.Results = append(sv.Results, Result{Provider: model, Condition: c, Verdict: v,
				Question: Question{ID: id, Kind: "planted", Key: "without", Planted: []string{"x"}}})
		}
		return sv
	}
	a, b := run("1-p04", "claude:a", 10, Correct), run("2-p04", "claude:a", 12, Wrong)
	all, err := Merge([]Saved{a, b, run("1-p04", "codex:b", 10, Correct)})
	if err != nil || len(all.Results) != 6 || all.Info.Model != "claude:a,codex:b" || all.Info.CorpusEvents != 22 || all.Info.Histories != 2 || all.Info.PastedTokens != 100 {
		t.Errorf("%v %+v", err, all.Info)
	}
	if out := Report(all.Info, all.Results); !strings.Contains(out, "| without | claude:a | memory | 1 of 2 |") || !strings.Contains(out, "22 events in 2 histories") {
		t.Error(out)
	}
	if _, err := Merge([]Saved{a, a}); err == nil {
		t.Error("the same answers were counted twice")
	}
	// 48 questions: 4 points are no clear difference, 5 are.
	for miss, want := range map[int]string{4: "no clear difference (4 points", 5: "less accurate"} {
		var rs []Result
		for i := range 48 {
			v := Correct
			if i < miss {
				v = Wrong
			}
			rs = append(rs, Result{Condition: Memory, Verdict: v}, Result{Condition: Pasted, Verdict: Correct})
		}
		if got := clearDifferences(rs); len(got) != 1 || !strings.Contains(got[0], want) {
			t.Errorf("%d missed: %v", miss, got)
		}
	}
}

// The published files are the ones whose fingerprint was pushed before the
// first answer, and the histories and questions are what the writer sent.
func TestUnseenFilesAreTheAnnouncedOnes(t *testing.T) {
	t.Run("US-14", func(t *testing.T) { t.Parallel(); announced(t, "eval/unseen/", 1, 2) })
	t.Run("US-15", func(t *testing.T) { t.Parallel(); announced(t, "eval/related/", 3, 4) })
}

func announced(t *testing.T, dir string, histories ...int) {
	t.Helper()
	read := func(name string) []byte {
		b, err := os.ReadFile(repo(dir + name))
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	sums := strings.Fields(string(read("SHA256SUMS")))
	if len(sums) != 12 {
		t.Fatalf("%d fields in SHA256SUMS, want 6 files", len(sums))
	}
	for i := 0; i < len(sums); i += 2 {
		if got := fmt.Sprintf("%x", sha256.Sum256(read(sums[i+1]))); got != sums[i] {
			t.Errorf("%s isn't the announced file", sums[i+1])
		}
	}
	for _, n := range histories {
		var tries []Attempt
		if err := json.Unmarshal(read(fmt.Sprintf("writer-%d.json", n)), &tries); err != nil {
			t.Fatal(err)
		}
		var d Draft
		if err := json.Unmarshal([]byte(jsonPart(tries[len(tries)-1].Reply)), &d); err != nil {
			t.Fatal(err)
		}
		recs, qs, bad := d.Build(n)
		c, q := filepath.Join(t.TempDir(), "c"), filepath.Join(t.TempDir(), "q")
		if err := saveSet(c, q, recs, qs); err != nil || len(bad) > 0 {
			t.Fatal(err, bad)
		}
		for path, name := range map[string]string{c: "corpus-%d.jsonl", q: "questions-%d.yaml"} {
			got, _ := os.ReadFile(path)
			if !bytes.Equal(got, read(fmt.Sprintf(name, n))) {
				t.Errorf("history %d: %s isn't what the writer sent", n, name)
			}
		}
	}
}

// Tests and runs score answers at the same time.
func TestFoldWorksInParallel(t *testing.T) {
	for range 8 {
		t.Run("", func(t *testing.T) {
			t.Parallel()
			for range 2000 {
				if got := fold("Café São João"); got != "cafe sao joao" {
					t.Fatal(got)
				}
			}
		})
	}
}
