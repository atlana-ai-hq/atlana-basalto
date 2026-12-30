# ADR 10: Hooks fail open

- Status: accepted
- Date: 2026-12-04

## Context

A hook that blocks or slows the agent is worse than a missed record.

## Decision

`basalto record` never exits 2 (Claude Code's code for "block"), and gives up after 2 s. When the DB is locked (busy timeout 50 ms), records are spooled to files and drained in order by the next `record`. Malformed payloads are dropped quietly unless `BASALTO_DEBUG` is set.

## Alternatives

- Retrying in the hook: it adds latency to the agent.

## Consequences

Records can wait in the spool, and `doctor` reports the backlog. A batch whose recorder died is recovered by a later `record` (ADR 18).
