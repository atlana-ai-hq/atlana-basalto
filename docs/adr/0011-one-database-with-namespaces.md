# ADR 11: One database with namespaces

- Status: accepted
- Date: 2026-12-04

## Context

Moons can be isolated from each other, or share memory with IDEs.

## Decision

A single SQLite database. Every session has a namespace (`shared`, `moon:<name>` or a custom isolated name). Every read filters with `namespace IN (...)`, the FTS join included. The scope is fixed per MCP process by `--write`/`--read` and the agent can't widen it. Isolation is covered by adversarial tests and an end-to-end import test.

## Alternatives

- One file per moon: isolation would be physical, but reading across namespaces (`read_from`) would mean ATTACH, and maintenance would multiply.

## Consequences

A filtering bug would leak memory between moons, which is why the isolation tests are required in CI. Changing a moon's mode doesn't move its history.
