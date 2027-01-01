package tests

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	"go.pedromvgomes.dev/agentic-toolkit/github"
)

// The library's GitHub client, as a path from the repo root and as an import
// path. The App's client is built on its transport, and a caller's token is
// spent through its ReadClient and LabelClient.
const (
	clientPackage    = libraryDir + "/github"
	clientImportPath = libraryModule + "/github"
)

// transportNames are what the client package exports that can post, or that
// reports ByViewer as GitHub gives it: the Transport and the functions over it.
var transportNames = []string{
	"Transport", "NewTransport", "ReviewThreadsAsViewer", "AnsweredThreadsAsViewer", "SubmittedReviewsAsViewer",
}

// A Transport posts whatever its token allows, and the functions over one report
// a comment as the viewer's. Under a caller's token the first posts as somebody
// who is not the App and the second lets the change's author speak as the App
// (ADR 0019), so only the package that holds the App's credential names them.
func TestOnlyTheAppsPackageNamesTheTransport(t *testing.T) {
	repo := repoRoot(t)
	const appPackage = "source/toolkit/internal/githubapp"
	var offenders []string
	named := map[string]bool{}
	fset := token.NewFileSet()
	for _, dir := range []string{moduleDir, libraryDir} {
		err := filepath.Walk(filepath.Join(repo, dir), func(path string, info os.FileInfo, err error) error {
			if err != nil || info.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return err
			}
			f, parseErr := parser.ParseFile(fset, path, nil, parser.SkipObjectResolution)
			if parseErr != nil {
				return parseErr
			}
			rel := filepath.ToSlash(mustRel(t, repo, path))
			pkg := filepath.ToSlash(filepath.Dir(rel))
			if pkg == clientPackage {
				for _, name := range transportHandedOut(f) {
					offenders = append(offenders, rel+" hands out a Transport through "+name)
				}
				return nil
			}
			for _, imp := range f.Imports {
				if importPath, _ := strconv.Unquote(imp.Path.Value); importPath != clientImportPath {
					continue
				}
				local := "github"
				if imp.Name != nil {
					local = imp.Name.Name
				}
				if local == "." {
					offenders = append(offenders, rel+" dot-imports "+clientImportPath)
				}
				ast.Inspect(f, func(n ast.Node) bool {
					sel, ok := n.(*ast.SelectorExpr)
					if !ok || !slices.Contains(transportNames, sel.Sel.Name) {
						return true
					}
					if x, ok := sel.X.(*ast.Ident); !ok || x.Name != local {
						return true
					}
					if pkg == appPackage {
						named[sel.Sel.Name] = true
					} else {
						offenders = append(offenders, rel+":"+strconv.Itoa(fset.Position(sel.Pos()).Line)+" names github."+sel.Sel.Name)
					}
					return true
				})
			}
			return nil
		})
		if err != nil {
			t.Fatalf("walk %s: %v", dir, err)
		}
	}
	for _, name := range transportNames {
		if !named[name] {
			t.Errorf("%s does not name github.%s, so this guard is not where it looks", appPackage, name)
		}
	}
	if len(offenders) > 0 {
		t.Errorf("a transport, or a read that says what its viewer wrote, is reached outside %s: %v", appPackage, offenders)
	}
}

// transportHandedOut returns what f, a file of the client package, exports that
// names Transport in its signature or in an exported field, beyond
// transportNames, which are guarded by name.
func transportHandedOut(f *ast.File) []string {
	names := func(n ast.Node) bool {
		found := false
		ast.Inspect(n, func(n ast.Node) bool {
			id, ok := n.(*ast.Ident)
			found = found || ok && id.Name == "Transport"
			return true
		})
		return found
	}
	var out []string
	for _, decl := range f.Decls {
		switch d := decl.(type) {
		case *ast.FuncDecl:
			if d.Name.IsExported() && !slices.Contains(transportNames, d.Name.Name) && names(d.Type) {
				out = append(out, d.Name.Name)
			}
		case *ast.GenDecl:
			for _, spec := range d.Specs {
				switch s := spec.(type) {
				case *ast.ValueSpec:
					if slices.ContainsFunc(s.Names, (*ast.Ident).IsExported) && names(s) {
						out = append(out, s.Names[0].Name)
					}
				case *ast.TypeSpec:
					if !s.Name.IsExported() || s.Name.Name == "Transport" {
						continue
					}
					st, ok := s.Type.(*ast.StructType)
					if !ok {
						if names(s.Type) {
							out = append(out, s.Name.Name)
						}
						continue
					}
					for _, field := range st.Fields.List {
						exported := len(field.Names) == 0 || slices.ContainsFunc(field.Names, (*ast.Ident).IsExported)
						if exported && names(field.Type) {
							out = append(out, s.Name.Name)
						}
					}
				}
			}
		}
	}
	return out
}

// Each way the client package could hand out a Transport is recognised, and the
// ways it keeps one are not taken for it. An Option that is a function is one:
// a caller could write one that keeps the Transport it is applied to.
func TestTheTransportGuardRecognisesEachWayOut(t *testing.T) {
	for src, want := range map[string]bool{
		`func (r *ReadClient) ReadTransport() *Transport { return r.t }`: true,
		`func Unwrap(r *ReadClient) *Transport { return r.t }`:           true,
		`type Option func(*Transport)`:                                   true,
		`type ReadClient struct { T *Transport }`:                        true,
		`type ReadClient struct { *Transport }`:                          true,
		`type Handle = Transport`:                                        true,
		`var Shared *Transport`:                                          true,
		`type ReadClient struct { t *Transport }`:                        false,
		`type Option struct { apply func(*Transport) }`:                  false,
		`func (t *Transport) Call() {}`:                                  false,
		`func NewTransport() *Transport { return nil }`:                  false,
	} {
		f, err := parser.ParseFile(token.NewFileSet(), "x.go", "package github; "+src, parser.SkipObjectResolution)
		if err != nil {
			t.Fatal(err)
		}
		if got := len(transportHandedOut(f)) > 0; got != want {
			t.Errorf("%s hands out a Transport: %v, want %v", src, got, want)
		}
	}
}

// assertHandsOutNothing fails when client, a pointer to a struct, has a field a
// caller could reach what it wraps through: an exported one, or an embedded one,
// whose methods are promoted onto it.
func assertHandsOutNothing(t *testing.T, client reflect.Type) {
	t.Helper()
	for i := range client.Elem().NumField() {
		field := client.Elem().Field(i)
		if field.IsExported() {
			t.Errorf("%s exports its field %s, so a caller could reach what it wraps", client, field.Name)
		}
		if field.Anonymous {
			t.Errorf("%s embeds %s, so the embedded type's methods are promoted onto it", client, field.Type)
		}
	}
}

// Every client keeps its transport to itself.
func TestNoClientHandsOutItsTransport(t *testing.T) {
	assertHandsOutNothing(t, reflect.TypeFor[*github.ReadClient]())
	assertHandsOutNothing(t, reflect.TypeFor[*github.LabelClient]())
}
