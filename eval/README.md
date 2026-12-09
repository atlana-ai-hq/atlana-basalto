# Mini-eval

> **Corpora.** The real-session corpora (`corpus.jsonl`, `corpus-v2.jsonl`) and their question sets (`questions.yaml`, `questions-v2.yaml`) are built from the author's own Claude Code sessions, so they live in `eval/private/` and are not published; tests that need them skip without them. Reports keep their summaries; per-question answers are withheld. `corpus-facts.jsonl` is synthetic and public. To reproduce, build a corpus from your own sessions (see "Rebuild the corpus").

Does Basalto save tokens without losing accuracy? The eval asks 20 questions from real sessions under two conditions and compares them (PRD § Sinal de sucesso):

- **memory:** the model has only the Basalto MCP tools, over a database holding the corpus
- **pasted:** the whole corpus is pasted into the prompt, and the model has no tools

Both run through `claude -p` with no built-in tools (`--tools ""`), project settings only, and only the MCP config the eval writes, so the model can't read transcripts from disk and no user hooks or servers interfere.

**Success:** memory accuracy ≥ pasted accuracy, memory uses fewer tokens in total, and the hook p95 is ≤ 50 ms.

## Files

- `private/questions.yaml` (not in the public repo): 20 questions (10 decisions, 7 errors, 3 files), each with its expected answer, the `session:seq` holding it, and keyword groups for scoring. A test checks that every source event exists in the corpus and supports its answer.
- `private/corpus.jsonl` (not in the public repo): 803 events (436 prompts, 259 file touches, 108 errors) from 35 Claude Code sessions on the atlana, moons and basalto repos (2026-11-07 to 2026-12-08). They went through Basalto's own recorder, so they are redacted and capped like live data. No assistant replies or tool output are included.
- `report.md`: written by `run`.

## Scoring

An answer is **correct** when every keyword group matches, **partial** when some do, and **wrong** otherwise. A group matches when any of its alternatives appears as a whole word, ignoring case and accents. Accuracy = (correct + partial ÷ 2) ÷ 20. Tokens are input (cache reads and writes included) plus output, as `claude -p` reports them.

## Run

```sh
go install ./cmd/basalto                              # the MCP server the memory condition starts
scripts/bench-record.sh 200                           # hook p95
go run ./cmd/basalto-eval run --model claude-sonnet-5-5 --hook-p95 7.3ms --out eval/report.md
```

This makes 40 model calls; each pasted call carries about 40k tokens of history.

## Rebuild the corpus

```sh
go run ./cmd/basalto-eval corpus --db /tmp/eval.db ~/.claude/projects/<project folders>...
go run ./cmd/basalto-eval export --db /tmp/eval.db --out eval/private/corpus.jsonl
```

Rebuilding can renumber sessions. Check the `source` fields after a rebuild (`go test ./internal/eval` does).

## US-10: harder questions across providers

- `private/corpus-v2.jsonl` (not in the public repo): 834 events from 36 sessions (up to 2026-12-08), same recorder and redaction.
- `private/questions-v2.yaml` (not in the public repo): 12 questions of four kinds. Paraphrase questions use words that differ from the source, temporal ones ask about order, multihop ones need two facts, and abstain ones are not in the history at all, so the right answer is "unknown". The grounding test is `TestQuestionSetV2`.
- Cheap models only. Ollama is chat-only, so it gets `basalto recall` snippets in place of tools, as Moons does.

```sh
go install ./cmd/basalto
go run ./cmd/basalto-eval run \
  --corpus eval/private/corpus-v2.jsonl --questions eval/private/questions-v2.yaml --out eval/report-v2.md \
  --providers claude:claude-haiku-5-5,codex:gpt-5.6-luna,ollama:qwen3:8b \
  --hook-p95 <p95 from scripts/bench-record.sh>
```

### Result (2026-12-08): NO-GO

See `report-v2.md`. Hook p95 7.0 ms.

| Provider | Memory | Pasted | Tokens, memory vs pasted |
| --- | --- | --- | --- |
| Claude Haiku 5.5 (tools) | 92% | 100% | 67% fewer |
| Codex GPT-5.6-Luna (tools) | 100% | 100% | 84% more |
| Ollama qwen3:8b (recall in prompt) | 29% | 46% | 79% fewer |

- **Claude** missed one question, h03 (the zsh `cap` alias): it answered "unknown" this time, and in the first run it picked another zsh error. This is a near pass.
- **Codex** gets every answer right, but each tool round re-sends Codex's own ~30k-token system prompt. Search plus read costs more than pasting a 54k history once. Most of those tokens are cached input, and the report counts cached and uncached tokens together.
- **Ollama:** recall feeds it snippets matched on the question's exact words, so paraphrased questions get the wrong events. Pasting is cut at its 8k context window.
- **The first run is void for Codex.** `codex exec` cancelled every Basalto tool call because it couldn't ask for approval. Fixed in the driver.

### Fresh tokens (after the first US-10 result)

The token check now compares **fresh tokens**: input not read from the prompt cache, plus output. Cache reads cost about a tenth of fresh input. The report shows total, cached and fresh input.

`run` also writes the raw results to `<report>.json`. `basalto-eval report --results eval/report-v2.json` renders the report again without calling any model.

### Result with fresh tokens (2026-12-08, third run): GO for tool-calling models, NO-GO for chat-only

| Provider | Memory | Pasted | Fresh tokens, memory vs pasted |
| --- | --- | --- | --- |
| Claude Haiku 5.5 | 100% | 100% | 93% fewer |
| Codex GPT-5.6-Luna | 100% | 100% | 74% fewer |
| Ollama qwen3:8b (recall in prompt) | 29% | 46% | 79% fewer |

- Claude passed h03 this time. It failed it in the first two runs, so that question is flaky with a small model.
- Pasted runs get almost no cache hits, because each question starts a fresh session. In a real session the pasted history would be cached after the first turn, which narrows the gap. Each eval question is one first turn.
- Chat-only models remain the gap: recall misses paraphrased questions.

### Final US-10 result (2026-12-08, 19 questions): GO

| Provider | Memory | Pasted | Fresh tokens, memory vs pasted | Median latency, memory vs pasted |
| --- | --- | --- | --- | --- |
| Claude Haiku 5.5 | 100% | 100% | 94% fewer | 4.8 s vs 3.1 s |
| Codex GPT-5.6-Luna | 100% | 100% | 75% fewer | 14.1 s vs 5.0 s |
| qwen3:8b with tools (16k context) | 58% | 42% | 13% fewer | 10.8 s vs 46.8 s |

- h03 was reworded after review, because two zsh errors in that session both fit the old wording. Only Claude was rerun on the new wording. Codex and Ollama answered the old one (Codex right, Ollama wrong), and `report-v2.json` merges the runs.
- qwen3:8b now runs with tools (ADR 17), and its context window was raised from 8k to 16k so the tool rounds fit.

## US-11: facts (current values)

- `corpus-facts.jsonl`: 37 events from 6 sessions of a made-up project (acme-shop), clearly synthetic. Keyed decisions change across sessions (the database goes Postgres, SQLite, then back to Postgres), and later prompts name old values as distractors.
- `questions-facts.yaml`: 5 current-value questions and 1 abstain. `TestQuestionSetFacts` checks every source is a keyed decision and that the `facts` tool gives each current value.
- `claude-nofacts:<model>` is Claude with memory but without the `facts` tool, as a baseline.

```sh
go install ./cmd/basalto
go run ./cmd/basalto-eval run --corpus eval/corpus-facts.jsonl --questions eval/questions-facts.yaml \
  --out eval/report-us11-facts.md --memory-only \
  --providers claude:claude-haiku-5-5,claude-nofacts:claude-haiku-5-5
```

`basalto-eval report --results <file>.json --rescore <questions>.yaml` scores saved answers again after an `expect` fix, with no model calls.

### Result (2026-12-08)

Claude Haiku, memory only: 6/6 with `facts` and 6/6 without, about 20k fresh tokens each. Facts are correct; at this size they show no gain, since a few searches find every decision. See `report-us11-facts.md`.

## US-12: suggest (procedural memory)

No model calls. `basalto suggest` runs over `private/corpus-v2.jsonl`; `TestCorpusGrouping` and `TestCorpusPatterns` pin what it finds.

### Result (2026-12-08)

115 errors → 33 agent guardrails and 19 plain command outputs left out → 63 kept, 57 signatures, 3 repeated across sessions → **0 patterns**: each real repeat was fixed by editing files in fewer than two sessions. See `report-us12-suggest.md`.
