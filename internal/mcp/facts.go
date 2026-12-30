package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
)

// Facts (ADR 16) are derived at read time from keyed decisions: for each
// (namespace, key) the newest decision is the current value and the older
// ones are what it replaced. Nothing is stored, so facts are always rebuilt
// from the log and never a source of truth.

// DefaultFacts is how many facts the tool and the brief list by default.
const (
	DefaultFacts = 20
	CapFacts     = 100
	briefFacts   = 8
)

type cite struct {
	Session, Seq int64
	TS, Text     string
}

func (c cite) String() string {
	return fmt.Sprintf("[%d:%d] %s %s", c.Session, c.Seq, c.TS[:min(len(c.TS), 10)], field(c.Text, 200))
}

type fact struct {
	Namespace, Key string
	Current        cite
	Replaced       []cite // newest first
}

// loadFacts returns facts in scope whose key is prefix or under it (all when
// prefix is empty), most recently changed first, at most limit.
func (s *Server) loadFacts(ctx context.Context, prefix string, limit int) ([]fact, error) {
	in, args := s.Scope.SQL()
	q := `SELECT s.namespace, json_extract(e.payload, '$.fact') AS k, e.session_id, e.seq, e.ts, e.text
	      FROM events e JOIN sessions s ON s.id = e.session_id
	      WHERE s.namespace IN (` + in + `) AND e.kind = 'decision' AND k IS NOT NULL`
	if prefix != "" {
		q += ` AND (k = ? OR k LIKE ? ESCAPE '\')`
		args = append(args, prefix, likePrefix(prefix+"."))
	}
	q += ` ORDER BY e.ts DESC, e.id DESC`
	rows, err := s.Store.DB.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []fact
	idx := map[[2]string]int{}
	for rows.Next() {
		var ns, k string
		var c cite
		if err := rows.Scan(&ns, &k, &c.Session, &c.Seq, &c.TS, &c.Text); err != nil {
			return nil, err
		}
		id := [2]string{ns, k}
		if i, ok := idx[id]; ok {
			out[i].Replaced = append(out[i].Replaced, c)
			continue
		}
		if len(out) == limit {
			continue // still scanning: later rows may be history of listed facts
		}
		idx[id] = len(out)
		out = append(out, fact{Namespace: ns, Key: k, Current: c})
	}
	return out, rows.Err()
}

func (f fact) line(withNS bool) string {
	k := field(f.Key, 100)
	if withNS {
		k += " (" + f.Namespace + ")"
	}
	return fmt.Sprintf("- %s: %s", k, f.Current)
}

func init() {
	tools = append(tools, tool{
		name: "facts",
		description: "Current value of each keyed decision (recorded with basalto record decision --key), newest wins, " +
			"with the values it replaced. Use it before acting on a past decision; cite session:seq.",
		schema: obj(map[string]any{
			"key":        str("Only this key or keys under it, e.g. brand or brand.color"),
			"history":    map[string]any{"type": "boolean", "description": "Also list replaced values (default true)"},
			"limit":      num(fmt.Sprintf("Max facts (default %d, max %d)", DefaultFacts, CapFacts)),
			"max_tokens": num(fmt.Sprintf("Token budget (default %d, max %d)", DefaultMaxTokens, CapMaxTokens)),
		}),
		run: runFacts,
	})
	sortTools()
}

type factsArgs struct {
	Key       string `json:"key"`
	History   *bool  `json:"history"`
	Limit     int    `json:"limit"`
	MaxTokens int    `json:"max_tokens"`
}

func runFacts(ctx context.Context, s *Server, raw json.RawMessage) (string, error) {
	var a factsArgs
	if err := decode(raw, &a); err != nil {
		return "", err
	}
	if s.Store == nil {
		return header("No facts: " + errNoHistory.Error() + "."), nil
	}
	key := normalizeKey(a.Key)
	facts, err := s.loadFacts(ctx, key, clamp(a.Limit, DefaultFacts, CapFacts))
	if err != nil {
		return "", err
	}
	if len(facts) == 0 {
		msg := "No facts in scope. Facts come from decisions recorded with basalto record decision --key."
		if key != "" {
			msg = "No facts under key " + echo(key) + "."
		}
		return header(msg), nil
	}
	withNS := multiNS(facts)
	history := a.History == nil || *a.History
	b := newBudget(clamp(a.MaxTokens, DefaultMaxTokens, CapMaxTokens),
		header(fmt.Sprintf("%d fact(s), most recently changed first. Current value, then what it replaced.", len(facts))))
	for i, f := range facts {
		if !b.add(f.line(withNS)) {
			b.note(fmt.Sprintf("(%d more facts omitted by the token budget; raise max_tokens up to %d or pass key.)", len(facts)-i, CapMaxTokens))
			break
		}
		if history {
			for _, r := range f.Replaced {
				if !b.add("    replaced " + r.String()) {
					break
				}
			}
		}
	}
	return b.String(), nil
}

func multiNS(fs []fact) bool {
	for _, f := range fs[1:] {
		if f.Namespace != fs[0].Namespace {
			return true
		}
	}
	return false
}

// normalizeKey matches recorder.NormalizeKey (kept here so the MCP package
// doesn't import the recorder).
func normalizeKey(k string) string {
	f := strings.FieldsFunc(strings.ToLower(k), func(r rune) bool {
		return r == ' ' || r == '\t' || r == '\n' || r == '.' || r == '/'
	})
	return strings.Join(f, ".")
}
