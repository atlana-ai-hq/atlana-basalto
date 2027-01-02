package eval

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"sync"
)

// Call is one Basalto tool call that an agent made while it answered (US-15).
type Call struct {
	Tool string
	Args json.RawMessage `json:",omitempty"`
}

// Related reports whether a search came with related words.
func (c Call) Related() bool {
	var a struct {
		Related []string `json:"related"`
	}
	return json.Unmarshal(c.Args, &a) == nil && len(a.Related) > 0
}

// Tap runs an MCP server between an agent and its stdin and stdout, unchanged,
// and appends each tool call to a file. It works the same for every agent and
// every version of Basalto.
func Tap(ctx context.Context, logPath string, command []string, in io.Reader, out, errw io.Writer) error {
	log, err := os.OpenFile(logPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer log.Close()
	cmd := exec.CommandContext(ctx, command[0], command[1:]...)
	cmd.Stdout, cmd.Stderr = out, errw
	pipe, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	var once sync.Once
	stop := func() { once.Do(func() { pipe.Close() }) }
	go func() {
		defer stop()
		r := bufio.NewReader(in)
		for {
			line, err := r.ReadBytes('\n')
			if len(line) > 0 {
				logCall(log, line)
				if _, werr := pipe.Write(line); werr != nil {
					return
				}
			}
			if err != nil {
				return
			}
		}
	}()
	return cmd.Wait()
}

func logCall(w io.Writer, line []byte) {
	var m struct {
		Method string `json:"method"`
		Params struct {
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
		} `json:"params"`
	}
	if json.Unmarshal(line, &m) != nil || m.Method != "tools/call" {
		return
	}
	b, _ := json.Marshal(Call{m.Params.Name, m.Params.Arguments})
	w.Write(append(b, '\n'))
}

// callsFile is where Tap logs, in the work folder of a run.
const callsFile = "calls.jsonl"

// readCalls returns what Tap logged; none when the agent called no tool.
func readCalls(path string) ([]Call, error) {
	raw, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []Call
	for _, l := range bytes.Split(bytes.TrimSpace(raw), []byte("\n")) {
		if len(l) == 0 {
			continue
		}
		var c Call
		if err := json.Unmarshal(l, &c); err != nil {
			return nil, fmt.Errorf("%s: %v", path, err)
		}
		out = append(out, c)
	}
	return out, nil
}

// server is the MCP server command for a condition: the binary under test, or
// the one before it, behind Tap when tap is set.
func server(cond Condition, basalto, before, tap, log string) []string {
	bin := basalto
	if cond == Before {
		bin = before
	}
	if bin == "" {
		bin = "basalto"
	}
	cmd := []string{bin, "mcp", "--write", "shared", "--read", "shared"}
	if tap != "" {
		cmd = append([]string{tap, "tap", "--log", log, "--"}, cmd...)
	}
	return cmd
}
