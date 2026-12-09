// Package eval is the US-5 mini-eval: it builds a Basalto corpus from
// Claude Code transcripts, asks each question with memory (Basalto MCP) and
// with the full context pasted, and scores the answers.
package eval

import (
	"bufio"
	"encoding/json"
	"io"
	"strings"
	"time"
)

// HookEvent is a Claude Code hook payload rebuilt from a transcript line,
// with the time the transcript recorded for it.
type HookEvent struct {
	TS      time.Time
	Payload []byte
}

type transcriptLine struct {
	Type        string    `json:"type"`
	SessionID   string    `json:"sessionId"`
	Cwd         string    `json:"cwd"`
	Timestamp   time.Time `json:"timestamp"`
	IsSidechain bool      `json:"isSidechain"`
	IsMeta      bool      `json:"isMeta"`
	PromptID    string    `json:"promptId"`
	Message     struct {
		Content json.RawMessage `json:"content"`
	} `json:"message"`
}

type block struct {
	Type      string          `json:"type"`
	Text      string          `json:"text"`
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	Input     json.RawMessage `json:"input"`
	ToolUseID string          `json:"tool_use_id"`
	IsError   bool            `json:"is_error"`
	Content   json.RawMessage `json:"content"`
}

// Transcript rebuilds the hook payloads Basalto would have recorded live:
// UserPromptSubmit for typed prompts, PostToolUse for tool calls and
// PostToolUseFailure for failed ones. Sidechains (subagents), injected
// context and command echoes are skipped, as hooks never see them as prompts.
func Transcript(r io.Reader) ([]HookEvent, error) {
	var out []HookEvent
	tools := map[string]block{} // tool_use id → the call
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 1<<20), 64<<20)
	for sc.Scan() {
		var l transcriptLine
		if json.Unmarshal(sc.Bytes(), &l) != nil || l.SessionID == "" || l.IsSidechain {
			continue
		}
		base := map[string]any{"session_id": l.SessionID, "cwd": l.Cwd}
		emit := func(event string, fields map[string]any) {
			p := map[string]any{"hook_event_name": event}
			for k, v := range base {
				p[k] = v
			}
			for k, v := range fields {
				p[k] = v
			}
			b, _ := json.Marshal(p)
			out = append(out, HookEvent{TS: l.Timestamp, Payload: b})
		}
		switch l.Type {
		case "user":
			if text, ok := promptText(l.Message.Content); ok && !l.IsMeta {
				emit("UserPromptSubmit", map[string]any{"prompt": text, "prompt_id": l.PromptID})
				continue
			}
			var blocks []block
			json.Unmarshal(l.Message.Content, &blocks)
			for _, b := range blocks {
				if b.Type != "tool_result" {
					continue
				}
				call, ok := tools[b.ToolUseID]
				if !ok {
					continue
				}
				f := map[string]any{"tool_name": call.Name, "tool_input": call.Input, "tool_use_id": b.ToolUseID}
				if b.IsError {
					f["error"] = resultText(b.Content)
					emit("PostToolUseFailure", f)
				} else {
					emit("PostToolUse", f)
				}
			}
		case "assistant":
			var blocks []block
			json.Unmarshal(l.Message.Content, &blocks)
			for _, b := range blocks {
				if b.Type == "tool_use" {
					tools[b.ID] = b
				}
			}
		}
	}
	return out, sc.Err()
}

// promptText returns what the person typed, or false for tool results and
// text the client injected (command echoes, reminders, continuation summaries).
func promptText(raw json.RawMessage) (string, bool) {
	var s string
	if json.Unmarshal(raw, &s) != nil {
		var blocks []block
		if json.Unmarshal(raw, &blocks) != nil {
			return "", false
		}
		var parts []string
		for _, b := range blocks {
			switch b.Type {
			case "text":
				parts = append(parts, b.Text)
			case "tool_result":
				return "", false
			}
		}
		s = strings.Join(parts, "\n")
	}
	s = strings.TrimSpace(s)
	if s == "" || strings.HasPrefix(s, "<") || strings.HasPrefix(s, "Caveat:") ||
		strings.HasPrefix(s, "This session is being continued") || strings.HasPrefix(s, "[Request interrupted") {
		return "", false
	}
	return s, true
}

func resultText(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var blocks []block
	json.Unmarshal(raw, &blocks)
	var parts []string
	for _, b := range blocks {
		if b.Type == "text" {
			parts = append(parts, b.Text)
		}
	}
	return strings.Join(parts, "\n")
}
