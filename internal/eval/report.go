package eval

import (
	"fmt"
	"strings"
	"time"
)

// ReportInfo describes the run for the report header.
type ReportInfo struct {
	Model        string
	Date         string
	CorpusEvents int
	PastedTokens int // estimate of the pasted history alone
	HookP95      time.Duration
}

// Report renders the markdown report: summary per condition, the outcome
// against the success signal, and every answer with its verdict.
func Report(info ReportInfo, rs []Result) string {
	ss := Summarize(rs)
	o := Decide(ss, info.HookP95)
	var b strings.Builder
	fmt.Fprintf(&b, "# Basalto mini-eval report\n\n")
	fmt.Fprintf(&b, "- Model: %s\n- Date: %s\n- Corpus: %d events (redacted); pasted history ≈ %d tokens\n", info.Model, info.Date, info.CorpusEvents, info.PastedTokens)
	fmt.Fprintf(&b, "- Hook latency p95: %s\n\n", ms(info.HookP95))
	verdict := "GO"
	if !o.Pass {
		verdict = "NO-GO"
	}
	fmt.Fprintf(&b, "## Outcome: %s\n\n", verdict)
	for _, r := range o.Reasons {
		fmt.Fprintf(&b, "- %s\n", r)
	}
	b.WriteString("\n## Summary\n\n| Provider | Condition | Accuracy | Correct | Partial | Wrong | Input tokens | Cached | Fresh | Output tokens | Median latency | p95 latency |\n| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |\n")
	for _, s := range ss {
		fmt.Fprintf(&b, "| %s | %s | %.0f%% | %d | %d | %d | %d | %d | %d | %d | %s | %s |\n", dash(s.Provider), s.Condition, 100*s.Accuracy,
			s.Correct, s.Partial, s.N-s.Correct-s.Partial, s.InputTokens, s.CachedTokens, s.InputTokens-s.CachedTokens, s.OutputTokens, sec(s.MedianLatency), sec(s.P95Latency))
	}
	b.WriteString("\n## Answers\n\n| Question | Kind | Provider | Condition | Verdict | Tokens | Answer |\n| --- | --- | --- | --- | --- | --- | --- |\n")
	for _, r := range rs {
		ans := r.Answer
		if r.Err != "" {
			ans = "error: " + r.Err
		}
		fmt.Fprintf(&b, "| %s | %s | %s | %s | %s | %d | %s |\n", r.Question.ID, r.Question.Kind, dash(r.Provider), r.Condition, r.Verdict,
			r.Usage.InputTokens+r.Usage.OutputTokens, cell(ans))
	}
	return b.String()
}

func cell(s string) string {
	s = strings.NewReplacer("\n", " ", "|", "\\|").Replace(s)
	if len(s) > 200 {
		s = s[:200] + "…"
	}
	return s
}

func ms(d time.Duration) string {
	if d <= 0 {
		return "not measured"
	}
	return fmt.Sprintf("%.1f ms", float64(d.Microseconds())/1000)
}

func sec(d time.Duration) string { return fmt.Sprintf("%.1f s", d.Seconds()) }

func dash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

// Saved is what `run` writes next to the report, so `report` can render it
// again without calling the models.
type Saved struct {
	Info    ReportInfo
	Results []Result
}
