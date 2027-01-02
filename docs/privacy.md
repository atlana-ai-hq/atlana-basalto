# Privacy: what is recorded, kept and sent

- **Recorded:** prompts, decisions, file paths, error messages and session times, on your machine.
- **Kept:** until you run `basalto purge`.
- **Sent:** Basalto makes no network requests. But **what an agent reads from it goes to that agent's AI provider**, like the rest of the conversation.

## What is recorded

| Recorded | Not recorded |
| --- | --- |
| Your prompts, up to 8 KB each (the start and end of longer ones) | The agent's replies |
| Decisions saved with `basalto record decision` | File contents |
| Paths of files the agent read, edited or wrote | The commands it ran |
| **Error messages of failed tools. They can include a failed command's output.** | The output of tools that worked |
| Session id, project folder, agent and tool names, times | Error messages about secrets files such as `.env` (only that there was an error) |

From Moons, `basalto import moons` brings in your prompts and the decisions of channels and groups. Moons without a `memory` block, or with `mode: off`, are skipped. **A group's decision goes to `shared`, even when an isolated moon took part.**

### Redaction

These are replaced with `[REDACTED:<rule>]` in every field, before anything is written:

- tokens from GitHub, AWS (key ids), Anthropic, OpenAI, OpenRouter, Slack, Google, GitLab, Stripe and npm
- JWTs, `Bearer` and `Basic` credentials, and private key blocks
- passwords and tokens in URLs, in `curl -u`, and in flags such as `--password`
- values assigned to names such as `API_KEY`, `client_secret`, `accessToken`, `password` or `senha`

**This is best effort.** It misses secrets in other shapes, short values (under 6 characters), and secrets that are split, encoded or cut. Atlana Station cuts error messages at 2 KB before Basalto gets them, so a secret at that point may not be recognized. It can also replace harmless text that looks like a secret.

The same rules run again when history is read, so events recorded before a rule existed come back redacted too. The old text is still in the file: `basalto doctor` tells you where.

## Who can read it

Each event belongs to a namespace, and each reader starts with a fixed list of them.

**Namespaces aren't projects.** The Atlana pack uses `shared` for every project and agent on the machine, so an agent working in one project can find history from another with `search`, and `basalto brief` lists recent errors and sessions from other folders after the current one's.

**Decisions are the exception** (since v0.4.0): `facts` and `basalto brief` show the current project's and those that apply to every project: recorded with `--global`, or before v0.4.0. This keeps rules apart; it isn't a barrier, because an agent can ask for the other projects.

To keep work apart, record it in its own namespace (lower-case letters, digits, `-` and `_`):

```sh
BASALTO_NAMESPACE=client-x claude                # hooks record this session in client-x
basalto recall --write client-x "what we chose"  # read it back; the agents' `shared` server doesn't
basalto purge --namespace client-x --all         # remove it when you're done
```

For agents to read it, register another MCP server with `basalto mcp --write client-x`.

## What reaches your AI provider

| What | When it is sent |
| --- | --- |
| Results of the MCP tools (`search`, `read`, `recent_sessions`, `session_summary`, `facts`) | When an agent calls them |
| The brief | At the start of a session, if you added `--brief` to the MCP server. For moons: with `mode: shared`, unless `brief: false` |
| Recalled snippets | On each message to a moon whose model can't call tools |

- **Remote model** (Claude, Codex, Gemini and so on): the snippets go to that provider, under its terms. That includes snippets first recorded with a different provider, or with a local model.
- **Local model** (such as Ollama on your machine): they stay on the machine, as long as its endpoint is local.

If some history must never reach a remote provider, keep it in a namespace that only local models read, or don't record it.

## Turning it on and off

| To | Do this |
| --- | --- |
| Record and read | `station install pack/basalto-memory --agent claude --scope user --only hooks,mcp` |
| Read, but record nothing new | `station uninstall basalto-memory --scope user`, then the install above with `--only mcp` |
| Stop both, keep the log | `station uninstall basalto-memory --scope user` |
| Turn a moon's memory off | `memory: { mode: off }` in its `moon.yaml` |
| Change how long sessions are kept | `basalto purge --set-retention 30`. Nothing is removed until you run `basalto purge` |
| Remove one session or one event | `basalto purge --session 12` or `--event 12:5`, with the numbers that `search` shows |
| Remove a namespace's history | `basalto purge --namespace <ns> --all` |
| Remove everything | Close the agents and delete `~/.basalto` |

`uninstall` removes the pack from every agent it is installed in. Restart agents that are open after a change.

## If a secret was recorded

1. **Rotate it.** Nothing below makes it safe again.
2. Run `basalto doctor`. It lists secrets in shapes it knows, by citation, without showing them, and gives the command that removes each one.
3. Run that command, with `--dry-run` first if you want to see what goes. For a secret `doctor` doesn't know, find its citation with `search`, using words near it and not the secret itself. `purge` [isn't a secure erase](storage.md#deleting).

If Basalto should have recognized it, please [report the shape](../SECURITY.md), not the secret.
