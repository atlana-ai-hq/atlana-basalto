// Package project says which project a folder belongs to, so that a decision
// recorded in one project doesn't reach the others (ADR 20).
package project

import (
	"os"
	"path/filepath"
	"strings"
)

// Root is the project dir belongs to: the main Git repository, also from a
// subfolder or a worktree, or dir itself outside Git. It is "" when dir says
// nothing about a project: empty, relative, the home folder or the top of the
// disk, where some editors start their servers. It reads a few small files
// and runs no command, because hooks have little time.
func Root(dir string) string {
	if dir == "" || !filepath.IsAbs(dir) {
		return ""
	}
	dir = resolve(filepath.Clean(dir))
	home, _ := os.UserHomeDir()
	if home != "" {
		home = resolve(home)
	}
	none := func(d string) bool { return d == home || d == filepath.Dir(d) }
	if none(dir) {
		return ""
	}
	// A repository at the home folder holds dotfiles, not every project.
	for d := dir; !none(d); d = filepath.Dir(d) {
		if fi, err := os.Stat(filepath.Join(d, ".git")); err == nil {
			if fi.IsDir() {
				return d
			}
			return mainRepo(d)
		}
	}
	return dir
}

// resolve follows links, so /tmp/x and /private/tmp/x are one project. The
// part of the path that no longer exists stays as it is.
func resolve(dir string) string {
	for d, rest := dir, ""; ; d, rest = filepath.Dir(d), filepath.Join(filepath.Base(d), rest) {
		if r, err := filepath.EvalSymlinks(d); err == nil {
			return filepath.Join(r, rest)
		}
		if d == filepath.Dir(d) {
			return dir
		}
	}
}

// mainRepo is the main repository of the worktree d, whose .git is a file:
//
//	d/.git:                    gitdir: /main/.git/worktrees/d
//	/main/.git/worktrees/d/commondir: ../..
//
// A submodule has no commondir and is a project of its own.
func mainRepo(d string) string {
	b, err := os.ReadFile(filepath.Join(d, ".git"))
	if err != nil {
		return d
	}
	gitdir, ok := strings.CutPrefix(strings.TrimSpace(string(b)), "gitdir: ")
	if !ok {
		return d
	}
	if !filepath.IsAbs(gitdir) {
		gitdir = filepath.Join(d, gitdir)
	}
	b, err = os.ReadFile(filepath.Join(gitdir, "commondir"))
	if err != nil {
		return d
	}
	common := strings.TrimSpace(string(b))
	if !filepath.IsAbs(common) {
		common = filepath.Join(gitdir, common)
	}
	common = resolve(filepath.Clean(common))
	if filepath.Base(common) == ".git" {
		return filepath.Dir(common)
	}
	return common // a bare repository
}
