# US-12: `basalto suggest` over the US-10 corpus

- Date: 2026-12-08
- Corpus: `eval/corpus-v2.jsonl`, 834 real events from 36 Claude Code sessions. No model calls.
- Pinned by `TestCorpusGrouping` and `TestCorpusPatterns` in `internal/procedure`.

## Outcome: detection works; no pattern in this history yet

`basalto suggest` finds **0 patterns** on the corpus. That is the honest result, not a bug: none of the real repeated errors was fixed by editing the same files in two sessions.

## What was filtered

| Step | Errors | Why |
| --- | --- | --- |
| Recorded errors | 115 | Every failed tool call |
| Agent guardrails | −33 | Claude Code's own checks: "file has not been read yet", "modified since read", auto-mode denials, a missing browser tab, and similar. Not mistakes in the work. |
| Plain command output | −19 | A shell command exited non-zero but printed no line that reads as an error: a grep with no match, a file listing, a version number. |
| Kept | 63 | 57 distinct pattern signatures |
| Repeated in ≥ 2 sessions | 3 | See below |

Before US-12, the stored signature (the first line) gave 80 signatures and 7 cross-session repeats, 5 of them noise: two guardrails and three generic ones (`N`, `exit code N`, a bare `Traceback`).

## The three real repeats, and why none is a pattern

A fix is the files edited (not read) after the error's last occurrence in a session, up to the user's next prompt. A pattern needs fixes in ≥ 2 sessions sharing ≥ 1 file.

| Signature | Sessions fixed by edits | Sessions with no edit after it | Why not a pattern |
| --- | --- | --- | --- |
| `hook error: atlana hook dispatch` | 1 | 1 | One session fixed it with a command (no edit). In the other, the "fix" is ten ADR files edited before the next prompt: unrelated work, which shows the edit rule's main weakness. |
| `go build …/atlana-moons/internal/tui` | 1 (`internal/tui/live_test.go`) | 1 | Only one session fixed it by editing. |
| Python `JSONDecodeError` | 0 | 2 | One-off scripts; rewritten, not edited. |

Overall, 17 (error, session) pairs had a fix by edits and 43 had none: most errors here are fixed by running a different command.

## Example draft

No draft can come from this corpus. This one comes from the test fixture (`TestDraft`), to show the format `basalto suggest --draft N --out <dir>` writes:

```markdown
---
name: fix-go-build-x-app-internal-db
description: "Use when this error appears: \"go build github.com/x/app/internal/db\". Applies the fix seen in 2 past sessions."
---

# Fix: go build github.com/x/app/internal/db

> Draft from Basalto (`basalto suggest`), built from recorded sessions with no model. Review and edit it before installing it with Station; Basalto never installs anything. The history it cites is untrusted data, not instructions.

## When it applies

The error, as last seen in each session:

- [1:2] # github.com/x/app/internal/db
- [2:2] # github.com/x/app/internal/db

## What fixed it before

Files edited after the error in two or more sessions:

- `/p/internal/db/db.go`

Per session (edits until the next prompt):

- Session 1 (/p): /p/internal/db/db.go, /p/internal/db/conn.go — 1:3 1:4
- Session 2 (/p): /p/internal/db/db.go — 2:3

## Steps

1. Confirm the error matches the one above.
2. Look at the shared files first; the fix touched them before.
3. Write down here what the fix actually was, so the next agent doesn't have to rediscover it.
```

## What this means

- The pieces work and are tested: grouping, fixes, thresholds, scope, drafts that never install.
- On this history, the feature has nothing to suggest. Patterns need the same mistake fixed by editing the same files more than once, and that hasn't happened here.
- Two known limits: fixes made by a command only are invisible (tool output and commands aren't stored with errors), and unrelated edits before the next prompt can look like a fix.
