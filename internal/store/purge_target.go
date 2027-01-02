package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// Target names one session, or one event of it when Seq isn't 0.
type Target struct {
	Session int64
	Seq     int64
}

// ParseSession reads the session number that search, read and doctor show.
func ParseSession(s string) (Target, error) {
	n, ok := number(s)
	if !ok {
		return Target{}, fmt.Errorf("session %q: use the number before the colon in a citation, such as 12", s)
	}
	return Target{Session: n}, nil
}

// ParseEvent reads a session:seq citation.
func ParseEvent(s string) (Target, error) {
	a, b, _ := strings.Cut(s, ":")
	sid, ok1 := number(a)
	seq, ok2 := number(b)
	if !ok1 || !ok2 {
		return Target{}, fmt.Errorf("event %q: use a citation, such as 12:5", s)
	}
	return Target{Session: sid, Seq: seq}, nil
}

// number accepts plain positive decimals only, so a typo is never guessed at.
func number(s string) (int64, bool) {
	n, err := strconv.ParseInt(s, 10, 64)
	return n, err == nil && n > 0 && strconv.FormatInt(n, 10) == s
}

func (t Target) String() string {
	if t.Seq == 0 {
		return fmt.Sprintf("session %d", t.Session)
	}
	return fmt.Sprintf("event %d:%d", t.Session, t.Seq)
}

// Flag is the purge flag that removes t.
func (t Target) Flag() string {
	if t.Seq == 0 {
		return fmt.Sprintf("--session %d", t.Session)
	}
	return fmt.Sprintf("--event %d:%d", t.Session, t.Seq)
}

// Removed describes a purged target without any recorded text.
type Removed struct {
	Target
	TS        string // the event's time, or the session's start
	Agent     string
	Source    string
	Project   string
	Kind      string // the event's kind; "" for a session
	Events    int
	Decisions int
}

// lastSessionKey and lastSeqKey hold the highest numbers that purge removed.
// SQLite would hand them out again, and then an old citation would point to
// other content, and repeating a purge could remove it (ADR 23).
const lastSessionKey = "last_purged_session"

func lastSeqKey(sid int64) string { return fmt.Sprintf("last_purged_seq:%d", sid) }

// keepMax never lowers a stored number.
const keepMax = `INSERT INTO meta(key, value) VALUES (?, ?)
	ON CONFLICT(key) DO UPDATE SET value = excluded.value
	WHERE CAST(excluded.value AS INTEGER) > CAST(meta.value AS INTEGER)`

// nextSeq allocates the next event number of session sid.
func nextSeq(ctx context.Context, tx *sql.Tx, sid int64) (seq int64, err error) {
	err = tx.QueryRowContext(ctx, `SELECT 1 + max(
		coalesce((SELECT max(seq) FROM events WHERE session_id = ?1), 0),
		coalesce((SELECT CAST(value AS INTEGER) FROM meta WHERE key = ?2), 0))`, sid, lastSeqKey(sid)).Scan(&seq)
	return seq, err
}

// keepNumbers remembers the highest session in temp.purge_ids, and drops
// what was remembered about the events of sessions that go away.
func keepNumbers(ctx context.Context, tx *sql.Tx) error {
	var last sql.NullInt64
	if err := tx.QueryRowContext(ctx, `SELECT max(id) FROM temp.purge_ids`).Scan(&last); err != nil || !last.Valid {
		return err
	}
	if _, err := tx.ExecContext(ctx, keepMax, lastSessionKey, strconv.FormatInt(last.Int64, 10)); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `DELETE FROM meta WHERE key IN (SELECT 'last_purged_seq:' || id FROM temp.purge_ids)`)
	return err
}

// purgeTargets removes the named events and puts the named sessions in
// temp.purge_ids for Purge to remove. Any missing target is an error, which
// rolls everything back.
func purgeTargets(ctx context.Context, tx *sql.Tx, targets []Target, res *PurgeResult) error {
	// Describe everything first, so a repeated target or an event of a session
	// that also goes away is still found.
	seen := map[Target]bool{}
	whole := map[int64]bool{}
	var todo []Target
	for _, t := range targets {
		if seen[t] {
			continue
		}
		seen[t] = true
		rm, err := describe(ctx, tx, t)
		if err != nil {
			return err
		}
		res.Removed = append(res.Removed, rm)
		todo = append(todo, t)
		if t.Seq == 0 {
			whole[t.Session] = true
			if _, err := tx.ExecContext(ctx, `INSERT INTO temp.purge_ids(id) VALUES (?)`, t.Session); err != nil {
				return err
			}
		}
	}
	changed := map[int64]bool{}
	for _, t := range todo {
		if t.Seq == 0 || whole[t.Session] {
			continue
		}
		for _, q := range []string{
			`DELETE FROM redactions WHERE event_id = (SELECT id FROM events WHERE session_id = ? AND seq = ?)`,
			`DELETE FROM files WHERE event_id = (SELECT id FROM events WHERE session_id = ? AND seq = ?)`,
			`DELETE FROM errors WHERE event_id = (SELECT id FROM events WHERE session_id = ? AND seq = ?)`,
			`DELETE FROM events WHERE session_id = ? AND seq = ?`,
		} {
			if _, err := tx.ExecContext(ctx, q, t.Session, t.Seq); err != nil {
				return err
			}
		}
		if _, err := tx.ExecContext(ctx, keepMax, lastSeqKey(t.Session), strconv.FormatInt(t.Seq, 10)); err != nil {
			return err
		}
		res.Events++
		changed[t.Session] = true
	}
	// The digest quotes the first prompt and the last decision.
	for sid := range changed {
		if err := saveDigest(ctx, tx, sid); err != nil {
			return err
		}
	}
	return nil
}

func describe(ctx context.Context, tx *sql.Tx, t Target) (Removed, error) {
	r := Removed{Target: t}
	var err error
	if t.Seq == 0 {
		err = tx.QueryRowContext(ctx, `SELECT s.started_at, s.agent, s.source, coalesce(s.project_path, ''),
			(SELECT count(*) FROM events WHERE session_id = s.id),
			(SELECT count(*) FROM events WHERE session_id = s.id AND kind = 'decision')
			FROM sessions s WHERE s.id = ?`, t.Session).
			Scan(&r.TS, &r.Agent, &r.Source, &r.Project, &r.Events, &r.Decisions)
	} else {
		r.Events = 1
		err = tx.QueryRowContext(ctx, `SELECT e.ts, s.agent, s.source, coalesce(s.project_path, ''), e.kind, e.kind = 'decision'
			FROM events e JOIN sessions s ON s.id = e.session_id WHERE e.session_id = ? AND e.seq = ?`, t.Session, t.Seq).
			Scan(&r.TS, &r.Agent, &r.Source, &r.Project, &r.Kind, &r.Decisions)
	}
	if errors.Is(err, sql.ErrNoRows) {
		return r, fmt.Errorf("%s doesn't exist; nothing was removed", t)
	}
	return r, err
}

// Clean rebuilds the search index and the database file, and empties the
// write-ahead log, so that purged text isn't left in them. A deleted row
// otherwise stays readable in unused pages and in old index segments. It
// fails with a busy error while another connection is in the way.
func (s *Store) Clean(ctx context.Context) error {
	c, err := s.DB.Conn(ctx)
	if err != nil {
		return err
	}
	defer c.Close()
	// This is a command someone waits for, not a hook: be patient.
	if _, err := c.ExecContext(ctx, `PRAGMA busy_timeout = 5000`); err != nil {
		return err
	}
	defer c.ExecContext(ctx, fmt.Sprintf(`PRAGMA busy_timeout = %d`, BusyTimeoutMS))
	for _, q := range []string{`INSERT INTO events_fts(events_fts) VALUES ('optimize')`, `VACUUM`} {
		if _, err := c.ExecContext(ctx, q); err != nil {
			return err
		}
	}
	// The checkpoint reports "busy" in its row, not as an error.
	for end := time.Now().Add(5 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		var busy, log, done int
		if err := c.QueryRowContext(ctx, `PRAGMA wal_checkpoint(TRUNCATE)`).Scan(&busy, &log, &done); err != nil {
			return err
		}
		if busy == 0 {
			return nil
		}
		if time.Now().After(end) {
			return errors.New("database is locked: another program is reading it")
		}
	}
}
