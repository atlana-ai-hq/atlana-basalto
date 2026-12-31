package cli

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/atlana-ai-hq/atlana-basalto/internal/mcp"
	"github.com/atlana-ai-hq/atlana-basalto/internal/scope"
	"github.com/atlana-ai-hq/atlana-basalto/internal/store"
)

// runBrief: basalto brief [--write ns] [--read ns,...] [--project dir] [--max-tokens n]
// Prints the session-start brief (working memory), or nothing. Like recall
// it is read-only, scoped and always exits 0.
func runBrief(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("brief", flag.ContinueOnError)
	fs.SetOutput(stderr)
	write := fs.String("write", scope.Shared, "the caller's namespace (also readable)")
	read := fs.String("read", "", "extra namespaces to read, comma-separated")
	cwd, _ := os.Getwd()
	project := fs.String("project", cwd, "show this folder's project: its decisions, and its sessions first")
	maxTok := fs.Int("max-tokens", mcp.DefaultBriefTokens, "token budget (max 4000)")
	if err := fs.Parse(args); err != nil {
		return ExitUsage
	}
	sc, err := scope.Parse(*write, *read)
	if err != nil {
		fmt.Fprintf(stderr, "basalto brief: %v\n", err)
		return ExitUsage
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	st, err := store.OpenReadOnly(ctx, DBPath())
	if err != nil {
		if !isNotExist(err) {
			fmt.Fprintf(stderr, "basalto brief: open %s: %v\n", DBPath(), err)
		}
		return ExitOK
	}
	defer st.Close()
	out, err := (&mcp.Server{Store: st, Scope: sc}).Brief(ctx, abs(*project), *maxTok)
	if err != nil {
		fmt.Fprintf(stderr, "basalto brief: %v\n", err)
		return ExitOK
	}
	if out != "" {
		fmt.Fprintln(stdout, out)
	}
	return ExitOK
}
