# ADR 22: Search takes related words

- Status: accepted
- Date: 2027-01-01
- Changes: ADR 17 (search widens only when nothing matches) and ADR 21 (only decisions with a key are listed)

## Context

On 48 questions nobody had seen (US-14), Codex GPT-6-Luna got 41 right with memory and 48 with the history pasted. Search matched words, and every word had to be there. The question said "terrain heights", and the decision said "elevation".

ADR 3 left search by meaning for when measurements show missed searches. They now do. Three ways to fix it were compared:

- **A local model for search by meaning (embeddings):** a model to download and run, and a second index to keep, purge and secure.
- **A synonym list inside Basalto:** general lists don't know technical terms, and each language needs its own.
- **The agent sends the other words:** it is a language model already, and knows the subject.

## Decision

`search` takes an optional `related` list, and its description asks agents to fill it. The matching changes too:

- An event matches with any of the words, the query's or the related ones. Words that say little, such as "the", are left out.
- English and Portuguese word endings are ignored, by cutting the word and searching for its start. Words under four letters, and words with digits, must match whole. An exact word ranks higher.
- Decisions without a key are listed with the current keyed ones, newest first and marked "no key". A decision is listed when it has at least half of the query's words, or any related word. The ones with the rarest words win.
- An event that is a replaced decision says which one replaced it.
- Listed decisions count toward `limit` and aren't repeated below.

The database doesn't change: this is only how it is asked.

## Consequences

- On the 36 known questions with an answer, search finds the record for 34 (v0.5.0: 23). The searches were written by a small model that saw only the questions. The matching was chosen with these questions, so expect less elsewhere.
- On 48 new questions, Codex went from 41 right to 47, and Claude from 45 to 47 (US-15, `eval/README.md`).
- It depends on agents sending related words. Without them it finds 26. In the test, both agents sent them with every search.
- More events match, so a list that used to be empty now has results that may not answer the question.
- Cutting endings can join words that aren't related.
- Asked for one project, search doesn't list older decisions without a key and without a project: nothing says where they belong.
- `recall`, for models without tools, doesn't change.
