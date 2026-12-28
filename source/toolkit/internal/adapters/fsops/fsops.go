// Package fsops provides the whole-owned-file write/track machinery shared
// by every platform adapter: render an entry (and, for bundles, copy its
// companion files verbatim, execute bit included), record what was written in a sidecar
// .agtk-manifest.json keyed by path relative to the tracked root, replace
// files by rename and never write through a link, refuse to
// overwrite anything on disk that isn't already tracked (unless the caller
// forces it), and remove files a re-render no longer plans to write before
// writing the ones it does.
//
// A caller names itself once via New(prefix) — the prefix appears in every
// error message this package returns, so two adapters sharing this
// machinery still produce adapter-attributable errors.
package fsops

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"github.com/pedromvgomes/agentic-toolkit/internal/definitions"
	"github.com/pedromvgomes/agentic-toolkit/internal/linkfs"
	"github.com/pedromvgomes/agentic-toolkit/internal/resolver"
)

// WholeOp is one planned write of a whole-owned file. Bundle copies expand
// into one WholeOp per file.
type WholeOp struct {
	// RelPath is forward-slash-relative to the tracked root. Used as the
	// manifest key.
	RelPath string
	// AbsPath is the destination on disk.
	AbsPath string
	// Content is the bytes to write.
	Content []byte
	// FromAction marks a file written by a copy action rather than by the
	// definition's own entry or companion files.
	FromAction bool
	// Executable marks a copy of a source file that has an execute bit.
	Executable bool
}

func (op WholeOp) mode() os.FileMode {
	if op.Executable {
		return 0o755
	}
	return 0o644
}

// NeedsWrite reports whether a render replaces the file at op.AbsPath, given
// the manifest of the render before it. Only a regular file is current: a
// link is replaced, never read through. Whether the file should be executable
// is compared with what that manifest recorded and never with the mode on
// disk, which a umask or a mount can hold at something else.
func (op WholeOp) NeedsWrite(old ManifestState) bool {
	info, err := os.Lstat(op.AbsPath)
	if err != nil || !info.Mode().IsRegular() {
		return true
	}
	existing, err := os.ReadFile(op.AbsPath)
	if err != nil || string(existing) != string(op.Content) {
		return true
	}
	if _, tracked := old.Files[op.RelPath]; !tracked {
		return op.Executable
	}
	return old.Executables[op.RelPath] != op.Executable
}

func executable(info fs.FileInfo) bool { return info.Mode().Perm()&0o111 != 0 }

// Ops binds the shared machinery to one adapter's error-message prefix.
type Ops struct {
	Prefix string
}

// New returns an Ops that tags every error it returns with prefix (e.g.
// "claude", "codex").
func New(prefix string) Ops { return Ops{Prefix: prefix} }

// BuildBundleOps renders an entry file plus a verbatim copy, execute bit
// included, of every companion file under path.Dir(d.EntryPath) in d.SourceFS. root is the
// tracked root the manifest keys are relative to; dirName/entryFilename
// place the bundle at <root>/<dirName>/<d.Name>/<entryFilename>.
//
// A companion that is a symbolic link is copied as the file it resolves to
// under linkfs.Resolve in d.RepoFS, at path.Join(d.SourceDir, <companion>), so
// a link to a sibling bundle's file renders that file's bytes. A link with an
// absolute target, one that leaves the repository, one that ends at a
// directory or at anything else that is not a regular file, a dangling link,
// and a chain longer than linkfs.MaxHops or a cycle fail the render, naming
// the link. The bundle directory itself must not be a link.
func (o Ops) BuildBundleOps(
	d resolver.PlannedDefinition,
	root, dirName, entryFilename string,
	renderEntry func(definitions.Definition) ([]byte, error),
) ([]WholeOp, error) {
	entryContent, err := renderEntry(d.Definition)
	if err != nil {
		return nil, err
	}
	bundleRel := path.Join(dirName, d.Name)
	ops := []WholeOp{{
		RelPath: path.Join(bundleRel, entryFilename),
		AbsPath: filepath.Join(root, dirName, d.Name, entryFilename),
		Content: entryContent,
	}}
	if d.SourceFS == nil {
		// Defensive: no SourceFS means we can't copy companions. The
		// resolver always populates SourceFS, so this is unreachable in
		// practice. Skip companions silently rather than fail.
		return ops, nil
	}
	bundleDir := path.Dir(d.EntryPath)
	if bundleDir == "." {
		bundleDir = ""
	}
	walkRoot := bundleDir
	if walkRoot == "" {
		walkRoot = "."
	}
	// A link copies whatever it points at into the rendered tree, so none is
	// read by following it. fs.WalkDir follows a link at its root, so the
	// root is checked with Lstat before the walk and refused when it is one.
	// A link beneath it is resolved lexically in the repository and only the
	// canonical file it names is read, so the result does not depend on
	// whether RepoFS itself follows links.
	// Local and fetched bundles are resolved alike, so a publisher's render
	// fails exactly where a consumer's would.
	rootInfo, lerr := fs.Lstat(d.SourceFS, walkRoot)
	if lerr != nil {
		return nil, fmt.Errorf("%s: walk bundle %s/%s: %w", o.Prefix, dirName, d.Name, lerr)
	}
	if rootInfo.Mode()&fs.ModeSymlink != 0 {
		return nil, fmt.Errorf("%s: walk bundle %s/%s: %s is a symbolic link", o.Prefix, dirName, d.Name, walkRoot)
	}
	werr := fs.WalkDir(d.SourceFS, walkRoot, func(p string, dirent fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if dirent.IsDir() {
			return nil
		}
		// Skip the entry file (already rendered above from parsed
		// Definition). Compare against the absolute entry path that the
		// resolver recorded.
		if p == d.EntryPath {
			return nil
		}
		rel := strings.TrimPrefix(p, bundleDir)
		rel = strings.TrimPrefix(rel, "/")
		raw, info, rerr := readCompanion(d, p, dirent)
		if rerr != nil {
			return rerr
		}
		ops = append(ops, WholeOp{
			RelPath:    path.Join(bundleRel, rel),
			AbsPath:    filepath.Join(root, dirName, d.Name, filepath.FromSlash(rel)),
			Content:    raw,
			Executable: executable(info),
		})
		return nil
	})
	if werr != nil {
		return nil, fmt.Errorf("%s: walk bundle %s/%s: %w", o.Prefix, dirName, d.Name, werr)
	}
	return ops, nil
}

// readCompanion returns the bytes of the companion at p in d.SourceFS and
// what is known of the file they come from, which for a link is its target.
func readCompanion(d resolver.PlannedDefinition, p string, dirent fs.DirEntry) ([]byte, fs.FileInfo, error) {
	if dirent.Type()&fs.ModeSymlink != 0 {
		return readLinkedCompanion(d, p)
	}
	info, err := dirent.Info()
	if err != nil {
		return nil, nil, err
	}
	raw, err := fs.ReadFile(d.SourceFS, p)
	return raw, info, err
}

// readLinkedCompanion returns the bytes and the file info of the regular file
// the companion link at p in d.SourceFS resolves to in d.RepoFS, reading only
// the canonical name linkfs.Resolve returns.
func readLinkedCompanion(d resolver.PlannedDefinition, p string) ([]byte, fs.FileInfo, error) {
	if d.RepoFS == nil {
		return nil, nil, fmt.Errorf("%s is a symbolic link and the bundle has no repository to resolve it in", p)
	}
	canonical, info, err := linkfs.Resolve(d.RepoFS, path.Join(d.SourceDir, p))
	if err != nil {
		return nil, nil, fmt.Errorf("symbolic link %s: %w", p, err)
	}
	raw, err := fs.ReadFile(d.RepoFS, canonical)
	if err != nil {
		return nil, nil, fmt.Errorf("symbolic link %s: %w", p, err)
	}
	return raw, info, nil
}

// BuildActionOps expands d's copy actions into one WholeOp per file, placed
// under <root>/<dirName>/<d.Name>/ like the bundle's own files, so they are
// tracked, drift-checked, dry-run reported and pruned the same way.
//
// An action's `from` is read from d.RepoFS and may name a file or a
// directory tree. A `from` that does not exist is an error. A `from` with a
// symbolic link on its path, or a link anywhere in the tree it names, is
// refused rather than resolved: an action copies what its stack entry names,
// and a link there stands for nothing a bundle needs that the entry could
// not name directly.
func (o Ops) BuildActionOps(d resolver.PlannedDefinition, root, dirName string) ([]WholeOp, error) {
	if len(d.Actions) == 0 {
		return nil, nil
	}
	if d.RepoFS == nil {
		return nil, fmt.Errorf("%s: %s/%s has copy actions but no source repository to read them from", o.Prefix, dirName, d.Name)
	}
	bundleRel := path.Join(dirName, d.Name)
	var ops []WholeOp
	for _, a := range d.Actions {
		if a.Copy == nil {
			continue
		}
		c := a.Copy
		if err := refuseSymlinkPath(d.RepoFS, c.From); err != nil {
			return nil, fmt.Errorf("%s: %s: copy from %q: %w", o.Prefix, bundleRel, c.From, err)
		}
		info, err := fs.Stat(d.RepoFS, c.From)
		if err != nil {
			return nil, fmt.Errorf("%s: %s: copy from %q: %w", o.Prefix, bundleRel, c.From, err)
		}
		add := func(srcPath, rel string, info fs.FileInfo) error {
			raw, rerr := fs.ReadFile(d.RepoFS, srcPath)
			if rerr != nil {
				return rerr
			}
			ops = append(ops, WholeOp{
				RelPath:    path.Join(bundleRel, rel),
				AbsPath:    filepath.Join(root, dirName, d.Name, filepath.FromSlash(rel)),
				Content:    raw,
				FromAction: true,
				Executable: executable(info),
			})
			return nil
		}
		if !info.IsDir() {
			if err := add(c.From, c.To, info); err != nil {
				return nil, fmt.Errorf("%s: %s: copy %q: %w", o.Prefix, bundleRel, c.From, err)
			}
			continue
		}
		werr := fs.WalkDir(d.RepoFS, c.From, func(p string, dirent fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if dirent.Type()&fs.ModeSymlink != 0 {
				return fmt.Errorf("%s is a symbolic link", p)
			}
			if dirent.IsDir() {
				return nil
			}
			fileInfo, ierr := dirent.Info()
			if ierr != nil {
				return ierr
			}
			return add(p, path.Join(c.To, strings.TrimPrefix(p, c.From+"/")), fileInfo)
		})
		if werr != nil {
			return nil, fmt.Errorf("%s: %s: copy %q: %w", o.Prefix, bundleRel, c.From, werr)
		}
	}
	return ops, nil
}

// refuseSymlinkPath fails when name, or any directory on the way to it, is a
// symbolic link. A source repository is third-party content, and a link
// inside it can point at files outside the checkout that a copy would then
// write into the consumer's tree.
func refuseSymlinkPath(fsys fs.FS, name string) error {
	parts := strings.Split(name, "/")
	for i := range parts {
		p := strings.Join(parts[:i+1], "/")
		info, err := fs.Lstat(fsys, p)
		if err != nil {
			return err
		}
		if info.Mode()&fs.ModeSymlink != 0 {
			return fmt.Errorf("%s is a symbolic link", p)
		}
	}
	return nil
}

// CheckActionOverlaps refuses a plan in which a file written by a copy
// action lands on a path another op owns, or on a path that another op
// needs as a directory (or the reverse). An action never overwrites a file
// the skill itself ships, another action's file, or another entry's.
func (o Ops) CheckActionOverlaps(ops []WholeOp) error {
	owner := make(map[string]bool, len(ops)) // rel path -> from action
	dirs := map[string]bool{}                // rel dir -> some op lives below it
	actionDirs := map[string]bool{}          // rel dir -> some action's op lives below it
	for _, op := range ops {
		for d := path.Dir(op.RelPath); d != "." && d != "/"; d = path.Dir(d) {
			dirs[d] = true
			if op.FromAction {
				actionDirs[d] = true
			}
		}
	}
	var errs []error
	seen := map[string]bool{}
	for _, op := range ops {
		if seen[op.RelPath] {
			if op.FromAction || owner[op.RelPath] {
				errs = append(errs, fmt.Errorf("%s: %s is written by a copy action but is already owned by another file or action; refusing to overwrite", o.Prefix, op.RelPath))
			}
		}
		seen[op.RelPath] = true
		if op.FromAction {
			owner[op.RelPath] = true
		}
	}
	for _, op := range ops {
		if (dirs[op.RelPath] && (op.FromAction || owner[op.RelPath])) || actionDirs[op.RelPath] {
			errs = append(errs, fmt.Errorf("%s: %s is a file here but a directory for another file; refusing to overwrite", o.Prefix, op.RelPath))
		}
	}
	return errors.Join(errs...)
}

// SingleFileOp builds the WholeOp for a one-file-per-definition category
// (e.g. a rule or a Claude command), rooted the same way BuildBundleOps is.
func SingleFileOp(root, dirName, name string, content []byte) WholeOp {
	rel := path.Join(dirName, name)
	return WholeOp{
		RelPath: rel,
		AbsPath: filepath.Join(root, filepath.FromSlash(rel)),
		Content: content,
	}
}

// DetectCollisions returns one error per target a render must not replace: an
// existing file manifest does not track, unless force is set, and, force or
// not, a directory holding anything but directories and files manifest tracks.
// A directory of those alone is no collision: RemoveStale empties it of its
// files and ApplyWholeOp removes what is left. An untracked file where a target
// needs a directory is an error with or without force, as no write replaces it.
func (o Ops) DetectCollisions(ops []WholeOp, manifest ManifestState, force bool) []error {
	var errs []error
	for _, op := range ops {
		info, err := os.Lstat(op.AbsPath)
		if errors.Is(err, syscall.ENOTDIR) {
			if file, key := fileAbove(op); manifest.Files[key] == "" {
				errs = append(errs, fmt.Errorf("%s: cannot write %s: %s is a file agtk did not write; move it elsewhere and render again", o.Prefix, op.AbsPath, file))
			}
		}
		if err != nil {
			continue
		}
		if info.IsDir() {
			if err := onlyTracked(op, manifest); err != nil {
				errs = append(errs, fmt.Errorf("%s: cannot replace directory %s with a file: %w", o.Prefix, op.AbsPath, err))
			}
			continue
		}
		if _, tracked := manifest.Files[op.RelPath]; !tracked && !force {
			errs = append(errs, fmt.Errorf("%s: %s exists and is not tracked by agtk; rerun with --force to overwrite", o.Prefix, op.AbsPath))
		}
	}
	return errs
}

// fileAbove returns the path and manifest key of the file that stands where op
// needs a directory. The caller has seen ENOTDIR for op, so there is one.
func fileAbove(op WholeOp) (file, key string) {
	file, key = filepath.Dir(op.AbsPath), path.Dir(op.RelPath)
	for {
		if _, err := os.Stat(file); err == nil {
			return file, key
		}
		file, key = filepath.Dir(file), path.Dir(key)
	}
}

// onlyTracked fails on the first thing below the directory at op's path that is
// neither a directory nor a file manifest tracks. A link is not followed.
func onlyTracked(op WholeOp, manifest ManifestState) error {
	return filepath.WalkDir(op.AbsPath, func(p string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		key := path.Join(op.RelPath, filepath.ToSlash(strings.TrimPrefix(p, op.AbsPath)))
		if _, tracked := manifest.Files[key]; !tracked {
			return fmt.Errorf("it holds %s, which agtk did not write; move it elsewhere and render again", p)
		}
		return nil
	})
}

// ApplyWholeOp writes one op, recording its hash and execute bit in
// newManifest. Idempotent: a file NeedsWrite finds current is skipped (still
// tracked). A project render runs Preflight first.
func (o Ops) ApplyWholeOp(op WholeOp, oldManifest, newManifest ManifestState, stdout io.Writer) error {
	newManifest.Files[op.RelPath] = ContentHash(op.Content)
	verb := "unchanged"
	if op.NeedsWrite(oldManifest) {
		if err := o.write(op); err != nil {
			// The record keeps describing the file still on disk, so the
			// next render tries again.
			if oldManifest.Executables[op.RelPath] {
				newManifest.Executables[op.RelPath] = true
			}
			return err
		}
		verb = "wrote"
	}
	if op.Executable {
		newManifest.Executables[op.RelPath] = true
	}
	if stdout != nil {
		fmt.Fprintf(stdout, "%s %s\n", verb, op.AbsPath)
	}
	return nil
}

// write puts op's content at its path, making the directory it belongs in and
// clearing an empty directory tree that holds the name.
func (o Ops) write(op WholeOp) error {
	if info, err := os.Lstat(op.AbsPath); err == nil && info.IsDir() {
		if err := removeEmptyDirs(op.AbsPath); err != nil {
			return fmt.Errorf("%s: clear directory %s: %w", o.Prefix, op.AbsPath, err)
		}
	}
	dir := filepath.Dir(op.AbsPath)
	if err := os.MkdirAll(dir, 0o755); err != nil { // #nosec G301 -- 0755: a directory of agent assets in the user's repo, meant to be committed
		return fmt.Errorf("%s: mkdir %s: %w", o.Prefix, dir, err)
	}
	if err := replaceFile(op.AbsPath, op.Content, op.mode()); err != nil {
		return fmt.Errorf("%s: write %s: %w", o.Prefix, op.AbsPath, err)
	}
	return nil
}

// removeEmptyDirs removes dir and the directories below it. It removes no file
// and no link, so it fails when the tree holds one.
func removeEmptyDirs(dir string) error {
	entries, _ := os.ReadDir(dir) // unread, dir is removed only if it is empty
	for _, entry := range entries {
		if entry.IsDir() {
			_ = removeEmptyDirs(filepath.Join(dir, entry.Name())) // a directory left behind fails the Remove below
		}
	}
	return os.Remove(dir)
}

// replaceFile puts content at dest by renaming a new file over it, so whatever
// holds the name, a link included, is replaced and never written through, and
// a failed write leaves it as it was. mode is subject to the umask.
func replaceFile(dest string, content []byte, mode os.FileMode) error {
	tmp := filepath.Join(filepath.Dir(dest), ".agtk-"+rand.Text()+".tmp")
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode) // #nosec G302 G304 -- 0644 or 0755 beside a planned destination: an agent asset meant to be committed and read or run by tools
	if err != nil {
		return err
	}
	_, werr := f.Write(content)
	err = errors.Join(werr, f.Close())
	if err == nil {
		err = os.Rename(tmp, dest)
	}
	if err != nil {
		_ = os.Remove(tmp)
	}
	return err
}

// RemoveStale deletes paths tracked by oldManifest that no op writes —
// files a previous render owned that this one no longer plans to write. A
// render calls it before writing, so that a path that changes between file
// and directory is free for what replaces it.
//
// The manifest is a committed file, so a key that does not stay below root
// lexically is reported and left alone. Where the links on a key lead is
// Preflight's to judge; a render that skips it, under user scope, removes
// through the user's own links.
//
// A tracked path with a regular file where one of its directories was
// (ENOTDIR) cannot hold the tracked file, and never will until that file
// is removed, so it counts as gone like a missing path: retained, it would
// fail every later render.
//
// A path whose removal failed stays in newManifest with its previous
// hash: dropped from the manifest, it would be a file no later render
// knows to prune. A refused key is dropped, so it fails one render rather
// than every one after it.
func (o Ops) RemoveStale(root string, ops []WholeOp, oldManifest, newManifest ManifestState, stdout io.Writer) []error {
	planned := plannedPaths(ops)
	var errs []error
	for relPath := range oldManifest.Files {
		if planned[relPath] {
			continue
		}
		if !localKey(relPath) {
			errs = append(errs, fmt.Errorf("%s: manifest entry %q resolves outside %s; not removed", o.Prefix, relPath, root))
			continue
		}
		full := filepath.Join(root, relPath)
		if rerr := os.Remove(full); rerr != nil && !gone(rerr) {
			errs = append(errs, fmt.Errorf("%s: remove stale %s: %w", o.Prefix, full, rerr))
			newManifest.Files[relPath] = oldManifest.Files[relPath]
			if oldManifest.Executables[relPath] {
				newManifest.Executables[relPath] = true
			}
		} else if stdout != nil {
			fmt.Fprintf(stdout, "removed %s\n", full)
		}
	}
	return errs
}

// plannedPaths is the manifest keys ops writes.
func plannedPaths(ops []WholeOp) map[string]bool {
	planned := make(map[string]bool, len(ops))
	for _, op := range ops {
		planned[op.RelPath] = true
	}
	return planned
}

// gone reports whether err says the path cannot hold a file: it does not
// exist, or one of its directories is a regular file.
func gone(err error) bool {
	return os.IsNotExist(err) || errors.Is(err, syscall.ENOTDIR)
}

// ReportDryRunWholeOps prints each op's intended action, and each
// no-longer-planned tracked file's pending removal, without touching disk.
// Callers with mixed-ownership files of their own (settings.json-shaped,
// CLAUDE.md/AGENTS.md-shaped) print those separately.
func (o Ops) ReportDryRunWholeOps(stdout io.Writer, ops []WholeOp, root string, manifest ManifestState) {
	if stdout == nil {
		return
	}
	for _, op := range ops {
		_, err := os.Lstat(op.AbsPath)
		switch {
		case err != nil:
			fmt.Fprintf(stdout, "would write %s\n", op.AbsPath)
		case op.NeedsWrite(manifest):
			fmt.Fprintf(stdout, "would update %s\n", op.AbsPath)
		default:
			fmt.Fprintf(stdout, "unchanged %s\n", op.AbsPath)
		}
	}
	planned := plannedPaths(ops)
	for relPath := range manifest.Files {
		if !planned[relPath] {
			fmt.Fprintf(stdout, "would remove %s\n", filepath.Join(root, relPath))
		}
	}
}

// ===== manifest =====

// ManifestFileName is the sidecar manifest's fixed name under the tracked
// root.
const ManifestFileName = ".agtk-manifest.json"

const manifestVersion = 1

// ManifestState is the sidecar .agtk-manifest.json shape: which paths a
// prior render wrote, and their content hashes.
type ManifestState struct {
	Version int               `json:"version"`
	Files   map[string]string `json:"files"`

	// Ephemeral is the display path of each ephemeral stack the render
	// that wrote this manifest composed over the entry manifest. A render
	// with none leaves it empty and omitted, and a reader that does not
	// know the field ignores it.
	Ephemeral []string `json:"ephemeral,omitempty"`

	// Executables holds each tracked file rendered executable. A manifest
	// without the field records none, and a reader that does not know it
	// ignores it.
	Executables PathSet `json:"executables,omitempty"`
}

// PathSet is a set of manifest keys, written as a sorted list.
type PathSet map[string]bool

// MarshalJSON implements json.Marshaler.
func (s PathSet) MarshalJSON() ([]byte, error) {
	return json.Marshal(slices.Sorted(maps.Keys(s)))
}

// UnmarshalJSON implements json.Unmarshaler.
func (s *PathSet) UnmarshalJSON(raw []byte) error {
	var list []string
	err := json.Unmarshal(raw, &list)
	*s = PathSet{}
	for _, relPath := range list {
		(*s)[relPath] = true
	}
	return err
}

// NewManifestState returns an empty manifest at the current version.
func NewManifestState() ManifestState {
	return ManifestState{Version: manifestVersion, Files: map[string]string{}, Executables: PathSet{}}
}

// ReadManifest reads the manifest under root, or an empty one if it
// doesn't exist yet.
func (o Ops) ReadManifest(root string) (ManifestState, error) {
	p := filepath.Join(root, ManifestFileName)
	raw, err := os.ReadFile(p) // #nosec G304 -- reads back the manifest agtk itself wrote under the tracked root
	if err != nil {
		if os.IsNotExist(err) {
			return NewManifestState(), nil
		}
		return ManifestState{}, fmt.Errorf("%s: read manifest %s: %w", o.Prefix, p, err)
	}
	var m ManifestState
	if err := json.Unmarshal(raw, &m); err != nil {
		return ManifestState{}, fmt.Errorf("%s: parse manifest %s: %w", o.Prefix, p, err)
	}
	if m.Files == nil {
		m.Files = map[string]string{}
	}
	return m, nil
}

// WriteManifest writes m under root, creating root if needed.
func (o Ops) WriteManifest(root string, m ManifestState) error {
	if err := os.MkdirAll(root, 0o755); err != nil { // #nosec G301 -- 0755: the tracked root in the user's repo, meant to be committed
		return fmt.Errorf("%s: mkdir %s: %w", o.Prefix, root, err)
	}
	p := filepath.Join(root, ManifestFileName)
	raw, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return fmt.Errorf("%s: marshal manifest: %w", o.Prefix, err)
	}
	raw = append(raw, '\n')
	if err := os.WriteFile(p, raw, 0o644); err != nil { // #nosec G306 -- 0644: the manifest in the user's repo, meant to be committed
		return fmt.Errorf("%s: write manifest %s: %w", o.Prefix, p, err)
	}
	return nil
}

// ContentHash returns the hex-encoded sha256 of b, used as the manifest's
// per-file fingerprint.
func ContentHash(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}
