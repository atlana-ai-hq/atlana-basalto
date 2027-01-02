// Package cli dispatches basalto subcommands.
package cli

import (
	"fmt"
	"io"
	"sort"
)

// Exit codes. record must never exit 2 (a Claude Code hook would block).
const (
	ExitOK    = 0
	ExitUsage = 64
)

type command struct {
	summary string
	run     func(args []string, stdin io.Reader, stdout, stderr io.Writer) int
}

var commands = map[string]command{
	"record":  {"Record a hook payload from stdin (or: record decision <text>)", runRecord},
	"import":  {"Import Moons logs incrementally (import moons [--root <dir>])", runImport},
	"brief":   {"Print a brief of recent work for the start of a session", runBrief},
	"mcp":     {"Serve the scoped, read-only MCP server on stdio", runMCP},
	"recall":  {"Print snippets related to a message, for clients without MCP tools", runRecall},
	"suggest": {"List repeated error→fix patterns; --draft writes a skill draft (never installs)", runSuggest},
	"doctor":  {"Check the log's health (secrets, permissions, spool)", runDoctor},
	"purge":   {"Remove old sessions, or what --session, --event or --namespace --all names (--dry-run, --set-retention)", runPurge},
	"version": {"Print the version", runVersion},
}

// Run executes basalto with args (without the program name) and returns the exit code.
func Run(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		usage(stderr)
		return ExitUsage
	}
	switch args[0] {
	case "-h", "--help", "help":
		usage(stdout)
		return ExitOK
	case "--version":
		return runVersion(nil, stdin, stdout, stderr)
	}
	cmd, ok := commands[args[0]]
	if !ok {
		fmt.Fprintf(stderr, "basalto: unknown command %q\n\n", args[0])
		usage(stderr)
		return ExitUsage
	}
	return cmd.run(args[1:], stdin, stdout, stderr)
}

// Names returns the subcommand names in sorted order.
func Names() []string {
	names := make([]string, 0, len(commands))
	for n := range commands {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}

func usage(w io.Writer) {
	fmt.Fprintln(w, "Usage: basalto <command> [args]")
	fmt.Fprintln(w, "\nCommands:")
	for _, n := range Names() {
		fmt.Fprintf(w, "  %-8s %s\n", n, commands[n].summary)
	}
}
