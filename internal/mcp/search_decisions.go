package mcp

import (
	"cmp"
	"context"
	"math"
	"slices"
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

// searchDecisions is how many decisions a search shows above its
// other results.
const searchDecisions = 3

// decisionsFor returns the decisions that are about a search, newest first:
// the current value of each key, and decisions without a key. It picks those
// that match the most telling words, in their text or key.
//
// Text that only quotes or claims something, such as an error output or a
// pasted email, can repeat a searcher's words and hide the decision itself,
// which says it differently (ADR 21). A decision is listed when it has at
// least half of the query's words, or any related word (ADR 22).
func (s *Server) decisionsFor(ctx context.Context, a searchArgs, terms []term) ([]fact, error) {
	if a.Agent != "" || a.Since != "" || a.Kind != "" && a.Kind != "decision" {
		return nil, nil // decisions can't answer those filters
	}
	dir := s.Project
	if a.Project != "" {
		dir = a.Project
	}
	all, _, err := s.loadFacts(ctx, dir, "", int(^uint(0)>>1))
	if err != nil {
		return nil, err
	}
	unkeyed, err := s.unkeyedDecisions(ctx, dir)
	if err != nil {
		return nil, err
	}
	for _, f := range unkeyed {
		// Decisions from before v0.4.0 have no project. Asked for one project,
		// don't guess that they belong to it.
		if a.Project == "" || f.Project != "" {
			all = append(all, f)
		}
	}

	// A word that few decisions have says more about what is meant.
	has := make([][]bool, len(all))
	count := make([]int, len(terms))
	for i, f := range all {
		words := splitWords(f.Key + " " + f.Current.Text)
		has[i] = make([]bool, len(terms))
		for j, t := range terms {
			if t.in(words) {
				has[i][j] = true
				count[j]++
			}
		}
	}
	type scored struct {
		fact
		score float64
	}
	var found []scored
	for i, f := range all {
		own, ownHas, related, score := 0, 0, false, 0.0
		for j, t := range terms {
			if !t.related {
				own++
			}
			if !has[i][j] {
				continue
			}
			if t.related {
				related = true
			} else {
				ownHas++
			}
			score += math.Log(1 + float64(len(all))/float64(count[j]))
		}
		if ownHas > 0 && ownHas*2 >= own || related {
			found = append(found, scored{f, score})
		}
	}
	newest := func(x, y scored) int { return strings.Compare(y.Current.TS, x.Current.TS) }
	slices.SortStableFunc(found, func(x, y scored) int { return cmp.Or(cmp.Compare(y.score, x.score), newest(x, y)) })
	found = found[:min(len(found), searchDecisions)]
	slices.SortStableFunc(found, newest)
	var out []fact
	for _, f := range found {
		out = append(out, f.fact)
	}
	return out, nil
}

// replacedBy maps each replaced decision in scope, as session and seq, to the
// current one for its key, so an old value isn't taken for today's.
func (s *Server) replacedBy(ctx context.Context) (map[[2]int64]cite, error) {
	all, _, err := s.loadFacts(ctx, "", "", int(^uint(0)>>1))
	if err != nil {
		return nil, err
	}
	out := map[[2]int64]cite{}
	for _, f := range all {
		for _, r := range f.Replaced {
			out[[2]int64{r.Session, r.Seq}] = f.Current
		}
	}
	return out, nil
}

// unkeyedDecisions are the decisions without a key that belong to dir's
// project or to every project; all of them when dir has no project.
func (s *Server) unkeyedDecisions(ctx context.Context, dir string) ([]fact, error) {
	in, args := s.Scope.SQL()
	rows, err := s.Store.DB.QueryContext(ctx, `SELECT s.namespace, e.session_id, e.seq, e.ts, e.text, `+decisionPlace+`
		FROM events e JOIN sessions s ON s.id = e.session_id
		WHERE s.namespace IN (`+in+`) AND e.kind = 'decision' AND json_extract(e.payload, '$.fact') IS NULL
		ORDER BY e.ts DESC, e.id DESC`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	here := projectOf(dir)
	var out []fact
	for rows.Next() {
		var f fact
		c := &f.Current
		if err := rows.Scan(&f.Namespace, &c.Session, &c.Seq, &c.TS, &c.Text, &f.Project); err != nil {
			return nil, err
		}
		if here == "" || f.Project == "" || f.Project == here {
			out = append(out, f)
		}
	}
	return out, rows.Err()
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
