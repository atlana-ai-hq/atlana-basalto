package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"

	"github.com/atlana-ai-hq/atlana-basalto/internal/mcp"
	"github.com/atlana-ai-hq/atlana-basalto/internal/scope"
	"github.com/atlana-ai-hq/atlana-basalto/internal/store"
)

// runMCP: basalto mcp [--write <ns>] [--read <ns,...>] — stdio only.
func runMCP(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("mcp", flag.ContinueOnError)
	fs.SetOutput(stderr)
	write := fs.String("write", scope.Shared, "namespace this agent writes to (also readable)")
	read := fs.String("read", "", "extra namespaces to read, comma-separated")
	brief := fs.Bool("brief", false, "add a brief of recent work to the server instructions (working memory)")
	if err := fs.Parse(args); err != nil {
		return ExitUsage
	}
	sc, err := scope.Parse(*write, *read)
	if err != nil {
		fmt.Fprintf(stderr, "basalto mcp: %v\n", err)
		return ExitUsage
	}
	ctx := context.Background()
	st, err := store.OpenReadOnly(ctx, DBPath())
	if err != nil && !isNotExist(err) {
		fmt.Fprintf(stderr, "basalto mcp: open %s: %v\n", DBPath(), err)
		return 1
	}
	if st != nil {
		defer st.Close()
	}
	// Clients start the server in the project's folder. In one that says
	// nothing about a project, facts covers all of them.
	cwd, _ := os.Getwd()
	srv := &mcp.Server{Store: st, Scope: sc, Version: version(), WithBrief: *brief, Project: cwd}
	if *brief {
		srv.BriefProject = cwd
	}
	if err := srv.Serve(ctx, stdin, stdout); err != nil {
		fmt.Fprintf(stderr, "basalto mcp: %v\n", err)
		return 1
	}
	return ExitOK
}

func isNotExist(err error) bool { return errors.Is(err, fs.ErrNotExist) }
