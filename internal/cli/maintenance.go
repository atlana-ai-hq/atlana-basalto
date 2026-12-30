package cli

import (
	"context"
	"flag"
	"fmt"
	"io"
	"path/filepath"

	"github.com/atlana-ai-hq/atlana-basalto/internal/doctor"
	"github.com/atlana-ai-hq/atlana-basalto/internal/recorder"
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
	// Spooled events would come back with the next record, so they go into the
	// log first and the same rules remove them.
	rc := recorder.New(DBPath(), "")
	if _, err := rc.Drain(ctx, st); err != nil {
		fmt.Fprintf(stderr, "basalto purge: drain the spool: %v\n", err)
		return 1
	}
	res, err := st.Purge(ctx, store.PurgeOptions{Namespace: *ns, All: *all})
	if err != nil {
		fmt.Fprintf(stderr, "basalto purge: %v\n", err)
		return 1
	}
	fmt.Fprintf(stdout, "purged %d session(s), %d event(s)\n", res.Sessions, res.Events)
	sp, err := recorder.ReadSpool(rc.SpoolDir)
	if err != nil {
		fmt.Fprintf(stderr, "basalto purge: read the spool: %v\n", err)
		return 1
	}
	if n := sp.Waiting + sp.Busy + sp.Interrupted; n > 0 {
		fmt.Fprintf(stderr, "basalto purge: %d spooled batch(es) in use were not purged; run it again in a minute\n", n)
	}
	if sp.Bad > 0 {
		fmt.Fprintf(stderr, "basalto purge: %d unreadable spool file(s) were not purged; they may hold recorded text: delete %s\n",
			sp.Bad, filepath.Join(rc.SpoolDir, "*.bad"))
	}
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
