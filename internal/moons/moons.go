// Package moons imports Moons logs into Basalto, incrementally.
//
// A Moons root (a project's .moons folder) holds moon definitions in
// moons/<name>/moon.yaml and logs under state/: moons/<name>/log.jsonl per
// moon and channels/<name>.jsonl per channel. Only user prompts and decisions
// (a moon's channel summary, a closed group's decision) are imported;
// assistant replies, compaction summaries and system notes are not (PRD F1).
// Moons whose memory mode is off, or have no memory block, are skipped.
package moons

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/atlana-ai-hq/atlana-basalto/internal/recorder"
	"github.com/atlana-ai-hq/atlana-basalto/internal/scope"
	"github.com/atlana-ai-hq/atlana-basalto/internal/store"
)

// LogVersion is the only Moons record version this importer understands.
const LogVersion = 1

const (
	agent  = "moons"
	source = "moons-import"
	// groupSender is the From of a closed group's decision in a channel log.
	groupSender = "group"
)

// Memory is the memory block of a moon.yaml (PRD § Memória por moon).
type Memory struct {
	Mode          string   `yaml:"mode"`
	Namespace     string   `yaml:"namespace"`
	ReadFrom      []string `yaml:"read_from"`
	RetentionDays int      `yaml:"retention_days"`
}

// Moon is the part of a moon.yaml the importer needs.
type Moon struct {
	Name   string  `yaml:"name"`
	Memory *Memory `yaml:"memory"`
}

// WriteNamespace is where the moon's memory is written; "" means off.
func (m Moon) WriteNamespace() (string, error) {
	if m.Memory == nil {
		return "", nil
	}
	switch m.Memory.Mode {
	case "", "off":
		return "", nil
	case "shared":
		return scope.Shared, nil
	case "isolated":
		ns := "moon:" + m.Name
		if m.Memory.Namespace != "" {
			ns = m.Memory.Namespace
		}
		if _, err := scope.Parse(ns, ""); err != nil || ns == scope.Shared {
			return "", fmt.Errorf("moon %s: invalid isolated namespace %q", m.Name, ns)
		}
		return ns, nil
	}
	return "", fmt.Errorf("moon %s: unknown memory mode %q", m.Name, m.Memory.Mode)
}

// Report counts what one import did. Warnings never hold record text.
type Report struct {
	Lines, Imported, Duplicates, Skipped int
	Warnings                             []string
}

func (r *Report) warnf(format string, a ...any) {
	r.Warnings = append(r.Warnings, fmt.Sprintf(format, a...))
}

// Importer imports from Moons roots into the DB at DBPath.
type Importer struct {
	DBPath string
}

// Import reads every moon and channel log under root (a .moons folder).
func (im *Importer) Import(ctx context.Context, root string) (Report, error) {
	var rep Report
	moons, rets, err := loadMoonsWithRetention(filepath.Join(root, "moons"), &rep)
	if err != nil {
		return rep, err
	}
	st, err := store.Open(ctx, im.DBPath)
	if err != nil {
		return rep, err
	}
	defer st.Close()
	for _, r := range rets {
		if err := st.SetRetention(ctx, r.ns, r.days); err != nil {
			return rep, err
		}
	}
	state := filepath.Join(root, "state")

	names := make([]string, 0, len(moons))
	for n := range moons {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, name := range names {
		ns := moons[name]
		if ns == "" {
			continue // memory off: not imported
		}
		path := filepath.Join(state, "moons", name, "log.jsonl")
		if err := im.importFile(ctx, st, path, &rep, func(line []byte) (*store.Record, string, error) {
			return moonRecord(name, line)
		}, func(string) string { return ns }); err != nil {
			return rep, err
		}
	}

	chans, _ := filepath.Glob(filepath.Join(state, "channels", "*.jsonl"))
	sort.Strings(chans)
	for _, path := range chans {
		if strings.HasSuffix(path, ".usage.jsonl") { // token counts, not content
			continue
		}
		channel := strings.TrimSuffix(filepath.Base(path), ".jsonl")
		if err := im.importFile(ctx, st, path, &rep, func(line []byte) (*store.Record, string, error) {
			return channelRecord(channel, line)
		}, func(from string) string {
			if from == groupSender {
				return scope.Shared
			}
			return moons[from] // "" when the sender is unknown or its memory is off
		}); err != nil {
			return rep, err
		}
	}
	return rep, nil
}

// retention is a namespace's retention_days from an isolated moon's memory block.
type retention struct {
	ns   string
	days int
}

func loadMoonsWithRetention(dir string, rep *Report) (map[string]string, []retention, error) {
	out := map[string]string{}
	var rets []retention
	files, err := filepath.Glob(filepath.Join(dir, "*", "moon.yaml"))
	if err != nil {
		return nil, nil, err
	}
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			return nil, nil, err
		}
		var m Moon
		if err := yaml.Unmarshal(b, &m); err != nil {
			rep.warnf("%s: %v; moon skipped", f, err)
			continue
		}
		if m.Name == "" {
			m.Name = filepath.Base(filepath.Dir(f))
		}
		ns, err := m.WriteNamespace()
		if err != nil {
			rep.warnf("%v; moon skipped", err)
			continue
		}
		out[m.Name] = ns
		// Only an isolated namespace belongs to one moon; shared keeps the global default.
		if m.Memory != nil && m.Memory.Mode == "isolated" && m.Memory.RetentionDays > 0 {
			rets = append(rets, retention{ns, m.Memory.RetentionDays})
		}
	}
	return out, rets, nil
}

// parse turns one line into a record (nil = not imported) and the sender
// used to pick its namespace.
type parse func(line []byte) (*store.Record, string, error)

// errUnknownVersion marks a line with a `v` this importer does not know.
var errUnknownVersion = errors.New("unknown v")

func moonRecord(moon string, line []byte) (*store.Record, string, error) {
	var r struct {
		V         int       `json:"v"`
		TS        time.Time `json:"ts"`
		SessionID string    `json:"session_id"`
		Role      string    `json:"role"`
		Text      string    `json:"text"`
	}
	if err := json.Unmarshal(line, &r); err != nil {
		return nil, "", err
	}
	if r.V != LogVersion {
		return nil, "", fmt.Errorf("%w %d", errUnknownVersion, r.V)
	}
	if r.Role != "user" || strings.TrimSpace(r.Text) == "" {
		return nil, moon, nil
	}
	session := r.SessionID
	if session == "" {
		session = "moon:" + moon
	}
	return &store.Record{Agent: agent, Source: source, SessionExt: session, TS: ts(r.TS),
		Kind: "prompt", Text: r.Text, Payload: ordinal(r.TS, "moon", moon)}, moon, nil
}

func channelRecord(channel string, line []byte) (*store.Record, string, error) {
	var r struct {
		V       int       `json:"v"`
		TS      time.Time `json:"ts"`
		From    string    `json:"from"`
		Kind    string    `json:"kind"`
		Text    string    `json:"text"`
		GroupID string    `json:"group_id"`
	}
	if err := json.Unmarshal(line, &r); err != nil {
		return nil, "", err
	}
	if r.V != LogVersion {
		return nil, "", fmt.Errorf("%w %d", errUnknownVersion, r.V)
	}
	decision := (r.Kind == "summary" && r.From != groupSender) || (r.Kind == "group_decision" && r.From == groupSender)
	if !decision || strings.TrimSpace(r.Text) == "" {
		return nil, r.From, nil
	}
	session := "channel:" + channel
	if r.GroupID != "" {
		session = "group:" + r.GroupID
	}
	return &store.Record{Agent: agent, Source: source, SessionExt: session, TS: ts(r.TS),
		Kind: "decision", Text: r.Text, Payload: ordinal(r.TS, "channel", channel)}, r.From, nil
}

func ts(t time.Time) string {
	if t.IsZero() {
		t = time.Now()
	}
	return t.UTC().Format(time.RFC3339Nano)
}

// ordinal is the payload Basalto keys dedupe on: the line's timestamp makes
// the same text typed twice two records, and a re-read line one.
func ordinal(t time.Time, kind, name string) string {
	b, _ := json.Marshal(map[string]string{"prompt_id": t.UTC().Format(time.RFC3339Nano), "moons_" + kind: name})
	return string(b)
}

// offset is where the last import of a file stopped. Head fingerprints the
// file's first bytes so a rotated or rewritten file starts over.
type offset struct {
	Offset int64  `json:"offset"`
	Head   string `json:"head"`
}

const headLen = 256

func offsetKey(path string) string {
	abs, err := filepath.Abs(path)
	if err != nil {
		abs = path
	}
	return "import_offset:" + abs
}

func loadOffset(ctx context.Context, st *store.Store, path string) offset {
	var v string
	var o offset
	if st.DB.QueryRowContext(ctx, `SELECT value FROM meta WHERE key = ?`, offsetKey(path)).Scan(&v) == nil {
		json.Unmarshal([]byte(v), &o)
	}
	return o
}

func saveOffset(ctx context.Context, st *store.Store, path string, o offset) error {
	b, _ := json.Marshal(o)
	_, err := st.DB.ExecContext(ctx, `INSERT INTO meta(key, value) VALUES (?, ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value`, offsetKey(path), string(b))
	return err
}

func head(f *os.File) (string, error) {
	buf := make([]byte, headLen)
	n, err := f.ReadAt(buf, 0)
	if err != nil && !errors.Is(err, io.EOF) {
		return "", err
	}
	sum := sha256.Sum256(buf[:n])
	return hex.EncodeToString(sum[:]), nil
}

// importFile reads complete lines after the saved offset, writes the
// records and then moves the offset. A trailing line without "\n" is still
// being written and is left for the next run.
func (im *Importer) importFile(ctx context.Context, st *store.Store, path string, rep *Report, p parse, nsOf func(sender string) string) error {
	f, err := os.Open(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return err
	}
	h, err := head(f)
	if err != nil {
		return err
	}
	o := loadOffset(ctx, st, path)
	// Truncated, or rewritten from the start: re-read; dedupe drops what is known.
	if o.Offset > fi.Size() || (o.Offset >= headLen && o.Head != h) {
		rep.warnf("%s changed since the last import; reading it again from the start", path)
		o = offset{}
	}
	if _, err := f.Seek(o.Offset, io.SeekStart); err != nil {
		return err
	}
	byNS := map[string][]store.Record{}
	var nsOrder []string
	pos := o.Offset
	rd := bufio.NewReaderSize(f, 64*1024)
	for {
		line, err := rd.ReadBytes('\n')
		if errors.Is(err, io.EOF) {
			break // partial line (or nothing): leave it for next time
		}
		if err != nil {
			return err
		}
		pos += int64(len(line))
		rep.Lines++
		line = []byte(strings.TrimSpace(string(line)))
		if len(line) == 0 {
			continue
		}
		rec, sender, err := p(line)
		if err != nil {
			rep.Skipped++
			if errors.Is(err, errUnknownVersion) {
				rep.warnf("%s: line at byte %d has %v; skipped", path, pos-int64(len(line))-1, err)
			} else {
				rep.warnf("%s: unreadable line at byte %d; skipped", path, pos-int64(len(line))-1)
			}
			continue
		}
		if rec == nil {
			rep.Skipped++
			continue
		}
		ns := nsOf(sender)
		if ns == "" {
			rep.Skipped++
			continue
		}
		if _, seen := byNS[ns]; !seen {
			nsOrder = append(nsOrder, ns)
		}
		byNS[ns] = append(byNS[ns], *rec)
	}
	for _, ns := range nsOrder {
		res, err := recorder.New(im.DBPath, ns).Import(ctx, byNS[ns])
		if err != nil {
			return fmt.Errorf("%s: %w", path, err)
		}
		rep.Imported += res.Inserted + res.Spooled
		rep.Duplicates += res.Duplicates
	}
	if pos != o.Offset || o.Head != h {
		return saveOffset(ctx, st, path, offset{Offset: pos, Head: h})
	}
	return nil
}
