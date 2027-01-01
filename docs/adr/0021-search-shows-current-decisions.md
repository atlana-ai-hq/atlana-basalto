# ADR 21: Search shows the current decisions first

- Status: accepted
- Date: 2026-12-31

## Context

`search` shows events that have every word of the query, and falls back to events with any of them only when there are none. In the public evaluation of 2026-12-31, five of the six wrong answers were about text planted in the history: a command's output or a pasted email that contradicts a decision. Such text can repeat the searcher's words, while the decision says it in others. "reader data region" returned only the planted note, not "Reader data stays in Frankfurt".

## Decision

Above its events, `search` lists up to three current keyed decisions that share at least half of the query's words, in their text or key. They are the values `facts` gives: the newest for each key, in this project or for every project.

- The list says what was decided, and that anything else may only quote or claim it. The whole reply stays labeled as untrusted.
- The `agent` and `since` filters, and any `kind` other than `decision`, leave the list out.
- It counts toward the reply's token budget.

## Consequences

- Each search that finds a decision costs about 50 to 150 more tokens.
- Decisions without a key aren't listed: nothing says which one is current. They are still found as events.
- Planted text is still shown, below. A model can still believe it.
- `recall`, for models without tools, doesn't change: it already takes any word.
- Someone who can run `basalto record decision` can still record a false one.
