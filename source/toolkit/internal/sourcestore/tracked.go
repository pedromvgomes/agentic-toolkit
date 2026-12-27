package sourcestore

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"slices"
	"strings"
)

// GuardTracked is GuardLinks over root, a directory of a git repository, that
// also refuses to read a file git does not track there. A branch decides which
// names a render reads and what .gitignore lists, so neither can keep the
// person's own files, a .env among them, out of the rendered output.
//
// The check is made on the canonical name a read resolves to, so it covers a
// link's target as it does a file named directly. Names match exactly: one
// written in another letter case is refused even where the filesystem would
// open it. Listing, Stat and Lstat are not checked, as they return no content.
func GuardTracked(root string) (fs.FS, error) {
	tracked, err := trackedFiles(root)
	if err != nil {
		return nil, fmt.Errorf("cannot tell which files git tracks in %s: %w", root, err)
	}
	return linkGuard{fsys: os.DirFS(root), tracked: &tracked}, nil
}

// repositoryEnv names the variables that have git answer for a repository, a
// work tree or an index other than the ones it finds from its working
// directory. A hook exports them.
var repositoryEnv = []string{"GIT_DIR", "GIT_WORK_TREE", "GIT_COMMON_DIR", "GIT_INDEX_FILE"}

// trackedFiles lists, relative to root, the files git's index holds under it,
// those of its submodules included.
func trackedFiles(root string) (map[string]bool, error) {
	ctx, cancel := context.WithTimeout(context.Background(), gitTimeout())
	defer cancel()
	env := slices.DeleteFunc(os.Environ(), func(kv string) bool {
		name, _, _ := strings.Cut(kv, "=")
		return slices.Contains(repositoryEnv, name)
	})
	// safe.bareRepository: a branch can commit the files of a bare repository,
	// whose config names commands git runs when it is started among them.
	out, err := runGitContext(ctx, root, env, "-c", "safe.bareRepository=explicit",
		"ls-files", "-z", "--cached", "--recurse-submodules")
	if err != nil {
		return nil, err
	}
	tracked := map[string]bool{}
	for _, name := range strings.Split(out, "\x00") {
		tracked[name] = true
	}
	return tracked, nil
}

// checkTracked refuses canonical, the name a read of name resolves to, when
// the guard holds a tracked set that lacks it.
func (g linkGuard) checkTracked(op, name, canonical string) error {
	if g.tracked == nil || (*g.tracked)[canonical] {
		return nil
	}
	err := fmt.Errorf("git does not track %s; run `git add` on it", name)
	if canonical != name {
		err = fmt.Errorf("%s leads to %s, which git does not track; run `git add` on %s", name, canonical, canonical)
	}
	return &fs.PathError{Op: op, Path: name, Err: err}
}
