// Package atlana turns Atlana's normalized hook event (atlana ADR 0022) into
// Basalto records, so one parser covers every agent Atlana wires hooks for.
// Like the Claude path, it keeps only prompts, touched files, errors and
// session boundaries; the normalized event never carries tool output.
package atlana

import (
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"time"

	"github.com/atlana-ai-hq/atlana-basalto/internal/redact"
	"github.com/atlana-ai-hq/atlana-basalto/internal/store"
)

// Event is atlana's normalized hook JSON (hookrun.Event).
type Event struct {
	Event     string `json:"event"`
	Agent     string `json:"agent"`
	Tool      string `json:"tool"`
	Path      string `json:"path"`
	Command   string `json:"command"`
	Prompt    string `json:"prompt"`
	Cwd       string `json:"cwd"`
	SessionID string `json:"session_id"`
	TS        string `json:"ts"`
	ToolName  string `json:"tool_name"`
	Outcome   string `json:"outcome"`
	ExitCode  *int   `json:"exit_code"`
	Error     string `json:"error"`
}

// ErrMalformed means the input is not a usable normalized event.
var ErrMalformed = errors.New("malformed atlana hook event")

var fileOps = map[string]string{"read": "read", "edit": "edit", "write": "write"}

// Normalize maps one event to zero or one record (not yet redacted). When
// the agent sends no session id, events are grouped per agent, folder and
// day. The ordinal (for dedupe) is the agent's timestamp, else now to the
// second: a re-delivered event collapses, the same prompt typed again later
// is kept.
func Normalize(raw []byte, now time.Time) ([]store.Record, error) {
	var e Event
	if err := json.Unmarshal(raw, &e); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrMalformed, err)
	}
	if e.Event == "" || e.Agent == "" {
		return nil, fmt.Errorf("%w: missing event or agent", ErrMalformed)
	}
	ts := now.UTC()
	if t, err := time.Parse(time.RFC3339Nano, e.TS); err == nil {
		ts = t.UTC()
	}
	session := e.SessionID
	if session == "" {
		session = fmt.Sprintf("%s:%s:%s", e.Agent, e.Cwd, ts.Format("2006-01-02"))
	}
	ordinal := e.TS
	if ordinal == "" {
		ordinal = now.UTC().Truncate(time.Second).Format(time.RFC3339)
	}
	r := store.Record{Agent: e.Agent, Source: "hook", SessionExt: session, ProjectPath: e.Cwd, TS: ts.Format(time.RFC3339Nano)}
	meta := map[string]string{"hook": e.Event, "input": "atlana", "ordinal": ordinal}
	switch e.Event {
	case "session_start":
		r.Kind = "session_start"
	case "session_end":
		r.Kind = "session_end"
	case "prompt_submit":
		if e.Prompt == "" {
			return nil, nil
		}
		r.Kind, r.Text = "prompt", e.Prompt
	case "post_tool":
		op, ok := fileOps[e.Tool]
		if !ok || e.Path == "" {
			return nil, nil
		}
		path := e.Path
		if !filepath.IsAbs(path) && e.Cwd != "" {
			path = filepath.Join(e.Cwd, filepath.FromSlash(path))
		}
		r.Kind, r.ToolName, r.Text = "file_touch", toolName(e), path
		r.Files = []store.File{{Path: path, Op: op}}
	case "post_tool_failure":
		if e.Error == "" {
			return nil, nil
		}
		if redact.DeniedPath(e.Path) {
			e.Error = redact.DeniedMessage
		}
		r.Kind, r.ToolName, r.Text = "error", toolName(e), e.Error
		r.Error = &store.ErrorInfo{ToolName: toolName(e), ExitCode: e.ExitCode, Message: e.Error}
	default: // pre_tool, stop, ...: not recorded
		return nil, nil
	}
	b, _ := json.Marshal(meta)
	r.Payload = string(b)
	return []store.Record{r}, nil
}

func toolName(e Event) string {
	if e.ToolName != "" {
		return e.ToolName
	}
	return e.Tool
}
