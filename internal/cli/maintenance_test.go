package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/atlana-ai-hq/atlana-basalto/internal/store"
)

func TestPurgeAndDoctorOnEmptyDB(t *testing.T) {
	if code, out, errOut := run("purge"); code != ExitOK || !strings.Contains(out, "purged 0 session") {
		t.Fatalf("purge: %d %q %q", code, out, errOut)
	}
	if code, out, _ := run("doctor"); code != ExitOK || !strings.Contains(out, "ok:") {
		t.Fatalf("doctor: %d %q", code, out)
	}
}

func TestPurgeFlags(t *testing.T) {
	if code, _, _ := run("purge", "--all"); code != ExitUsage {
		t.Fatalf("--all alone: %d", code)
	}
	if code, out, _ := run("purge", "--set-retention", "7", "--namespace", "moon:a"); code != ExitOK || !strings.Contains(out, "moon:a: 7 days") {
		t.Fatalf("set-retention: %d %q", code, out)
	}
	if code, _, _ := run("purge", "--set-retention", "-1"); code != ExitUsage {
		t.Fatalf("negative days: %d", code)
	}
	if code, _, _ := run("purge", "--namespace", "moon:a", "--all"); code != ExitOK {
		t.Fatalf("namespace --all: %d", code)
	}
}

// spooled leaves a batch with one event of ns in the spool, under name.
func spooled(t *testing.T, name, ns, text string) string {
	t.Helper()
	dir := filepath.Join(filepath.Dir(os.Getenv("BASALTO_DB")), "spool")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal([]store.Record{{Namespace: ns, Agent: "claude", Source: "hook", SessionExt: "s",
		TS: time.Now().UTC().Format(time.RFC3339Nano), Kind: "prompt", Text: text, DedupeKey: ns + text}})
	if err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, b, 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func eventsIn(t *testing.T, ns string) (n int) {
	t.Helper()
	st, err := store.OpenReadOnly(t.Context(), os.Getenv("BASALTO_DB"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := st.DB.QueryRow(`SELECT count(*) FROM events e JOIN sessions s ON s.id = e.session_id WHERE s.namespace = ?`, ns).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// Events in the spool must not come back after their namespace was purged.
func TestPurgeCoversTheSpoolOfItsNamespaceOnly(t *testing.T) {
	t.Setenv("BASALTO_DB", filepath.Join(t.TempDir(), "b", "basalto.db"))
	spooled(t, "1-1.json", "moon:gone", "waiting")
	crashed := spooled(t, "2-1.json.draining", "moon:gone", "interrupted")
	hourAgo := time.Now().Add(-time.Hour)
	os.Chtimes(crashed, hourAgo, hourAgo)
	spooled(t, "3-1.json", "moon:kept", "other")

	code, out, errOut := run("purge", "--namespace", "moon:gone", "--all")
	if code != ExitOK || !strings.Contains(out, "2 event(s)") || errOut != "" {
		t.Fatalf("purge: %d %q %q", code, out, errOut)
	}
	if code, _, errOut := run("record", "decision", "--session", "s", "x"); code != ExitOK {
		t.Fatalf("record: %d %q", code, errOut)
	}
	if n := eventsIn(t, "moon:gone"); n != 0 {
		t.Errorf("%d purged event(s) came back", n)
	}
	if n := eventsIn(t, "moon:kept"); n != 1 {
		t.Errorf("moon:kept has %d events, want 1", n)
	}
}

func TestPurgeSaysWhatItLeft(t *testing.T) {
	t.Setenv("BASALTO_DB", filepath.Join(t.TempDir(), "b", "basalto.db"))
	live := spooled(t, "1-1.json.draining", "moon:gone", "topsecret")
	bad := spooled(t, "2-1.json.bad", "moon:gone", "topsecret")
	code, _, errOut := run("purge", "--namespace", "moon:gone", "--all")
	if code != ExitOK || !strings.Contains(errOut, "1 spooled batch(es) in use") || !strings.Contains(errOut, "1 unreadable") {
		t.Fatalf("purge: %d %q", code, errOut)
	}
	if strings.Contains(errOut, "topsecret") {
		t.Errorf("message leaks content: %q", errOut)
	}
	for _, p := range []string{live, bad} {
		if _, err := os.Stat(p); err != nil {
			t.Errorf("purge touched %s: %v", filepath.Base(p), err)
		}
	}
}
