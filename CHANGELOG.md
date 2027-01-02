# Changelog

What changed in each Basalto release. The release workflow publishes the section of a version as its GitHub release notes, so add the next version's section before you push its tag.

## [Unreleased]

## [0.7.0] - 2027-01-02

You can remove one session or one event, for example when a password was recorded, and keep the rest of your history.

### Added

- `basalto purge --session 12` and `basalto purge --event 12:5` remove what you name, by the numbers in a citation ([ADR 23](https://github.com/atlana-ai-hq/atlana-basalto/blob/main/docs/adr/0023-purge-one-session-or-event.md)). Both can be repeated. If one doesn't exist, nothing is removed.
- `basalto purge --dry-run` shows what any purge would remove.

### Changed

- `basalto doctor` names a secret by its citation, and gives the command that removes it. Before, it showed a row number that no command took.
- `purge` leaves no removed text in Basalto's own files. Before, it could still be read in unused parts of `basalto.db`. Run `basalto purge` once to clean up after earlier purges; it also removes sessions past retention, as always.
- The numbers of removed sessions and events aren't used again, so an old citation never points to something else.

### What to do

- Update the program and restart open agents. The pack (0.6.0) and your history don't change.

### Limits

- There is no undo, and it isn't a secure erase: backups, snapshots, your agent's own transcripts and Moons' logs can still have the text. Rotate a secret first.

## [0.6.0] - 2027-01-01

`search` finds what was recorded in other words. Before, it only found records that share a word with your search, so "terrain heights" didn't find "Elevation comes from Copernicus".

### Changed

- `search` takes `related`, a list of other words the history may use, and asks agents to send it ([ADR 22](https://github.com/atlana-ai-hq/atlana-basalto/blob/main/docs/adr/0022-search-takes-related-words.md)). Searches without it still work.
- Any of the words can match, and English and Portuguese word endings are ignored: "reminder" finds "reminders".
- Decisions without a key are listed first too, marked "no key", newest first. Basalto can't tell whether a later one replaced them.
- A replaced decision that shows up among the events says which one replaced it.
- The decisions count toward `limit`, and aren't repeated as events.

### Measured

- On [48 new questions](https://github.com/atlana-ai-hq/atlana-basalto/blob/main/eval/README.md#us-15-related-words-in-search) that nobody had seen, right answers with memory went from 41 to 47 with GPT-6-Luna, and from 45 to 47 with Claude Haiku 5.5, which is no clear difference. Pasting the whole history got 48 and 47. The histories are invented and tidy, so expect less on your own.
- Version 0.5.0 on [48 questions nobody had seen](https://github.com/atlana-ai-hq/atlana-basalto/blob/main/eval/README.md#us-14-questions-nobody-has-seen): Claude Haiku 5.5 got 45 right with memory and 44 with the whole history pasted. GPT-6-Luna got 41 with memory and 48 pasted, so the 23 of 24 reported for 0.5.0 was too good for it. Search matches words, not meanings, which likely explains most of what it missed.

### What to do

- Update the program and restart open agents. The pack (0.6.0) and your history don't change.

### Limits

- Search still matches words. It finds other words only when the agent sends them; in the test, both agents always did.
- A search takes longer on a very large history: about 130 ms with 84,000 events, where 0.5.0 took 41 ms.
- Asked for one project, `search` doesn't list older decisions without a key that have no project.

## [0.5.0] - 2026-12-31

`search` shows what was decided first. Before, a command's output or a pasted text that repeated your words could hide the decision itself.

### Changed

- `search` lists up to three current decisions about your words above the events it finds ([ADR 21](https://github.com/atlana-ai-hq/atlana-basalto/blob/main/docs/adr/0021-search-shows-current-decisions.md)). With the `agent` or `since` filter, or a `kind` other than `decision`, it works as before.

### Measured

- On a [public set of 24 questions](https://github.com/atlana-ai-hq/atlana-basalto/blob/main/eval/README.md), right answers with memory went from 22 to 23 with Claude Haiku 5.5, and from 20 to 23 with GPT-6-Luna. Pasting the whole history got 24 with both, and used many more fresh tokens. The questions were known when this was written, so expect less on your own history.

### What to do

- Update the program and restart open agents. The pack (0.6.0) and your history don't change.

### Limits

- Only decisions recorded with `--key` are listed: without one, nothing says which is current.
- Text that contradicts a decision still appears below it, and a model can still believe it.

## [0.4.0] - 2026-12-31

A decision now belongs to the project where you record it. Before, a rule for one project reached all of them, and two projects that used the same key replaced each other's value.

### Changed

- `basalto record decision` records for the current folder's project: its main Git repository, so worktrees count as the same project. `--global` makes a decision apply to every project, and `--project <folder>` records it for another one.
- `basalto brief` and the `facts` tool show this project's decisions and the global ones. For the same key, the project's value wins. To see others, `facts` takes `project` or `all_projects`.
- **Decisions you already have still apply to every project.** Older versions didn't store a reliable project. To keep one to its project, record it again there with the same key: the new value wins in that project, but the old one still shows in the others.

### What to do

- Update the program first, then the pack (0.6.0): its rule tells agents about `--global`, which older versions don't have.
- From now on, use `--global` for a rule that applies everywhere, or that several related repositories share.

### Limits

- This isn't a privacy barrier: `search`, and the errors and sessions in the brief, still cover every project. See [what is recorded and sent](https://github.com/atlana-ai-hq/atlana-basalto/blob/main/docs/privacy.md).
- An app that starts Basalto in your home folder or in `/` can't tell which project you are in, so `facts` shows every project's decisions and names each one.

## [0.3.1] - 2026-12-31

The first release with programs to download. The program itself is the same as v0.3.0.

### New

- Releases have programs to download for macOS and Linux (Intel and ARM), so Basalto no longer needs Go on Linux. `checksums.txt` lists their checksums, and GitHub records where they were built: `gh attestation verify <file> --repo atlana-ai-hq/atlana-basalto`.

## [0.3.0] - 2026-12-31

`basalto version`. See the [release page](https://github.com/atlana-ai-hq/atlana-basalto/releases/tag/v0.3.0).

## [0.2.0] - 2026-12-31

Privacy and storage recovery, with v0.1.1. See the [release page](https://github.com/atlana-ai-hq/atlana-basalto/releases/tag/v0.2.0).
