# ADR 19: Redact on output too

- Status: accepted
- Date: 2026-12-30

## Context

Redaction ran only at ingest (ADR 5), and only on prompts and errors. Tests with fake secrets in every field found that:

- project folders, file paths, session ids, tool names and decision keys were stored and returned as they came
- an event recorded before a rule existed was returned with its secret, although `doctor` could see it
- recorded text could start a line with `[12:5]`, and so pose as another event
- long queries, paths and closing hints weren't counted in the token budget (ADR 6), and `read` said "No events" when the first one didn't fit

## Decision

- **Ingest redacts every field** an agent or a path can fill. For a failed tool on a secrets file (`.env`, keys), the message isn't kept, since it can quote the file.
- **Output redacts again**, in the MCP tools, `recall`, `brief`, `suggest` and digests. Where text is cut (snippets, titles, signatures), the whole event is checked first, because a cut secret matches no rule.
- **Only Basalto starts a line with a citation.** Short fields stay on one line, and `read` quotes imitations with `| `. Terminal escapes and invisible characters are dropped.
- **The budget covers the whole reply.** Only the header and closing hints are always kept, about 150 tokens, even if `max_tokens` is smaller. `read` shows the start of an event that doesn't fit.
- **Digests are rebuilt 50 sessions at a time**, because opening the log happens inside hooks that stop after 2 seconds.

## Alternatives

- Rewriting old events with the new rules: it breaks the immutable log (ADR 2), and the old text stays in free pages anyway.
- Refusing to return events that match a rule: a false positive would hide useful history.

## Consequences

- `read` is no longer strictly verbatim: secrets, control characters and imitated citations change.
- More patterns mean more false positives, so harmless values are sometimes replaced.
- It stays best effort. The label can't stop a model from following recorded instructions.
