# ADR 16: Derived semantic and procedural memory

- Status: accepted
- Date: 2026-12-08

## Context

Agents act on decisions that were later changed. Basalto stores events, not facts (ADR 2), and the log on a real machine held no decisions at all: no agent records them unless told to. Free-text decisions also can't say which earlier decision they replace.

## Decision

- **Semantic memory** is a derived `facts` view: for each key, the current value, the values it replaced, and a `session:seq` citation for each. It is built deterministically from explicit decisions, rebuilt from the log when missing or when its builder version changes (like session digests, ADR 7), and never a source of truth.
- **Keys.** `basalto record decision --key <k>` stores a normalized key (lowercase, dotted) in the event payload as `fact`. A newer decision with the same key replaces the older one. Unkeyed decisions stay plain events.
- **Recording stays on the CLI.** The pack installs a rule telling agents when to run `basalto record decision`. The MCP server stays read-only (ADR 9).
- **No session id.** Only Claude Code gives the agent its session id. Without `--session`, a decision joins the session with the latest event in the namespace.
- **Procedural memory** (US-12) is a proposal for Station, never installed by Basalto.
- **LLM extraction** of decisions from prompts only if the eval shows explicit decisions miss too much.

## Alternatives

- A `record_decision` MCP tool: easier for agents, but the server would no longer be read-only.
- Extracting decisions from prompts with a model: costs tokens and isn't reproducible.
- Detecting replacement from free text: not deterministic.

## Consequences

- Facts are only as good as what agents record; the rule is the lever, and the eval checks it.
- "Latest session" can pick the wrong session when two agents run at once in one namespace. The decision is still recorded and cited.
