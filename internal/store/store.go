// Package store owns Basalto's SQLite database: opening, migrations,
// the append-only events log and maintenance transactions.
package store

import (
	"context"
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	_ "modernc.org/sqlite"
)

//go:embed migrations/*.sql
var migrationFS embed.FS

// BusyTimeoutMS keeps hooks fast: a locked DB fails quickly and the recorder spools.
const BusyTimeoutMS = 50

// ErrImmutable is returned when an UPDATE/DELETE on events is attempted outside maintenance.
var ErrImmutable = errors.New("events are immutable")

// Store is an open Basalto database.
type Store struct{ DB *sql.DB }

// Open creates the parent dir (0700) and DB file (0600) if needed, enables
// WAL, busy_timeout and foreign keys, and runs pending migrations.
// Transactions begin IMMEDIATE so writers serialize at BEGIN.
func Open(ctx context.Context, path string) (*Store, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, fmt.Errorf("create db dir: %w", err)
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, fmt.Errorf("create db file: %w", err)
	}
	f.Close()
	dsn := fmt.Sprintf("file:%s?_pragma=journal_mode(WAL)&_pragma=busy_timeout(%d)&_pragma=foreign_keys(1)&_txlock=immediate",
		path, BusyTimeoutMS)
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	s := &Store{DB: db}
	if err := s.Migrate(ctx); err != nil {
		db.Close()
		return nil, err
	}
	if _, err := s.RebuildDigests(ctx); err != nil {
		db.Close()
		return nil, fmt.Errorf("rebuild digests: %w", err)
	}
	return s, nil
}

// Close closes the database.
func (s *Store) Close() error { return s.DB.Close() }

// SchemaVersion returns meta.schema_version (0 if unset).
func (s *Store) SchemaVersion(ctx context.Context) (int, error) {
	var v string
	err := s.DB.QueryRowContext(ctx, `SELECT value FROM meta WHERE key = 'schema_version'`).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	return strconv.Atoi(v)
}

type migration struct {
	version int
	sql     string
}

func migrations() ([]migration, error) {
	names, err := fs.Glob(migrationFS, "migrations/*.sql")
	if err != nil {
		return nil, err
	}
	sort.Strings(names)
	out := make([]migration, 0, len(names))
	for _, n := range names {
		base := filepath.Base(n)
		v, err := strconv.Atoi(strings.SplitN(base, "_", 2)[0])
		if err != nil {
			return nil, fmt.Errorf("bad migration name %s", base)
		}
		b, err := migrationFS.ReadFile(n)
		if err != nil {
			return nil, err
		}
		out = append(out, migration{v, string(b)})
	}
	return out, nil
}

// Migrate applies numbered migrations above meta.schema_version, each in its own transaction.
// When the schema is current it only reads, so opening never takes the
// write lock on the hot path.
func (s *Store) Migrate(ctx context.Context) error {
	ms, err := migrations()
	if err != nil {
		return err
	}
	var hasMeta int
	if err := s.DB.QueryRowContext(ctx, `SELECT count(*) FROM sqlite_master WHERE type = 'table' AND name = 'meta'`).Scan(&hasMeta); err != nil {
		return err
	}
	if hasMeta == 1 {
		cur, err := s.SchemaVersion(ctx)
		if err != nil {
			return err
		}
		if len(ms) == 0 || ms[len(ms)-1].version <= cur {
			return nil
		}
	} else if _, err := s.DB.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS meta (key TEXT PRIMARY KEY, value TEXT)`); err != nil {
		return err
	}
	for _, m := range ms {
		tx, err := s.DB.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		var cur int
		var v sql.NullString
		if err := tx.QueryRowContext(ctx, `SELECT value FROM meta WHERE key = 'schema_version'`).Scan(&v); err != nil && !errors.Is(err, sql.ErrNoRows) {
			tx.Rollback()
			return err
		}
		if v.Valid {
			cur, _ = strconv.Atoi(v.String)
		}
		if m.version <= cur {
			tx.Rollback()
			continue
		}
		if _, err := tx.ExecContext(ctx, m.sql); err != nil {
			tx.Rollback()
			return fmt.Errorf("migration %d: %w", m.version, err)
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO meta(key, value) VALUES ('schema_version', ?)
			ON CONFLICT(key) DO UPDATE SET value = excluded.value`, strconv.Itoa(m.version)); err != nil {
			tx.Rollback()
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
	}
	return nil
}

// Event is one row of the append-only log. Seq is allocated by AppendEvent.
type Event struct {
	SessionID int64
	TS        string
	Kind      string
	ToolName  string
	Text      string
	Payload   string
	Truncated bool
	DedupeKey string
}

// AppendEvent inserts e with the next per-session seq, allocated inside an
// IMMEDIATE transaction so concurrent writers never collide.
func (s *Store) AppendEvent(ctx context.Context, e Event) (id, seq int64, err error) {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return 0, 0, err
	}
	defer tx.Rollback()
	if err := tx.QueryRowContext(ctx, `SELECT coalesce(max(seq), 0) + 1 FROM events WHERE session_id = ?`, e.SessionID).Scan(&seq); err != nil {
		return 0, 0, err
	}
	res, err := tx.ExecContext(ctx, `INSERT INTO events(session_id, seq, ts, kind, tool_name, text, payload, truncated, dedupe_key)
		VALUES (?, ?, ?, ?, nullif(?, ''), ?, nullif(?, ''), ?, ?)`,
		e.SessionID, seq, e.TS, e.Kind, e.ToolName, e.Text, e.Payload, e.Truncated, e.DedupeKey)
	if err != nil {
		return 0, 0, err
	}
	if id, err = res.LastInsertId(); err != nil {
		return 0, 0, err
	}
	return id, seq, tx.Commit()
}

// Maintenance runs fn in a transaction with the immutability lock lifted.
// The flag lives in meta and is cleared before commit, so no other
// connection ever observes it.
func (s *Store) Maintenance(ctx context.Context, fn func(*sql.Tx) error) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `INSERT INTO meta(key, value) VALUES ('maintenance', '1')
		ON CONFLICT(key) DO UPDATE SET value = '1'`); err != nil {
		return err
	}
	if err := fn(tx); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM meta WHERE key = 'maintenance'`); err != nil {
		return err
	}
	return tx.Commit()
}

// IsImmutable reports whether err came from the events immutability trigger.
func IsImmutable(err error) bool {
	return err != nil && strings.Contains(err.Error(), ErrImmutable.Error())
}

// OpenReadOnly opens an existing database read-only (mode=ro plus
// query_only), for the MCP server. It never creates or migrates.
func OpenReadOnly(ctx context.Context, path string) (*Store, error) {
	if _, err := os.Stat(path); err != nil {
		return nil, err
	}
	dsn := fmt.Sprintf("file:%s?mode=ro&_pragma=query_only(1)&_pragma=busy_timeout(%d)", path, 1000)
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	if err := db.PingContext(ctx); err != nil {
		db.Close()
		return nil, err
	}
	return &Store{DB: db}, nil
}

// LatestSchemaVersion is the highest embedded migration number.
func LatestSchemaVersion() int {
	ms, err := migrations()
	if err != nil || len(ms) == 0 {
		return 0
	}
	return ms[len(ms)-1].version
}
