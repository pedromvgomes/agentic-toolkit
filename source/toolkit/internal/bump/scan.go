package bump

import (
	"cmp"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"slices"
	"strings"

	"github.com/goccy/go-yaml"

	"github.com/pedromvgomes/agentic-toolkit/internal/lockfile"
	"github.com/pedromvgomes/agentic-toolkit/internal/resolver"
	"github.com/pedromvgomes/agentic-toolkit/internal/sourceref"
	"github.com/pedromvgomes/agentic-toolkit/internal/stack"
)

// Pin is a remote reference a scanned file makes that no lock row covers.
type Pin struct {
	// URL is the repository url exactly as written, cut at its `.git/`
	// boundary the way a lock row records it. It is never normalised, so the
	// Pin keeps the spelling its referencing file uses.
	URL string
	// Ref is the ref as written; "" names the remote's default branch.
	Ref string
	// Origins are the files that make the reference, sorted: the path of each
	// stack file under the scanned stacks directory, or the Catalog's path for
	// a reference a Catalog Definition makes.
	Origins []string
}

// ID is the Pin's identifier, `git:<url>@<ref>`.
func (p Pin) ID() string { return "git:" + p.URL + "@" + p.Ref }

// ScannedStack is one stack file under the scanned stacks directory.
type ScannedStack struct {
	// Path is the file's path in the repository.
	Path string
	// Root is the stack's effective `root:`: its own value, otherwise
	// stack.DefaultRoot. It is where the stack's bare names resolve, whatever
	// the Catalog is.
	Root  string
	Stack *stack.Stack
}

// RootIn returns the stack as a comparison root over the repository fsys.
func (s ScannedStack) RootIn(fsys fs.FS) Root {
	return Root{Stack: s.Stack, FS: fsys, Path: s.Path}
}

// Scan is what a Catalog scan found: the stack files under its stacks
// directory, the Catalog's Definitions, and the Pins among their references
// that no lock row covers.
type Scan struct {
	Catalog string
	// StacksDir is the directory the stack files were read from: see
	// scanStacksDir.
	StacksDir string
	Stacks    []ScannedStack
	// CatalogDefinitions counts the Definitions the Catalog holds. A
	// Definition makes no remote reference: one the resolver is refused fails
	// the scan.
	CatalogDefinitions int
	// Pins are the references with no lock row, from the stacks and the
	// Catalog, one per url and ref, sorted by url and ref.
	Pins []Pin
	// Locked are the references an existing lock row covers, one per row,
	// sorted by url and ref, each with the files that make it. A reference
	// matches a row by its exact url and ref: one written without a ref names
	// the remote's default branch and is never covered by the url's only row.
	Locked []Pin
	// Skipped are the .yaml and .yml files under the root `stacks/` that were
	// not read as stacks, sorted by path, whether or not the scan read that
	// directory: see scanStacksDir.
	Skipped []SkippedFile
}

// CatalogNote says that the Catalog contributes nothing: its Definitions make
// no remote reference, so the Pins a scan finds are those of the stacks.
func (s *Scan) CatalogNote() string {
	return fmt.Sprintf("catalog %s: no definition carries a pin (%d scanned), so the catalog contributes nothing", s.Catalog, s.CatalogDefinitions)
}

// RootMismatchError is a scanned stack whose effective `root:` is not the
// Catalog. The stack's bare names resolve under its own root, so a
// Catalog elsewhere would scan Definitions the published stack never names
// and miss the ones it does.
type RootMismatchError struct {
	Stack     string
	Root      string
	Catalog   string
	StacksDir string
}

func (e *RootMismatchError) Error() string {
	return fmt.Sprintf("stack %s resolves its names under root %q, but the catalog is %q: the catalog must be the root of every stack under %s/", e.Stack, e.Root, e.Catalog, e.StacksDir)
}

// ScanCatalog enumerates the stack files under scanStacksDir and the
// Definitions under catalog in the repository fsys, checks that the Catalog is every
// stack's effective root, and lists the remote references among them that
// no row of lock covers. lock may be nil. Nothing is fetched: the references
// are read as the resolver parses them, and nothing is written.
//
// The root rule is checked here rather than in manifest parsing because only
// a scan sees the stack files; every mismatch is reported, each as a
// *RootMismatchError, and the scan fails with no Pins.
func ScanCatalog(fsys fs.FS, catalog string, lock *lockfile.Lockfile) (*Scan, error) {
	catalog = path.Clean(catalog)
	if info, err := fs.Stat(fsys, catalog); err != nil {
		return nil, fmt.Errorf("catalog %s: %w", catalog, err)
	} else if !info.IsDir() {
		return nil, fmt.Errorf("catalog %s is not a directory", catalog)
	}
	sd, err := scanStacksDir(fsys)
	if err != nil {
		return nil, err
	}
	dir := sd.dir
	out := &Scan{Catalog: catalog, StacksDir: dir, Skipped: sd.skipped}

	stacks, err := scanStacks(fsys, sd)
	if err != nil {
		return nil, err
	}
	var mismatches []error
	for _, s := range stacks {
		if path.Clean(s.Root) != catalog {
			mismatches = append(mismatches, &RootMismatchError{Stack: s.Path, Root: s.Root, Catalog: catalog, StacksDir: dir})
		}
	}
	if len(mismatches) > 0 {
		return nil, errors.Join(mismatches...)
	}
	out.Stacks = stacks

	refs := map[srcKey]map[string]bool{}
	add := func(k srcKey, origin string) {
		if refs[k] == nil {
			refs[k] = map[string]bool{}
		}
		refs[k][origin] = true
	}
	for _, s := range stacks {
		for _, k := range stackRefs(s.Stack) {
			add(k, s.Path)
		}
	}
	n, err := countCatalogDefinitions(fsys, catalog)
	if err != nil {
		return nil, err
	}
	out.CatalogDefinitions = n

	rows := map[srcKey]bool{}
	if lock != nil {
		for _, row := range lock.Sources {
			rows[srcKey{URL: row.URL, Ref: row.Ref}] = true
		}
	}
	for k, origins := range refs {
		p := Pin{URL: k.URL, Ref: k.Ref}
		for o := range origins {
			p.Origins = append(p.Origins, o)
		}
		slices.Sort(p.Origins)
		if rows[k] {
			out.Locked = append(out.Locked, p)
		} else {
			out.Pins = append(out.Pins, p)
		}
	}
	for _, ps := range [][]Pin{out.Pins, out.Locked} {
		slices.SortFunc(ps, func(a, b Pin) int {
			return cmp.Or(strings.Compare(a.URL, b.URL), strings.Compare(a.Ref, b.Ref))
		})
	}
	return out, nil
}

// rootStacksDir is the repository-root stacks directory a repository keeps
// when `bump.catalog` exempts it from the namespace layout.
const rootStacksDir = "stacks"

// SkippedFile is a .yaml or .yml file under the root `stacks/` that the scan
// did not read as a stack, with the reason.
type SkippedFile struct {
	Path   string
	Reason string
}

// noteEscaper keeps a file name or a YAML key holding a line break from
// forging a line of the note.
var noteEscaper = strings.NewReplacer("\n", `\n`, "\r", `\r`, "\t", `\t`)

// SkippedNote names each file under the root `stacks/` the scan did not read, one line each, or is "" when there is none. Without it a stack
// whose shape the scan misjudges drops out of the report with no trace.
func (s *Scan) SkippedNote() string {
	lines := make([]string, 0, len(s.Skipped))
	for _, f := range s.Skipped {
		lines = append(lines, fmt.Sprintf("%s: skipped (%s)", noteEscaper.Replace(f.Path), noteEscaper.Replace(f.Reason)))
	}
	return strings.Join(lines, "\n")
}

// stacksDir is the directory a scan reads its stack files from, with the
// verdict on each file under the root `stacks/` when that is the directory
// judged.
type stacksDir struct {
	dir string
	// candidates are the root `stacks/` files hasStackShape judged stacks.
	candidates map[string]bool
	skipped    []SkippedFile
}

// scanStacksDir returns the directory whose stack files a scan reads:
// stack.StacksDir when it exists, otherwise a root `stacks/` holding at least
// one stack-shaped .yaml or .yml file, otherwise stack.StacksDir, which then holds none.
// Every file under the root `stacks/` is judged once, and each one the scan
// does not read is returned as skipped whichever directory is chosen: a
// stack-shaped file is skipped as shadowed when stack.StacksDir wins.
// Without the fallback, a repository that sets `bump.catalog` to keep its
// catalog at the root scans no stack at all and reports none of their Pins.
func scanStacksDir(fsys fs.FS) (stacksDir, error) {
	info, statErr := fs.Stat(fsys, stack.StacksDir)
	if statErr == nil && !info.IsDir() {
		return stacksDir{}, fmt.Errorf("%s is not a directory", stack.StacksDir)
	}
	namespaced := statErr == nil || !errors.Is(statErr, fs.ErrNotExist)
	out := stacksDir{dir: stack.StacksDir, candidates: map[string]bool{}}
	// WalkDir follows a symlink at its root, so a shadowed `stacks` that links
	// elsewhere would have the target's files read and their contents quoted in
	// the skipped note.
	rootLinked := false
	if li, err := fs.Lstat(fsys, rootStacksDir); err == nil && li.Mode()&fs.ModeSymlink != 0 {
		if namespaced {
			out.skipped = append(out.skipped, SkippedFile{Path: rootStacksDir, Reason: "not a regular directory"})
			return out, nil
		}
		rootLinked = true
	}
	err := fs.WalkDir(fsys, rootStacksDir, func(p string, e fs.DirEntry, err error) error {
		if err != nil {
			if p == rootStacksDir && errors.Is(err, fs.ErrNotExist) {
				return fs.SkipAll
			}
			if namespaced && p != rootStacksDir {
				return skipUnreadable(&out, p, err)
			}
			return err
		}
		if e.IsDir() || !isStackFile(p) {
			return nil
		}
		// Only the shadowed directory is diagnostic: a file there is never
		// scanned, so reading through a link would only quote its target. The
		// directory a scan reads follows links as the resolver does.
		if namespaced && !e.Type().IsRegular() {
			out.skipped = append(out.skipped, SkippedFile{Path: p, Reason: "not a regular file"})
			return nil
		}
		// A file reached through a link is read for its Pins, but what it
		// links to is not repository content: its reasons quote nothing of it.
		linked := rootLinked || e.Type()&fs.ModeSymlink != 0
		raw, err := fs.ReadFile(fsys, p)
		if err != nil {
			if linked && !namespaced {
				out.skipped = append(out.skipped, SkippedFile{Path: p, Reason: "unreadable"})
				return nil
			}
			if namespaced {
				return skipUnreadable(&out, p, err)
			}
			return err
		}
		ok, reason := hasStackShape(raw)
		if !ok && linked {
			reason = "not a stack"
		}
		switch {
		case !ok:
			out.skipped = append(out.skipped, SkippedFile{Path: p, Reason: reason})
		case namespaced:
			out.skipped = append(out.skipped, SkippedFile{Path: p, Reason: "shadowed by " + stack.StacksDir})
		default:
			out.candidates[p] = true
		}
		return nil
	})
	if err != nil {
		return stacksDir{}, fmt.Errorf("scan %s/: %w", rootStacksDir, err)
	}
	if !namespaced && len(out.candidates) > 0 {
		out.dir = rootStacksDir
	}
	return out, nil
}

// skipUnreadable records p, which the shadowed root `stacks/` holds and the
// scan could not read, as skipped: the directory that wins is not the one
// that failed, so the failure does not stop the scan.
func skipUnreadable(out *stacksDir, p string, err error) error {
	msg, _, _ := strings.Cut(err.Error(), "\n")
	out.skipped = append(out.skipped, SkippedFile{Path: p, Reason: "unreadable: " + msg})
	return nil
}

func isStackFile(p string) bool {
	ext := path.Ext(p)
	return ext == ".yaml" || ext == ".yml"
}

// hasStackShape reports whether raw, a file under the root `stacks/`, is a
// stack candidate, and when it is not, why. A document that is not valid YAML
// is not a candidate; any other document is judged by stack.HasStackShape. A
// candidate is then parsed strictly, so a stack with a near-miss category
// fails naming the file and the key rather than dropping every Pin it names
// out of the report.
func hasStackShape(raw []byte) (bool, string) {
	var doc any
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		// The parser's message quotes the source over several lines; its
		// first line keeps the note to one line per file.
		msg, _, _ := strings.Cut(err.Error(), "\n")
		return false, "not valid YAML: " + msg
	}
	return stack.HasStackShape(doc)
}

// scanStacks parses every .yaml or .yml file at or below sd.dir, sorted by
// path. A repository with no such directory has none; a file that does not
// parse fails the scan, since its references cannot be read. Under the root
// `stacks/`, only the files scanStacksDir judged candidates are read, each
// parsed strictly.
func scanStacks(fsys fs.FS, sd stacksDir) ([]ScannedStack, error) {
	dir := sd.dir
	var out []ScannedStack
	err := fs.WalkDir(fsys, dir, func(p string, e fs.DirEntry, err error) error {
		if err != nil {
			if p == dir && errors.Is(err, fs.ErrNotExist) {
				return fs.SkipAll
			}
			return err
		}
		if e.IsDir() {
			return nil
		}
		if !isStackFile(p) {
			return nil
		}
		if dir == rootStacksDir && !sd.candidates[p] {
			return nil
		}
		st, err := stack.ParseInFS(fsys, p)
		if err != nil {
			return err
		}
		out = append(out, ScannedStack{Path: p, Root: st.EffectiveRoot(), Stack: st})
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("scan %s/: %w", dir, err)
	}
	return out, nil
}

// countCatalogDefinitions resolves the Catalog the way the resolver scans a
// convention root, with a provider that refuses every source, and returns the
// number of Definitions resolved. The resolver asks for a source only when a
// Definition references one, so a source it is refused fails the count.
func countCatalogDefinitions(fsys fs.FS, catalog string) (int, error) {
	plan, err := resolver.Resolve(&stack.EntryManifest{Root: catalog}, fsys, refuseAll{})
	if err != nil {
		return 0, fmt.Errorf("catalog %s: %w", catalog, err)
	}
	return len(plan.Definitions), nil
}

// refuseAll is a resolver.SourceProvider that contacts nothing: it refuses
// each source with an *UnfetchedError naming it.
type refuseAll struct{}

func (refuseAll) Provide(s sourceref.Source) (fs.FS, resolver.ResolvedRef, error) {
	return nil, resolver.ResolvedRef{}, &UnfetchedError{URL: s.URL, Ref: s.Ref}
}

// Current resolves p live, as `agtk lock` would pin it, and returns the lock
// row that is its current side in a comparison. The row exists only in
// memory: a caller compares against a lockfile holding it, and nothing is
// written. A Pin written without a ref is reported under the default
// branch's name.
func (l *Live) Current(p Pin) (lockfile.ResolvedSource, error) {
	r, err := l.resolve(p.URL, p.Ref)
	if err != nil {
		return lockfile.ResolvedSource{}, fmt.Errorf("resolve %s: %w", p.ID(), err)
	}
	return lockfile.ResolvedSource{URL: p.URL, Ref: r.Ref, SHA: r.SHA}, nil
}
