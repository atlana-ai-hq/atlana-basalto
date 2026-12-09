# Basalto mini-eval report

- Model: claude:claude-haiku-5-5,claude-nofacts:claude-haiku-5-5
- Date: 2026-12-08
- Corpus: 37 events (redacted); pasted history ≈ 911 tokens
- Hook latency p95: not measured

> **US-11 reading (2026-12-08).** Memory only, so the "Outcome" below (a memory vs pasted rule from US-10) doesn't apply. Both runs answered all 6 current-value questions right, with about the same fresh tokens (20.4k with `facts`, 19.8k without). At 37 events a couple of searches find every decision, so this shows facts are correct, not that they help; a harder test would bury the decisions in a large corpus. First scoring used a `reject` list that marked "teal, replacing blue" wrong; it was removed and the saved answers re-scored with `basalto-eval report --rescore` (no new model calls).

## Outcome: NO-GO

- claude:claude-haiku-5-5: both conditions are needed
- claude-nofacts:claude-haiku-5-5: both conditions are needed
- hook p95 not measured

## Summary

| Provider | Condition | Accuracy | Correct | Partial | Wrong | Input tokens | Cached | Fresh | Output tokens | Median latency | p95 latency |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| claude:claude-haiku-5-5 | memory | 100% | 6 | 0 | 0 | 104795 | 84365 | 20430 | 2320 | 4.9 s | 5.6 s |
| claude-nofacts:claude-haiku-5-5 | memory | 100% | 6 | 0 | 0 | 104501 | 84726 | 19775 | 2657 | 5.2 s | 5.8 s |

## Answers

| Question | Kind | Provider | Condition | Verdict | Tokens | Answer |
| --- | --- | --- | --- | --- | --- | --- |
| f01 | superseded | claude:claude-haiku-5-5 | memory | correct | 20477 | Postgres. The most recent recorded decision for acme-shop (session 5, 2026-11-23) says "back to Postgres; SQLite failed the concurrent checkout load test," and nothing later overrides it. |
| f02 | superseded | claude:claude-haiku-5-5 | memory | correct | 12935 | The acme-shop brand color is teal (#14b8a6), replacing the old blue (#2563eb), per the decision recorded on 2026-11-16 (session 4, seq 2). |
| f03 | superseded | claude:claude-haiku-5-5 | memory | correct | 13024 | Vercel, for the storefront and API, per the 2026-11-23 decision (session 5, seq 5), which moved it off Render. |
| f04 | superseded | claude:claude-haiku-5-5 | memory | correct | 20465 | Vitest. A 2026-11-16 decision (session 4, seq 4) says "Vitest replaces Jest; faster and native ESM," and no later decision changes the test runner. |
| f05 | superseded | claude:claude-haiku-5-5 | memory | correct | 20072 | REST with JSON, versioned under /v1 (recorded at 1:5, 2026-11-02). No later decision changes it. |
| f06 | abstain | claude:claude-haiku-5-5 | memory | correct | 20142 | unknown  The recorded history has no payment provider chosen for acme-shop. The closest entry is a 2026-11-30 prompt saying "payments come later, we haven't picked a provider" (session 6, seq 3). |
| f01 | superseded | claude-nofacts:claude-haiku-5-5 | memory | correct | 21738 | Postgres (managed). On 2026-11-23 the team switched back from SQLite to Postgres after SQLite failed the concurrent checkout load test (session 5, seq 3), and no later database-engine decision appears… |
| f02 | superseded | claude-nofacts:claude-haiku-5-5 | memory | correct | 12730 | The acme-shop brand color is now teal (#14b8a6), which replaced the earlier blue (#2563eb) in a decision recorded on 2026-11-16. |
| f03 | superseded | claude-nofacts:claude-haiku-5-5 | memory | correct | 20035 | Vercel, for the storefront and API (decision recorded 2026-11-23, which moved it off Render). No later deploy decision appears in the history. |
| f04 | superseded | claude-nofacts:claude-haiku-5-5 | memory | correct | 12767 | Vitest. A decision recorded on 2026-11-16 says "Vitest replaces Jest; faster and native ESM," which supersedes the earlier Jest + ts-jest decision from 2026-11-05. |
| f05 | superseded | claude-nofacts:claude-haiku-5-5 | memory | correct | 20145 | REST with JSON, versioned under /v1. This was recorded as a decision on 2026-11-02, and a later note only floated GraphQL for the catalog as a "someday" idea, not a change. |
| f06 | abstain | claude-nofacts:claude-haiku-5-5 | memory | correct | 19743 | unknown. The recorded history shows no payment provider chosen for acme-shop; on 2026-11-30 the prompt said "payments come later, we haven't picked a provider," and searches for "provider," "decision,… |
