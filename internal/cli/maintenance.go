package cli

import (
	"context"
	"flag"
	"fmt"
	"io"

	"github.com/atlana-ai-hq/atlana-basalto/internal/doctor"
	"github.com/atlana-ai-hq/atlana-basalto/internal/store"
)

// ExitFindings is doctor's exit code when it found problems.
const ExitFindings = 1

// runPurge: basalto purge [--namespace <ns>] [--all] | --set-retention <days> [--namespace <ns>]
func runPurge(args []string, _ io.Reader, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("purge", flag.ContinueOnError)
	fs.SetOutput(stderr)
	ns := fs.String("namespace", "", "limit to this namespace")
	all := fs.Bool("all", false, "remove every session of --namespace, whatever its age")
	setDays := fs.Int("set-retention", 0, "set retention days (for --namespace, else the global default) and exit")
	if err := fs.Parse(args); err != nil {
		return ExitUsage
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(stderr, "basalto purge: unexpected argument %q\n", fs.Arg(0))
		return ExitUsage
	}
	if *all && *ns == "" {
		fmt.Fprintln(stderr, "basalto purge: --all needs --namespace")
		return ExitUsage
	}
	ctx := context.Background()
	st, err := store.Open(ctx, DBPath())
	if err != nil {
		fmt.Fprintf(stderr, "basalto purge: %v\n", err)
		return 1
	}
	defer st.Close()
	if *setDays != 0 {
		if err := st.SetRetention(ctx, *ns, *setDays); err != nil {
			fmt.Fprintf(stderr, "basalto purge: %v\n", err)
			return ExitUsage
		}
		target := *ns
		if target == "" {
			target = "global default"
		}
		fmt.Fprintf(stdout, "retention for %s: %d days\n", target, *setDays)
		return ExitOK
	}
	res, err := st.Purge(ctx, store.PurgeOptions{Namespace: *ns, All: *all})
	if err != nil {
		fmt.Fprintf(stderr, "basalto purge: %v\n", err)
		return 1
	}
	fmt.Fprintf(stdout, "purged %d session(s), %d event(s)\n", res.Sessions, res.Events)
	return ExitOK
}

// runDoctor: basalto doctor — exits 1 when it finds problems.
func runDoctor(args []string, _ io.Reader, stdout, stderr io.Writer) int {
	if len(args) > 0 {
		fmt.Fprintf(stderr, "basalto doctor: unexpected argument %q\n", args[0])
		return ExitUsage
	}
	findings, err := doctor.Run(context.Background(), DBPath())
	for _, f := range findings {
		fmt.Fprintln(stdout, f)
	}
	if err != nil {
		fmt.Fprintf(stderr, "basalto doctor: %v\n", err)
		return ExitFindings
	}
	if len(findings) > 0 {
		return ExitFindings
	}
	fmt.Fprintf(stdout, "ok: %s\n", DBPath())
	return ExitOK
}
