# ADR 23: Purge removes one session or one event, and cleans the file

- Status: accepted
- Date: 2027-01-02
- Extends: ADR 2 (only `purge` lifts the lock on the log)

## Context

`doctor` finds secrets that were recorded, but `purge` could only remove old sessions or a whole namespace. Removing one password meant losing everything else.

Two things were also wrong with every purge. The removed text stayed readable in unused pages of `basalto.db` and in old parts of the search index. And SQLite gives the number of the last row out again: after the newest session was removed, the next one got its number, so an old citation pointed to other content, and repeating a purge could remove it.

## Decision

- **Name what to remove by its citation.** `--session 12` and `--event 12:5` take the numbers that `search`, `read` and `doctor` show. One missing number stops the whole command.
- **Delete the rows,** in the same maintenance transaction as other purges (ADR 2). The session's summary is built again from what is left.
- **Keep the highest removed numbers in `meta`,** and continue above them. Nothing else about the removed rows is kept: a hash of a short secret could be guessed.
- **Clean after every purge:** merge the search index, `VACUUM`, and empty the write-ahead log.
- **No MCP tool removes anything.** Agents read; people purge.
- **`--dry-run` runs the same transaction and rolls it back,** so it can't disagree with the real one.

Rejected: keeping the row with its text blanked. Numbers would stay by themselves, but every reader, and every older version, would have to skip blank events.

## Consequences

- Cleaning rewrites the file: about 0.2 seconds with 84,000 events, and it needs room for a second copy. Hooks that fire meanwhile use the spool, as with any busy database.
- A reader in the middle of a query can stop the cleaning. `purge` then fails and says so; the events are already gone, and running it again finishes the job.
- There is no schema change. Versions before this one open the same database, but they ignore the stored numbers and can reuse them.
- Nothing stops a source from being read again: a rewritten Moons log can bring a purged event back.
