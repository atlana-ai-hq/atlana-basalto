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
	"os"
	"path/filepath"
	"regexp"
	"sort"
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
}

// New returns a Recorder for dbPath with the spool next to it.
func New(dbPath, namespace string) *Recorder {
	if namespace == "" {
		namespace = DefaultNamespace
	}
	return &Recorder{DBPath: dbPath, SpoolDir: filepath.Join(filepath.Dir(dbPath), "spool"), Namespace: namespace, Now: time.Now}
}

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
func (rc *Recorder) RecordDecision(ctx context.Context, agent, session, key, text string) (Result, error) {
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
	if k := NormalizeKey(key); k != "" {
		payload["fact"] = k
	}
	b, _ := json.Marshal(payload)
	r := store.Record{Agent: agent, Source: "hook", SessionExt: session, Kind: "decision",
		Text: text, TS: rc.Now().UTC().Format(time.RFC3339Nano), Payload: string(b)}
	return rc.write(ctx, rc.prepareAll([]store.Record{r}))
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

// prepare redacts, caps and keys a record. Nothing unredacted leaves it.
func (rc *Recorder) prepare(r store.Record) store.Record {
	r.Namespace = rc.Namespace
	var hits []store.Redaction
	add := func(field string, hs []redact.Hit) {
		for _, h := range hs {
			hits = append(hits, store.Redaction{Field: field, Rule: h.Rule, Count: h.Count})
		}
	}
	var hs []redact.Hit
	if r.Kind != "file_touch" { // file_touch text is a path, kept as is
		r.Text, hs = redact.Text(r.Text)
		add("text", hs)
	}
	if e := r.Error; e != nil {
		e.Message, hs = redact.Text(e.Message)
		add("error.message", hs)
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
	}
	json.Unmarshal([]byte(r.Payload), &meta)
	ordinal := meta.ToolUseID
	if ordinal == "" && r.Kind == "prompt" {
		ordinal = meta.PromptID
	}
	if ordinal == "" {
		ordinal = meta.Ordinal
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

func (rc *Recorder) spool(recs []store.Record) error {
	if err := os.MkdirAll(rc.SpoolDir, 0o700); err != nil {
		return err
	}
	b, err := json.Marshal(recs)
	if err != nil {
		return err
	}
	name := fmt.Sprintf("%019d-%d.json", time.Now().UnixNano(), os.Getpid())
	tmp := filepath.Join(rc.SpoolDir, "."+name+".tmp")
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, filepath.Join(rc.SpoolDir, name))
}

// drain inserts spooled records oldest first. Each file is claimed by
// rename so two recorders never drain the same file; on failure the
// file is put back and draining stops, keeping order.
func (rc *Recorder) drain(ctx context.Context, s *store.Store) (int, error) {
	names, err := filepath.Glob(filepath.Join(rc.SpoolDir, "*.json"))
	if err != nil || len(names) == 0 {
		return 0, err
	}
	sort.Strings(names)
	n := 0
	for _, name := range names {
		claimed := name + ".draining"
		if err := os.Rename(name, claimed); err != nil {
			continue // another recorder took it
		}
		b, err := os.ReadFile(claimed)
		var recs []store.Record
		if err == nil {
			err = json.Unmarshal(b, &recs)
		}
		if err != nil {
			os.Rename(claimed, name+".bad") // keep for doctor, don't block the queue
			continue
		}
		for _, r := range recs {
			if _, err := s.Insert(ctx, r); err != nil {
				// Duplicates are skipped by Insert, so a retry of the whole file is safe.
				os.Rename(claimed, name)
				return n, err
			}
		}
		os.Remove(claimed)
		n += len(recs)
	}
	return n, nil
}

// Import redacts, caps, keys and writes records from an importer (not a
// hook). Every record is attributed to rc.Namespace.
func (rc *Recorder) Import(ctx context.Context, recs []store.Record) (Result, error) {
	return rc.write(ctx, rc.prepareAll(recs))
}
