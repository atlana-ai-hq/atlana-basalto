package recorder

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/atlana-ai-hq/atlana-basalto/internal/store"
)

func spoolFiles(t *testing.T, rc *Recorder) []string {
	t.Helper()
	es, err := os.ReadDir(rc.SpoolDir)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	var out []string
	for _, e := range es {
		out = append(out, e.Name())
	}
	return out
}

// spoolPrompts leaves one waiting batch per prompt list, as a locked DB does.
func spoolPrompts(t *testing.T, rc *Recorder, batches ...[]string) {
	t.Helper()
	for i, texts := range batches {
		var recs []store.Record
		for j, text := range texts {
			recs = append(recs, store.Record{Agent: "claude", Source: "hook", SessionExt: "s1", Kind: "prompt",
				Text: text, TS: fmt.Sprintf("2026-12-07T09:%02d:%02dZ", i, j)})
		}
		if err := rc.spool(rc.prepareAll(recs)); err != nil {
			t.Fatal(err)
		}
	}
}

// rename gives the only spool file a new name and time.
func rename(t *testing.T, rc *Recorder, to func(batch string) string, mtime time.Time) string {
	t.Helper()
	fs := spoolFiles(t, rc)
	if len(fs) != 1 {
		t.Fatalf("spool files: %v", fs)
	}
	name := to(fs[0])
	if err := os.Rename(rc.spoolPath(fs[0]), rc.spoolPath(name)); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(rc.spoolPath(name), mtime, mtime); err != nil {
		t.Fatal(err)
	}
	return name
}

func wantOnce(t *testing.T, rc *Recorder, texts ...string) {
	t.Helper()
	for _, text := range texts {
		if n := count(t, rc, `SELECT count(*) FROM events WHERE text = ?`, text); n != 1 {
			t.Errorf("%q recorded %d times, want 1", text, n)
		}
	}
}

func TestClaims(t *testing.T) {
	now := time.Now()
	stamped := func(d time.Duration) func(string) string {
		return func(b string) string { return claimName(b, now.Add(-d)) }
	}
	old := func(b string) string { return b + claimSuffix }
	tmp := func(b string) string { return "." + b + tmpSuffix }
	hourAgo := now.Add(-time.Hour)
	for name, c := range map[string]struct {
		to        func(string) string
		mtime     time.Time
		recovered bool
	}{
		// The batch waited an hour, but its claim is new: the name decides.
		"live claim":                {stamped(time.Second), hourAgo, false},
		"interrupted claim":         {stamped(2 * ClaimExpiry), hourAgo, true},
		"claim from the future":     {stamped(-time.Hour), now, true},
		"live claim, old format":    {old, now, false},
		"interrupted, old format":   {old, hourAgo, true},
		"temp file being written":   {tmp, now, false},
		"temp file left by a crash": {tmp, hourAgo, true},
	} {
		t.Run(name, func(t *testing.T) {
			rc := newRec(t)
			spoolPrompts(t, rc, []string{"waiting"})
			file := rename(t, rc, c.to, c.mtime)

			st, err := ReadSpool(rc.SpoolDir)
			want := SpoolState{Busy: 1}
			if c.recovered {
				want = SpoolState{Interrupted: 1}
			}
			if err != nil || st != want {
				t.Fatalf("ReadSpool = %+v, %v; want %+v", st, err, want)
			}

			if _, err := rc.RecordHook(ctx, prompt("s1", "next")); err != nil {
				t.Fatal(err)
			}
			wantOnce(t, rc, "next")
			left := spoolFiles(t, rc)
			if c.recovered {
				wantOnce(t, rc, "waiting")
				if len(left) != 0 {
					t.Errorf("spool not empty: %v", left)
				}
			} else if len(left) != 1 || left[0] != file {
				t.Errorf("a live file was touched: %v, want %s", left, file)
			}
		})
	}
}

// A write cut short is set aside, not lost silently, and doesn't block others.
func TestHalfWrittenBatchIsSetAside(t *testing.T) {
	rc := newRec(t)
	spoolPrompts(t, rc, []string{"cut"})
	name := rename(t, rc, func(b string) string { return "." + b + tmpSuffix }, time.Now())
	if err := os.Truncate(rc.spoolPath(name), 20); err != nil {
		t.Fatal(err)
	}
	hourAgo := time.Now().Add(-time.Hour)
	os.Chtimes(rc.spoolPath(name), hourAgo, hourAgo)
	spoolPrompts(t, rc, []string{"whole"})
	if _, err := rc.RecordHook(ctx, prompt("s1", "next")); err != nil {
		t.Fatal(err)
	}
	wantOnce(t, rc, "whole", "next")
	if st, _ := ReadSpool(rc.SpoolDir); st != (SpoolState{Bad: 1}) {
		t.Errorf("spool = %+v, want one bad file", st)
	}
}

// An owner that was only slow finishes after another recorder took over.
func TestSlowOwnerLosesItsClaimSafely(t *testing.T) {
	rc := newRec(t)
	spoolPrompts(t, rc, []string{"one", "two"})
	other := New(rc.DBPath, "")
	stolen := false
	rc.fault = func(step string) {
		if step != "inserted" || stolen {
			return
		}
		stolen = true
		hourAgo := time.Now().Add(-time.Hour)
		rename(t, rc, func(string) string {
			return claimName(batchOf(t, rc), hourAgo)
		}, hourAgo)
		if res, err := other.RecordHook(ctx, prompt("s1", "other")); err != nil || res.Drained != 2 {
			t.Errorf("takeover: %+v %v", res, err)
		}
	}
	if _, err := rc.RecordHook(ctx, prompt("s1", "slow")); err != nil {
		t.Fatal(err)
	}
	if !stolen {
		t.Fatal("the claim was never taken over")
	}
	wantOnce(t, rc, "one", "two", "other", "slow")
	if left := spoolFiles(t, rc); len(left) != 0 {
		t.Errorf("spool not empty: %v", left)
	}
}

const crashEnv = "BASALTO_TEST_CRASH"

// TestCrashHelper is the process TestKilledRecorder kills.
func TestCrashHelper(t *testing.T) {
	step := os.Getenv(crashEnv)
	if step == "" {
		t.Skip("run by TestKilledRecorder")
	}
	rc := New(os.Getenv("BASALTO_TEST_DB"), "")
	rc.fault = func(s string) {
		if s == step {
			syscall.Kill(os.Getpid(), syscall.SIGKILL)
			select {} // never run past the kill
		}
	}
	if step == "spool written" {
		spoolPrompts(t, rc, []string{"one", "two"})
	}
	rc.RecordHook(ctx, prompt("s1", "lost with its process"))
	t.Fatalf("never reached %q", step)
}

func TestKilledRecorder(t *testing.T) {
	for _, step := range []string{"spool written", "claimed", "inserted", "drained"} {
		t.Run(step, func(t *testing.T) {
			rc := newRec(t)
			if step != "spool written" {
				spoolPrompts(t, rc, []string{"one", "two"})
			}
			cmd := exec.Command(os.Args[0], "-test.run=^TestCrashHelper$")
			cmd.Env = append(os.Environ(), crashEnv+"="+step, "BASALTO_TEST_DB="+rc.DBPath)
			out, err := cmd.CombinedOutput()
			var ee *exec.ExitError
			if !errors.As(err, &ee) || ee.Sys().(syscall.WaitStatus).Signal() != syscall.SIGKILL {
				t.Fatalf("helper wasn't killed: %v\n%s", err, out)
			}

			// Right after the crash, the file still looks live and is left alone.
			if st, _ := ReadSpool(rc.SpoolDir); st != (SpoolState{Busy: 1}) {
				t.Fatalf("after the crash: %+v", st)
			}
			if _, err := rc.RecordHook(ctx, prompt("s1", "soon")); err != nil {
				t.Fatal(err)
			}
			if left := spoolFiles(t, rc); len(left) != 1 {
				t.Fatalf("a young claim was touched: %v", left)
			}

			// Once it expires, the next record recovers it.
			hourAgo := time.Now().Add(-time.Hour)
			rename(t, rc, func(f string) string {
				if step == "spool written" {
					return f
				}
				return batchOf(t, rc) + fmt.Sprintf(".%d-1%s", hourAgo.UnixNano(), claimSuffix)
			}, hourAgo)
			if res, err := rc.RecordHook(ctx, prompt("s1", "later")); err != nil || res.Drained != 2 {
				t.Fatalf("recovery: %+v %v", res, err)
			}
			wantOnce(t, rc, "one", "two", "soon", "later")
			if left := spoolFiles(t, rc); len(left) != 0 {
				t.Errorf("spool not empty: %v", left)
			}
		})
	}
}

func batchOf(t *testing.T, rc *Recorder) string {
	t.Helper()
	fs, err := listSpool(rc.SpoolDir, time.Now())
	if err != nil || len(fs) != 1 {
		t.Fatalf("spool: %v %v", fs, err)
	}
	return fs[0].batch
}

// Many recorders meet waiting, interrupted and live files at once.
func TestConcurrentRecorders(t *testing.T) {
	rc := newRec(t)
	if _, err := rc.RecordHook(ctx, prompt("s1", "create the DB")); err != nil {
		t.Fatal(err)
	}
	var want []string
	for i := range 12 {
		text := fmt.Sprintf("batch %d", i)
		spoolPrompts(t, rc, []string{text, text + " again"})
		want = append(want, text, text+" again")
	}
	files := spoolFiles(t, rc)
	for i, f := range files[:8] {
		os.Rename(rc.spoolPath(f), rc.spoolPath(claimName(f, time.Now().Add(-time.Hour-time.Duration(i)))))
	}
	// One claim is live and must survive everything below.
	live := claimName(files[11], time.Now().Add(ClaimExpiry/2))
	os.Rename(rc.spoolPath(files[11]), rc.spoolPath(live))
	want = want[:22]

	var wg sync.WaitGroup
	for w := range 8 {
		wg.Go(func() {
			r := New(rc.DBPath, "")
			for i := range 5 {
				if _, err := r.RecordHook(ctx, prompt("s1", fmt.Sprintf("worker %d.%d", w, i))); err != nil {
					t.Errorf("worker %d: %v", w, err)
				}
			}
		})
	}
	wg.Wait()
	// Workers that met a locked DB spooled; one last record drains it all.
	if _, err := rc.RecordHook(ctx, prompt("s1", "last")); err != nil {
		t.Fatal(err)
	}
	for w := range 8 {
		for i := range 5 {
			want = append(want, fmt.Sprintf("worker %d.%d", w, i))
		}
	}
	wantOnce(t, rc, append(want, "last")...)
	if left := spoolFiles(t, rc); len(left) != 1 || left[0] != live {
		t.Errorf("spool = %v, want only the live claim %s", left, filepath.Base(live))
	}
}
