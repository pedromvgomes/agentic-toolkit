package cli

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"

	"github.com/pedromvgomes/agentic-toolkit/internal/adapters/fsops"
	"github.com/pedromvgomes/agentic-toolkit/internal/sourcestore"
)

// checkProjectFile refuses path when its links lead outside the directory it
// has to stay in, or into a .git directory: a repository can commit a link,
// and following one reads or overwrites a file no branch can commit. A path in
// base has to stay in base, and one elsewhere in the repository it is written
// in. A path in neither was put there by the user, links included.
func checkProjectFile(base, path string) error {
	root, err := filepath.Abs(base)
	if err != nil {
		return err
	}
	if path, err = filepath.Abs(path); err != nil {
		return err
	}
	if rel, err := filepath.Rel(root, path); err != nil || !filepath.IsLocal(rel) {
		if root = enclosingRepository(path); root == "" {
			return nil
		}
	}
	if (fsops.Ops{}).Preflight(fsops.Paths{Project: root, Followed: []string{path}}) != nil {
		return fmt.Errorf("%s %w; remove the symbolic link on that path", path, fsops.ErrOutsideProject)
	}
	return nil
}

// enclosingRepository returns the innermost git repository path is written in,
// or "" when there is none. The walk goes down from the top and stops at a
// link inside a repository: what lies behind it is not that repository's, and
// a .git found there would let the link vouch for itself.
func enclosingRepository(path string) string {
	var dirs []string
	for dir := filepath.Dir(path); ; dir = filepath.Dir(dir) {
		dirs = append(dirs, dir)
		if dir == filepath.Dir(dir) {
			break
		}
	}
	repo := ""
	for _, dir := range slices.Backward(dirs) {
		if info, err := os.Lstat(dir); err != nil || repo != "" && info.Mode()&fs.ModeSymlink != 0 {
			break
		}
		if _, err := os.Lstat(filepath.Join(dir, ".git")); err == nil {
			repo = dir
		}
	}
	return repo
}

// projectTree returns the filesystem a resolve reads local content from,
// rooted at root. No link in it leads a read outside root, and where root lies
// in a git repository a file git does not track is not read.
func projectTree(root string) (fs.FS, error) {
	dir, err := filepath.Abs(root)
	if err == nil {
		// A link on the way to root can lead into a repository, which git
		// finds from the directory behind it.
		dir, err = filepath.EvalSymlinks(dir)
	}
	switch {
	case errors.Is(err, fs.ErrNotExist):
		// Nothing is there to read; the caller reports what it looked for.
		return sourcestore.GuardLinks(os.DirFS(root)), nil
	case err != nil:
		return nil, err
	}
	if enclosingRepository(filepath.Join(dir, ".git")) == "" {
		return sourcestore.GuardLinks(os.DirFS(root)), nil
	}
	return sourcestore.GuardTracked(dir)
}

// checkProjectPaths refuses an invocation whose entry manifest or lockfile is
// a link that leads out of the project. Env runs it for every command that
// takes the manifest flags, so none of them reads or writes either file first.
func checkProjectPaths(env *Env) error {
	if env.SourceDir == "" {
		return errors.Join(
			checkProjectFile(env.WorkDir, configFilePath(env)),
			checkProjectFile(env.WorkDir, lockfilePath(env)),
		)
	}
	return errors.Join(
		checkProjectFile(env.SourceDir, configFilePath(env)),
		checkProjectFile(env.WorkDir, lockfilePath(env)),
		checkProjectFile(env.WorkDir, memoryManifestPath(env)),
	)
}

// writeProjectFile writes a committed file, creating its directory first. The
// caller has checked path with checkProjectFile.
func writeProjectFile(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil { // #nosec G301 -- 0755: a directory of the user's repo
		return fmt.Errorf("mkdir %s: %w", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil { // #nosec G306 -- 0644: a file in the user's repo, meant to be committed
		return fmt.Errorf("write %s: %w", path, err)
	}
	return nil
}
