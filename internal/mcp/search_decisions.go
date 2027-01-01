package mcp

import (
	"context"
	"slices"
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

// searchDecisions is how many current decisions a search shows above its
// other results.
const searchDecisions = 3

// decisionsFor returns the current keyed decisions (facts) that share at
// least half of a search's words, in their text or key, best match first.
//
// A search shows events with every word when there are any. Text that only
// quotes or claims something, such as an error output or a pasted email, can
// have every word and hide the decision itself, which says it differently
// (ADR 21).
func (s *Server) decisionsFor(ctx context.Context, a searchArgs) ([]fact, error) {
	if a.Agent != "" || a.Since != "" || a.Kind != "" && a.Kind != "decision" {
		return nil, nil // facts can't answer those filters
	}
	words := searchWords(a.Query)
	if len(words) == 0 {
		return nil, nil
	}
	dir := s.Project
	if a.Project != "" {
		dir = a.Project
	}
	all, _, err := s.loadFacts(ctx, dir, "", int(^uint(0)>>1))
	if err != nil {
		return nil, err
	}
	shared := map[cite]int{}
	var out []fact
	for _, f := range all {
		have := splitWords(f.Key + " " + f.Current.Text)
		n := 0
		for _, w := range words {
			if slices.ContainsFunc(have, func(h string) bool { return sameWord(w, h) }) {
				n++
			}
		}
		if n*2 >= len(words) {
			shared[f.Current] = n
			out = append(out, f)
		}
	}
	// Stable: among equals, the most recently changed stays first.
	slices.SortStableFunc(out, func(x, y fact) int { return shared[y.Current] - shared[x.Current] })
	return out[:min(len(out), searchDecisions)], nil
}

// splitWords splits as the search index does, without accents.
func splitWords(s string) []string {
	return strings.FieldsFunc(foldAccents(strings.ToLower(s)), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
}

func foldAccents(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.Is(unicode.Mn, r) {
			return -1
		}
		return r
	}, norm.NFD.String(s))
}

// searchWords are a query's distinct words that carry meaning, up to 16.
func searchWords(q string) []string {
	var out []string
	for _, w := range splitWords(q) {
		if len([]rune(w)) >= 3 && !stopWords[w] && !slices.Contains(out, w) && len(out) < 16 {
			out = append(out, w)
		}
	}
	return out
}

// sameWord also takes a longer form of a word of 4+ letters, such as a plural.
func sameWord(a, b string) bool {
	if len(a) > len(b) {
		a, b = b, a
	}
	return a == b || len([]rune(a)) >= 4 && strings.HasPrefix(b, a) && len(b)-len(a) <= 2
}
