package project

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func git(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@example.invalid", "-c", "protocol.file.allow=always"}, args...)...)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func TestRoot(t *testing.T) {
	top, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	home := filepath.Join(top, "home")
	mk := func(p ...string) string {
		d := filepath.Join(append([]string{home}, p...)...)
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
		return d
	}
	repo, plain := mk("repo"), mk("plain", "sub")
	t.Setenv("HOME", home)
	git(t, repo, "init", "-q")
	git(t, repo, "commit", "-q", "--allow-empty", "-m", "x")
	mk("repo", "a", "b")
	git(t, repo, "worktree", "add", "-q", filepath.Join(home, "wt"))
	git(t, repo, "worktree", "add", "-q", filepath.Join(repo, ".moons", "wt2"))
	git(t, home, "clone", "-q", "--bare", repo, "bare.git")
	git(t, filepath.Join(home, "bare.git"), "worktree", "add", "-q", "-b", "y", filepath.Join(home, "wt3"))
	super := mk("super")
	git(t, super, "init", "-q")
	git(t, super, "submodule", "--quiet", "add", repo, "lib")
	if err := os.Symlink(repo, filepath.Join(home, "link")); err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string][2]string{
		"repository":              {repo, repo},
		"subfolder":               {filepath.Join(repo, "a", "b"), repo},
		"worktree":                {filepath.Join(home, "wt"), repo},
		"worktree inside":         {filepath.Join(repo, ".moons", "wt2"), repo},
		"worktree of a bare repo": {filepath.Join(home, "wt3"), filepath.Join(home, "bare.git")},
		"submodule":               {filepath.Join(super, "lib"), filepath.Join(super, "lib")},
		"link":                    {filepath.Join(home, "link", "a"), repo},
		"deleted subfolder":       {filepath.Join(repo, "gone", "x"), repo},
		"deleted project":         {filepath.Join(home, "gone", "x"), filepath.Join(home, "gone", "x")},
		"not Git":                 {plain, plain},
		"home":                    {home, ""},
		"top of the disk":         {"/", ""},
		"empty":                   {"", ""},
		"relative":                {"repo", ""},
	} {
		if got := Root(c[0]); got != c[1] {
			t.Errorf("%s: Root(%q) = %q, want %q", name, c[0], got, c[1])
		}
	}
	// Dotfiles kept in a repository at the home folder.
	git(t, home, "init", "-q")
	if got := Root(plain); got != plain {
		t.Errorf("with a repository at home: %q", got)
	}
}
