# ADR 1: Official hooks, not parsing vendor files

- Status: accepted
- Date: 2026-12-04

## Context

Claude Code and Cursor keep their own session files (JSONL, `state.vscdb`). Those formats change without notice and mix in credentials and tool output.

## Decision

Basalto records from the agents' official hooks. A transcript parser exists only for optional backfill, and today only the eval uses it (`internal/eval`). The exception is the Moons log, a versioned format we own (`basalto import moons`).

## Alternatives

- Parsing the vendor files: it gives full history from day one, but breaks on every format change and reads everything, secrets included.

## Consequences

Only sessions from installation onward are recorded, except Moons imports. Payload changes are caught by tests with fixtures captured from the live agent (`testdata/claude`).
