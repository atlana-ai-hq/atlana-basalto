package cli

import (
	"context"
	"flag"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/atlana-ai-hq/atlana-basalto/internal/mcp"
	"github.com/atlana-ai-hq/atlana-basalto/internal/scope"
	"github.com/atlana-ai-hq/atlana-basalto/internal/store"
)

// runRecall: basalto recall [--write ns] [--read ns,...] [--limit n] [--max-tokens n] [--terms words] [message]
// Prints snippets related to the message (read from stdin when no argument),
// labeled untrusted, or nothing. For clients that can't call MCP tools
// (Moons' chat-only providers). Read-only and scoped like mcp; it never
// fails loudly: errors go to stderr with exit 0 and no output.
func runRecall(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("recall", flag.ContinueOnError)
	fs.SetOutput(stderr)
	write := fs.String("write", scope.Shared, "the caller's namespace (also readable)")
	read := fs.String("read", "", "extra namespaces to read, comma-separated")
	limit := fs.Int("limit", 5, "max snippets (max 20)")
	maxTok := fs.Int("max-tokens", 800, "token budget (max 4000)")
	terms := fs.String("terms", "", "search words written by the caller's model for the message, searched first (US-13)")
	if err := fs.Parse(args); err != nil {
		return ExitUsage
	}
	sc, err := scope.Parse(*write, *read)
	if err != nil {
		fmt.Fprintf(stderr, "basalto recall: %v\n", err)
		return ExitUsage
	}
	msg := strings.Join(fs.Args(), " ")
	if msg == "" {
		b, _ := io.ReadAll(io.LimitReader(stdin, 64<<10))
		msg = string(b)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	st, err := store.OpenReadOnly(ctx, DBPath())
	if err != nil {
		if !isNotExist(err) {
			fmt.Fprintf(stderr, "basalto recall: open %s: %v\n", DBPath(), err)
		}
		return ExitOK
	}
	defer st.Close()
	srv := &mcp.Server{Store: st, Scope: sc, Version: version()}
	out, err := srv.Recall(ctx, msg, *limit, *maxTok, *terms)
	if err != nil {
		fmt.Fprintf(stderr, "basalto recall: %v\n", err)
		return ExitOK
	}
	if out != "" {
		fmt.Fprintln(stdout, out)
	}
	return ExitOK
}
