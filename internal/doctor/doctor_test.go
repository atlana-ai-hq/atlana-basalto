package doctor

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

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
	if len(sec) != 1 || !strings.Contains(sec[0], "event 1:1 text") || !strings.Contains(sec[0], "basalto purge --event 1:1") || !strings.Contains(sec[0], "github_token") {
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

func write(t *testing.T, path string, mode os.FileMode, at time.Time) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("[] "+planted), mode); err != nil {
		t.Fatal(err)
	}
	os.Chmod(path, mode) // whatever the umask
	os.Chtimes(path, at, at)
}

func TestInterruptedSpoolReportedLiveOneNot(t *testing.T) {
	path := seed(t, "x")
	dir := filepath.Join(filepath.Dir(path), "spool")
	write(t, filepath.Join(dir, "1-1.json.draining"), 0o600, time.Now())
	if fs := mustRun(t, path); len(fs) != 0 {
		t.Fatalf("a live claim is not a problem: %v", fs)
	}
	hourAgo := time.Now().Add(-time.Hour)
	write(t, filepath.Join(dir, "1-1.json.draining"), 0o600, hourAgo)
	write(t, filepath.Join(dir, ".2-1.json.tmp"), 0o600, hourAgo)
	sp := checks(mustRun(t, path))["spool"]
	if len(sp) != 1 || !strings.Contains(sp[0], "2 interrupted") {
		t.Fatalf("spool findings: %v", sp)
	}
}

func TestSpoolWithoutDBReported(t *testing.T) {
	path := filepath.Join(t.TempDir(), "basalto", "basalto.db")
	write(t, filepath.Join(filepath.Dir(path), "spool", "1-1.json"), 0o600, time.Now())
	if sp := checks(mustRun(t, path))["spool"]; len(sp) != 1 {
		t.Fatalf("spool findings: %v", sp)
	}
}

// Files made before Basalto, or by a copy, keep their loose modes.
func TestLooseSpoolAndSidecars(t *testing.T) {
	path := seed(t, "x")
	dir := filepath.Join(filepath.Dir(path), "spool")
	write(t, filepath.Join(dir, "1-1.json"), 0o644, time.Now())
	os.Chmod(dir, 0o755)
	write(t, path+"-shm", 0o640, time.Now())
	fs := permissions(path)
	if len(fs) != 3 {
		t.Fatalf("findings: %v", fs)
	}
	for _, f := range fs {
		if strings.Contains(f.String(), planted) {
			t.Fatalf("finding leaks content: %s", f)
		}
	}
}

func TestSymlinks(t *testing.T) {
	for name, c := range map[string]struct {
		dir, file os.FileMode
		want      int
	}{
		"private target": {0o700, 0o600, 0},
		"open file":      {0o700, 0o644, 1},
		"open folder":    {0o755, 0o600, 1},
	} {
		t.Run("database: "+name, func(t *testing.T) {
			real := seed(t, "x")
			link := filepath.Join(t.TempDir(), "home", "basalto.db")
			os.MkdirAll(filepath.Dir(link), 0o700)
			if err := os.Symlink(real, link); err != nil {
				t.Fatal(err)
			}
			os.Chmod(real, c.file)
			os.Chmod(filepath.Dir(real), c.dir)
			perm := checks(mustRun(t, link))["permissions"]
			if len(perm) != c.want {
				t.Fatalf("findings: %v", perm)
			}
			if name == "open file" && !strings.Contains(perm[0], "link to") {
				t.Errorf("the real file isn't named: %v", perm)
			}
		})
	}
	t.Run("sidecar next to the real database", func(t *testing.T) {
		real := seed(t, "x")
		link := filepath.Join(t.TempDir(), "basalto.db")
		os.Chmod(filepath.Dir(link), 0o700)
		os.Symlink(real, link)
		write(t, real+"-wal", 0o644, time.Now())
		if fs := permissions(link); len(fs) != 1 || !strings.Contains(fs[0].Detail, "-wal") {
			t.Fatalf("findings: %v", fs)
		}
	})
	t.Run("whole folder", func(t *testing.T) {
		real := seed(t, "x")
		os.Chmod(filepath.Dir(real), 0o755)
		link := filepath.Join(t.TempDir(), "basalto")
		os.Symlink(filepath.Dir(real), link)
		perm := checks(mustRun(t, filepath.Join(link, "basalto.db")))["permissions"]
		if len(perm) != 1 || !strings.Contains(perm[0], "link to") {
			t.Fatalf("findings: %v", perm)
		}
	})
}
