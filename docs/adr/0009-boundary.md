# ADR 9: Boundary: a binary plus an Atlana pack

- Status: accepted
- Date: 2026-12-04

## Context

Atlana installs packs into agents, and Moons runs agents. Memory should not grow the core of either.

## Decision

The `basalto` binary does `record`, `import`, `mcp`, `doctor` and `purge`. The `basalto-memory` Atlana pack wires the hooks and MCP into Claude Code, and needs atlana's raw hook input (Atlana ADR 0021). Moons uses a `memory` block in `moon.yaml` (moons/v1). The pack is a pack, not a moon (Atlana ADR 0020).

## Alternatives

- `atlana memory` inside the Atlana CLI: it would couple Atlana releases to the memory schema.

## Consequences

Three repos change together for memory features. The schema copies are checked in the Moons CI.
