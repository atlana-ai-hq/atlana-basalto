package doctor

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/atlana-ai-hq/atlana-basalto/internal/store"
)

var ctx = context.Background()

const planted = "ghp_" + "abcdefghijklmnopqrstuvwxyz0123456789AB"

func seed(t *testing.T, text string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "basalto", "basalto.db")
	s, err := store.Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	_, err = s.Insert(ctx, store.Record{Namespace: "shared", Agent: "claude", Source: "hook", SessionExt: "s",
		TS: "2026-12-07T00:00:00Z", Kind: "prompt", Text: text, DedupeKey: "k"})
	if err != nil {
		t.Fatal(err)
	}
	return path
}

func checks(fs []Finding) map[string][]string {
	m := map[string][]string{}
	for _, f := range fs {
		m[f.Check] = append(m[f.Check], f.Detail)
	}
	return m
}

func TestCleanDBHasNoFindings(t *testing.T) {
	fs, err := Run(ctx, seed(t, "nothing secret here"))
	if err != nil {
		t.Fatal(err)
	}
	if len(fs) != 0 {
		t.Fatalf("findings: %v", fs)
	}
}

func TestMissingDBIsFine(t *testing.T) {
	if fs, err := Run(ctx, filepath.Join(t.TempDir(), "none.db")); err != nil || len(fs) != 0 {
		t.Fatalf("%v %v", fs, err)
	}
}

func TestPlantedSecretReportedWithoutValue(t *testing.T) {
	// Insert stores text as given; the recorder is what redacts, so this
	// simulates a secret that slipped past an older rule set.
	fs, err := Run(ctx, seed(t, "token is "+planted))
	if err != nil {
		t.Fatal(err)
	}
	sec := checks(fs)["secret"]
	if len(sec) != 1 || !strings.Contains(sec[0], "event 1 text") || !strings.Contains(sec[0], "github_token") {
		t.Fatalf("secret findings: %v", sec)
	}
	for _, f := range fs {
		if strings.Contains(f.String(), planted) || strings.Contains(f.String(), "abcdefghij") {
			t.Fatalf("finding leaks the value: %s", f)
		}
	}
}

func TestWrongPermissions(t *testing.T) {
	path := seed(t, "x")
	os.Chmod(path, 0o644)
	os.Chmod(filepath.Dir(path), 0o755)
	perm := checks(mustRun(t, path))["permissions"]
	if len(perm) != 2 {
		t.Fatalf("permission findings: %v", perm)
	}
}

func TestPendingSpool(t *testing.T) {
	path := seed(t, "x")
	dir := filepath.Join(filepath.Dir(path), "spool")
	os.MkdirAll(dir, 0o700)
	os.WriteFile(filepath.Join(dir, "0001-1.json"), []byte("[]"), 0o600)
	os.WriteFile(filepath.Join(dir, "0002-1.json.bad"), []byte("{"), 0o600)
	sp := checks(mustRun(t, path))["spool"]
	if len(sp) != 2 || !strings.Contains(sp[0], "1 spooled") {
		t.Fatalf("spool findings: %v", sp)
	}
}

func mustRun(t *testing.T, path string) []Finding {
	t.Helper()
	fs, err := Run(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	return fs
}
