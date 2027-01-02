package reviewrun

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"sort"
	"strings"
	"sync"
	"time"
)

// NewBaseFS returns a read-only view of base's tree in the repository whose
// top-level directory is repo, reading each blob from git when it is opened.
//
// It holds what BuildRoot would write for base and nothing else: a symlink, a
// gitlink, an unsafe path and an instruction file are absent from it, as they
// are absent from a review root, so nothing it serves leads outside the tree.
// The working tree is never consulted, so a file the branch adds or edits is
// invisible here.
//
// Listing the tree is the only work done up front. Reading a manifest and the
// few files it reaches costs those files, where a materialised copy of base
// would cost every blob in the repository.
func NewBaseFS(repo, base string) (fs.FS, error) {
	return NewNamedBaseFS(repo, base, RulesAt(""))
}

// NewNamedBaseFS is NewBaseFS with what its errors call base, as RulesAt names
// it.
func NewNamedBaseFS(repo, base, at string) (fs.FS, error) {
	if base == "" {
		return nil, fmt.Errorf("read the %s: no base was named", at)
	}
	if strings.HasPrefix(base, "-") {
		return nil, fmt.Errorf("read the %s %s: a ref cannot begin with a dash", at, base)
	}
	tree, err := resolveTree(context.Background(), repo, base)
	if err != nil {
		return nil, err
	}
	// --full-tree keeps every path relative to the repository's top level,
	// whichever directory repo names inside it.
	out, err := git(repo, "ls-tree", "--full-tree", "-r", "-z", tree)
	if err != nil {
		return nil, fmt.Errorf("list the %s's tree: %w", at, err)
	}
	files, _ := classifyEntries(parseLsTree(out))

	b := &baseFS{
		repo:  repo,
		at:    at,
		files: map[string]treeEntry{},
		dirs:  map[string]map[string]bool{".": {}},
		blobs: map[string][]byte{},
	}
	for _, e := range files {
		// classifyEntries has already refused what safeRelPath refuses; a path
		// io/fs would reject is left out rather than served under a name no
		// caller could ask for.
		if !fs.ValidPath(e.Path) {
			continue
		}
		b.files[e.Path] = e
		child := e.Path
		for {
			parent := path.Dir(child)
			if b.dirs[parent] == nil {
				b.dirs[parent] = map[string]bool{}
			}
			b.dirs[parent][path.Base(child)] = true
			if parent == "." {
				break
			}
			child = parent
		}
	}
	return b, nil
}

// baseFS is the view NewBaseFS returns. Directories exist only as the parents
// of a file it serves, as on disk under a review root, where a directory is
// created only to hold a file written into it.
type baseFS struct {
	repo string
	// at is what an error calls the commit served.
	at    string
	files map[string]treeEntry
	// dirs maps each directory to the names of its children.
	dirs map[string]map[string]bool

	mu    sync.Mutex
	blobs map[string][]byte
}

var (
	_ fs.ReadFileFS = (*baseFS)(nil)
	_ fs.ReadDirFS  = (*baseFS)(nil)
	_ fs.StatFS     = (*baseFS)(nil)
)

// Open opens a file or directory of base's tree.
func (b *baseFS) Open(name string) (fs.File, error) {
	if !fs.ValidPath(name) {
		return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrInvalid}
	}
	if e, ok := b.files[name]; ok {
		body, err := b.blob(e)
		if err != nil {
			return nil, &fs.PathError{Op: "open", Path: name, Err: err}
		}
		return &baseFile{info: fileInfo(e, len(body)), r: bytes.NewReader(body)}, nil
	}
	if _, ok := b.dirs[name]; ok {
		entries, err := b.readDir(name)
		if err != nil {
			return nil, &fs.PathError{Op: "open", Path: name, Err: err}
		}
		return &baseDir{info: dirInfo(name), entries: entries}, nil
	}
	return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrNotExist}
}

// ReadFile returns a file's contents. The slice is the caller's own.
func (b *baseFS) ReadFile(name string) ([]byte, error) {
	if !fs.ValidPath(name) {
		return nil, &fs.PathError{Op: "readfile", Path: name, Err: fs.ErrInvalid}
	}
	e, ok := b.files[name]
	if !ok {
		if _, dir := b.dirs[name]; dir {
			return nil, &fs.PathError{Op: "readfile", Path: name, Err: errors.New("is a directory")}
		}
		return nil, &fs.PathError{Op: "readfile", Path: name, Err: fs.ErrNotExist}
	}
	body, err := b.blob(e)
	if err != nil {
		return nil, &fs.PathError{Op: "readfile", Path: name, Err: err}
	}
	return bytes.Clone(body), nil
}

// ReadDir lists a directory, sorted by name.
func (b *baseFS) ReadDir(name string) ([]fs.DirEntry, error) {
	if !fs.ValidPath(name) {
		return nil, &fs.PathError{Op: "readdir", Path: name, Err: fs.ErrInvalid}
	}
	if _, ok := b.dirs[name]; !ok {
		if _, file := b.files[name]; file {
			return nil, &fs.PathError{Op: "readdir", Path: name, Err: errors.New("not a directory")}
		}
		return nil, &fs.PathError{Op: "readdir", Path: name, Err: fs.ErrNotExist}
	}
	entries, err := b.readDir(name)
	if err != nil {
		return nil, &fs.PathError{Op: "readdir", Path: name, Err: err}
	}
	return entries, nil
}

// Stat describes a file or directory. A file's size is its blob's, so the
// blob is read.
func (b *baseFS) Stat(name string) (fs.FileInfo, error) {
	if !fs.ValidPath(name) {
		return nil, &fs.PathError{Op: "stat", Path: name, Err: fs.ErrInvalid}
	}
	info, err := b.stat(name)
	if err != nil {
		return nil, &fs.PathError{Op: "stat", Path: name, Err: err}
	}
	return info, nil
}

func (b *baseFS) stat(name string) (fs.FileInfo, error) {
	if e, ok := b.files[name]; ok {
		body, err := b.blob(e)
		if err != nil {
			return nil, err
		}
		return fileInfo(e, len(body)), nil
	}
	if _, ok := b.dirs[name]; ok {
		return dirInfo(name), nil
	}
	return nil, fs.ErrNotExist
}

func (b *baseFS) readDir(name string) ([]fs.DirEntry, error) {
	names := make([]string, 0, len(b.dirs[name]))
	for n := range b.dirs[name] {
		names = append(names, n)
	}
	sort.Strings(names)
	entries := make([]fs.DirEntry, 0, len(names))
	for _, n := range names {
		child := n
		if name != "." {
			child = name + "/" + n
		}
		entries = append(entries, &baseDirEntry{fsys: b, name: n, path: child})
	}
	return entries, nil
}

// blob reads an entry's contents once, by object id.
//
// Keyed by the id rather than by `<base>:<path>`, so a path the branch author
// chose never reaches git's argument list.
func (b *baseFS) blob(e treeEntry) ([]byte, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if body, ok := b.blobs[e.SHA]; ok {
		return body, nil
	}
	body, err := git(b.repo, "cat-file", "blob", e.SHA)
	if err != nil {
		return nil, fmt.Errorf("read %s at the %s: %w", e.Path, b.at, err)
	}
	b.blobs[e.SHA] = body
	return body, nil
}

// baseInfo is the fs.FileInfo of an entry in base's tree. Tree objects carry
// no times, so ModTime is the zero time.
type baseInfo struct {
	name string
	size int64
	mode fs.FileMode
}

func fileInfo(e treeEntry, size int) *baseInfo {
	mode := fs.FileMode(0o644)
	if e.Mode == modeExec {
		mode = 0o755
	}
	return &baseInfo{name: path.Base(e.Path), size: int64(size), mode: mode}
}

func dirInfo(name string) *baseInfo {
	return &baseInfo{name: path.Base(name), mode: fs.ModeDir | 0o755}
}

func (i *baseInfo) Name() string       { return i.name }
func (i *baseInfo) Size() int64        { return i.size }
func (i *baseInfo) Mode() fs.FileMode  { return i.mode }
func (i *baseInfo) ModTime() time.Time { return time.Time{} }
func (i *baseInfo) IsDir() bool        { return i.mode.IsDir() }
func (i *baseInfo) Sys() any           { return nil }

// baseDirEntry is one child of a directory. Its type is known from the
// listing; its Info reads the blob only when asked.
type baseDirEntry struct {
	fsys *baseFS
	name string
	path string
}

func (d *baseDirEntry) Name() string { return d.name }

func (d *baseDirEntry) IsDir() bool {
	_, ok := d.fsys.dirs[d.path]
	return ok
}

func (d *baseDirEntry) Type() fs.FileMode {
	if d.IsDir() {
		return fs.ModeDir
	}
	return 0
}

func (d *baseDirEntry) Info() (fs.FileInfo, error) { return d.fsys.stat(d.path) }

func (d *baseDirEntry) String() string { return fs.FormatDirEntry(d) }

// baseFile is an open file of base's tree.
type baseFile struct {
	info *baseInfo
	r    *bytes.Reader
}

func (f *baseFile) Stat() (fs.FileInfo, error) { return f.info, nil }
func (f *baseFile) Read(p []byte) (int, error) { return f.r.Read(p) }
func (f *baseFile) Close() error               { return nil }

// Seek and ReadAt are offered because the contents are already in memory.
func (f *baseFile) Seek(offset int64, whence int) (int64, error) {
	return f.r.Seek(offset, whence)
}

func (f *baseFile) ReadAt(p []byte, off int64) (int, error) { return f.r.ReadAt(p, off) }

// baseDir is an open directory of base's tree.
type baseDir struct {
	info    *baseInfo
	entries []fs.DirEntry
	offset  int
}

func (d *baseDir) Stat() (fs.FileInfo, error) { return d.info, nil }

func (d *baseDir) Read([]byte) (int, error) {
	return 0, &fs.PathError{Op: "read", Path: d.info.name, Err: errors.New("is a directory")}
}

func (d *baseDir) Close() error { return nil }

// ReadDir follows fs.ReadDirFile: n <= 0 returns everything left and a nil
// error, n > 0 returns at most n entries and io.EOF once none are left.
func (d *baseDir) ReadDir(n int) ([]fs.DirEntry, error) {
	rest := d.entries[d.offset:]
	if n <= 0 {
		d.offset = len(d.entries)
		return rest, nil
	}
	if len(rest) == 0 {
		return nil, io.EOF
	}
	if n > len(rest) { // [lydite:exclude_from_mutation][conditional-boundary ">" -> ">=": at n == len(rest) the clamp assigns n the value it already has, so the two operators return the same entries]
		n = len(rest)
	}
	d.offset += n
	return rest[:n], nil
}
