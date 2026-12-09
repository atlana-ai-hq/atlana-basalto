# ADR 15: Working memory is a deterministic brief

- Status: accepted
- Date: 2026-12-08

## Context

Basalto is episodic memory: an agent has to think of searching it. At the start of a session the agent knows nothing about recent work, and that is when a short summary helps most (PRD addendum F9).

## Decision

- `basalto brief` builds the brief from the log: up to 5 last decisions, up to 5 latest distinct errors (one per signature, with the "Exit code N" line dropped) and up to 5 recent sessions, all in scope. Sessions in the current project come first.
- The brief is deterministic: no LLM and no clock in the output, so the same database gives the same brief. It is cited `session:seq`, labeled untrusted, and kept within 600 tokens by default.
- **Delivery to MCP clients:** `basalto mcp --brief` appends the brief to the server instructions, sent once per session at initialize. It is opt-in. Station's hook dispatcher discards hook stdout, so a `SessionStart` hook can't inject context through the pack.
- **Delivery to Moons:** Moons runs `basalto brief` once per session and adds the result to the system prompt. It is on by default for `mode: shared` (Celo, 08/12) and opt-in (`memory.brief`) for other modes.

## Alternatives

- **A `SessionStart` hook with `additionalContext`:** this needs Station to forward hook output in the agent's own format. It may come later as a Station change.
- **An LLM summary:** it costs tokens, isn't reproducible, and was a PRD non-goal.

## Consequences

- Whether an MCP client shows server instructions to its model is up to the client. The brief is only useful where the client does.
- The brief adds up to 600 tokens to every session that uses it. The cross-provider eval (US-10) should measure whether that pays off.
