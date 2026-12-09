package cli

import (
	"context"
	"flag"
	"fmt"
	"io"
	"strings"

	"github.com/atlana-ai-hq/atlana-basalto/internal/moons"
)

// stringList is a repeatable flag.
type stringList []string

func (l *stringList) String() string     { return strings.Join(*l, ",") }
func (l *stringList) Set(v string) error { *l = append(*l, v); return nil }

// runImport: basalto import moons [--root <.moons dir>]...
func runImport(args []string, _ io.Reader, stdout, stderr io.Writer) int {
	if len(args) == 0 || args[0] != "moons" {
		fmt.Fprintln(stderr, "usage: basalto import moons [--root <dir>]... (default ./.moons)")
		return ExitUsage
	}
	fs := flag.NewFlagSet("import moons", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var roots stringList
	fs.Var(&roots, "root", "a Moons folder with moons/ and state/ (repeatable; default ./.moons)")
	if err := fs.Parse(args[1:]); err != nil {
		return ExitUsage
	}
	if len(roots) == 0 {
		roots = stringList{".moons"}
	}
	im := &moons.Importer{DBPath: DBPath()}
	code := ExitOK
	for _, root := range roots {
		rep, err := im.Import(context.Background(), root)
		for _, w := range rep.Warnings {
			fmt.Fprintf(stderr, "warning: %s\n", w)
		}
		if err != nil {
			fmt.Fprintf(stderr, "basalto import moons: %s: %v\n", root, err)
			code = 1
			continue
		}
		fmt.Fprintf(stdout, "%s: %d line(s) read, %d imported, %d duplicate(s), %d skipped\n",
			root, rep.Lines, rep.Imported, rep.Duplicates, rep.Skipped)
	}
	return code
}
