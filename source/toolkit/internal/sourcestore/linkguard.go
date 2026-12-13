package sourcestore

import (
	"fmt"
	"io/fs"
	"path"
	"strings"
)

// linkGuard wraps a cached worktree so that no path read through it passes
// through a symbolic link. A checkout materialises whatever links the
// publisher committed, and os.DirFS follows them, so without the guard a link
// committed as a review note or an included instruction reads any file the
// operator can read and hands its bytes to the reviewers. Every component is
// checked from the worktree root, so a linked directory on the way to an
// entry, or a linked in-repo path the source URL names, is refused as surely
// as a linked entry. Open and ReadFile also refuse an entry that is neither a
// regular file nor a directory: opening a FIFO blocks, and a device reads
// without end. Lstat and ReadLink still answer for a link that is the last
// component, without following it, so a caller can record a link as a link;
// neither returns a byte of what the link points at.
//
// The guard implements no Sub: fs.Sub over it keeps every read routed through
// the full name from the worktree root.
type linkGuard struct {
	fsys fs.FS
}

func guardLinks(fsys fs.FS) fs.FS {
	return linkGuard{fsys: fsys}
}

// check refuses name when any of its components is a symbolic link, and
// returns what Lstat reports for the last of them.
func (g linkGuard) check(op, name string) (fs.FileInfo, error) {
	if !fs.ValidPath(name) {
		return nil, &fs.PathError{Op: op, Path: name, Err: fs.ErrInvalid}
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

// checkReadable refuses what check refuses, and an entry that is neither a
// regular file nor a directory.
func (g linkGuard) checkReadable(op, name string) error {
	info, err := g.check(op, name)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() && !info.IsDir() {
		return &fs.PathError{Op: op, Path: name, Err: fmt.Errorf("not a regular file or directory (%s)", info.Mode().Type())}
	}
	return nil
}

func (g linkGuard) Open(name string) (fs.File, error) {
	if err := g.checkReadable("open", name); err != nil {
		return nil, err
	}
	return g.fsys.Open(name)
}

func (g linkGuard) ReadFile(name string) ([]byte, error) {
	if err := g.checkReadable("readfile", name); err != nil {
		return nil, err
	}
	return fs.ReadFile(g.fsys, name)
}

func (g linkGuard) ReadDir(name string) ([]fs.DirEntry, error) {
	if _, err := g.check("readdir", name); err != nil {
		return nil, err
	}
	return fs.ReadDir(g.fsys, name)
}

func (g linkGuard) Stat(name string) (fs.FileInfo, error) {
	// With no link on the path, Lstat of the last component is its Stat.
	return g.check("stat", name)
}

// checkParents refuses name when a component before the last is a symbolic
// link.
func (g linkGuard) checkParents(op, name string) error {
	if !fs.ValidPath(name) {
		return &fs.PathError{Op: op, Path: name, Err: fs.ErrInvalid}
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
