# Security policy

Basalto records what happens in your agent sessions and gives it back to agents later, so we take security reports seriously.

## Reporting a vulnerability

Please **don't open a public issue**. Report it privately through GitHub: [Report a vulnerability](https://github.com/atlana-ai-hq/atlana-basalto/security/advisories/new).

Include the version or commit, what you ran, what happened and the impact you expect. **Don't send your own log, or real secrets.** A synthetic example is enough: for a missed secret, send its shape with the characters changed.

We'll reply as soon as we can, keep you updated while we work on a fix, and credit you in the advisory unless you'd rather stay anonymous.

If you exposed a real secret, rotate it first. A fix here can't make it safe again.

## Supported versions

Only the latest release gets security fixes while Basalto is at v0.x.

## What Basalto protects

A way to break one of these is a vulnerability:

- **Scope.** `mcp`, `recall`, `brief` and `suggest` return only the namespaces they were started with. A tool call can't widen them.
- **Read-only access.** The MCP server can't change the log. It speaks only over stdio and opens no network port.
- **Redaction.** A secret in a [known shape](docs/privacy.md#redaction) is replaced in every recorded field before it is written, and again before it is returned.
- **Labels.** Recorded history comes back labeled as untrusted, and can't pose as another event or as Basalto's own text.
- **Local files.** Basalto creates its files readable only by you, and makes no network requests.
- **Suggestions.** `suggest --draft` writes a text file and never installs it.

## What it doesn't protect against

- Secrets in a shape no rule knows, or that are split, encoded or cut short.
- An agent that follows instructions found in the history. The label asks it not to, but can't stop it.
- What your AI provider does with the history your agent reads: see [Privacy](docs/privacy.md#what-reaches-your-ai-provider).
- Programs running as your user. They can read the log, and start Basalto with any namespace. **Namespaces keep agents' memories apart; they aren't access control.**
- Recovery of deleted text: [purging isn't a secure erase](docs/storage.md#deleting).
