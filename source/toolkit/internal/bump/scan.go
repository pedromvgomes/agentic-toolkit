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

	"github.com/pedromvgomes/agentic-toolkit/internal/definitions"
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
	dir, err := scanStacksDir(fsys)
	if err != nil {
		return nil, err
	}
	out := &Scan{Catalog: catalog, StacksDir: dir}

	stacks, err := scanStacks(fsys, dir)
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

// scanStacksDir returns the directory whose stack files a scan reads:
// stack.StacksDir when it exists, otherwise a root `stacks/` holding at least
// one stack-shaped .yaml or .yml file, otherwise stack.StacksDir, which then holds none.
// Without the fallback, a repository that sets `bump.catalog` to keep its
// catalog at the root scans no stack at all and reports none of their Pins.
func scanStacksDir(fsys fs.FS) (string, error) {
	if _, err := fs.Stat(fsys, stack.StacksDir); err == nil || !errors.Is(err, fs.ErrNotExist) {
		return stack.StacksDir, nil
	}
	found := false
	err := fs.WalkDir(fsys, rootStacksDir, func(p string, e fs.DirEntry, err error) error {
		if err != nil {
			if p == rootStacksDir && errors.Is(err, fs.ErrNotExist) {
				return fs.SkipAll
			}
			return err
		}
		if e.IsDir() || !isStackFile(p) {
			return nil
		}
		ok, err := hasStackShape(fsys, p)
		if err != nil {
			return err
		}
		if ok {
			found = true
			return fs.SkipAll
		}
		return nil
	})
	if err != nil {
		return "", fmt.Errorf("scan %s/: %w", rootStacksDir, err)
	}
	if found {
		return rootStacksDir, nil
	}
	return stack.StacksDir, nil
}

func isStackFile(p string) bool {
	ext := path.Ext(p)
	return ext == ".yaml" || ext == ".yml"
}

// stackKeys are the top-level keys a Stack declares.
var stackKeys = func() map[string]bool {
	keys := map[string]bool{"description": true, "root": true, "extends": true}
	for _, c := range definitions.AllCategories {
		keys[c.CategoryDir()] = true
	}
	return keys
}()

// hasStackShape reports whether the file at p is a stack candidate under the
// root `stacks/`, which is shared with unrelated YAML such as infrastructure
// templates. A file that is not valid YAML is an error naming it. A document
// that is not a map is not a stack. A map is a candidate when every top-level
// key is a Stack key and one of them is `extends` or a category, or when it
// carries `root` or `extends`; a candidate is then parsed strictly, so a
// misspelled category beside `root:` fails rather than being skipped.
func hasStackShape(fsys fs.FS, p string) (bool, error) {
	raw, err := fs.ReadFile(fsys, p)
	if err != nil {
		return false, err
	}
	var doc any
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		return false, fmt.Errorf("%s: not valid YAML: %w", p, err)
	}
	var keys []string
	switch m := doc.(type) {
	case map[string]any:
		for k := range m {
			keys = append(keys, k)
		}
	case map[any]any:
		for k := range m {
			keys = append(keys, fmt.Sprint(k))
		}
	default:
		return false, nil
	}
	allStack, structural := true, false
	for _, k := range keys {
		switch {
		case k == "root" || k == "extends":
			return true, nil
		case !stackKeys[k]:
			allStack = false
		case k != "description":
			structural = true
		}
	}
	return allStack && structural, nil
}

// scanStacks parses every .yaml or .yml file at or below dir, sorted by path.
// A repository with no dir has none; a file that does not parse fails the
// scan, since its references cannot be read. Under the root `stacks/`, a file
// that is not valid YAML fails the scan, a file hasStackShape does not judge
// a stack candidate is skipped, and every candidate is parsed strictly.
func scanStacks(fsys fs.FS, dir string) ([]ScannedStack, error) {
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
		if dir == rootStacksDir {
			ok, err := hasStackShape(fsys, p)
			if err != nil {
				return err
			}
			if !ok {
				return nil
			}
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
