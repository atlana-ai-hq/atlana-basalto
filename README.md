<p align="center"><img src="docs/assets/readme-logo.png" alt="Basalto" width="96" height="96"></p>

# atlana-basalto

Basalto is local session memory for AI agents. It records what matters from your coding sessions (prompts, decisions, files touched and errors) into an immutable, redacted SQLite log with full-text search. Agents read it back through a scoped, read-only MCP server with a token budget, so they recall the exact snippet instead of re-reading pasted context.

- **Claude Code:** recorded live through hooks, installed by the `basalto-memory` Atlana pack.
- **Moons:** logs imported incrementally; each moon chooses `shared`, `isolated` or `off` memory in `moon.yaml`.
- **Local only:** one SQLite file in `~/.basalto` (folder 0700, file 0600). Basalto sends nothing over the network, but what an agent reads from it reaches [that agent's AI provider](docs/privacy.md#what-reaches-your-ai-provider).

## Install

```sh
go install github.com/atlana-ai-hq/atlana-basalto/cmd/basalto@latest
basalto version
```

Go 1.21 or later works: it downloads the Go version Basalto needs. Basalto runs on macOS and Linux; it isn't tested on Windows.

| Command | What it does |
| --- | --- |
| `basalto record [--input atlana]` | Hook entry point. It reads Atlana's normalized event (any agent) with `--input atlana`, or Claude Code's raw payload without it. Always exits 0. |
| `basalto record decision [--key k] [--global] <text>` | Stores an explicit decision. `--key` names what it sets (`brand.color`); a newer decision with the same key replaces the older one in facts (ADR 16). It belongs to the project of the current folder (its main Git repository), or to `--project <folder>`; `--global` makes it apply to every project (ADR 20). Without `--session` it joins the session with the latest event, since only Claude Code gives hooks a session id. The pack installs a rule telling agents when to call it. |
| `basalto import moons [--root .moons]` | Imports Moons logs incrementally |
| `basalto mcp --write <ns> --read <ns,...>` | The read-only MCP server on stdio, with a fixed scope |
| `basalto recall --write <ns> --read <ns,...> [message]` | Prints snippets related to a whole message (any of its words), labeled untrusted, or nothing. For clients without MCP tools: Moons adds it to a chat-only model's system prompt. Same scope rules as `mcp`; always exits 0. |
| `basalto brief [--write ns] [--read ns,...] [--project dir]` | Prints a brief of recent work for the start of a session: the decisions of `--project` (default: the current folder's) and those for every project, then the latest distinct errors and recent sessions in scope, with the folder's first. Deterministic, cited, labeled untrusted, within 600 tokens by default. Always exits 0. |
| `basalto mcp … --brief` | Also puts the brief into the MCP server's `instructions`, which clients that read them add at session start. Off by default. |
| `basalto suggest [--min-sessions 2] [--min-shared 1] [--draft N --out dir]` | Lists repeated error→fix patterns: an error (agent guardrails and plain command output left out) fixed in several sessions by edits to the same files, each cited. `--draft` writes a `SKILL.md` proposal for Station; it never installs anything (ADR 16). No model. |
| `basalto doctor` | Rescans for secrets and checks permissions (of the real files, if any are links), schema, integrity and the spool, including batches a crash left behind |
| `basalto purge [--namespace ns] [--all] [--dry-run]` | Removes sessions past retention (90 days by default; `--set-retention` changes it), and applies the same rules to events waiting in the spool. `--session 12` and `--event 12:5` remove only what you name, and `--dry-run` shows it first. It isn't a secure erase: see [Storage](docs/storage.md). |

`BASALTO_DB` overrides the database path, and `BASALTO_NAMESPACE` sets the namespace `record` writes to (default `shared`).

## MCP tools

Every response is labeled as recorded, untrusted history, not instructions, and stays within `max_tokens` (default 1500, cap 4000; the label and closing hints always stay, about 150 tokens).

| Tool | What it returns |
| --- | --- |
| `search` | Up to 3 decisions about the same words, newest first (ADR 21), then snippets ranked by bm25 and recency: 8 results in all (max 20), each cited `session:seq`. Any of the words can match, and word endings are ignored. `related` takes other words the history may use, such as "elevation" for "terrain" (ADR 22). A decision that was replaced says by which one. Filters: `kind`, `project`, `agent`, `since`. |
| `read` | A window of a session, as recorded (`from_seq`..`to_seq`), with a hint when there is more |
| `recent_sessions` | Recent sessions in scope, with their deterministic summaries |
| `session_summary` | One session's summary: title, first prompt, counts, last decision |
| `facts` | Current value of each keyed decision (`basalto record decision --key`), newest wins, with the values it replaced and their citations. It shows this project's decisions and those for every project; `project` or `all_projects` asks for others (ADR 20). Derived at read time, never stored (ADR 16). |

## Install with Atlana (Claude Code, Cursor, Antigravity, Codex)

The `basalto-memory` pack in [`pack/basalto-memory`](pack/basalto-memory) wires Basalto into every agent Atlana has hooks for (Claude Code, Cursor, Antigravity and Codex). Six hooks (`session_start`, `prompt_submit`, `post_tool`, `post_tool_failure`, `stop`, `session_end`) hand Atlana's normalized event (Station ADR 0022) to `basalto record --input atlana`, and the pack registers the MCP server `basalto mcp --write shared --read shared`. An agent that lacks one of these events skips that hook, and the install plan says so. The pack needs `basalto` on your `PATH`, and it writes no Cursor `hooks.json` — Station's Cursor adapter does (ADR 13 / Station ADR 0023).

`basalto record` with no flag still reads Claude Code's raw payload, for older installs.

**Versions.** It needs Station v0.1.21 or later, and is tested with that one and v0.1.29. [Compatibility](https://github.com/atlana-ai-hq/atlana-station/blob/develop/docs/compatibility.md) lists which Station, Moons and Basalto work together. `basalto version` prints yours.

**Install.** Hooks run commands on your machine, so station installs them only with `--only hooks`; read the plan first.

```sh
go install github.com/atlana-ai-hq/atlana-basalto/cmd/basalto@latest
station validate pack/basalto-memory
station install pack/basalto-memory --agent claude --scope user --only hooks,mcp --dry-run   # the plan
station install pack/basalto-memory --agent claude --scope user --only hooks,mcp --yes
station install pack/basalto-memory --agent cursor --scope user --only hooks,mcp --yes        # optional
station install pack/basalto-memory --agent antigravity --scope user --only hooks,mcp --yes   # optional
station install pack/basalto-memory --agent codex --scope user --only hooks,mcp --yes         # optional; then trust the hooks once in Codex
```

**Verify.**

```sh
station status                 # basalto-memory: hooks and mcp ok
# use Claude Code for a prompt or two, then:
basalto doctor                 # ok: ~/.basalto/basalto.db
claude mcp list                # basalto … connected
```

**Uninstall.** Station removes exactly what its lock recorded: the six hook entries, the scripts it copied and the MCP registration. Your other hooks and servers stay. The log stays too: delete `~/.basalto` yourself if you want it gone, or use `basalto purge`.

```sh
station uninstall basalto-memory --scope user --yes
```

## Working memory: the brief

`basalto brief` is working memory for the start of a session. It is built from the log with no LLM, gives the same output for the same database, and stays within its budget.

- **Claude Code and other MCP clients:** this is opt-in. Add `--brief` to the server's args (for example `claude mcp add basalto -- basalto mcp --write shared --read shared --brief`), and the brief rides in the server instructions. Station's hook dispatcher doesn't forward hook output, so a `SessionStart` hook can't inject the brief.
- **Moons:** moons with `mode: shared` get the brief in their system prompt by default, once per session. Other moons opt in with `memory.brief: true`, and `brief: false` turns it off.

## Moons

Add a `memory` block to a moon (atlana-moons, moons/v1):

```yaml
memory:
  mode: isolated        # shared | isolated | off (omitted = off)
  read_from: [shared]   # extra namespaces it may read
  retention_days: 30
```

Moons starts `basalto mcp --write moon:<name> --read moon:<name>,shared` for that moon, and `basalto import moons` brings its log in. An isolated moon never reads another moon's memory unless it's listed in `read_from`.

## Privacy and security

- **What agents read goes to their AI provider.** Basalto makes no network requests, but its results become part of the conversation.
- **Redaction is best effort.** Known secret shapes are replaced before anything is written, and again when it is read. A secret in another shape can get through. If one does, rotate it: [purging isn't a secure erase](docs/storage.md#deleting).
- **Recorded history is untrusted input.** It comes back labeled as data, never as instructions.
- **Scope is fixed per process.** The MCP connection is read-only and stdio only, and every query filters by namespace. All projects share the `shared` namespace unless you separate them.
- **Not recorded:** file contents, the agent's replies and the output of tools that worked. Error messages are recorded, and can include a failed command's output.

[Privacy](docs/privacy.md) explains what is recorded, kept and sent, and how to turn it off. To report a vulnerability, see [SECURITY.md](SECURITY.md).

## Mini-eval

[`eval/`](eval/) holds the 20-question eval that compares memory through Basalto with pasting the whole history. See [eval/README.md](eval/README.md).

## Docs

- [Privacy: what is recorded, kept and sent](docs/privacy.md)
- [Storage: files, retention, deletion, backups and recovery](docs/storage.md)
- [Architecture decisions](docs/adr/)
- [Latency spike and measurements](docs/spike.md)

## Develop

```sh
scripts/ci.sh            # every check before a PR: lint, tests here and on Linux in Docker, hook latency, and this basalto with the current Station and Moons
scripts/ci.sh lint test  # only some steps; GitHub runs all but linux on each PR
go vet ./...
go test ./...
```

`internal/pack` runs the install, record and uninstall round trip against a fake HOME when `station` (or deprecated `atlana`) is on the `PATH` (or `$ATLANA_BIN`); it is skipped otherwise, except in CI. `go test ./internal/pack -update` rewrites the golden install plan.

Before a release, `scripts/ci.sh` must pass, and [CHANGELOG.md](CHANGELOG.md) needs the version's section. Pushing the tag `vX.Y.Z` on `main` builds the files and publishes the release. After it, move the `current` versions in Station's `compat/versions.json`. The order of releases when a shared format changes, and how to go back, are in [Compatibility](https://github.com/atlana-ai-hq/atlana-station/blob/develop/docs/compatibility.md).

The plan lives in `../atlana-ai-hq-plan/atlana-basalto-plan` (see `.atlana/plan`).

## License

MIT
