// Package linkfs resolves a name in a tree that may hold symbolic links, under
// the one rule agtk applies to every tree it reads definitions from: a
// relative link whose target stays inside the tree and ends at a regular file
// is dereferenced, and every other link is refused.
//
// Nothing under a directory named .git is ever resolved to, at any depth and
// in any letter case. A checkout and a project root both hold a repository's
// own .git, whose files are regular files inside the tree but are not
// committed content: a link to .git/FETCH_HEAD or .git/config would otherwise
// copy git metadata wherever the link's bytes are rendered.
//
// Resolution is lexical. A link's target is joined to the directory holding
// the link, and that directory is itself already free of links, so `..` in a
// target means exactly what it means on disk. Nothing here relies on the
// underlying filesystem following a link: a caller opens the canonical name
// Resolve returns, which names no link at all.
package linkfs

import (
	"errors"
	"fmt"
	"io/fs"
	"path"
	"strings"
)

// MaxHops is how many links one resolution may pass through. A chain longer
// than this, or a cycle, is refused.
const MaxHops = 8

// Resolve walks name from the root of fsys one component at a time with
// fs.Lstat. A component that is a symbolic link is replaced by its target,
// read with fs.ReadLink and joined to the link's own directory, and the walk
// continues through the components the target names, each checked the same
// way. It returns the canonical name, which passes through no link, and what
// fs.Lstat reports for it.
//
// A name with a .git component is refused. A link is refused when its target
// is empty or absolute (a leading slash, a backslash, or a volume name), when
// the joined target leaves the root of fsys or has a .git component, or when
// the resolution passes through more than MaxHops links. One whose target does
// not exist is refused with an error that is not fs.ErrNotExist: a caller that
// skips an absent file must not skip a broken link. A name that passed through
// at least one link must end at a regular file: a link to a directory, a FIFO
// or a device is refused. A name with no link on it may end at anything
// fs.Lstat reports, and the caller decides what it may open.
func Resolve(fsys fs.FS, name string) (string, fs.FileInfo, error) {
	if !fs.ValidPath(name) {
		return "", nil, &fs.PathError{Op: "resolve", Path: name, Err: fs.ErrInvalid}
	}
	if InGitDir(name) {
		return "", nil, refuse(name, fmt.Errorf("%s is inside a .git directory", name))
	}
	pending := split(name)
	resolved := "."
	hops := 0
	linked := false
	after := len(pending) // components left once the links' own targets are walked
	for len(pending) > 0 {
		p := path.Join(resolved, pending[0])
		pending = pending[1:]
		info, err := fs.Lstat(fsys, p)
		if len(pending) >= after && errors.Is(err, fs.ErrNotExist) {
			return "", nil, refuse(name, fmt.Errorf("symbolic link leads to %s, which does not exist", p))
		}
		if err != nil {
			return "", nil, err
		}
		if info.Mode()&fs.ModeSymlink == 0 {
			resolved = p
			continue
		}
		hops++
		if hops > MaxHops {
			return "", nil, refuse(name, fmt.Errorf("symbolic link %s: more than %d links to resolve, or a cycle", p, MaxHops))
		}
		target, err := fs.ReadLink(fsys, p)
		if err != nil {
			return "", nil, err
		}
		if target == "" {
			return "", nil, refuse(name, fmt.Errorf("symbolic link %s has an empty target", p))
		}
		if absolute(target) {
			return "", nil, refuse(name, fmt.Errorf("symbolic link %s points at an absolute path (%s)", p, target))
		}
		joined := path.Join(path.Dir(p), target)
		if !fs.ValidPath(joined) {
			return "", nil, refuse(name, fmt.Errorf("symbolic link %s points outside the tree (%s)", p, target))
		}
		if InGitDir(joined) {
			return "", nil, refuse(name, fmt.Errorf("symbolic link %s points into a .git directory (%s)", p, target))
		}
		after = min(after, len(pending))
		pending = append(split(joined), pending...)
		resolved = "."
		linked = true
	}
	if InGitDir(resolved) {
		return "", nil, refuse(name, fmt.Errorf("resolves to %s, which is inside a .git directory", resolved))
	}
	info, err := fs.Lstat(fsys, resolved)
	if err != nil {
		return "", nil, err
	}
	if linked && !info.Mode().IsRegular() {
		return "", nil, refuse(name, fmt.Errorf("symbolic link resolves to %s, which is not a regular file (%s)", resolved, kind(info)))
	}
	return resolved, info, nil
}

// InGitDir reports whether any component of the slash-separated name is .git,
// in any letter case: a case-insensitive filesystem opens .GIT as .git.
func InGitDir(name string) bool {
	for _, c := range strings.Split(name, "/") {
		if strings.EqualFold(c, ".git") {
			return true
		}
	}
	return false
}

// split returns the components of a valid name, none for the root.
func split(name string) []string {
	if name == "." {
		return nil
	}
	return strings.Split(name, "/")
}

// absolute reports whether a link target names a path from a root rather
// than from the link's directory, in any form a platform reads that way.
func absolute(target string) bool {
	if strings.HasPrefix(target, "/") || strings.Contains(target, `\`) {
		return true
	}
	return len(target) >= 2 && target[1] == ':'
}

func kind(info fs.FileInfo) string {
	if info.IsDir() {
		return "a directory"
	}
	return info.Mode().Type().String()
}

func refuse(name string, err error) error {
	return &fs.PathError{Op: "resolve", Path: name, Err: err}
}
