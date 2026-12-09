# ADR 7: Derived views

- Status: accepted
- Date: 2026-12-04

## Context

Navigation ("what did I do yesterday") needs per-session summaries.

## Decision

The MVP has only `session_digests`. They are deterministic (title, first prompt, counts, last decision), built without an LLM, rebuilt when missing or when `DigestBuilderVersion` changes, and never a source of truth.

## Alternatives

- LLM summaries: they cost tokens and aren't reproducible.

## Consequences

Summaries are plain. Richer views can be added later, rebuilt from the log.
