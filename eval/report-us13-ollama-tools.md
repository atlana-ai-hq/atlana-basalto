# Basalto mini-eval report

- Model: ollama:qwen3:8b
- Date: 2026-12-08
- Corpus: 834 events (redacted); pasted history ≈ 54699 tokens
- Hook latency p95: 7.0 ms

## Outcome: NO-GO

- ollama:qwen3:8b: both conditions are needed
- hook p95 7.0 ms <= 50 ms

## Summary

| Provider | Condition | Accuracy | Correct | Partial | Wrong | Input tokens | Cached | Fresh | Output tokens | Median latency | p95 latency |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| ollama:qwen3:8b | memory | 50% | 6 | 0 | 6 | 100703 | 0 | 100703 | 1563 | 10.0 s | 51.4 s |


## Answers

Per-question answers are withheld from the public repo: they quote private sessions.
