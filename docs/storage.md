# Storage: files, retention, deletion, backups and recovery

Everything Basalto records is in `~/.basalto`, or in the folder of `$BASALTO_DB`.

| File | What it holds |
| --- | --- |
| `basalto.db` | The log: redacted events, sessions, file paths, errors and the search index |
| `basalto.db-wal`, `basalto.db-shm` | SQLite's recent writes and their index. They hold recorded text too. |
| `spool/` | Redacted events that wait because the database was locked, in JSON |

If `basalto.db` is a link, SQLite keeps `-wal` and `-shm` next to the real file. The spool stays next to the link.

## Permissions

Basalto creates folders with mode 0700 and files with 0600. It doesn't change files or folders that already exist, such as a restored copy. `basalto doctor` reports any that other users could open, following links to the real file. To fix them:

```sh
chmod 700 ~/.basalto ~/.basalto/spool
chmod 600 ~/.basalto/basalto.db*
```

The files aren't encrypted. Programs running as your user, and administrators, can read them.

## Retention

- Sessions are kept for 90 days after their last event. `basalto purge --set-retention <days>` changes that, and `--namespace <ns>` limits the change to one namespace.
- **Nothing is deleted on its own.** Sessions past retention stay until you run `basalto purge`.
- `basalto purge --namespace <ns> --all` removes every session of a namespace, whatever its age.

`purge` first moves the spool into the log, so events waiting there follow the same rules. It tells you when it had to leave something:

- **Batches in use:** another process holds them, or held them when it died. Run `purge` again in a minute.
- **Unreadable files (`*.bad`):** Basalto can't tell which namespace they belong to. They may hold recorded text, so delete them yourself.

## Deleting

`purge` is a logical delete: Basalto no longer finds or returns the events. **It is not a secure erase.** Old text can remain in:

- unused pages of `basalto.db` and its search index, until SQLite reuses them
- `basalto.db-wal`, until SQLite overwrites or removes it
- backups, file system snapshots and the disk's own spare blocks

If a secret was recorded, rotate it. Purging doesn't make it safe again.

To remove everything, close the agents that use Basalto and delete the folder. That doesn't erase backups, snapshots or disk blocks either.

## Backups

Basalto makes no backups. Tools that copy your home folder, such as Time Machine, copy the log too, and `purge` doesn't reach those copies. Exclude `~/.basalto` if you don't want that.

Copying only `basalto.db` while an agent is running can miss recent events that are still in `-wal`. Use SQLite's own backup, and keep the copy private:

```sh
(umask 077 && sqlite3 ~/.basalto/basalto.db ".backup '$HOME/basalto-backup.db'")
```

To restore, close the agents, move the old `basalto.db`, `-wal` and `-shm` away, put the copy in place with mode 0600 and run `basalto doctor`.

## Recovery after a crash

- **An interrupted batch** is recovered by the next `record` or `purge` once it is a minute old. Events already in the log aren't repeated ([ADR 18](adr/0018-spool-claims-expire.md)).
- **A batch cut short while being written** becomes a `.bad` file, which `doctor` reports.
- **A power loss** can lose the latest events: spool files aren't forced to disk.
