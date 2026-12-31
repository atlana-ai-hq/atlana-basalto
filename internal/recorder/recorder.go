// Package recorder is the write path behind `basalto record`: normalize,
// redact, cap, dedupe, insert; spool when the DB is locked (ADR 10).
package recorder

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/atlana-ai-hq/atlana-basalto/internal/atlana"
	"github.com/atlana-ai-hq/atlana-basalto/internal/claude"
	"github.com/atlana-ai-hq/atlana-basalto/internal/redact"
	"github.com/atlana-ai-hq/atlana-basalto/internal/store"
)

// DefaultNamespace is used when no namespace is configured.
const DefaultNamespace = "shared"

// Recorder writes records to the DB at DBPath, spooling to SpoolDir on lock.
type Recorder struct {
	DBPath    string
	SpoolDir  string
	Namespace string
	Now       func() time.Time

	fault func(step string) // tests kill the process here; nil otherwise
}

// New returns a Recorder for dbPath with the spool next to it.
func New(dbPath, namespace string) *Recorder {
	if namespace == "" {
		namespace = DefaultNamespace
	}
	return &Recorder{DBPath: dbPath, SpoolDir: filepath.Join(filepath.Dir(dbPath), "spool"), Namespace: namespace, Now: time.Now}
}

// Global is the project of a decision that applies to every project.
const Global = "*"

// Result says what happened to one call.
type Result struct {
	Inserted, Duplicates, Spooled, Drained int
}

// RecordHook ingests one Claude Code hook payload. A malformed payload
// returns claude.ErrMalformed and writes nothing.
func (rc *Recorder) RecordHook(ctx context.Context, raw []byte) (Result, error) {
	recs, err := claude.Normalize(raw, rc.Now())
	if err != nil {
		return Result{}, err
	}
	return rc.write(ctx, rc.prepareAll(recs))
}

// RecordAtlana ingests one Atlana normalized hook event (any agent). A
// malformed event returns atlana.ErrMalformed and writes nothing.
func (rc *Recorder) RecordAtlana(ctx context.Context, raw []byte) (Result, error) {
	recs, err := atlana.Normalize(raw, rc.Now())
	if err != nil {
		return Result{}, err
	}
	return rc.write(ctx, rc.prepareAll(recs))
}

// RecordDecision stores an explicit decision. A non-empty key names what the
// decision sets: a newer decision with the same key replaces the older one in
// the facts view (ADR 16). With no session, the decision joins the session
// with the latest event, since only Claude Code exposes its session id.
//
// project is the folder of the project it belongs to (project.Root), and
// Global means every project (ADR 20). With "", the folder said nothing
// about a project, and it applies to every project too.
func (rc *Recorder) RecordDecision(ctx context.Context, agent, session, project, key, text string) (Result, error) {
	if strings.TrimSpace(text) == "" {
		return Result{}, errors.New("decision needs text")
	}
	if session == "" {
		s, err := store.Open(ctx, rc.DBPath)
		if err != nil {
			return Result{}, err
		}
		a, ext, ok, err := s.LatestSession(ctx, rc.Namespace)
		s.Close()
		if err != nil {
			return Result{}, err
		}
		if !ok {
			return Result{}, errors.New("decision needs a session: pass --session (no session recorded yet)")
		}
		agent, session = a, ext
	}
	payload := map[string]string{"cmd": "record decision"}
	key, keyHits := redact.Text(key) // before normalizing, which would hide a token's shape
	if k := NormalizeKey(key); k != "" {
		payload["fact"] = k
	}
	switch project {
	case "":
	case Global:
		payload["global"] = "true"
	default:
		payload["project"] = project
	}
	b, _ := json.Marshal(payload)
	r := store.Record{Agent: agent, Source: "hook", SessionExt: session, Kind: "decision",
		Text: text, TS: rc.Now().UTC().Format(time.RFC3339Nano), Payload: string(b)}
	r = rc.prepare(r)
	for _, h := range keyHits {
		r.Redactions = append(r.Redactions, store.Redaction{Field: "payload", Rule: h.Rule, Count: h.Count})
	}
	return rc.write(ctx, []store.Record{r})
}

// NormalizeKey lowercases a decision key and joins its words with dots, so
// "Brand Color" and "brand.color" are the same fact.
func NormalizeKey(k string) string {
	f := strings.FieldsFunc(strings.ToLower(k), func(r rune) bool {
		return r == ' ' || r == '\t' || r == '\n' || r == '.' || r == '/'
	})
	return strings.Join(f, ".")
}

func (rc *Recorder) prepareAll(recs []store.Record) []store.Record {
	for i := range recs {
		recs[i] = rc.prepare(recs[i])
	}
	return recs
}

// prepare redacts, caps and keys a record. Every field an agent or a path
// can fill goes through redaction; the namespace is ours.
func (rc *Recorder) prepare(r store.Record) store.Record {
	r.Namespace = rc.Namespace
	var hits []store.Redaction
	add := func(field string, hs []redact.Hit) {
		for _, h := range hs {
			hits = append(hits, store.Redaction{Field: field, Rule: h.Rule, Count: h.Count})
		}
	}
	field := func(name string, p *string) {
		var hs []redact.Hit
		*p, hs = redact.Text(*p)
		add(name, hs)
	}
	field("text", &r.Text)
	field("project_path", &r.ProjectPath)
	field("session", &r.SessionExt)
	field("tool_name", &r.ToolName)
	for i := range r.Files {
		field("files.path", &r.Files[i].Path)
	}
	var meta map[string]string
	if json.Unmarshal([]byte(r.Payload), &meta) == nil {
		before := len(hits)
		for k, v := range meta {
			field("payload", &v)
			meta[k] = v
		}
		if len(hits) > before {
			b, _ := json.Marshal(meta)
			r.Payload = string(b)
		}
	}
	if e := r.Error; e != nil {
		field("error.message", &e.Message)
		e.ToolName, _ = redact.Text(e.ToolName) // same value as tool_name
		e.Message, _ = redact.Cap(e.Message)
		e.Signature = Signature(e.Message)
	}
	r.Redactions = hits
	r.Text, r.Truncated = redact.Cap(r.Text)
	r.DedupeKey = dedupeKey(r)
	return r
}

// dedupeKey = namespace + agent + session + kind + content + ordinal.
// The ordinal is the tool_use_id for tool events and the prompt_id for
// prompts (one per submitted prompt), so a re-delivered payload collapses
// while the same prompt typed twice is kept twice.
func dedupeKey(r store.Record) string {
	var meta struct {
		ToolUseID string `json:"tool_use_id"`
		PromptID  string `json:"prompt_id"`
		Ordinal   string `json:"ordinal"` // atlana input: the event's time
		Project   string `json:"project"` // decisions (ADR 20): the same words
		Global    string `json:"global"`  // can be decided in two projects
	}
	json.Unmarshal([]byte(r.Payload), &meta)
	ordinal := meta.ToolUseID
	if ordinal == "" && r.Kind == "prompt" {
		ordinal = meta.PromptID
	}
	if ordinal == "" {
		ordinal = meta.Ordinal
	}
	if ordinal == "" && r.Kind == "decision" && meta.Project+meta.Global != "" {
		ordinal = "project:" + meta.Project + meta.Global
	}
	h := sha256.New()
	for _, s := range []string{r.Namespace, r.Agent, r.SessionExt, r.Kind, r.Text, ordinal} {
		h.Write([]byte(s))
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil))
}

var (
	reDigits = regexp.MustCompile(`\d+`)
	reHex    = regexp.MustCompile(`\b0x[0-9a-f]+\b|\b[0-9a-f]{12,}\b`)
	reSpaces = regexp.MustCompile(`\s+`)
)

var reExitLine = regexp.MustCompile(`(?i)^exit code -?\d+$`)

// Signature normalizes an error message so repeats group together. It uses
// the first meaningful line, skipping Claude Code's "Exit code N" prefix
// (the exit code is stored separately).
func Signature(msg string) string {
	line := ""
	for _, l := range strings.Split(msg, "\n") {
		l = strings.TrimSpace(l)
		if l == "" || reExitLine.MatchString(l) {
			if line == "" && l != "" {
				line = l // fallback when the message is only "Exit code N"
			}
			continue
		}
		line = l
		break
	}
	line = strings.ToLower(line)
	line = reHex.ReplaceAllString(line, "<hex>")
	line = reDigits.ReplaceAllString(line, "N")
	line = reSpaces.ReplaceAllString(line, " ")
	if len(line) > 160 {
		line = line[:160]
	}
	return line
}

// write drains the spool, then inserts recs; any DB failure spools them.
func (rc *Recorder) write(ctx context.Context, recs []store.Record) (Result, error) {
	var res Result
	if len(recs) == 0 {
		return res, nil
	}
	s, err := store.Open(ctx, rc.DBPath)
	if err != nil {
		return res, rc.spoolAndCount(&res, recs, err)
	}
	defer s.Close()
	if res.Drained, err = rc.drain(ctx, s); err != nil {
		return res, rc.spoolAndCount(&res, recs, err)
	}
	for i, r := range recs {
		ok, err := s.Insert(ctx, r)
		if err != nil {
			return res, rc.spoolAndCount(&res, recs[i:], err)
		}
		if ok {
			res.Inserted++
		} else {
			res.Duplicates++
		}
	}
	return res, nil
}

func (rc *Recorder) spoolAndCount(res *Result, recs []store.Record, cause error) error {
	if err := rc.spool(recs); err != nil {
		return fmt.Errorf("db: %v; spool: %w", cause, err)
	}
	res.Spooled += len(recs)
	return nil
}

// Import redacts, caps, keys and writes records from an importer (not a
// hook). Every record is attributed to rc.Namespace.
func (rc *Recorder) Import(ctx context.Context, recs []store.Record) (Result, error) {
	return rc.write(ctx, rc.prepareAll(recs))
}
