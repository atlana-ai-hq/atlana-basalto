package cli

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/atlana-ai-hq/atlana-basalto/internal/atlana"
	"github.com/atlana-ai-hq/atlana-basalto/internal/claude"
	"github.com/atlana-ai-hq/atlana-basalto/internal/project"
	"github.com/atlana-ai-hq/atlana-basalto/internal/recorder"
	"github.com/atlana-ai-hq/atlana-basalto/internal/redact"
)

// RecordTimeout bounds one hook invocation; past it the hook gives up silently.
const RecordTimeout = 2 * time.Second

// DBPath is $BASALTO_DB, else ~/.basalto/basalto.db.
func DBPath() string {
	if p := os.Getenv("BASALTO_DB"); p != "" {
		return p
	}
	home, err := os.UserHomeDir()
	if err != nil {
		home = "."
	}
	return filepath.Join(home, ".basalto", "basalto.db")
}

// abs makes a folder given as a flag absolute.
func abs(dir string) string {
	if a, err := filepath.Abs(dir); err == nil && dir != "" {
		return a
	}
	return dir
}

func newRecorder() *recorder.Recorder {
	return recorder.New(DBPath(), os.Getenv("BASALTO_NAMESPACE"))
}

func debugf(stderr io.Writer, format string, a ...any) {
	if os.Getenv("BASALTO_DEBUG") != "" {
		fmt.Fprintf(stderr, "basalto record: "+format+"\n", a...)
	}
}

// runRecord is the hook entry point. It fails open: whatever happens it
// exits 0 so the agent is never blocked (ADR 10). Exit code 2 is never used.
func runRecord(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	if len(args) > 0 && args[0] == "decision" {
		return runDecision(args[1:], stdin, stdout, stderr)
	}
	// --input atlana: Atlana's normalized event, any agent (default: Claude
	// Code's raw payload). Unknown flags are ignored: never block the agent.
	input := "claude"
	if len(args) >= 2 && args[0] == "--input" {
		input = args[1]
	} else if len(args) == 1 && strings.HasPrefix(args[0], "--input=") {
		input = strings.TrimPrefix(args[0], "--input=")
	}
	ctx, cancel := context.WithTimeout(context.Background(), RecordTimeout)
	defer cancel()
	raw, err := io.ReadAll(io.LimitReader(stdin, 4<<20))
	if err != nil {
		debugf(stderr, "read stdin: %v", err)
		return ExitOK
	}
	rc := newRecorder()
	var res recorder.Result
	if input == "atlana" {
		res, err = rc.RecordAtlana(ctx, raw)
	} else {
		res, err = rc.RecordHook(ctx, raw)
	}
	if err != nil {
		malformed := strings.Contains(err.Error(), claude.ErrMalformed.Error()) || strings.Contains(err.Error(), atlana.ErrMalformed.Error())
		if !malformed || os.Getenv("BASALTO_DEBUG") != "" {
			debugf(stderr, "%v", err)
		}
		return ExitOK
	}
	debugf(stderr, "%+v", res)
	return ExitOK
}

// runDecision: basalto record decision --session <id> [--agent claude] <text...>
// [--key k] [--project dir | --global]
// (text from stdin when no args). Called by people or agents, not hooks.
func runDecision(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("record decision", flag.ContinueOnError)
	fs.SetOutput(stderr)
	session := fs.String("session", os.Getenv("CLAUDE_SESSION_ID"), "session id (default $CLAUDE_SESSION_ID)")
	agent := fs.String("agent", claude.Agent, "agent that owns the session (ignored without --session)")
	key := fs.String("key", "", "what the decision sets, e.g. brand.color; a newer decision with the same key replaces it")
	cwd, _ := os.Getwd()
	folder := fs.String("project", cwd, "a folder of the project the decision belongs to")
	global := fs.Bool("global", false, "the decision applies to every project")
	if err := fs.Parse(args); err != nil {
		return ExitUsage
	}
	text := strings.Join(fs.Args(), " ")
	if text == "" {
		b, _ := io.ReadAll(io.LimitReader(stdin, 1<<20))
		text = string(b)
	}
	ctx, cancel := context.WithTimeout(context.Background(), RecordTimeout)
	defer cancel()
	place, where := project.Root(abs(*folder)), " for every project (this folder has no project)"
	if *global {
		place, where = recorder.Global, " for every project"
	} else if place != "" {
		where = " for " + redact.Display(filepath.Base(place))
	}
	res, err := newRecorder().RecordDecision(ctx, *agent, *session, place, *key, text)
	if err != nil {
		fmt.Fprintf(stderr, "basalto record decision: %v\n", err)
		return 1
	}
	switch {
	case res.Inserted > 0:
		fmt.Fprintln(stdout, "decision recorded"+where)
	case res.Spooled > 0:
		fmt.Fprintln(stdout, "decision spooled (database busy)")
	default:
		fmt.Fprintln(stdout, "decision already recorded")
	}
	return ExitOK
}
