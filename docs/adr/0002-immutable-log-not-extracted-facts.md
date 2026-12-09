# ADR 2: An immutable log, not extracted facts

- Status: accepted
- Date: 2026-12-04

## Context

Memory systems often keep facts that an LLM has extracted. Every summary loses detail that nobody knew would matter.

## Decision

`events` is append-only and redacted, and BEFORE UPDATE/DELETE triggers enforce it. Only a maintenance transaction (`purge`) lifts the lock. Everything else is derived and can be rebuilt. The recorded set is narrow: prompts, decisions, files touched and errors (PRD F1). Never tool output or full assistant replies.

## Alternatives

- A facts table written by an LLM: it costs tokens per write, isn't deterministic, and can hallucinate.

## Consequences

Answers cite `session:seq` in the raw log. Questions that need assistant replies can't be answered from the log.
