package sourcestore

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode"
)

// GuardTracked is GuardLinks over root, a directory of the git repository repo,
// that also refuses to read a file git does not track there. A branch decides
// which names a render reads and what .gitignore lists, so neither can keep the
// person's own files, a .env among them, out of the rendered output.
//
// repo is the directory that holds .git. git runs there and nowhere below it,
// since a branch can commit a directory git would take for a repository, with a
// config and an index of the branch's making.
//
// The check is made on the canonical name a read resolves to, so it covers a
// link's target as it does a file named directly. Names match exactly: one
// written in another letter case is refused even where the filesystem would
// open it. Listing, Stat and Lstat are not checked, as they return no content.
func GuardTracked(repo, root string) (fs.FS, error) {
	index, err := indexUnder(repo, root)
	if err != nil {
		return nil, fmt.Errorf("cannot tell which files git tracks in %s: %w", root, err)
	}
	return linkGuard{fsys: os.DirFS(root), index: index}, nil
}

// repositoryEnv names the variables that have git answer for a repository, a
// work tree or an index other than the ones it finds from its working
// directory. A hook exports them.
var repositoryEnv = []string{"GIT_DIR", "GIT_WORK_TREE", "GIT_COMMON_DIR", "GIT_INDEX_FILE"}

// The mark before each name in a linkGuard's index.
const (
	// asCommitted marks a file whose local changes git reports.
	asCommitted = "\x00+"
	// changesHidden marks a file git is told not to look at for changes, as is
	// done to keep private values in a copy of a committed file.
	changesHidden = "\x00-"
)

// indexUnder lists, relative to root, the files repo's index holds under it,
// each after its mark, with a NUL closing the list. The files of a submodule
// are not among them: a branch chooses which directory a submodule's index
// answers for, and can choose one that holds the person's own files.
func indexUnder(repo, root string) (string, error) {
	prefix := strings.TrimPrefix(slashed(root), slashed(repo))
	ctx, cancel := context.WithTimeout(context.Background(), gitTimeout())
	defer cancel()
	env := slices.DeleteFunc(os.Environ(), func(kv string) bool {
		name, _, _ := strings.Cut(kv, "=")
		return slices.Contains(repositoryEnv, name)
	})
	out, err := runGitContext(ctx, repo, env, "ls-files", "-z", "--cached", "-v")
	if err != nil {
		return "", err
	}
	var index strings.Builder
	for _, entry := range strings.Split(out, "\x00") {
		tag, name, _ := strings.Cut(entry, " ")
		name, under := strings.CutPrefix(name, prefix)
		if !under || name == "" {
			continue
		}
		mark := asCommitted
		// S is skip-worktree, and a lower-case tag assume-unchanged.
		if tag == "S" || strings.ContainsFunc(tag, unicode.IsLower) {
			mark = changesHidden
		}
		index.WriteString(mark + name)
	}
	return index.String() + "\x00", nil
}

// slashed returns dir with forward slashes and exactly one at its end, which
// the root of a filesystem already has.
func slashed(dir string) string {
	return strings.TrimSuffix(filepath.ToSlash(dir), "/") + "/"
}

// checkTracked refuses canonical, the name a read of name resolves to, unless
// the guard has no index or the index holds it as committed.
func (g linkGuard) checkTracked(op, name, canonical string) error {
	if g.index == "" || strings.Contains(g.index, asCommitted+canonical+"\x00") {
		return nil
	}
	err := fmt.Errorf("git does not track %s; `git add` it only if it is meant to be committed", name)
	switch {
	case strings.Contains(g.index, changesHidden+canonical+"\x00"):
		err = fmt.Errorf("git is told to ignore local changes to %s (skip-worktree or assume-unchanged), so it may hold what was never committed", canonical)
	case canonical != name:
		err = fmt.Errorf("%s leads to %s, which git does not track; point it at a committed file", name, canonical)
	}
	return &fs.PathError{Op: op, Path: name, Err: err}
}
