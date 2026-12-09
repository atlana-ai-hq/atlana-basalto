# Basalto mini-eval report

- Model: claude-sonnet-5-5
- Date: 2026-12-08
- Corpus: 803 events (redacted); pasted history ≈ 52466 tokens
- Hook latency p95: 6.6 ms (scripts/bench-record.sh 200, darwin/arm64: p50 6.3 ms, max 9.1 ms)

## Outcome: GO

- accuracy: memory 100% >= pasted 100%
- tokens: memory 619905 < pasted 1942641 (68% fewer)
- hook p95 6.6 ms <= 50 ms

## Summary

| Condition | Accuracy | Correct | Partial | Wrong | Input tokens | Output tokens | Median latency | p95 latency |
| --- | --- | --- | --- | --- | --- | --- | --- | --- |
| memory | 100% | 20 | 0 | 0 | 610331 | 9574 | 6.0 s | 10.2 s |
| pasted | 100% | 20 | 0 | 0 | 1940314 | 2327 | 2.9 s | 3.9 s |


## Answers

Per-question answers are withheld from the public repo: they quote private sessions.
