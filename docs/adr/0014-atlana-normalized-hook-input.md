# ADR 14: Record from Atlana's normalized hook event

- Status: accepted
- Date: 2026-12-08

## Context

The MVP read Claude Code's raw hook payload (atlana ADR 0021), so only Claude Code was recorded live. Atlana already maps every agent's hooks to canonical events. Since atlana v0.1.18 (ADR 0022), its normalized event also carries the session id, the timestamp, the agent's tool name, the outcome, the exit code and the error text.

## Decision

`basalto record --input atlana` reads the normalized event, and the `basalto-memory` pack uses it for every target (Claude Code and Antigravity today). The raw Claude path stays for installs made before this. When an agent sends no session id, events are grouped by agent, folder and day. When it sends no timestamp, the recorder stamps one. The dedupe ordinal is the event's timestamp, or the recorder's time to the second.

## Alternatives

- One raw parser per agent in Basalto: this duplicates Atlana's adapters and breaks whenever a vendor changes its payload.
- Keep Claude on raw and add normalized hooks for others only: a pack can't choose the input per agent.

## Consequences

- A new agent in Atlana with hooks is recorded with no Basalto change. Each new agent still gets a fixture captured from `atlana hook dispatch`.
- Claude's `prompt_id` and `tool_use_id` are no longer stored. The same prompt sent twice in the same second collapses into one record.
