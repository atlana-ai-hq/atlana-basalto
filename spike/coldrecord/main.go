// Command coldrecord is a spike: the minimum work `basalto record` will do
// (read stdin, open SQLite in WAL, insert one row into a FTS5 table, exit).
// It is timed by scripts/bench-record.sh to decide go/no-go against 50 ms.
package main

import (
	"database/sql"
	"io"
	"os"

	_ "modernc.org/sqlite"
)

func main() {
	payload, _ := io.ReadAll(os.Stdin)
	db, err := sql.Open("sqlite", os.Args[1]+"?_pragma=journal_mode(WAL)&_pragma=busy_timeout(50)")
	if err != nil {
		os.Exit(1)
	}
	defer db.Close()
	if _, err := db.Exec(`CREATE VIRTUAL TABLE IF NOT EXISTS ev USING fts5(body, tokenize = 'unicode61 remove_diacritics 2')`); err != nil {
		os.Exit(1)
	}
	if _, err := db.Exec(`INSERT INTO ev(body) VALUES (?)`, string(payload)); err != nil {
		os.Exit(1)
	}
}
