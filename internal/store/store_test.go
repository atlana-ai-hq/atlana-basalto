package store

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"
)

var ctx = context.Background()

func open(t *testing.T, path string) *Store {
	t.Helper()
	s, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func newStore(t *testing.T) *Store {
	return open(t, filepath.Join(t.TempDir(), "basalto", "basalto.db"))
}

func addSession(t *testing.T, s *Store, ext string) int64 {
	t.Helper()
	res, err := s.DB.Exec(`INSERT INTO sessions(namespace, agent, source, external_id, started_at)
		VALUES ('shared', 'claude', 'hook', ?, '2026-12-07T00:00:00Z')`, ext)
	if err != nil {
		t.Fatal(err)
	}
	id, _ := res.LastInsertId()
	return id
}

func appendText(t *testing.T, s *Store, sid int64, text string) int64 {
	t.Helper()
	id, _, err := s.AppendEvent(ctx, Event{SessionID: sid, TS: "2026-12-07T00:00:00Z", Kind: "prompt", Text: text, DedupeKey: text})
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func ftsHits(t *testing.T, s *Store, q string) int {
	t.Helper()
	var n int
	if err := s.DB.QueryRow(`SELECT count(*) FROM events_fts WHERE events_fts MATCH ?`, q).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestFreshDBReachesLatestSchemaAndRerunIsNoop(t *testing.T) {
	path := filepath.Join(t.TempDir(), "b.db")
	s := open(t, path)
	if v, _ := s.SchemaVersion(ctx); v != LatestSchemaVersion() || v < 2 {
		t.Fatalf("schema_version = %d, want %d", v, LatestSchemaVersion())
	}
	appendText(t, s, addSession(t, s, "a"), "keep me")
	if err := s.Migrate(ctx); err != nil {
		t.Fatalf("re-run: %v", err)
	}
	s.Close()
	s2 := open(t, path) // reopen also migrates
	if v, _ := s2.SchemaVersion(ctx); v != LatestSchemaVersion() {
		t.Fatalf("after rerun schema_version = %d", v)
	}
	var n int
	s2.DB.QueryRow(`SELECT count(*) FROM events`).Scan(&n)
	if n != 1 {
		t.Fatalf("rerun changed data: %d events", n)
	}
}

// Opening a migrated DB must not need the write lock: a hook that opens
// while another process writes would otherwise fail.
func TestOpenDoesNotNeedWriteLock(t *testing.T) {
	path := filepath.Join(t.TempDir(), "b.db")
	open(t, path)
	holder := open(t, path)
	tx, err := holder.DB.BeginTx(ctx, nil) // IMMEDIATE: holds the write lock
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	s, err := Open(ctx, path)
	if err != nil {
		t.Fatalf("open while locked: %v", err)
	}
	s.Close()
}

func TestPermissionsAndWAL(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "basalto")
	path := filepath.Join(dir, "basalto.db")
	s := open(t, path)
	for p, want := range map[string]os.FileMode{dir: 0o700, path: 0o600} {
		fi, err := os.Stat(p)
		if err != nil {
			t.Fatal(err)
		}
		if got := fi.Mode().Perm(); got != want {
			t.Errorf("%s: mode %o, want %o", p, got, want)
		}
	}
	var mode string
	s.DB.QueryRow(`PRAGMA journal_mode`).Scan(&mode)
	if mode != "wal" {
		t.Errorf("journal_mode = %q", mode)
	}
	var busy int
	s.DB.QueryRow(`PRAGMA busy_timeout`).Scan(&busy)
	if busy != BusyTimeoutMS {
		t.Errorf("busy_timeout = %d", busy)
	}
}

func TestInsertAppearsInFTS(t *testing.T) {
	s := newStore(t)
	appendText(t, s, addSession(t, s, "a"), "Tomamos a decisão de usar SQLite")
	if n := ftsHits(t, s, "decisao"); n != 1 {
		t.Fatalf("fts hits = %d", n)
	}
}

func TestEventsAreImmutable(t *testing.T) {
	s := newStore(t)
	id := appendText(t, s, addSession(t, s, "a"), "original")
	if _, err := s.DB.Exec(`UPDATE events SET text = 'changed' WHERE id = ?`, id); !IsImmutable(err) {
		t.Errorf("update: err = %v", err)
	}
	if _, err := s.DB.Exec(`DELETE FROM events WHERE id = ?`, id); !IsImmutable(err) {
		t.Errorf("delete: err = %v", err)
	}
	var text string
	s.DB.QueryRow(`SELECT text FROM events WHERE id = ?`, id).Scan(&text)
	if text != "original" {
		t.Errorf("text = %q", text)
	}
}

func TestMaintenanceFlagNeverLeaks(t *testing.T) {
	s := newStore(t)
	id := appendText(t, s, addSession(t, s, "a"), "x")
	s.Maintenance(ctx, func(*sql.Tx) error { return fmt.Errorf("boom") })
	if _, err := s.DB.Exec(`DELETE FROM events WHERE id = ?`, id); !IsImmutable(err) {
		t.Errorf("lock lifted after failed maintenance: %v", err)
	}
}

func TestDeleteUnderMaintenanceLeavesNoOrphanFTS(t *testing.T) {
	s := newStore(t)
	sid := addSession(t, s, "a")
	gone := appendText(t, s, sid, "segredo antigo removido")
	appendText(t, s, sid, "evento que fica")
	s.DB.Exec(`INSERT INTO files(event_id, session_id, path, op) VALUES (?, ?, 'a.go', 'edit')`, gone, sid)
	s.DB.Exec(`INSERT INTO redactions(event_id, field, rule, count) VALUES (?, 'text', 'github_token', 1)`, gone)

	err := s.Maintenance(ctx, func(tx *sql.Tx) error {
		for _, q := range []string{
			`DELETE FROM files WHERE event_id = ?`, `DELETE FROM errors WHERE event_id = ?`,
			`DELETE FROM redactions WHERE event_id = ?`, `DELETE FROM events WHERE id = ?`,
		} {
			if _, err := tx.Exec(q, gone); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if n := ftsHits(t, s, "segredo"); n != 0 {
		t.Errorf("orphan FTS rows: %d", n)
	}
	if n := ftsHits(t, s, "fica"); n != 1 {
		t.Errorf("kept event missing from FTS: %d", n)
	}
	if _, err := s.DB.Exec(`INSERT INTO events_fts(events_fts) VALUES ('integrity-check')`); err != nil {
		t.Errorf("fts integrity: %v", err)
	}
}

// Writers on separate connections (as separate hook processes would be)
// must get distinct, gap-free seqs. With a 50 ms busy_timeout a writer may
// see SQLITE_BUSY; the recorder spools in that case, here we just retry.
func TestSeqAllocationWithConcurrentWriters(t *testing.T) {
	path := filepath.Join(t.TempDir(), "b.db")
	sid := addSession(t, open(t, path), "a")
	const writers, each = 8, 10
	var mu sync.Mutex
	var seqs []int64
	var wg sync.WaitGroup
	stores := make([]*Store, writers)
	for w := range stores {
		stores[w] = open(t, path)
	}
	for w := 0; w < writers; w++ {
		s := stores[w]
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			for i := 0; i < each; i++ {
				e := Event{SessionID: sid, TS: "t", Kind: "prompt", Text: "x", DedupeKey: fmt.Sprintf("%d-%d", w, i)}
				for {
					_, seq, err := s.AppendEvent(ctx, e)
					if err == nil {
						mu.Lock()
						seqs = append(seqs, seq)
						mu.Unlock()
						break
					}
					if !strings.Contains(err.Error(), "SQLITE_BUSY") && !strings.Contains(err.Error(), "locked") {
						t.Error(err)
						return
					}
					time.Sleep(time.Millisecond)
				}
			}
		}(w)
	}
	wg.Wait()
	sort.Slice(seqs, func(i, j int) bool { return seqs[i] < seqs[j] })
	if len(seqs) != writers*each {
		t.Fatalf("got %d seqs", len(seqs))
	}
	for i, v := range seqs {
		if v != int64(i+1) {
			t.Fatalf("seqs not 1..N: position %d has %d", i, v)
		}
	}
}
