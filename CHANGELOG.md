# Changelog

What changed in each Basalto release. The release workflow publishes the section of a version as its GitHub release notes, so add the next version's section before you push its tag.

## [Unreleased]

### Changed

- `search` shows the current decisions about your words first, above the events it finds. Before, a command output or a pasted text that repeated your words could hide the decision itself ([ADR 21](https://github.com/atlana-ai-hq/atlana-basalto/blob/main/docs/adr/0021-search-shows-current-decisions.md)). It covers decisions recorded with `--key`.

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
