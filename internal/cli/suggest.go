package cli

import (
	"context"
	"flag"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/atlana-ai-hq/atlana-basalto/internal/mcp"
	"github.com/atlana-ai-hq/atlana-basalto/internal/procedure"
	"github.com/atlana-ai-hq/atlana-basalto/internal/scope"
	"github.com/atlana-ai-hq/atlana-basalto/internal/store"
)

// runSuggest lists repeated error→fix patterns and, with --draft, writes a
// skill draft. It never installs anything (ADR 16).
func runSuggest(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("suggest", flag.ContinueOnError)
	fs.SetOutput(stderr)
	write := fs.String("write", scope.Shared, "the caller's namespace (also readable)")
	read := fs.String("read", "", "extra namespaces to read, comma-separated")
	minSessions := fs.Int("min-sessions", 2, "a pattern must be fixed in at least this many sessions")
	minShared := fs.Int("min-shared", 1, "fixes must share at least this many edited files")
	draft := fs.Int("draft", 0, "write a skill draft for pattern number N (from the list)")
	out := fs.String("out", "", "folder for the draft (required with --draft)")
	if err := fs.Parse(args); err != nil {
		return ExitUsage
	}
	if *draft > 0 && *out == "" {
		fmt.Fprintln(stderr, "basalto suggest: --draft needs --out <folder>")
		return ExitUsage
	}
	sc, err := scope.Parse(*write, *read)
	if err != nil {
		fmt.Fprintf(stderr, "basalto suggest: %v\n", err)
		return ExitUsage
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	st, err := store.OpenReadOnly(ctx, DBPath())
	if err != nil {
		if isNotExist(err) {
			fmt.Fprintln(stdout, "No history yet.")
			return ExitOK
		}
		fmt.Fprintf(stderr, "basalto suggest: open %s: %v\n", DBPath(), err)
		return 1
	}
	defer st.Close()
	in, sargs := sc.SQL()
	ps, err := procedure.Find(ctx, st.DB, in, sargs, procedure.Options{MinSessions: *minSessions, MinShared: *minShared})
	if err != nil {
		fmt.Fprintf(stderr, "basalto suggest: %v\n", err)
		return 1
	}
	if *draft > 0 {
		if *draft > len(ps) {
			fmt.Fprintf(stderr, "basalto suggest: no pattern %d (%d found)\n", *draft, len(ps))
			return ExitUsage
		}
		path, err := procedure.WriteDraft(*out, ps[*draft-1])
		if err != nil {
			fmt.Fprintf(stderr, "basalto suggest: %v\n", err)
			return 1
		}
		fmt.Fprintf(stdout, "Draft written to %s\nReview and edit it, then add it to a pack and install it with Station (e.g. atlana-create-skill). Basalto installs nothing.\n", path)
		return ExitOK
	}
	fmt.Fprintln(stdout, mcp.Untrusted)
	if len(ps) == 0 {
		fmt.Fprintf(stdout, "No repeated error→fix patterns (an error fixed in ≥ %d sessions with ≥ %d shared edited file).\n", *minSessions, *minShared)
		return ExitOK
	}
	fmt.Fprintf(stdout, "%d pattern(s), most sessions first. Draft one with --draft N --out <folder>.\n", len(ps))
	for i, p := range ps {
		var cites []string
		for _, f := range p.Fixes {
			cites = append(cites, f.Error.String())
		}
		fmt.Fprintf(stdout, "\n%d. %s\n   fixed in %d sessions (%s); unfixed in %d\n   shared files: %s\n",
			i+1, p.Signature, len(p.Fixes), strings.Join(cites, " "), p.Unfixed, strings.Join(p.Shared, ", "))
	}
	return ExitOK
}
