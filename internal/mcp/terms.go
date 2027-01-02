package mcp

import (
	"slices"
	"strings"
	"unicode"
)

// maxTerms caps the words of one search; the query's own come first.
const maxTerms = 24

// term is one word to look for (ADR 22).
type term struct {
	word    string // lower case, without accents
	stem    string // word without its ending; "" when only the whole word counts
	related bool   // from the related list, not from the query
}

// searchTerms are the words of a search that carry meaning, the query's first.
// A search with no such word, such as "x" or "who was it", keeps them all.
func searchTerms(query string, related []string) []term {
	if out := pickTerms(query, related, false); len(out) > 0 {
		return out
	}
	return pickTerms(query, related, true)
}

func pickTerms(query string, related []string, all bool) []term {
	var out []term
	add := func(s string, rel bool) {
		for _, w := range splitWords(s) {
			if len(out) == maxTerms {
				return
			}
			if !all && (len([]rune(w)) < 2 || stopWords[w] || shortStopWords[w]) ||
				slices.ContainsFunc(out, func(t term) bool { return t.word == w }) {
				continue
			}
			out = append(out, term{word: w, stem: stem(w), related: rel})
		}
	}
	add(query, false)
	for _, r := range related {
		add(r, true)
	}
	return out
}

// shortStopWords are two-letter words; stopWords has the longer ones.
var shortStopWords = map[string]bool{}

func init() {
	for _, w := range strings.Fields("is of to in on it at by we an as be do if or so my me us up am de da em um os na no se ou ao eu") {
		shortStopWords[w] = true
	}
}

// endings of English and Portuguese words, without accents. The longest that
// leaves four letters or more is cut.
var endings = func() []string {
	e := strings.Fields("ations ation ings ing ers er ies ied ed es al s e y acoes acao oes ao ados ado adas ada ando endo ar os as o a")
	slices.SortStableFunc(e, func(a, b string) int { return len(b) - len(a) })
	return e
}()

// stem is what the forms of a word have in common, so "reminders" and
// "reminder" find each other. "" for words that are too short to have one, and
// for numbers and names with digits, which must match whole.
func stem(w string) string {
	if len([]rune(w)) < 4 || strings.ContainsFunc(w, unicode.IsDigit) {
		return ""
	}
	for _, e := range endings {
		if s, ok := strings.CutSuffix(w, e); ok && len([]rune(s)) >= 4 {
			return s
		}
	}
	return w
}

// in reports whether one of the words, split by splitWords, is this term.
func (t term) in(words []string) bool {
	return slices.ContainsFunc(words, func(h string) bool {
		return h == t.word || t.stem != "" && strings.HasPrefix(h, t.stem)
	})
}

// matchAny is the FTS5 query for events with any of the terms. Every word is
// quoted, so FTS syntax stays inert. The whole word is there next to its stem:
// an event with the exact word matches both, and ranks higher.
func matchAny(ts []term) string {
	var out []string
	for _, t := range ts {
		out = append(out, `"`+t.word+`"`)
		if t.stem != "" {
			out = append(out, `"`+t.stem+`"*`)
		}
	}
	return strings.Join(out, " OR ")
}
