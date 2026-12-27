package sourcestore

import (
	"fmt"
	"io/fs"
	"path"
	"strings"

	"github.com/pedromvgomes/agentic-toolkit/internal/linkfs"
)

// linkGuard wraps a tree of committed files, a cached worktree or a project's
// own directory, so that no read through it reaches anything outside that
// tree. A checkout materialises whatever links were committed, and os.DirFS
// follows them, so without the guard a link committed as a skill's companion,
// a review note, an included instruction or a context file reads any file the
// operator can read and hands its bytes on.
//
// Open, ReadFile, ReadDir and Stat resolve the name with linkfs.Resolve from
// the tree's root and read the canonical name it returns, which passes
// through no link, so os.DirFS's own link-following is never relied on. A
// relative link whose target stays inside the worktree and ends at a regular
// file is dereferenced; a link with an absolute target, one that leaves the
// worktree, one that ends at a directory or anything else that is not a
// regular file, and a chain longer than linkfs.MaxHops or a cycle are
// refused. Every component is resolved, so a linked directory on the way to
// an entry, or a linked in-repo path the source URL names, is checked as
// surely as a linked entry. Open and ReadFile also refuse an entry that is
// neither a regular file nor a directory: opening a FIFO blocks, and a device
// reads without end.
//
// A name with a .git component, in any letter case, is refused in both modes,
// by every method: a worktree and a project are whole repositories, .git
// included, and their git metadata is not content the source committed.
//
// A strict guard refuses every link instead of resolving it. It serves reads
// whose content is handed to a model as written, such as a review note, where
// no publisher has reason to commit a link.
//
// Lstat and ReadLink answer for a link that is the last component, without
// following it, so a caller can record a link as a link; neither returns a
// byte of what the link points at, and both refuse a name reached through a
// linked directory. ReadDir reports a link's entry as a link.
//
// The guard implements no Sub: fs.Sub over it keeps every read routed through
// the full name from the worktree root.
type linkGuard struct {
	fsys   fs.FS
	strict bool
	// tracked, when set, is what Open and ReadFile serve: see GuardTracked.
	// A pointer keeps the guard comparable, which telling one tree from
	// another relies on.
	tracked *map[string]bool
}

// GuardLinks wraps fsys in a guard that dereferences in-tree links to
// regular files and refuses every other link.
func GuardLinks(fsys fs.FS) fs.FS {
	return linkGuard{fsys: fsys}
}

// refuseLinks wraps fsys in a guard that refuses every link.
func refuseLinks(fsys fs.FS) fs.FS {
	return linkGuard{fsys: fsys, strict: true}
}

// refuseGitDir refuses name when any of its components is .git.
func refuseGitDir(op, name string) error {
	if linkfs.InGitDir(name) {
		return &fs.PathError{Op: op, Path: name, Err: fmt.Errorf("%s is inside a .git directory", name)}
	}
	return nil
}

// check refuses name when any of its components is .git or a symbolic link,
// and returns what Lstat reports for the last of them.
func (g linkGuard) check(op, name string) (fs.FileInfo, error) {
	if !fs.ValidPath(name) {
		return nil, &fs.PathError{Op: op, Path: name, Err: fs.ErrInvalid}
	}
	if err := refuseGitDir(op, name); err != nil {
		return nil, err
	}
	if name == "." {
		return fs.Lstat(g.fsys, name)
	}
	parts := strings.Split(name, "/")
	var info fs.FileInfo
	for i := range parts {
		p := strings.Join(parts[:i+1], "/")
		var err error
		info, err = fs.Lstat(g.fsys, p)
		if err != nil {
			return nil, err
		}
		if info.Mode()&fs.ModeSymlink != 0 {
			return nil, &fs.PathError{Op: op, Path: name, Err: fmt.Errorf("%s is a symbolic link", p)}
		}
	}
	return info, nil
}

// resolve returns the name to read for name in the wrapped filesystem, which
// passes through no link, and what Lstat reports for it. A strict guard
// returns name itself, or refuses it when any component is a link.
func (g linkGuard) resolve(op, name string) (string, fs.FileInfo, error) {
	if g.strict {
		info, err := g.check(op, name)
		if err != nil {
			return "", nil, err
		}
		return name, info, nil
	}
	if err := refuseGitDir(op, name); err != nil {
		return "", nil, err
	}
	canonical, info, err := linkfs.Resolve(g.fsys, name)
	if err != nil {
		return "", nil, err
	}
	if canonical != name {
		info = namedInfo{FileInfo: info, name: path.Base(name)}
	}
	return canonical, info, nil
}

// resolveReadable refuses what resolve refuses, and an entry that is neither
// a regular file nor a directory, and a file checkTracked refuses.
func (g linkGuard) resolveReadable(op, name string) (string, error) {
	canonical, info, err := g.resolve(op, name)
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() && !info.IsDir() {
		return "", &fs.PathError{Op: op, Path: name, Err: fmt.Errorf("not a regular file or directory (%s)", info.Mode().Type())}
	}
	if !info.IsDir() {
		if err := g.checkTracked(op, name, canonical); err != nil {
			return "", err
		}
	}
	return canonical, nil
}

func (g linkGuard) Open(name string) (fs.File, error) {
	canonical, err := g.resolveReadable("open", name)
	if err != nil {
		return nil, err
	}
	return g.fsys.Open(canonical)
}

func (g linkGuard) ReadFile(name string) ([]byte, error) {
	canonical, err := g.resolveReadable("readfile", name)
	if err != nil {
		return nil, err
	}
	return fs.ReadFile(g.fsys, canonical)
}

func (g linkGuard) ReadDir(name string) ([]fs.DirEntry, error) {
	canonical, _, err := g.resolve("readdir", name)
	if err != nil {
		return nil, err
	}
	return fs.ReadDir(g.fsys, canonical)
}

func (g linkGuard) Stat(name string) (fs.FileInfo, error) {
	_, info, err := g.resolve("stat", name)
	return info, err
}

// checkParents refuses name when any of its components is .git, or a
// component before the last is a symbolic link.
func (g linkGuard) checkParents(op, name string) error {
	if !fs.ValidPath(name) {
		return &fs.PathError{Op: op, Path: name, Err: fs.ErrInvalid}
	}
	if err := refuseGitDir(op, name); err != nil {
		return err
	}
	if dir := path.Dir(name); dir != "." {
		if _, err := g.check(op, dir); err != nil {
			return err
		}
	}
	return nil
}

func (g linkGuard) Lstat(name string) (fs.FileInfo, error) {
	if err := g.checkParents("lstat", name); err != nil {
		return nil, err
	}
	return fs.Lstat(g.fsys, name)
}

func (g linkGuard) ReadLink(name string) (string, error) {
	if err := g.checkParents("readlink", name); err != nil {
		return "", err
	}
	return fs.ReadLink(g.fsys, name)
}

// namedInfo reports a resolved entry under the name it was asked for, as
// os.Stat does for a link.
type namedInfo struct {
	fs.FileInfo
	name string
}

func (i namedInfo) Name() string { return i.name }
