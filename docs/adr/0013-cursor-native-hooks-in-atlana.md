# ADR 13: Cursor native hooks belong in Atlana

- Status: accepted (Atlana slice shipped in Station v0.1.21 / ADR 0023)
- Date: 2026-12-04
- Updated: 2026-12-08

## Context

Cursor has its own native hooks (`sessionStart`, `beforeSubmitPrompt`, `postToolUse`, …), and Atlana didn't install them yet when this ADR was written.

## Decision

The Basalto pack never writes Cursor's `hooks.json`. Cursor support waits for an Atlana slice that adds native Cursor hooks. The rest of the MVP doesn't depend on it.

## Alternatives

- Writing `hooks.json` from the pack: it would bypass Atlana's lock and uninstall.

## Consequences

- MVP shipped without Cursor recording (US-6 deferred to Next).
- Station v0.1.21 wires Cursor hooks through the dispatcher (Atlana ADR 0023). Basalto US-6 adds `cursor` to the pack `targets.include` and records via `basalto record --input atlana`. The pack still does not write `hooks.json`.
