# 17. Local models call the memory tools; recall is the fallback

**Status:** accepted (Celo, 08/12)
**Story:** US-13 (ADR 16 is reserved for semantic and procedural memory)

## Context
In the US-10 eval (08/12), Claude and Codex search Basalto with tools and scored 100% with memory. qwen3:8b got recall snippets in its prompt (US-8) and scored 29%, below the 46% it scored with the history pasted. Having the model write search terms first didn't change that.

Recall makes one word search. It can't find an event the question shares no words with, such as "pin the Station release" for "`ATLANA_REF` to `v0.1.19`". Tool-calling models get there by searching again and reading around what they find. qwen3 and other local models support tool calling in Ollama.

## Decision
- **Local models get the MCP tools.** Moons' local driver (Ollama, LM Studio, llama.cpp, vLLM) passes the approved MCP servers to the model through the OpenAI-compatible tool-calling API, at most 6 rounds a turn. If the model rejects tools, the moon falls back to recall for the rest of the session.
- **Search widens when nothing matches.** When no event has every word, `search` shows events with any of them and says so. Small models search with whole phrases; with all words required, every search came back empty (17% in the first tools run).
- **`read` and `session_summary` accept looser citations.** They also take "session:12", "session 12", "12" and "[12:5]", forms small models copy from the tool description.
- **Local models are judged on accuracy and latency, not tokens.** Local tokens cost nothing, and the token rule exists to save money. Each tool round re-sends the conversation, so tools use about twice the tokens of a pasted history cut to the model's context window.
- **`recall --terms` stays** for callers that write their own terms. It is not used by default.

## Result (qwen3:8b, 12 harder questions)
| | Accuracy | Median latency | Tokens |
| --- | --- | --- | --- |
| Memory with tools | 50% | 10 s | 100.7k |
| Pasted history (cut at 8k) | 46% | 22 s | 50.8k |
| Recall in prompt | 29% | 4 s | 10.7k |

## Consequences
- Moons local moons now report memory `via tools` in `moons memory`.
- A tool turn is not streamed: its reply arrives whole.
- Recall stays as the path for API drivers without tool calling, and for models that reject tools.
