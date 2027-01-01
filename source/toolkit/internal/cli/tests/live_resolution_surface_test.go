package tests

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// moduleDir is agtk's module root, as a path from the repo root.
const moduleDir = "source/toolkit"

// sourceStoreDir is the package that defines the live provider and the
// prober, as a path from the repo root. Its own files construct both, so the
// guard walks every package but this one.
const sourceStoreDir = "source/toolkit/internal/sourcestore"

// sourceStoreImportPath is the same package as an import path.
const sourceStoreImportPath = "github.com/pedromvgomes/agentic-toolkit/internal/sourcestore"

// bumpImportPath is the package that judges a pin against what its remote
// offers now.
const bumpImportPath = "github.com/pedromvgomes/agentic-toolkit/internal/bump"

// liveResolutionNames are the sourcestore names that resolve a ref against a
// remote as it is now rather than as the lockfile froze it: the live provider,
// the lock-first provider that falls back to it, and the prober, as
// constructors and as types.
var liveResolutionNames = map[string]bool{
	"NewLiveProvider":      true,
	"LiveProvider":         true,
	"NewLockFirstProvider": true,
	"LockFirstProvider":    true,
	"NewProber":            true,
	"Prober":               true,
}

// liveResolutionMethods are the sourcestore methods that resolve a ref live
// whatever the lockfile pins. A method is called on a value, which a file can
// hold without importing sourcestore, so a call to one is found on any
// receiver.
var liveResolutionMethods = map[string]bool{
	"ProvideLive": true,
}

// liveResolutionAllowed are the only non-test files, as paths from the repo
// root, that may name a live resolution name or import internal/bump: `lock`
// and `sync`, which write the lockfile, the `bump` command, which reports
// what a lockfile pin would move to, and render's --with, whose stack is
// resolved live for one run (ADR 0038). Every other command reads what the
// lockfile pins and nothing newer.
var liveResolutionAllowed = []string{
	"source/toolkit/internal/cli/lock.go",
	"source/toolkit/internal/cli/sync.go",
	"source/toolkit/internal/cli/bump.go",
	"source/toolkit/internal/cli/bumpcheck.go",
	"source/toolkit/internal/cli/render_with.go",
}

// lockfileReadingCommands are the commands that must render, plan, fetch and
// report from the lockfile alone, as paths from the repo root. render reaches
// live resolution only through render_with.go, for a --with stack, so its own
// file names none of it.
var lockfileReadingCommands = []string{
	"source/toolkit/internal/cli/render.go",
	"source/toolkit/internal/cli/plan.go",
	"source/toolkit/internal/cli/fetch.go",
	"source/toolkit/internal/cli/status.go",
}

// liveResolutionUse is one place a non-test file reaches live resolution.
type liveResolutionUse struct {
	file string
	what string
}

// scanLiveResolution walks every non-test Go file of both modules outside
// sourcestore and returns each import of internal/bump, each live resolution
// name and each call of a live resolution method it finds, by file.
func scanLiveResolution(t *testing.T, repo string) []liveResolutionUse {
	t.Helper()
	var uses []liveResolutionUse
	fset := token.NewFileSet()
	walk := func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if path == filepath.Join(repo, sourceStoreDir) || d.Name() == "testdata" || d.Name() == "vendor" {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		f, parseErr := parser.ParseFile(fset, path, nil, parser.SkipObjectResolution)
		if parseErr != nil {
			return parseErr
		}
		rel := filepath.ToSlash(mustRel(t, repo, path))
		local := ""
		for _, imp := range f.Imports {
			importPath, _ := strconv.Unquote(imp.Path.Value)
			switch importPath {
			case bumpImportPath:
				uses = append(uses, liveResolutionUse{rel, "imports " + bumpImportPath})
			case sourceStoreImportPath:
				local = "sourcestore"
				if imp.Name != nil {
					local = imp.Name.Name
				}
				// A dot import names the live provider unqualified, which
				// the selector walk below cannot see.
				if local == "." {
					uses = append(uses, liveResolutionUse{rel, "dot-imports " + sourceStoreImportPath})
				}
			}
		}
		named := local != "" && local != "_" && local != "."
		ast.Inspect(f, func(n ast.Node) bool {
			sel, ok := n.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			line := strconv.Itoa(fset.Position(sel.Pos()).Line)
			if liveResolutionMethods[sel.Sel.Name] {
				uses = append(uses, liveResolutionUse{rel, "calls " + sel.Sel.Name + " at line " + line})
				return true
			}
			pkg, ok := sel.X.(*ast.Ident)
			if !named || !ok || pkg.Name != local || !liveResolutionNames[sel.Sel.Name] {
				return true
			}
			uses = append(uses, liveResolutionUse{rel, "names sourcestore." + sel.Sel.Name + " at line " + line})
			return true
		})
		return nil
	}
	for _, dir := range []string{moduleDir, libraryDir} {
		if err := filepath.WalkDir(filepath.Join(repo, dir), walk); err != nil {
			t.Fatalf("walk %s: %v", dir, err)
		}
	}
	return uses
}

// sourceStoreDeclares fails the calling test unless sourcestore still
// declares every live resolution name and method. A renamed constructor is
// named by no file, so a guard looking for the old name would pass while
// asserting nothing.
func sourceStoreDeclares(t *testing.T, repo string) {
	t.Helper()
	declared := map[string]bool{}
	methods := map[string]bool{}
	pkgs, err := os.ReadDir(filepath.Join(repo, sourceStoreDir))
	if err != nil {
		t.Fatalf("read %s: %v", sourceStoreDir, err)
	}
	fset := token.NewFileSet()
	for _, e := range pkgs {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".go") || strings.HasSuffix(e.Name(), "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, filepath.Join(repo, sourceStoreDir, e.Name()), nil, parser.SkipObjectResolution)
		if err != nil {
			t.Fatalf("parse %s: %v", e.Name(), err)
		}
		for _, decl := range f.Decls {
			switch d := decl.(type) {
			case *ast.FuncDecl:
				if d.Recv == nil {
					declared[d.Name.Name] = true
				} else {
					methods[d.Name.Name] = true
				}
			case *ast.GenDecl:
				for _, spec := range d.Specs {
					if ts, ok := spec.(*ast.TypeSpec); ok {
						declared[ts.Name.Name] = true
					}
				}
			}
		}
	}
	for name := range liveResolutionNames {
		if !declared[name] {
			t.Fatalf("%s declares no %s, so the guard looks for a name nothing can use", sourceStoreDir, name)
		}
	}
	for name := range liveResolutionMethods {
		if !methods[name] {
			t.Fatalf("%s declares no method %s, so the guard looks for a call nothing can make", sourceStoreDir, name)
		}
	}
}

// Only `lock`, `sync`, `bump` and render's --with resolve a ref against a
// remote as it is now. Every other command, and render without --with, works
// from what the lockfile pins: a live lookup there would render, plan or fetch
// content nobody locked, and a moved tag upstream would change a repo without
// a lockfile diff anyone reviewed. Holding this
// as a list of files rather than a convention means a command reaching for
// live resolution has to widen the list, in a diff a reviewer sees.
func TestOnlyTheNamedFilesResolveARefLive(t *testing.T) {
	repo := repoRoot(t)
	sourceStoreDeclares(t, repo)
	for _, file := range liveResolutionAllowed {
		if _, err := os.Stat(filepath.Join(repo, file)); err != nil {
			t.Fatalf("the allow-list names %s, which does not exist: %v", file, err)
		}
	}
	uses := scanLiveResolution(t, repo)
	if len(uses) == 0 {
		t.Fatal("no file resolves a ref live, so this guard is not where it looks")
	}
	for _, u := range uses {
		if !slices.Contains(liveResolutionAllowed, u.file) {
			t.Errorf("%s %s; only these files may resolve a ref live or import internal/bump: %v", u.file, u.what, liveResolutionAllowed)
		}
	}
}

// render, plan, fetch and status read what the lockfile pins and nothing
// newer, so none of them is on the allow-list and none reaches live
// resolution. render's --with stack, the one thing it resolves live, does so
// from render_with.go, which is on the allow-list.
func TestTheLockfileReadingCommandsDoNotResolveLive(t *testing.T) {
	repo := repoRoot(t)
	sourceStoreDeclares(t, repo)
	uses := scanLiveResolution(t, repo)
	for _, file := range lockfileReadingCommands {
		if _, err := os.Stat(filepath.Join(repo, file)); err != nil {
			t.Fatalf("%s does not exist, so the guard cannot vouch for it: %v", file, err)
		}
		if slices.Contains(liveResolutionAllowed, file) {
			t.Errorf("%s is on the live resolution allow-list: %v", file, liveResolutionAllowed)
		}
		for _, u := range uses {
			if u.file == file {
				t.Errorf("%s %s", u.file, u.what)
			}
		}
	}
}
