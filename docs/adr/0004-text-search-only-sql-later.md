# ADR 4: Text search only in v1; SQL later

- Status: accepted
- Date: 2026-12-04

## Context

A read-only SQL tool would let agents ask anything, but it's a wide surface.

## Decision

v1 has no `sql` tool. If one is added later: `mode=ro`, an authorizer, no ATTACH or `load_extension`, row and time limits, and the same namespace filter.

## Alternatives

- SQL in v1: Celo asked only for text search.

## Consequences

Aggregate questions ("how many errors this week") are out of reach for now.
