// Package claude turns Claude Code hook payloads into Basalto records.
// It keeps only prompts, touched files, errors and session boundaries;
// tool output (tool_response) is never read into a record.
package claude

import (
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/atlana-ai-hq/atlana-basalto/internal/redact"
	"github.com/atlana-ai-hq/atlana-basalto/internal/store"
)

// Agent is the agent name stored on sessions.
const Agent = "claude"

type payload struct {
	SessionID string          `json:"session_id"`
	Cwd       string          `json:"cwd"`
	Event     string          `json:"hook_event_name"`
	Source    string          `json:"source"`
	Reason    string          `json:"reason"`
	Prompt    string          `json:"prompt"`
	ToolName  string          `json:"tool_name"`
	ToolInput json.RawMessage `json:"tool_input"`
	ToolUseID string          `json:"tool_use_id"`
	PromptID  string          `json:"prompt_id"`
	Error     string          `json:"error"`
	Interrupt bool            `json:"is_interrupt"`
}

type toolInput struct {
	FilePath     string `json:"file_path"`
	NotebookPath string `json:"notebook_path"`
	Path         string `json:"path"` // Grep, Glob
}

var fileOps = map[string]string{
	"Read": "read", "Edit": "edit", "MultiEdit": "edit", "NotebookEdit": "edit", "Write": "write",
}

// ErrMalformed means the payload is not a usable Claude Code hook payload.
var ErrMalformed = errors.New("malformed hook payload")

// Normalize maps one hook payload to zero or one record. Records are NOT
// yet redacted and carry no namespace or dedupe key: the recorder adds them.
// Hooks carry no timestamp, so now stamps the event.
func Normalize(raw []byte, now time.Time) ([]store.Record, error) {
	var p payload
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrMalformed, err)
	}
	if p.SessionID == "" || p.Event == "" {
		return nil, fmt.Errorf("%w: missing session_id or hook_event_name", ErrMalformed)
	}
	r := store.Record{
		Agent:       Agent,
		Source:      "hook",
		SessionExt:  p.SessionID,
		ProjectPath: p.Cwd,
		TS:          now.UTC().Format(time.RFC3339Nano),
	}
	meta := map[string]string{"hook": p.Event}
	if p.ToolUseID != "" {
		meta["tool_use_id"] = p.ToolUseID
	}
	if p.PromptID != "" {
		meta["prompt_id"] = p.PromptID
	}

	switch p.Event {
	case "SessionStart":
		r.Kind, r.Text = "session_start", p.Source
	case "SessionEnd":
		r.Kind, r.Text = "session_end", p.Reason
	case "UserPromptSubmit":
		if p.Prompt == "" {
			return nil, nil
		}
		r.Kind, r.Text = "prompt", p.Prompt
	case "PostToolUse":
		op, ok := fileOps[p.ToolName]
		if !ok {
			return nil, nil
		}
		var in toolInput
		json.Unmarshal(p.ToolInput, &in)
		path := in.FilePath
		if path == "" {
			path = in.NotebookPath
		}
		if path == "" {
			return nil, nil
		}
		r.Kind, r.ToolName, r.Text = "file_touch", p.ToolName, path
		r.Files = []store.File{{Path: path, Op: op}}
	case "PostToolUseFailure":
		if p.Error == "" {
			return nil, nil
		}
		var in toolInput
		json.Unmarshal(p.ToolInput, &in)
		if redact.DeniedPath(in.FilePath) || redact.DeniedPath(in.Path) {
			p.Error = redact.DeniedMessage
		}
		r.Kind, r.ToolName, r.Text = "error", p.ToolName, p.Error
		r.Error = &store.ErrorInfo{ToolName: p.ToolName, ExitCode: exitCode(p.Error), Message: p.Error}
		if p.Interrupt {
			meta["interrupt"] = "true"
		}
	default: // Stop, Notification, PreToolUse, ...: not recorded
		return nil, nil
	}
	b, _ := json.Marshal(meta)
	r.Payload = string(b)
	return []store.Record{r}, nil
}

func exitCode(msg string) *int {
	var n int
	if _, err := fmt.Sscanf(msg, "Exit code %d", &n); err == nil {
		return &n
	}
	return nil
}
