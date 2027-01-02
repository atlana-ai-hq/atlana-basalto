package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/atlana-ai-hq/atlana-basalto/internal/project"
)

// Facts (ADR 16) are derived at read time from keyed decisions: for each
// (namespace, project, key) the newest decision is the current value and the
// older ones are what it replaced. Nothing is stored, so facts are always
// rebuilt from the log and never a source of truth.
//
// A decision belongs to a project or to all of them (ADR 20). A reader in a
// project sees that project's and the global ones; for the same key, the
// project's value wins.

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
	Project        string // "" for every project
	Current        cite
	Replaced       []cite // newest first
	Global         *cite  // the value for every project that this one overrides
}

// decisionPlace is the project of a decision, in a query over events e: ""
// for every project. Decisions from before v0.4.0 have none. Their session's
// folder can't tell: they joined the latest session, often another project's.
const decisionPlace = `coalesce(json_extract(e.payload, '$.project'), '')`

// projectOf is the project of a folder as the recorder stores it.
func projectOf(dir string) string { return recordedPath(project.Root(dir)) }

// loadFacts returns facts in scope whose key is prefix or under it (all when
// prefix is empty), most recently changed first, at most limit. With a
// project folder it returns that project's facts and the global ones, and how
// many facts of other projects it left out.
func (s *Server) loadFacts(ctx context.Context, dir, prefix string, limit int) ([]fact, int, error) {
	in, args := s.Scope.SQL()
	q := `SELECT s.namespace, json_extract(e.payload, '$.fact') AS k, e.session_id, e.seq, e.ts, e.text, ` + decisionPlace + `
	      FROM events e JOIN sessions s ON s.id = e.session_id
	      WHERE s.namespace IN (` + in + `) AND e.kind = 'decision' AND k IS NOT NULL`
	if prefix != "" {
		q += ` AND (k = ? OR k LIKE ? ESCAPE '\')`
		args = append(args, prefix, likePrefix(prefix+"."))
	}
	q += ` ORDER BY e.ts DESC, e.id DESC`
	rows, err := s.Store.DB.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	here := projectOf(dir)
	var all []fact
	idx := map[[3]string]int{}
	other := map[[3]string]bool{}
	for rows.Next() {
		var ns, k, p string
		var c cite
		if err := rows.Scan(&ns, &k, &c.Session, &c.Seq, &c.TS, &c.Text, &p); err != nil {
			return nil, 0, err
		}
		id := [3]string{ns, p, k}
		if here != "" && p != "" && p != here {
			other[id] = true
			continue
		}
		if i, ok := idx[id]; ok {
			all[i].Replaced = append(all[i].Replaced, c)
			continue
		}
		idx[id] = len(all)
		all = append(all, fact{Namespace: ns, Key: k, Project: p, Current: c})
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	var out []fact
	for _, f := range all {
		if here != "" && f.Project == "" {
			if _, ok := idx[[3]string{f.Namespace, here, f.Key}]; ok {
				continue // shown with the project's value
			}
		}
		if here != "" && f.Project != "" {
			if i, ok := idx[[3]string{f.Namespace, "", f.Key}]; ok {
				f.Global = &all[i].Current
			}
		}
		if len(out) < limit {
			out = append(out, f)
		}
	}
	return out, len(other), nil
}

// factLabels says what a list has to name on each line: only what differs.
type factLabels struct{ ns, project, paths bool }

func labels(fs []fact) (l factLabels) {
	first := ""
	for _, f := range fs {
		l.ns = l.ns || f.Namespace != fs[0].Namespace
		l.project = l.project || f.Project != fs[0].Project
		if first == "" {
			first = f.Project
		}
		l.paths = l.paths || f.Project != "" && f.Project != first
	}
	return l
}

func (f fact) line(l factLabels) string {
	k := field(f.Key, 100)
	if f.Key == "" {
		k = "no key"
	}
	if l.ns {
		k += " (" + f.Namespace + ")"
	}
	if l.project && f.Project == "" {
		k += " (every project)"
	} else if l.paths {
		k += " (" + field(f.Project, maxField) + ")"
	}
	return fmt.Sprintf("- %s: %s", k, f.Current)
}

func init() {
	tools = append(tools, tool{
		name: "facts",
		description: "Current value of each keyed decision (recorded with basalto record decision --key), newest wins, " +
			"with the values it replaced: this project's decisions and those for every project. " +
			"Use it before acting on a past decision; cite session:seq.",
		schema: obj(map[string]any{
			"key":          str("Only this key or keys under it, e.g. brand or brand.color"),
			"project":      str("A folder of the project to show, instead of the one the server started in"),
			"all_projects": map[string]any{"type": "boolean", "description": "Show every project's decisions, naming each project (default false)"},
			"history":      map[string]any{"type": "boolean", "description": "Also list replaced values (default true)"},
			"limit":        num(fmt.Sprintf("Max facts (default %d, max %d)", DefaultFacts, CapFacts)),
			"max_tokens":   num(fmt.Sprintf("Token budget (default %d, max %d)", DefaultMaxTokens, CapMaxTokens)),
		}),
		run: runFacts,
	})
	sortTools()
}

type factsArgs struct {
	Key       string `json:"key"`
	Project   string `json:"project"`
	All       bool   `json:"all_projects"`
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
	dir := s.Project
	if a.Project != "" {
		dir = a.Project
	}
	if a.All {
		dir = ""
	}
	facts, other, err := s.loadFacts(ctx, dir, key, clamp(a.Limit, DefaultFacts, CapFacts))
	if err != nil {
		return "", err
	}
	if len(facts) == 0 {
		msg := "No facts in scope. Facts come from decisions recorded with basalto record decision --key."
		if key != "" {
			msg = "No facts under key " + echo(key) + "."
		}
		if other > 0 {
			msg += fmt.Sprintf(" Other projects have %d; pass all_projects to see them.", other)
		}
		return header(msg), nil
	}
	l := labels(facts)
	history := a.History == nil || *a.History
	b := newBudget(clamp(a.MaxTokens, DefaultMaxTokens, CapMaxTokens),
		header(fmt.Sprintf("%d fact(s), most recently changed first. Current value, then what it replaced.", len(facts))))
	for i, f := range facts {
		if !b.add(f.line(l)) {
			b.note(fmt.Sprintf("(%d more facts omitted by the token budget; raise max_tokens up to %d or pass key.)", len(facts)-i, CapMaxTokens))
			break
		}
		if f.Global != nil {
			b.add("    overrides the value for every project: " + f.Global.String())
		}
		if history {
			for _, r := range f.Replaced {
				if !b.add("    replaced " + r.String()) {
					break
				}
			}
		}
	}
	if other > 0 {
		b.note(fmt.Sprintf("(Other projects have %d more; pass all_projects to see them.)", other))
	}
	return b.String(), nil
}

// normalizeKey matches recorder.NormalizeKey (kept here so the MCP package
// doesn't import the recorder).
func normalizeKey(k string) string {
	f := strings.FieldsFunc(strings.ToLower(k), func(r rune) bool {
		return r == ' ' || r == '\t' || r == '\n' || r == '.' || r == '/'
	})
	return strings.Join(f, ".")
}
