package store

import (
	"database/sql"
	"path/filepath"
	"testing"

	_ "modernc.org/sqlite"
)

func openFTS(t *testing.T) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "fts.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := db.Exec(`CREATE VIRTUAL TABLE ev USING fts5(body, tokenize = 'unicode61 remove_diacritics 2')`); err != nil {
		t.Fatalf("fts5 unavailable: %v", err)
	}
	for _, s := range []string{
		"Tomamos a decisão de usar SQLite",
		"configuração do hook",
		"unrelated text",
	} {
		if _, err := db.Exec(`INSERT INTO ev(body) VALUES (?)`, s); err != nil {
			t.Fatal(err)
		}
	}
	return db
}

func match(t *testing.T, db *sql.DB, q string) []string {
	t.Helper()
	rows, err := db.Query(`SELECT body FROM ev WHERE ev MATCH ? ORDER BY rowid`, q)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var s string
		rows.Scan(&s)
		out = append(out, s)
	}
	return out
}

func TestFTSAccentFolding(t *testing.T) {
	db := openFTS(t)
	for _, q := range []string{"decisao", "decisão", "DECISAO"} {
		got := match(t, db, q)
		if len(got) != 1 || got[0] != "Tomamos a decisão de usar SQLite" {
			t.Errorf("%q: got %v", q, got)
		}
	}
}

func TestFTSPrefixQuery(t *testing.T) {
	db := openFTS(t)
	got := match(t, db, "configura*")
	if len(got) != 1 || got[0] != "configuração do hook" {
		t.Errorf("prefix: got %v", got)
	}
	if got := match(t, db, "deci*"); len(got) != 1 {
		t.Errorf("accented prefix: got %v", got)
	}
}
