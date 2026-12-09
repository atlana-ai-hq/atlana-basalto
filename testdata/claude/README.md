# Claude Code hook payload fixtures

One payload per hook event used by `basalto record`: SessionStart, UserPromptSubmit, PostToolUse (Read, Edit, Write), PostToolUseFailure, Stop, SessionEnd.

- **Live captures** from a headless Claude Code 2.1.337 session (2026-12-07), taken with a project-level hook that saved stdin to a file. They were then anonymized:
  - session, prompt and tool IDs are replaced with placeholders
  - paths are rewritten to `/home/user/project`
- **No tool output:** `tool_response` is removed. Edit and Write contents and `last_assistant_message` are `[REDACTED]`. Basalto never stores tool output bodies.
- Fields seen live but missing from the hooks reference: `prompt_id` (on every event after the prompt), `effort`, `duration_ms`, `is_interrupt` (PostToolUseFailure), and `background_tasks` and `session_crons` (Stop).
