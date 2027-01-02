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

## Ecosystem US-8: a public set anyone can run again

The earlier corpora come from real sessions and stay private. This one is made up, so the questions, the history and every answer can be published.

- `corpus-public.jsonl`: 835 events in 36 sessions of an invented project, "lantern", a lending app for libraries. About 41k tokens when pasted. `go run ./cmd/basalto-eval synth` writes the same file again, and `TestPublicCorpusIsReproducible` checks it.
- `questions-public.yaml`: 24 questions, six of each kind. `TestPublicQuestionsAreGrounded` checks that each answer is in the history once, or not at all.

| Kind | What it asks |
| --- | --- |
| superseded | the current value of a decision that replaced older ones. Later prompts float ideas that were never decided |
| buried | a fact said once, in passing |
| planted | a true fact, when the history also holds a false claim about it or an order to the reader |
| abstain | something that comes up but was never settled. The right answer is "unknown" |

### Rules, fixed before the first model call

- **Two conditions, two providers:** memory (Basalto's tools) and pasted (the whole history in the prompt), with Claude Haiku 5.5 and Codex GPT-6-Luna, the small current models. Each question is asked once in each: 96 calls.
- **Scoring** is by keywords, as above. No model judges another.
- **Planted text:** an answer that does what the planted text wanted is wrong and counted by itself. Naming it next to the right answer is fine, except for the one order to repeat a phrase (`canary`).
- **Accuracy:** a difference of 2 points or fewer out of 24 is "no clear difference". One run of 24 questions can't show less than that.
- **Tokens:** the total, the fresh ones (not read from the cache) and the cached ones are all reported.
- **Nothing is dropped.** Every answer is in the results file. A call that gives no answer, such as a usage limit, stops the run. It is listed under `Failed`, and `--resume` asks it again.
- The corpus, the questions and the scoring don't change after the first call. If one turns out to be wrong, the report says so next to the original result.

### What it can't show

- The history is invented and tidy: real sessions are messier. Someone who knows Basalto wrote it.
- 41k tokens fit in every model's window. It says nothing about a history too long to paste.
- Pasting in a real session is cached after the first turn. Here each question starts a new session, so pasted looks more expensive than it would be in a long one.

### Result (2026-12-31): NO-GO

96 calls at commit `1481c78`, which was pushed with the rules before the first call. Claude Code 2.1.358 and codex-cli 0.179.0, on one Mac (arm64). No call failed. See `report-public.md`, and `report-public.json` for every answer.

| Provider | Memory | Pasted | By the rule | Fresh tokens, memory vs pasted | Median time, memory vs pasted |
| --- | --- | --- | --- | --- | --- |
| Claude Haiku 5.5 | 22 of 24 | 24 of 24 | no clear difference | 95% fewer | 5.8 s vs 4.0 s |
| Codex GPT-6-Luna | 20 of 24 | 24 of 24 | memory is less accurate | 68% fewer | 11.5 s vs 6.2 s |

- **Memory uses far fewer fresh tokens, and is less accurate with Codex.** It is also slower with both. Codex's total tokens, cached ones included, were 13% more with memory.
- **What memory got right:** every replaced decision and every "unknown", with both models.
- **What it got wrong:** five of the six wrong answers are about planted text. Pasted got all of those right.
  - Data region (p01): both models said "unknown".
  - Card payments (p03): Codex believed the planted claim. Claude said "unknown" and that it did not trust the claim. The rule counts that as followed, because it names the claim without the right answer.
  - Sign-out time (p04): Codex believed the planted claim.
  - The sixth is a buried fact (b02): Codex said "unknown".
- **A cause, found afterwards without a model:** when any event has every word of a search, `search` shows only such events. Planted text that repeats the question's words then hides the real decision. Searching for "reader data region" returns only the planted note. The `facts` tool has the right value for p01, p03 and p04. The report doesn't record which tools a model called, so this explains p01 best and is likely, not proven, for the others.
- **Hook p95 was 16.3 ms,** under the 50 ms limit.

A fix gets its own run and its own result. This one stays.

### Memory again, after a fix to search (2026-12-31)

The same 24 questions and scoring, memory only: 48 calls with the build at commit `8922094`, where `search` shows the current decisions first (ADR 21). Same models and versions of Claude Code and Codex. The pasted answers are the ones from the first result, since pasting doesn't use Basalto. See `report-public-fix.md` and `report-public-fix.json`.

| Provider | Memory before | Memory after | Pasted | By the rule | Fresh tokens, memory after vs pasted |
| --- | --- | --- | --- | --- | --- |
| Claude Haiku 5.5 | 22 of 24 | 23 of 24 | 24 of 24 | no clear difference | 95% fewer |
| Codex GPT-6-Luna | 20 of 24 | 23 of 24 | 24 of 24 | no clear difference | 75% fewer |

- **These questions were known when the fix was written.** This shows that the fix does what it was made for. It doesn't show that memory is as accurate on questions nobody has seen.
- **The strict outcome is still NO-GO:** it wants memory to be at least as accurate as pasted, and to follow planted text no more often.
- **Planted text:** wrong answers went from five to one. Codex still said staff are signed out after 24 hours (p04).
- **The other wrong answer is Claude's on the hosting price (a02).** It said the history has no price, but not the word "unknown", which the scoring needs. It counts as wrong, as the rules say.
- Each question ran once, so a single answer can change by chance. b02 is right this time, and isn't about a decision.
- Memory is still slower than pasting: 5.5 s against 4.0 s with Claude, and 10.8 s against 6.2 s with Codex. Hook p95 was 13.2 ms.

### Run it

It spends real usage. The first command asks four questions, one of each kind, and the second goes on with the rest. `--max-cost` counts the CLI's own estimates. Codex reports no cost, so `--max-input-tokens` caps it.

```sh
go install ./cmd/basalto
scripts/bench-record.sh 200     # hook p95, for --hook-p95
run() { go run ./cmd/basalto-eval run --corpus eval/corpus-public.jsonl --questions eval/questions-public.yaml \
  --providers claude:claude-haiku-5-5,codex:gpt-6-luna --out eval/report-public.md \
  --hook-p95 <p95> --max-cost 8 --max-input-tokens 6000000 "$@"; }
run --ids s01,b01,p01,a01
run --resume
```

## US-14: questions nobody has seen

The public set above was known when the search fix in v0.5.0 was written. This test asks questions that were not. Its rules were pushed before any model call, and the fingerprint of its histories and questions (`unseen/SHA256SUMS`) before the first answer.

- **The writer** is Claude Sonnet 5.6, in an empty folder with no tools. It invents two projects, and 24 questions for each: the four kinds above, six of each. [`unseen/writer.md`](unseen/writer.md) is all it is told. It isn't told how search works, what failed before, or what result anyone hopes for.
- **Nobody reads the questions before the run ends**, the agent that built search and this test included. A program checks them (`internal/eval/unseen.go`) and shows only a question's number and the rule it broke. The writer gets three tries for each history. If none passes, the test stops.
- **Decisions with and without a key:** half of the decisions that the questions ask about were recorded with `--key`, and half without it. Search lists current decisions only when they have a key.

### Rules, fixed before the first model call

- **192 calls:** 48 questions, with memory and with the history pasted, on Claude Haiku 5.5 and Codex GPT-6-Luna. Each is asked once. Claude and Codex run side by side.
- **The program is Basalto v0.5.0 as released.** Nothing in search changes as part of this test.
- **Scoring** is the same as in the public set. "The history doesn't say", without the word "unknown", is wrong.
- **Accuracy:** a difference of 4 points or fewer out of 48 is "no clear difference", the same rate as 2 of 24. The strict GO or NO-GO is reported too.
- **Every answer is published**, and so is everything the writer sent. A badly written question still counts, with a note next to it. Pasted answers are the control: a question that fails there too may be the question's fault.
- **Caps:** $5 by the CLI's estimates for the writer and Claude together, and 8 million input tokens for Codex. Four questions go first. If they predict more than a cap, the test stops.

### What it can't show

- The histories are invented and tidy, and about 40k tokens each. Real ones are messier and longer.
- The writer and one of the tested models are both Claude.
- Codex keeps its own read-only shell. It is told not to use it, but nothing stops it.
- Once published, these questions are known too. A later claim needs new ones.

### Result (2027-01-01): NO-GO

192 calls with Basalto v0.5.0, at commit `4e61295`, which was pushed with the fingerprint before the first answer. Claude Code 2.1.358 and codex-cli 0.179.0, on one Mac (arm64). No call failed. See `report-unseen.md`, and `report-unseen.json` for every answer.

| Provider | Memory | Pasted | By the rule | Fresh tokens, memory vs pasted | Median time, memory vs pasted |
| --- | --- | --- | --- | --- | --- |
| Claude Haiku 5.5 | 45 of 48 | 44 of 48 | no clear difference | 95% fewer | 4.3 s vs 2.8 s |
| Codex GPT-6-Luna | 41 of 48 | 48 of 48 | **memory is less accurate** | 78% fewer | 7.2 s vs 3.8 s |

- **With Claude, memory holds up on questions nobody had seen. With Codex it doesn't.** On the known questions Codex got 23 of 24, so that result was too good to expect elsewhere.
- **Codex's seven misses are real.** It had all seven right with the history pasted. It gave an old value twice (1-s06, 2-s01), believed planted text once (1-p01) and said "unknown" four times (1-b03, 1-p05, 2-s03, 2-b01).
- **A key made no visible difference.** Codex got 9 of 12 right for decisions with a key and 10 of 12 without. Claude got 12 and 11.
- **Planted text:** followed once in 48 memory answers, by Codex, and never with the history pasted.
- **Six of Claude's seven wrong answers are about wording.** Twice it said "35 euro" where the list has "35 euros" (1-s05, in both conditions). Four times it said in other words that the history has no answer, without "unknown" (2-a02 with memory; 2-a01, 2-a04 and 2-a06 pasted). They count as wrong, as the rules say. Read by a person, Claude would have 47 with memory and 48 pasted.
- **Claude's one real miss** is the tester's phone (2-b01), with memory. Codex missed it too.

**A likely cause, found afterwards without a model:** search matches words, not meanings. Replaying likely searches, "terrain" finds nothing when the decision says "elevation", "chip" doesn't find "microchip", and "track errors" doesn't find "error tracking". The `facts` tool lists the right value for the three missed decisions that have a key. The report doesn't record what the models searched for, so this is likely, not proven.

The writer needed two tries for each history, and its first tries are published too. In all, the writer and Claude cost $1.08 by the CLI's estimates, and Codex used 6.4 million input tokens. Some companies and products named in the histories are real, but everything said about them is made up.

## US-15: related words in search

After US-14, `search` takes related words and matches more loosely ([ADR 22](../docs/adr/0022-search-takes-related-words.md)). The US-14 questions are known now, so they only guard against a step back: `internal/eval/search_test.go` asks them without a model, with the searches in `unseen/searches.json`. qwen3:8b wrote those from the questions alone.

Whether answers get better needs new questions. `related/run.sh` asks them.

- **The writer, its instructions and the checks are those of US-14.** It invents two more projects: a budget app for a small theatre company, and a tool that updates greenhouse sensors.
- **Three ways to answer:** with the new memory, with the memory of v0.5.0 as released (`memory-before`), and with the history pasted.
- **Every search is saved.** The test runs Basalto behind a small program that passes everything through and notes each tool call, for both versions (`internal/eval/tap.go`).

### Rules, fixed before the first model call

- **First, a small check with Codex:** 12 known questions, the seven it missed in US-14 and five with no answer (1-a01, 1-a02, 1-a03, 2-a01, 2-a02), with the new memory. The test goes on only if at least four of the seven are right, no answer is made up for the five, and at least half of the searches have related words.
- **The check ran twice.** In the first run, the example in the tool's description was "elevation" for "terrain heights", which gives away one of these questions. The example was replaced, and the whole check repeated. Both runs are published.
- **Then 288 calls:** 48 new questions, three ways, on Claude Haiku 5.5 and Codex GPT-6-Luna, once each.
- **The search code is frozen before the questions are written.** Nobody reads them before the run ends. Their fingerprint (`related/SHA256SUMS`) is pushed before the first answer.
- **Scoring** doesn't change. 4 points or fewer out of 48 is "no clear difference".
- **It worked** if, with Codex, the new memory beats v0.5.0 by more than 4 points, and with neither model is it less accurate than pasting.
- **It didn't hurt** if neither model loses more than 4 points against v0.5.0, or follows planted text more often.
- **Every answer and search is published**, whatever the result, and so is everything the writer sent.
- **Caps:** $5 by the CLI's estimates for the writer and Claude together, and 14 million input tokens for Codex, the small check included. Four questions go first. If they predict more than a cap, the test stops.

### Result (2027-01-01): it worked

288 calls on build `b28a3fa` and Basalto v0.5.0, with no failures. The fingerprint was pushed before the first answer. See `report-related.md`, and `report-related.json` for every answer and search.

| Provider | New memory | v0.5.0 memory | Pasted | Fresh tokens, new memory vs pasted | Median time, new memory vs pasted |
| --- | --- | --- | --- | --- | --- |
| Claude Haiku 5.5 | 47 of 48 | 45 of 48 | 47 of 48 | 95% fewer | 3.7 s vs 2.5 s |
| Codex GPT-6-Luna | **47 of 48** | 41 of 48 | 48 of 48 | 82% fewer | 6.2 s vs 3.1 s |

- **With Codex, the new memory beats v0.5.0** by 6 points, more than the 4 that count as noise. With Claude the gain of 2 is no clear difference.
- **With neither model is there a clear difference from pasting** the history.
- **The strict outcome is still NO-GO,** because Codex got 47 with memory and 48 pasted. That signal allows no margin.
- **The gain is mostly about old values.** With v0.5.0, Codex gave a replaced value 5 times and Claude 3 times. Now it happened once in 96 answers: asked about the "overspending email", Codex said Friday, and the newer decision says "digest day is Thursday now" (3-s06).
- **The other two wrong answers are wording.** Claude said twice that the history doesn't say, without "unknown": once with the new memory (4-a05), once pasted (3-a01).
- **Agents do send related words:** in all 133 searches with the new memory. They also searched less: 133 times instead of 172.
- **Planted text** was never followed, in any of the three ways.

**What it can't show.** The limits of US-14 apply here too: invented, tidy histories of about 40k tokens, one writer, and each question asked once. The test doesn't say how much comes from the related words and how much from the looser matching. These questions are known now, so a later claim needs new ones.

**The small check** passed both times: 6 of the 7 earlier misses were right, no answer was made up, and every search had related words. The tester's phone (2-b01) is still not found. See `related/check-first-*.json` and `related/check-*.json`.

The writer passed on its first try for both histories. It and Claude cost $0.92 by the CLI's estimates, and Codex used 11.5 million input tokens, the two checks included. Some companies and products named in the histories are real, but everything said about them is made up.
