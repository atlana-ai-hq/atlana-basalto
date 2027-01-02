package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"time"
)

// DefaultRetentionDays is the global retention when meta has none.
const DefaultRetentionDays = 90

// RetentionDays returns the days kept for ns: its override, else the global default.
func (s *Store) RetentionDays(ctx context.Context, ns string) (int, error) {
	var d int
	err := s.DB.QueryRowContext(ctx, `SELECT days FROM retention WHERE namespace = ?`, ns).Scan(&d)
	if err == nil {
		return d, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return 0, err
	}
	return s.globalRetention(ctx)
}

func (s *Store) globalRetention(ctx context.Context) (int, error) {
	var v sql.NullString
	err := s.DB.QueryRowContext(ctx, `SELECT value FROM meta WHERE key = 'retention_days'`).Scan(&v)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return 0, err
	}
	if d, convErr := strconv.Atoi(v.String); v.Valid && convErr == nil && d > 0 {
		return d, nil
	}
	return DefaultRetentionDays, nil
}

// SetRetention sets the days kept for ns, or the global default when ns is "".
func (s *Store) SetRetention(ctx context.Context, ns string, days int) error {
	if days <= 0 {
		return fmt.Errorf("retention days must be > 0, got %d", days)
	}
	if ns == "" {
		_, err := s.DB.ExecContext(ctx, `INSERT INTO meta(key, value) VALUES ('retention_days', ?)
			ON CONFLICT(key) DO UPDATE SET value = excluded.value`, strconv.Itoa(days))
		return err
	}
	_, err := s.DB.ExecContext(ctx, `INSERT INTO retention(namespace, days) VALUES (?, ?)
		ON CONFLICT(namespace) DO UPDATE SET days = excluded.days`, ns, days)
	return err
}

// PurgeOptions selects what Purge removes.
type PurgeOptions struct {
	// Namespace limits the purge to one namespace; "" means every namespace.
	Namespace string
	// All removes every session of Namespace regardless of age (e.g. a removed moon).
	All bool
	// Targets removes exactly these sessions and events, whatever their age.
	// It can't be combined with Namespace or All.
	Targets []Target
	// DryRun reports what would be removed and changes nothing.
	DryRun bool
	// Now is the reference time; zero means time.Now().
	Now time.Time
}

// PurgeResult counts what was removed.
type PurgeResult struct {
	Sessions int
	Events   int
	// Removed describes each target, in the order given.
	Removed []Removed
}

// errDryRun rolls the purge back once it has been counted.
var errDryRun = errors.New("dry run")

// Purge deletes expired sessions and all their child rows (files, errors,
// redactions, digests, events and so FTS rows) in one maintenance transaction.
// A session expires when its last activity is older than its namespace's retention.
func (s *Store) Purge(ctx context.Context, o PurgeOptions) (PurgeResult, error) {
	if o.All && o.Namespace == "" {
		return PurgeResult{}, errors.New("purge --all needs --namespace")
	}
	if len(o.Targets) > 0 && o.Namespace != "" {
		return PurgeResult{}, errors.New("a session or an event can't be combined with a namespace")
	}
	now := o.Now
	if now.IsZero() {
		now = time.Now()
	}
	global, err := s.globalRetention(ctx)
	if err != nil {
		return PurgeResult{}, err
	}
	var res PurgeResult
	err = s.Maintenance(ctx, func(tx *sql.Tx) error {
		// Expired session ids go into a temp table so every child delete uses the same set.
		if _, err := tx.ExecContext(ctx, `CREATE TEMP TABLE IF NOT EXISTS purge_ids (id INTEGER PRIMARY KEY)`); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM temp.purge_ids`); err != nil {
			return err
		}
		if len(o.Targets) > 0 {
			if err := purgeTargets(ctx, tx, o.Targets, &res); err != nil {
				return err
			}
		} else if _, err := tx.ExecContext(ctx, `
			INSERT INTO temp.purge_ids(id)
			SELECT s.id FROM sessions s
			LEFT JOIN retention r ON r.namespace = s.namespace
			WHERE (?1 = '' OR s.namespace = ?1)
			  AND (?2 OR julianday(coalesce(
			        (SELECT max(e.ts) FROM events e WHERE e.session_id = s.id),
			        s.ended_at, s.started_at))
			      < julianday(?3) - coalesce(r.days, ?4))`,
			o.Namespace, o.All, now.UTC().Format(time.RFC3339Nano), global); err != nil {
			return fmt.Errorf("select expired: %w", err)
		}
		if err := keepNumbers(ctx, tx); err != nil {
			return err
		}
		steps := []string{
			`DELETE FROM redactions WHERE event_id IN (SELECT id FROM events WHERE session_id IN (SELECT id FROM temp.purge_ids))`,
			`DELETE FROM files WHERE session_id IN (SELECT id FROM temp.purge_ids)`,
			`DELETE FROM errors WHERE session_id IN (SELECT id FROM temp.purge_ids)`,
			`DELETE FROM session_digests WHERE session_id IN (SELECT id FROM temp.purge_ids)`,
			`DELETE FROM events WHERE session_id IN (SELECT id FROM temp.purge_ids)`,
			`DELETE FROM sessions WHERE id IN (SELECT id FROM temp.purge_ids)`,
		}
		for i, q := range steps {
			r, err := tx.ExecContext(ctx, q)
			if err != nil {
				return err
			}
			n, _ := r.RowsAffected()
			switch i {
			case 4:
				res.Events += int(n)
			case 5:
				res.Sessions = int(n)
			}
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM temp.purge_ids`); err != nil {
			return err
		}
		if o.DryRun {
			return errDryRun
		}
		return nil
	})
	if errors.Is(err, errDryRun) {
		err = nil
	}
	if err != nil {
		return PurgeResult{}, err
	}
	return res, nil
}

// CheckIntegrity looks for FTS rows without an event (and events without
// FTS rows) via the docsize shadow table, and for child rows whose event or
// session is gone. It only reads, so it works on a read-only connection.
func (s *Store) CheckIntegrity(ctx context.Context) error {
	var fts int
	if err := s.DB.QueryRowContext(ctx, `SELECT
		(SELECT count(*) FROM events_fts_docsize WHERE id NOT IN (SELECT id FROM events)) +
		(SELECT count(*) FROM events WHERE id NOT IN (SELECT id FROM events_fts_docsize))`).Scan(&fts); err != nil {
		return err
	}
	if fts > 0 {
		return fmt.Errorf("%d events/FTS rows out of sync", fts)
	}
	var n int
	err := s.DB.QueryRowContext(ctx, `SELECT
		(SELECT count(*) FROM files WHERE event_id NOT IN (SELECT id FROM events)) +
		(SELECT count(*) FROM errors WHERE event_id NOT IN (SELECT id FROM events)) +
		(SELECT count(*) FROM redactions WHERE event_id NOT IN (SELECT id FROM events)) +
		(SELECT count(*) FROM session_digests WHERE session_id NOT IN (SELECT id FROM sessions)) +
		(SELECT count(*) FROM events WHERE session_id NOT IN (SELECT id FROM sessions))`).Scan(&n)
	if err != nil {
		return err
	}
	if n > 0 {
		return fmt.Errorf("%d orphan rows", n)
	}
	return nil
}
