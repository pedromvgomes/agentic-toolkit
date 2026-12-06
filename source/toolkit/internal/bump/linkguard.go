package bump

import (
	"fmt"
	"io/fs"
	"strings"
)

// linkGuard wraps a fetched source tree so that no path read through it
// passes through a symbolic link. A tag nobody has vetted can commit any
// directory on the way to a definition, not only the definition's own, as a
// link out of the checkout; checking every component from the repository root
// is what keeps the walk from reading the operator's files. Lstat and
// ReadLink still answer for a link that is the last component, so a link
// inside a hashed tree is recorded as a link rather than followed.
type linkGuard struct {
	fsys fs.FS
}

func guardLinks(fsys fs.FS) fs.FS {
	if fsys == nil {
		return nil
	}
	return linkGuard{fsys: fsys}
}

// check refuses name when a component before the last, or the last when
// final is set, is a symbolic link.
func (g linkGuard) check(op, name string, final bool) error {
	if !fs.ValidPath(name) {
		return &fs.PathError{Op: op, Path: name, Err: fs.ErrInvalid}
	}
	if name == "." {
		return nil
	}
	parts := strings.Split(name, "/")
	if !final {
		parts = parts[:len(parts)-1]
	}
	for i := range parts {
		p := strings.Join(parts[:i+1], "/")
		info, err := fs.Lstat(g.fsys, p)
		if err != nil {
			return err
		}
		if info.Mode()&fs.ModeSymlink != 0 {
			return &fs.PathError{Op: op, Path: name, Err: fmt.Errorf("%s is a symbolic link", p)}
		}
	}
	return nil
}

func (g linkGuard) Open(name string) (fs.File, error) {
	if err := g.check("open", name, true); err != nil {
		return nil, err
	}
	return g.fsys.Open(name)
}

func (g linkGuard) ReadFile(name string) ([]byte, error) {
	if err := g.check("readfile", name, true); err != nil {
		return nil, err
	}
	return fs.ReadFile(g.fsys, name)
}

func (g linkGuard) ReadDir(name string) ([]fs.DirEntry, error) {
	if err := g.check("readdir", name, true); err != nil {
		return nil, err
	}
	return fs.ReadDir(g.fsys, name)
}

func (g linkGuard) Stat(name string) (fs.FileInfo, error) {
	if err := g.check("stat", name, true); err != nil {
		return nil, err
	}
	return fs.Stat(g.fsys, name)
}

func (g linkGuard) Lstat(name string) (fs.FileInfo, error) {
	if err := g.check("lstat", name, false); err != nil {
		return nil, err
	}
	return fs.Lstat(g.fsys, name)
}

func (g linkGuard) ReadLink(name string) (string, error) {
	if err := g.check("readlink", name, false); err != nil {
		return "", err
	}
	return fs.ReadLink(g.fsys, name)
}
