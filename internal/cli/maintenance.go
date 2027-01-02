package cli

import (
	"context"
	"flag"
	"fmt"
	"io"
	"path/filepath"

	"github.com/atlana-ai-hq/atlana-basalto/internal/doctor"
	"github.com/atlana-ai-hq/atlana-basalto/internal/recorder"
	"github.com/atlana-ai-hq/atlana-basalto/internal/redact"
	"github.com/atlana-ai-hq/atlana-basalto/internal/store"
)

// ExitFindings is doctor's exit code when it found problems.
const ExitFindings = 1

// runPurge: basalto purge [--namespace <ns>] [--all] [--dry-run]
// | (--session <n> | --event <n:seq>)... [--dry-run]
// | --set-retention <days> [--namespace <ns>]
func runPurge(args []string, _ io.Reader, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("purge", flag.ContinueOnError)
	fs.SetOutput(stderr)
	ns := fs.String("namespace", "", "limit to this namespace")
	all := fs.Bool("all", false, "remove every session of --namespace, whatever its age")
	var sessions, events stringList
	fs.Var(&sessions, "session", "remove this session, by the number before the colon in a citation (repeatable)")
	fs.Var(&events, "event", "remove this event, by its citation, such as 12:5 (repeatable)")
	dry := fs.Bool("dry-run", false, "show what would be removed, and remove nothing")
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
	var targets []store.Target
	for _, l := range []struct {
		args  []string
		parse func(string) (store.Target, error)
	}{{sessions, store.ParseSession}, {events, store.ParseEvent}} {
		for _, a := range l.args {
			t, err := l.parse(a)
			if err != nil {
				fmt.Fprintf(stderr, "basalto purge: %v\n", err)
				return ExitUsage
			}
			targets = append(targets, t)
		}
	}
	if len(targets) > 0 && (*ns != "" || *all || *setDays != 0) {
		fmt.Fprintln(stderr, "basalto purge: --session and --event can't be combined with --namespace, --all or --set-retention")
		return ExitUsage
	}
	if *dry && *setDays != 0 {
		fmt.Fprintln(stderr, "basalto purge: --set-retention removes nothing, so it takes no --dry-run")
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
	res, err := st.Purge(ctx, store.PurgeOptions{Namespace: *ns, All: *all, Targets: targets, DryRun: *dry})
	if err != nil {
		fmt.Fprintf(stderr, "basalto purge: %v\n", err)
		return 1
	}
	code := ExitOK
	describeRemoved(stdout, stderr, res.Removed)
	if *dry {
		fmt.Fprintf(stdout, "would purge %d session(s), %d event(s); nothing was removed\n", res.Sessions, res.Events)
	} else {
		fmt.Fprintf(stdout, "purged %d session(s), %d event(s)\n", res.Sessions, res.Events)
		if err := st.Clean(ctx); err != nil {
			fmt.Fprintf(stderr, "basalto purge: the events are gone from the log, but their text may still be in the database file: %v; "+
				"run basalto purge again\n", err)
			code = 1
		}
	}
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
	return code
}

// describeRemoved names each session or event, and says what follows from
// removing it. It never prints recorded text.
func describeRemoved(stdout, stderr io.Writer, rs []store.Removed) {
	var decisions, moons bool
	for _, r := range rs {
		what := r.Kind
		if r.Seq == 0 {
			what = fmt.Sprintf("%d event(s)", r.Events)
		}
		line := fmt.Sprintf("%s · %s · %s · %s", r.Target, r.TS, r.Agent, what)
		if r.Project != "" {
			line += " · " + redact.Display(r.Project)
		}
		fmt.Fprintln(stdout, line)
		decisions = decisions || r.Decisions > 0
		moons = moons || r.Source != "hook"
	}
	if decisions {
		fmt.Fprintln(stderr, "note: this includes a decision. If an older one set the same key, that one is current again.")
	}
	if moons {
		fmt.Fprintln(stderr, "note: this was imported from Moons. Its text is also in the logs under .moons/state.")
	}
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
