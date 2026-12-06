package bump

import (
	"cmp"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"slices"
	"strings"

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
	// stack file under `stacks/`, or the Catalog's path for a reference a
	// Catalog Definition makes.
	Origins []string
}

// ID is the Pin's identifier, `git:<url>@<ref>`.
func (p Pin) ID() string { return "git:" + p.URL + "@" + p.Ref }

// ScannedStack is one stack file under `stacks/`.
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

// Scan is what a Catalog scan found: the stack files under `stacks/`, the
// Catalog's Definitions, and the Pins among their references that no lock
// row covers.
type Scan struct {
	Catalog string
	Stacks  []ScannedStack
	// CatalogDefinitions counts the Definitions the Catalog holds. It is set
	// only when none of them makes a remote reference: a reference the
	// resolver is refused stops the resolution before it can count.
	CatalogDefinitions int
	// CatalogPins counts the remote references the Catalog's Definitions
	// make, locked or not.
	CatalogPins int
	// Pins are the references with no lock row, from the stacks and the
	// Catalog, one per url and ref, sorted by url and ref.
	Pins []Pin
	// Locked are the references an existing lock row covers, one per row,
	// sorted by url and ref, each with the files that make it. A reference
	// matches a row by its exact url and ref: one written without a ref names
	// the remote's default branch and is never covered by the url's only row.
	Locked []Pin
}

// CatalogNote says that the Catalog contributes nothing when none of its
// Definitions makes a remote reference, and is "" otherwise.
func (s *Scan) CatalogNote() string {
	if s.CatalogPins > 0 {
		return ""
	}
	return fmt.Sprintf("catalog %s: no definition carries a pin (%d scanned), so the catalog contributes nothing", s.Catalog, s.CatalogDefinitions)
}

// RootMismatchError is a stack under `stacks/` whose effective `root:` is not
// the Catalog. The stack's bare names resolve under its own root, so a
// Catalog elsewhere would scan Definitions the published stack never names
// and miss the ones it does.
type RootMismatchError struct {
	Stack   string
	Root    string
	Catalog string
}

func (e *RootMismatchError) Error() string {
	return fmt.Sprintf("stack %s resolves its names under root %q, but the catalog is %q: the catalog must be the root of every stack under %s/", e.Stack, e.Root, e.Catalog, stack.StacksDir)
}

// ScanCatalog enumerates the stack files under `stacks/` and the Definitions
// under catalog in the repository fsys, checks that the Catalog is every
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
	out := &Scan{Catalog: catalog}

	stacks, err := scanStacks(fsys)
	if err != nil {
		return nil, err
	}
	var mismatches []error
	for _, s := range stacks {
		if path.Clean(s.Root) != catalog {
			mismatches = append(mismatches, &RootMismatchError{Stack: s.Path, Root: s.Root, Catalog: catalog})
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
	catalogRefs, n, err := catalogRefs(fsys, catalog)
	if err != nil {
		return nil, err
	}
	out.CatalogDefinitions, out.CatalogPins = n, len(catalogRefs)
	for _, k := range catalogRefs {
		add(k, catalog)
	}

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

// scanStacks parses every .yaml or .yml file at or below `stacks/`, sorted by
// path. A repository with no `stacks/` has none; a file that does not parse
// fails the scan, since its references cannot be read.
func scanStacks(fsys fs.FS) ([]ScannedStack, error) {
	var out []ScannedStack
	err := fs.WalkDir(fsys, stack.StacksDir, func(p string, e fs.DirEntry, err error) error {
		if err != nil {
			if p == stack.StacksDir && errors.Is(err, fs.ErrNotExist) {
				return fs.SkipAll
			}
			return err
		}
		if e.IsDir() {
			return nil
		}
		if ext := path.Ext(p); ext != ".yaml" && ext != ".yml" {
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
		return nil, fmt.Errorf("scan %s/: %w", stack.StacksDir, err)
	}
	return out, nil
}

// catalogRefs resolves the Catalog the way the resolver scans a convention
// root, with a provider that refuses every source, and returns the sources
// the refusals name and the number of Definitions resolved. The resolver
// asks for a source only when a Definition references one, so a Catalog
// whose Definitions reference nothing resolves in full and returns none.
func catalogRefs(fsys fs.FS, catalog string) ([]srcKey, int, error) {
	const entry = ".agentic-toolkit.yaml"
	plan, err := resolver.Resolve(&stack.EntryManifest{Root: catalog}, fsys, entry, refuseAll{})
	if err == nil {
		return nil, len(plan.Definitions), nil
	}
	unfetched, rest := splitUnfetched(err)
	if len(rest) > 0 {
		return nil, 0, fmt.Errorf("catalog %s: %w", catalog, errors.Join(rest...))
	}
	out := make([]srcKey, 0, len(unfetched))
	for _, s := range unfetched {
		out = append(out, srcKey(s))
	}
	return out, 0, nil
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
