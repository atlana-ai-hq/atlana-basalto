# MCP client transcript

`claude_code_requests.jsonl` holds the requests Claude Code 2.1.337 sent to `basalto mcp`, recorded on 2026-12-07 through a wrapper that copied stdin to a file. The session ran in a throwaway project, and tool-use IDs are replaced with placeholders.

It shows the real handshake: a `server/discover` probe (we answer method-not-found and the client carries on), then `initialize` with protocol 2025-11-25, `notifications/initialized`, `tools/list`, and `search` then `read` calls carrying `_meta`.

`internal/mcp` replays it in tests.
