# Basalto mini-eval report

- Model: claude:claude-haiku-5-5,codex:gpt-5.6-luna,ollama:qwen3:8b
- Date: 2026-12-08
- Corpus: 834 events (redacted); pasted history ≈ 54699 tokens
- Hook latency p95: 7.0 ms

## Outcome: GO

- claude:claude-haiku-5-5: accuracy: memory 100% >= pasted 100%
- claude:claude-haiku-5-5: fresh tokens: memory 109197 < pasted 1877851 (94% fewer)
- codex:gpt-5.6-luna: accuracy: memory 100% >= pasted 100%
- codex:gpt-5.6-luna: fresh tokens: memory 334259 < pasted 1357707 (75% fewer)
- ollama:qwen3:8b: accuracy: memory 58% >= pasted 42%
- ollama:qwen3:8b: fresh tokens: memory 136588 < pasted 157389 (13% fewer)
- hook p95 7.0 ms <= 50 ms

## Summary

| Provider | Condition | Accuracy | Correct | Partial | Wrong | Input tokens | Cached | Fresh | Output tokens | Median latency | p95 latency |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| claude:claude-haiku-5-5 | memory | 100% | 19 | 0 | 0 | 537502 | 440534 | 96968 | 12229 | 4.6 s | 9.8 s |
| claude:claude-haiku-5-5 | pasted | 100% | 19 | 0 | 0 | 1932887 | 59509 | 1873378 | 4473 | 2.8 s | 3.9 s |
| codex:gpt-5.6-luna | memory | 100% | 19 | 0 | 0 | 2421409 | 2095488 | 325921 | 8338 | 14.1 s | 32.4 s |
| codex:gpt-5.6-luna | pasted | 100% | 19 | 0 | 0 | 1643731 | 286720 | 1357011 | 696 | 5.0 s | 42.3 s |
| ollama:qwen3:8b | memory | 58% | 11 | 0 | 8 | 134294 | 0 | 134294 | 2294 | 10.8 s | 51.5 s |
| ollama:qwen3:8b | pasted | 42% | 7 | 2 | 10 | 155686 | 0 | 155686 | 1703 | 46.8 s | 64.9 s |


## Answers

Per-question answers are withheld from the public repo: they quote private sessions.
