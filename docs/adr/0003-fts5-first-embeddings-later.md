# ADR 3: FTS5 first, embeddings later

- Status: accepted
- Date: 2026-12-04

## Context

The evidence in the PRD (Hatchery, "the bitter lesson for agent memory") is that full-text search over the raw log ties or beats specialized memory with strong models.

## Decision

SQLite FTS5 over external content, with `unicode61 remove_diacritics 2` so Portuguese and English match without accents. bm25 is combined with recency. Semantic search is added only if the eval shows missed searches.

## Alternatives

- Embeddings from the start: they need another model or service, and an index to keep in sync.

## Consequences

There is no synonym matching. The model has to search for words that were actually used.
