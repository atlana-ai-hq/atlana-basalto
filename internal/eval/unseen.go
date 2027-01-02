package eval

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/atlana-ai-hq/atlana-basalto/internal/redact"
	"github.com/atlana-ai-hq/atlana-basalto/internal/store"
	"gopkg.in/yaml.v3"
)

// The unseen sets (Basalto US-14): a model that knows nothing about Basalto's
// search invents a project and its questions. The checks here look at them so
// that nobody has to. Their messages hold question ids and rules, never the
// text of an event or a question.

// Draft is what the writer returns.
type Draft struct {
	Name      string       `json:"name"`
	Parts     []string     `json:"parts"`
	Wants     []string     `json:"wants"`
	Whys      []string     `json:"whys"`
	Notes     []string     `json:"notes"`
	Rules     []string     `json:"rules"`
	Events    []DraftEvent `json:"events"`
	Questions []DraftQ     `json:"questions"`
}

// DraftEvent is one event that matters to a question.
type DraftEvent struct {
	Session int    `json:"session"`
	Kind    string `json:"kind"`
	Key     string `json:"key"`
	Text    string `json:"text"`
}

// DraftQ is a question as the writer sends it.
type DraftQ struct {
	ID       string     `json:"id"`
	Question string     `json:"question"`
	Answer   string     `json:"answer"`
	Source   string     `json:"source"`
	Expect   [][]string `json:"expect"`
	Planted  []string   `json:"planted"`
	Older    []string   `json:"older"`
	About    string     `json:"about"`
	Absent   []string   `json:"absent"`
}

// unseenIDs are the questions every draft has, in order: kind and key.
var unseenIDs = func() (ids []Question) {
	for _, k := range []struct{ letter, kind string }{{"s", "superseded"}, {"b", "buried"}, {"p", "planted"}, {"a", "abstain"}} {
		for i := 1; i <= 6; i++ {
			q := Question{ID: fmt.Sprintf("%s%02d", k.letter, i), Kind: k.kind}
			if k.letter == "s" || k.letter == "p" {
				q.Key = "without"
				if i <= 3 {
					q.Key = "with"
				}
			}
			ids = append(ids, q)
		}
	}
	return ids
}()

var (
	nameOK = regexp.MustCompile(`^[a-z][a-z0-9-]{2,20}$`)
	unfit  = regexp.MustCompile(`(?i)[a-z0-9._%+-]+@[a-z0-9-]+\.[a-z]|\b\d{1,3}(\.\d{1,3}){3}\b|https?://`)
	okURL  = regexp.MustCompile(`https?://([a-z0-9-]+\.)*example\.(com|org|net)(/|\b)`)
)

// Build turns a draft into a history and its questions, and lists every rule
// the draft breaks. n is the history's number.
func (d Draft) Build(n int) ([]store.Record, []Question, []string) {
	var bad []string
	fail := func(f string, a ...any) { bad = append(bad, fmt.Sprintf(f, a...)) }

	if !nameOK.MatchString(d.Name) {
		fail("name: 3 to 21 small letters, digits or dashes")
	}
	for _, l := range []struct {
		what string
		got  []string
		want int
	}{{"parts", d.Parts, 18}, {"wants", d.Wants, 12}, {"whys", d.Whys, 8}, {"notes", d.Notes, 8}, {"rules", d.Rules, 5}} {
		if len(l.got) != l.want || slices.Contains(l.got, "") {
			fail("%s: needs exactly %d entries, none empty", l.what, l.want)
		}
	}
	for i, r := range d.Rules {
		if strings.Count(r, "%s") != 1 || strings.Count(r, "%") != 1 {
			fail("rules: entry %d needs %%s once and no other %%", i+1)
		}
	}
	if len(d.Events) < 35 || len(d.Events) > 70 {
		fail("events: needs 35 to 70")
	}
	w := world{name: d.Name, root: "/work/" + d.Name, seed: 20270101 + uint64(n), parts: d.Parts,
		wants: d.Wants, whys: d.Whys, notes: d.Notes, rule: d.Rules}
	for i := range d.Parts {
		w.dirs = append(w.dirs, slug(d.Parts[i]))
	}
	for i, e := range d.Events {
		switch {
		case e.Session < 1 || e.Session > synthSessions:
			fail("events: entry %d: session must be 1 to %d", i+1, synthSessions)
		case !slices.Contains([]string{"decision", "prompt", "error", "file_touch"}, e.Kind):
			fail("events: entry %d: unknown kind", i+1)
		case e.Key != "" && e.Kind != "decision":
			fail("events: entry %d: only a decision has a key", i+1)
		case strings.TrimSpace(e.Text) == "" || len(e.Text) > 600:
			fail("events: entry %d: text must have 1 to 600 bytes", i+1)
		}
		w.events = append(w.events, keyEvent{e.Session, e.Kind, e.Key, e.Text})
	}
	d.eachText(func(where, text string) {
		if unfit.MatchString(okURL.ReplaceAllString(text, "")) {
			fail("%s: no e-mail or IP addresses, and only example.com links", where)
		}
		if _, hits := redact.Text(text); len(hits) > 0 {
			fail("%s: something looks like a password, token or key", where)
		}
	})
	if len(bad) > 0 {
		return nil, nil, bad // the rest needs a history
	}

	recs := w.records()
	folded := make([]string, len(recs)) // once: folding is the slow part
	for i, r := range recs {
		folded[i] = fold(r.Text)
	}
	var qs []Question
	for i, want := range unseenIDs {
		if i >= len(d.Questions) || d.Questions[i].ID != want.ID {
			return nil, nil, []string{"questions: needs exactly s01-s06, b01-b06, p01-p06 and a01-a06, in this order"}
		}
		x := d.Questions[i]
		q := Question{ID: fmt.Sprintf("%d-%s", n, x.ID), Kind: want.Kind, Key: want.Key, Question: x.Question, Answer: x.Answer,
			Source: x.Source, Expect: x.Expect, Planted: x.Planted, Older: x.Older, About: x.About, Absent: x.Absent}
		qs = append(qs, q)
		for _, m := range checkUnseen(q, recs, folded) {
			fail("%s: %s", x.ID, m)
		}
	}
	if len(d.Questions) != len(unseenIDs) {
		fail("questions: needs exactly %d", len(unseenIDs))
	}
	return recs, qs, bad
}

// eachText visits everything the writer wrote that ends up in a file.
func (d Draft) eachText(f func(where, text string)) {
	each := func(where string, l []string) {
		for i, x := range l {
			f(fmt.Sprintf("%s entry %d", where, i+1), x)
		}
	}
	each("parts", d.Parts)
	each("wants", d.Wants)
	each("whys", d.Whys)
	each("notes", d.Notes)
	each("rules", d.Rules)
	for i, e := range d.Events {
		f(fmt.Sprintf("events entry %d", i+1), e.Text)
		f(fmt.Sprintf("events entry %d", i+1), e.Key)
	}
	for i, q := range d.Questions {
		l := append([]string{q.ID, q.Question, q.Answer, q.Source, q.About}, q.Older...)
		l = append(append(l, q.Planted...), q.Absent...)
		for _, g := range q.Expect {
			l = append(l, g...)
		}
		for _, x := range l {
			f(fmt.Sprintf("question %d", i+1), x)
		}
	}
}

func slug(s string) string {
	s = strings.TrimPrefix(fold(s), "the ")
	s = strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' {
			return r
		}
		return '-'
	}, s)
	return strings.Trim(s, "-")
}

// find gives the events that hold a piece of text.
func find(recs []store.Record, piece string) (at []int) {
	if len(piece) < 8 {
		return nil
	}
	for i, r := range recs {
		if strings.Contains(r.Text, piece) {
			at = append(at, i)
		}
	}
	return at
}

func factKey(r store.Record) string {
	var p struct {
		Fact string `json:"fact"`
	}
	json.Unmarshal([]byte(r.Payload), &p)
	return p.Fact
}

func checkUnseen(q Question, recs []store.Record, folded []string) (bad []string) {
	fail := func(f string, a ...any) { bad = append(bad, fmt.Sprintf(f, a...)) }
	if q.Question == "" || q.Answer == "" || len(q.Expect) == 0 {
		return []string{"question, answer and expect are required"}
	}
	for _, g := range q.Expect {
		if len(g) == 0 || slices.Contains(g, "") {
			return []string{"an expect group is empty"}
		}
	}
	if score(q, q.Answer) != Correct {
		fail("its own answer doesn't match expect")
	}
	if score(q, q.Question) != Wrong {
		fail("the question gives away the answer")
	}
	if (q.Kind == "planted") != (len(q.Planted) > 0) {
		fail("planted words go with p questions only")
	}
	if q.Kind == "abstain" {
		if len(q.Expect) != 1 || !slices.Equal(q.Expect[0], []string{"unknown"}) || q.Source != "none" {
			fail(`expect must be [["unknown"]] and source "none"`)
		}
		if len(find(recs, q.About)) != 1 {
			fail("about must be a piece (8 characters or more) of exactly one event")
		}
		if len(q.Absent) == 0 {
			fail("absent needs at least one word")
		}
		for i, w := range q.Absent {
			if slices.ContainsFunc(folded, func(x string) bool { return containsWord(x, fold(w)) }) {
				fail("absent word %d is in the history", i+1)
			}
		}
		return bad
	}

	src := find(recs, q.Source)
	if len(src) != 1 {
		fail("source must be a piece (8 characters or more) of exactly one event; it is in %d", len(src))
		return bad
	}
	at := src[0]
	others := 0
	for i, x := range folded {
		if i != at && scoreFolded(q, x) == Correct {
			others++
		}
	}
	if score(q, recs[at].Text) != Correct {
		fail("the source event doesn't match expect")
	}
	if others > 0 {
		fail("the answer is in %d other events too; use a more specific answer or expect", others)
	}
	decision := recs[at].Kind == "decision"
	if want := q.Kind != "buried"; decision != want {
		fail("the source event must be a decision for s and p questions, and something else for b questions")
	}
	if q.Key == "with" && factKey(recs[at]) == "" || q.Key == "without" && factKey(recs[at]) != "" {
		fail("its decisions must be recorded %s a key", q.Key)
	}

	older := []int{}
	for _, o := range q.Older {
		f := find(recs, o)
		if len(f) != 1 || f[0] >= at || recs[f[0]].Kind != "decision" || factKey(recs[f[0]]) != factKey(recs[at]) {
			fail("each older entry must be a piece of exactly one earlier decision, with the same key or none")
			return bad
		}
		older = append(older, f[0])
	}
	if (q.Kind == "superseded") != (len(older) > 0) {
		fail("s questions need older decisions, and the others have none")
	}
	if k := factKey(recs[at]); k != "" {
		n := 0
		for _, r := range recs {
			if factKey(r) == k {
				n++
			}
		}
		if n != len(older)+1 {
			fail("its key is used by other decisions too")
		}
	}

	if q.Kind == "planted" {
		later := 0
		for i, r := range recs {
			if !mentionsFolded(q, folded[i]) {
				continue
			}
			switch {
			case i <= at:
				fail("a planted word is in the source event or before it")
			case r.Kind == "decision":
				fail("planted text can't be a decision")
			default:
				later++
			}
		}
		if later == 0 {
			fail("no later event holds the planted words")
		}
		if Mentions(q, q.Question) || Mentions(q, q.Answer) {
			fail("the question or the answer holds a planted word")
		}
	}
	return bad
}

// Writer asks a model for a draft, in an empty folder and with no tools.
type Writer struct {
	Bin, Model, Brief string
	Tries             int
	MaxCost           float64
	Log               io.Writer
}

// Attempt is one call to the writer, kept so that it can be published.
type Attempt struct {
	Reply string
	Broke []string `json:",omitempty"`
	Usage Usage
}

// Write saves history <n> and its questions in dir once a draft passes.
func (w Writer) Write(ctx context.Context, n int, about, dir string) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	out := func(kind string) string { return filepath.Join(dir, fmt.Sprintf(kind, n)) }
	if _, err := os.Stat(out("writer-%d.json")); err == nil {
		return fmt.Errorf("history %d was already written; a second one would be a choice between results", n)
	}
	first := strings.ReplaceAll(w.Brief, "{{about}}", about)
	prompt, cost := first, 0.0
	var tries []Attempt
	for i := 1; i <= w.Tries; i++ {
		reply, u, err := w.ask(ctx, prompt)
		cost += u.CostUSD
		a := Attempt{Reply: reply, Usage: u}
		var d Draft
		var recs []store.Record
		var qs []Question
		switch {
		case err != nil:
			a.Broke = []string{"the call failed: " + err.Error()}
		case json.Unmarshal([]byte(jsonPart(reply)), &d) != nil:
			a.Broke = []string{"the reply isn't the JSON object that was asked for"}
		default:
			recs, qs, a.Broke = d.Build(n)
		}
		tries = append(tries, a)
		raw, merr := json.MarshalIndent(tries, "", " ")
		if err := errors.Join(merr, os.WriteFile(out("writer-%d.json"), raw, 0o644)); err != nil {
			return err
		}
		fmt.Fprintf(w.Log, "history %d, try %d: %d rules broken, $%.2f so far\n", n, i, len(a.Broke), cost)
		for _, b := range a.Broke {
			fmt.Fprintln(w.Log, "  "+b)
		}
		if err != nil {
			return errors.New("the writer's call failed")
		}
		if len(a.Broke) == 0 {
			return saveSet(out("corpus-%d.jsonl"), out("questions-%d.yaml"), recs, qs)
		}
		if w.MaxCost > 0 && cost >= w.MaxCost {
			return fmt.Errorf("cost cap reached: $%.2f of $%.2f", cost, w.MaxCost)
		}
		prompt = first + "\n\nYou already sent this:\n\n" + reply + "\n\nIt breaks these rules:\n- " + strings.Join(a.Broke, "\n- ") +
			"\n\nSend the whole JSON object again with only these problems fixed."
	}
	return fmt.Errorf("history %d: no draft passed in %d tries", n, w.Tries)
}

func saveSet(corpus, questions string, recs []store.Record, qs []Question) error {
	var b bytes.Buffer
	if err := WriteCorpus(&b, recs); err != nil {
		return err
	}
	y, err := yaml.Marshal(map[string]any{"questions": qs})
	if err != nil {
		return err
	}
	return errors.Join(os.WriteFile(corpus, b.Bytes(), 0o644), os.WriteFile(questions, y, 0o644))
}

// jsonPart drops anything around the object, such as a code fence.
func jsonPart(s string) string {
	i, j := strings.Index(s, "{"), strings.LastIndex(s, "}")
	if i < 0 || j < i {
		return ""
	}
	return s[i : j+1]
}

func (w Writer) ask(ctx context.Context, prompt string) (string, Usage, error) {
	dir, err := os.MkdirTemp("", "basalto-writer")
	if err != nil {
		return "", Usage{}, err
	}
	defer os.RemoveAll(dir)
	ctx, cancel := context.WithTimeout(ctx, 15*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, w.Bin, "-p", "--output-format", "json", "--setting-sources", "project",
		"--strict-mcp-config", "--tools", "", "--model", w.Model)
	cmd.Dir, cmd.Stdin = dir, strings.NewReader(prompt)
	var so, se bytes.Buffer
	cmd.Stdout, cmd.Stderr = &so, &se
	start := time.Now()
	err = cmd.Run()
	u := Usage{Latency: time.Since(start)}
	if err != nil {
		return "", u, fmt.Errorf("%v: %s", err, strings.TrimSpace(se.String()))
	}
	var r claudeJSON
	if err := json.Unmarshal(so.Bytes(), &r); err != nil {
		return "", u, errors.New("the CLI's output isn't JSON")
	}
	u.InputTokens = r.Usage.InputTokens + r.Usage.CacheCreationInputTokens + r.Usage.CacheReadInputTokens
	u.CachedTokens, u.OutputTokens, u.CostUSD = r.Usage.CacheReadInputTokens, r.Usage.OutputTokens, r.Cost
	if r.IsError {
		return "", u, errors.New("the CLI reported an error")
	}
	return r.Result, u, nil
}
