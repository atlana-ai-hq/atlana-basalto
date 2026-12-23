# Spike: hook latency, FTS5, hook payloads (US-1 · 1.1.2)

Run on 2026-12-06 · darwin/arm64 · go1.27.4 · modernc.org/sqlite v1.64.0

## 1. `record` cold-start latency: **GO**

`scripts/bench-record.sh 200` builds `spike/coldrecord` and runs it 200 times, one fresh process each time. Each run reads a fixture payload from stdin, opens SQLite in WAL mode (busy_timeout 50 ms), inserts the payload into an FTS5 table and exits. The time includes process start.

| runs | p50 | p95 | max | target |
| --- | --- | --- | --- | --- |
| 200 | 5.2 ms | 5.9 ms | 7.5 ms | p95 ≤ 50 ms |

**Decision: go.** The pure-Go driver (no cgo) leaves about 44 ms of room for parsing, redaction and dedupe.

**Rerun with the real recorder (milestone 1.3, 2026-12-07):** 200 runs of `basalto record` (normalize, redact, migrate check, dedupe, insert) on a growing DB: p50 6.6 ms, p95 8.2 ms, max 12.2 ms. Still a go.

**Linux (GitHub Actions, linux/x86_64, 2026-12-07):** `basalto record`, 200 runs: p50 6.9 ms, p95 7.9 ms, max 101.3 ms (one outlier on a shared runner). **Go.** CI runs `scripts/bench-record.sh` on each pull request and fails if p95 goes over 50 ms.

## 2. FTS5 with diacritics folding: **works**

modernc.org/sqlite ships FTS5. `tokenize = 'unicode61 remove_diacritics 2'` folds accents and case:

- `decisao`, `decisão` and `DECISAO` all match "decisão"
- the prefix query `configura*` matches "configuração", and `deci*` matches "decisão"

Covered by `internal/store/fts_test.go`.

## 3. Claude Code hook payloads

The fixtures in `testdata/claude/` are **live captures** from a headless Claude Code 2.1.337 session (2026-12-07), anonymized. They cover SessionStart, UserPromptSubmit, PostToolUse (Read, Edit, Write), PostToolUseFailure, Stop and SessionEnd.

- `basalto record` normalized every live payload correctly: 7 events, 3 file touches, 1 error; Stop is skipped.
- PostToolUse carries `tool_input` but **never** `tool_response` in the fixtures. `internal/fixtures` enforces this.
- Events have no timestamp, so the recorder stamps the time.
- Fields seen live but missing from the reference:
  - `prompt_id`: one per submitted prompt, and also present on later tool and Stop events. It is now the dedupe ordinal for prompts.
  - `effort`, `duration_ms`
  - `is_interrupt` (PostToolUseFailure): kept in the error payload
  - `background_tasks`, `session_crons` (Stop)
- Failed tools arrive as `PostToolUseFailure` with `error` = `"Exit code N\n<message>"`. The error signature skips the exit code line.
