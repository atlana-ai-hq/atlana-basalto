# ADR 6: Token budget on output

- Status: accepted
- Date: 2026-12-04

## Context

Memory only pays off if a recall costs fewer tokens than pasting the context.

## Decision

Every tool takes `max_tokens` (default 1500, cap 4000) and returns snippets that cite `session:seq`. Tokens are estimated as characters ÷ 4. Results default to 8 (max 20), sessions to 10 (max 50). When a result is cut, the reply says how to ask for more.

## Alternatives

- Returning whole sessions: simple, but it defeats the purpose.

## Consequences

The model may need two calls (`search`, then `read`). The eval measures the total.
