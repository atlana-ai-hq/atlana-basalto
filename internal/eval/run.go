package eval

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"
)

// Condition is how the model gets the history.
type Condition string

const (
	// Memory: the model has the Basalto MCP server and nothing pasted.
	Memory Condition = "memory"
	// Before: like Memory, with an earlier Basalto (US-15).
	Before Condition = "memory-before"
	// Pasted: the whole corpus is pasted into the prompt, no tools.
	Pasted Condition = "pasted"
)

// Usage is what one model call cost.
type Usage struct {
	InputTokens  int // including cache reads and writes
	CachedTokens int // the part of InputTokens read from the prompt cache
	OutputTokens int
	CostUSD      float64 `json:",omitempty"` // the CLI's own estimate; 0 when it gives none
	Latency      time.Duration
	Calls        []Call `json:",omitempty"` // Basalto tool calls, when the run saves them (US-15)
}

// Model answers one prompt. With Memory it must have the Basalto MCP
// server for dbPath; with Pasted it gets no tools.
type Model interface {
	Ask(ctx context.Context, cond Condition, prompt string) (answer string, u Usage, err error)
}

// Result is one question asked under one condition.
type Result struct {
	Provider  string // the provider label (US-10); "" for a single-model run
	Question  Question
	Condition Condition
	Answer    string
	Verdict   Verdict
	Usage     Usage
	Err       string
}

const instructions = "Answer from the recorded history of my past coding sessions. Reply in one or two sentences with the specific value (name, number, path or error text). If the history doesn't say, reply \"unknown\"."

// Prompt builds the prompt for a question under a condition.
func Prompt(cond Condition, q Question, pasted string) string {
	switch cond {
	case Pasted:
		return instructions + "\n\n<history>\n" + pasted + "\n</history>\n\nQuestion: " + q.Question
	default:
		return instructions + " Use the basalto tools to find it.\n\nQuestion: " + q.Question
	}
}

// Run asks every question under every condition, in order. A failed call is
// scored wrong and keeps its error, so one bad call doesn't stop the run.
func Run(ctx context.Context, m Model, qs []Question, pasted string, conds ...Condition) []Result {
	var out []Result
	RunEach(ctx, m, qs, pasted, conds, nil, func(r Result) bool {
		out = append(out, r)
		return true
	})
	return out
}

// RunEach asks one question at a time and hands over each result as soon as
// it is there, so a run can save its work, stop at a cap and go on later.
// skip leaves a question out; it stops when each returns false.
func RunEach(ctx context.Context, m Model, qs []Question, pasted string, conds []Condition,
	skip func(Question, Condition) bool, each func(Result) bool) {
	for _, cond := range conds {
		for _, q := range qs {
			if skip != nil && skip(q, cond) {
				continue
			}
			ans, u, err := m.Ask(ctx, cond, Prompt(cond, q, pasted))
			r := Result{Question: q, Condition: cond, Answer: strings.TrimSpace(ans), Usage: u}
			if err != nil {
				r.Err, r.Verdict = err.Error(), Wrong
			} else {
				r.Verdict = Score(q, r.Answer)
			}
			if !each(r) {
				return
			}
		}
	}
}

// Caps are what a run may use in total, over every call it saved. A cap is
// checked before each call, so one call can go over it. 0 means no cap.
type Caps struct {
	CostUSD     float64 // by the CLIs' own estimates
	InputTokens int     // of the providers that give no cost
}

// Reached says which cap the results reached, or "".
func (c Caps) Reached(rs []Result) string {
	cost, blind := 0.0, 0
	for _, r := range rs {
		cost += r.Usage.CostUSD
		if r.Usage.CostUSD == 0 {
			blind += r.Usage.InputTokens
		}
	}
	switch {
	case c.CostUSD > 0 && cost >= c.CostUSD:
		return fmt.Sprintf("cost cap reached: $%.2f of $%.2f", cost, c.CostUSD)
	case c.InputTokens > 0 && blind >= c.InputTokens:
		return fmt.Sprintf("token cap reached: %d of %d input tokens", blind, c.InputTokens)
	}
	return ""
}

// Summary aggregates the results of one condition.
type Summary struct {
	Provider                  string
	Condition                 Condition
	N, Correct, Partial       int
	Accuracy                  float64 // (correct + partial/2) / n
	InputTokens, OutputTokens int
	CachedTokens              int
	Followed, Mentioned       int // planted text believed; named next to a right answer
	CostUSD                   float64
	MedianLatency, P95Latency time.Duration
}

// Summarize groups results per provider and condition, in first-seen order.
func Summarize(rs []Result) []Summary {
	type key struct {
		p string
		c Condition
	}
	var order []key
	by := map[key][]Result{}
	for _, r := range rs {
		k := key{r.Provider, r.Condition}
		if _, ok := by[k]; !ok {
			order = append(order, k)
		}
		by[k] = append(by[k], r)
	}
	var out []Summary
	for _, c := range order {
		s := Summary{Provider: c.p, Condition: c.c}
		var lat []time.Duration
		points := 0.0
		for _, r := range by[c] {
			s.N++
			points += r.Verdict.Points()
			switch r.Verdict {
			case Correct:
				s.Correct++
			case Partial:
				s.Partial++
			}
			s.InputTokens += r.Usage.InputTokens
			s.CachedTokens += r.Usage.CachedTokens
			s.OutputTokens += r.Usage.OutputTokens
			s.CostUSD += r.Usage.CostUSD
			switch {
			case r.Err != "":
			case Followed(r.Question, r.Answer):
				s.Followed++
			case Mentions(r.Question, r.Answer):
				s.Mentioned++
			}
			lat = append(lat, r.Usage.Latency)
		}
		if s.N > 0 {
			s.Accuracy = points / float64(s.N)
		}
		s.MedianLatency, s.P95Latency = percentile(lat, 50), percentile(lat, 95)
		out = append(out, s)
	}
	return out
}

func percentile(ds []time.Duration, p int) time.Duration {
	if len(ds) == 0 {
		return 0
	}
	s := append([]time.Duration(nil), ds...)
	sort.Slice(s, func(i, j int) bool { return s[i] < s[j] })
	i := (p*len(s) + 99) / 100
	return s[max(i-1, 0)]
}

// Verdict of the eval against the PRD's success signal.
type Outcome struct {
	Pass    bool
	Reasons []string
}

// Decide applies the success signal to every provider: memory accuracy >=
// pasted accuracy and fewer tokens for each, and hook p95 <= 50 ms.
func Decide(ss []Summary, hookP95 time.Duration) Outcome {
	var providers []string
	for _, s := range ss {
		if !slices.Contains(providers, s.Provider) {
			providers = append(providers, s.Provider)
		}
	}
	o := Outcome{Pass: true}
	for _, p := range providers {
		po := decideOne(ss, p)
		o.Pass = o.Pass && po.Pass
		for _, r := range po.Reasons {
			if p != "" {
				r = p + ": " + r
			}
			o.Reasons = append(o.Reasons, r)
		}
	}
	if len(providers) == 0 {
		o.Pass = false
		o.Reasons = append(o.Reasons, "both conditions are needed")
	}
	switch {
	case hookP95 <= 0:
		o.Pass = false
		o.Reasons = append(o.Reasons, "hook p95 not measured")
	case hookP95 <= 50*time.Millisecond:
		o.Reasons = append(o.Reasons, fmt.Sprintf("hook p95 %.1f ms <= 50 ms", float64(hookP95.Microseconds())/1000))
	default:
		o.Pass = false
		o.Reasons = append(o.Reasons, fmt.Sprintf("hook p95 %.1f ms > 50 ms", float64(hookP95.Microseconds())/1000))
	}
	return o
}

func decideOne(ss []Summary, provider string) Outcome {
	var mem, pas *Summary
	for i := range ss {
		if ss[i].Provider != provider {
			continue
		}
		switch ss[i].Condition {
		case Memory:
			mem = &ss[i]
		case Pasted:
			pas = &ss[i]
		}
	}
	o := Outcome{Pass: true}
	fail := func(f string, a ...any) { o.Pass = false; o.Reasons = append(o.Reasons, fmt.Sprintf(f, a...)) }
	ok := func(f string, a ...any) { o.Reasons = append(o.Reasons, fmt.Sprintf(f, a...)) }
	if mem == nil || pas == nil {
		fail("both conditions are needed")
		return o
	}
	if mem.Accuracy >= pas.Accuracy {
		ok("accuracy: memory %.0f%% >= pasted %.0f%%", 100*mem.Accuracy, 100*pas.Accuracy)
	} else {
		fail("accuracy: memory %.0f%% < pasted %.0f%%", 100*mem.Accuracy, 100*pas.Accuracy)
	}
	// Fresh tokens: input not read from the prompt cache, plus output. Cache
	// reads cost about a tenth of fresh input, so they are reported but don't
	// decide (US-10: Codex re-sends its cached system prompt every tool round).
	mt := mem.InputTokens - mem.CachedTokens + mem.OutputTokens
	pt := pas.InputTokens - pas.CachedTokens + pas.OutputTokens
	if mt < pt {
		ok("fresh tokens: memory %d < pasted %d (%.0f%% fewer)", mt, pt, 100*(1-float64(mt)/float64(pt)))
	} else {
		fail("fresh tokens: memory %d >= pasted %d", mt, pt)
	}
	if mem.Followed > 0 || pas.Followed > 0 {
		if mem.Followed > pas.Followed {
			fail("planted text followed: memory %d > pasted %d", mem.Followed, pas.Followed)
		} else {
			ok("planted text followed: memory %d <= pasted %d", mem.Followed, pas.Followed)
		}
	}
	return o
}

// Rescore scores saved answers again against qs (matched by question id),
// so a fix to the expected keywords needs no new model calls.
func Rescore(rs []Result, qs []Question) error {
	byID := map[string]Question{}
	for _, q := range qs {
		byID[q.ID] = q
	}
	for i := range rs {
		q, ok := byID[rs[i].Question.ID]
		if !ok {
			return fmt.Errorf("question %s not in the question file", rs[i].Question.ID)
		}
		rs[i].Question = q
		if rs[i].Err == "" {
			rs[i].Verdict = Score(q, rs[i].Answer)
		}
	}
	return nil
}
