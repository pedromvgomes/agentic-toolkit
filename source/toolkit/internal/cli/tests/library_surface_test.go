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

// libraryDir is the library module's root, as a path from the repo root.
const libraryDir = "source/agentic-toolkit"

// libraryModule is the library's module path.
const libraryModule = "go.vipengele.org/agentic-toolkit"

// shippedGoDirs hold the Go code the agtk binary is built from: its own
// packages and the library's.
var shippedGoDirs = []string{"source/toolkit/internal", libraryDir}

// walkShippedGo runs filepath.Walk with fn over each of shippedGoDirs.
func walkShippedGo(repo string, fn filepath.WalkFunc) error {
	for _, dir := range shippedGoDirs {
		if err := filepath.Walk(filepath.Join(repo, dir), fn); err != nil {
			return err
		}
	}
	return nil
}

// libraryAllowedImports are the packages outside its own module that the
// library may import: none reaches the environment or the disk merely by being
// imported. Adding one is a deliberate edit, and one holding functions that read
// or print needs them listed in libraryBannedCalls.
var libraryAllowedImports = []string{
	"context", "errors", "fmt", "io", "io/fs", "path", "path/filepath", "slices", "sort", "strconv", "strings", "time",
}

// libraryBannedCalls are the functions in allowed packages that print, or read
// the terminal, the environment or the filesystem.
var libraryBannedCalls = map[string][]string{
	"fmt":           {"Print", "Printf", "Println", "Scan", "Scanf", "Scanln"},
	"path/filepath": {"Abs", "EvalSymlinks", "Glob", "Walk", "WalkDir"},
	"time":          {"LoadLocation"},
}

// libraryOffences returns what f does that the library may not. It judges the
// file's own imports and calls, not what a dependency does.
func libraryOffences(f *ast.File) []string {
	var offences []string
	locals := map[string][]string{}
	for _, imp := range f.Imports {
		path, _ := strconv.Unquote(imp.Path.Value)
		if !slices.Contains(libraryAllowedImports, path) && path != libraryModule && !strings.HasPrefix(path, libraryModule+"/") {
			offences = append(offences, "imports "+path)
		}
		banned, ok := libraryBannedCalls[path]
		if !ok {
			continue
		}
		local := filepath.Base(path)
		if imp.Name != nil {
			local = imp.Name.Name
		}
		if local == "." {
			offences = append(offences, "dot-imports "+path)
		}
		locals[local] = banned
	}
	ast.Inspect(f, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.SelectorExpr:
			if pkg, ok := n.X.(*ast.Ident); ok && slices.Contains(locals[pkg.Name], n.Sel.Name) {
				offences = append(offences, "names "+pkg.Name+"."+n.Sel.Name)
			}
		case *ast.CallExpr:
			if id, ok := n.Fun.(*ast.Ident); ok && (id.Name == "print" || id.Name == "println") {
				offences = append(offences, "calls "+id.Name)
			}
		}
		return true
	})
	return offences
}

// The library reads nothing of its own and does not depend on agtk (ADR 0078):
// its caller gives it everything it works on.
func TestTheLibraryReadsStartsAndPrintsNothing(t *testing.T) {
	repo := repoRoot(t)
	files := 0
	fset := token.NewFileSet()
	err := filepath.WalkDir(filepath.Join(repo, libraryDir), func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return err
		}
		f, err := parser.ParseFile(fset, path, nil, parser.SkipObjectResolution)
		if err != nil {
			return err
		}
		files++
		for _, offence := range libraryOffences(f) {
			t.Errorf("%s %s", filepath.ToSlash(mustRel(t, repo, path)), offence)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk %s: %v", libraryDir, err)
	}
	if files == 0 {
		t.Fatalf("%s holds no Go file, so this guard is not where it looks", libraryDir)
	}
	mod, err := os.ReadFile(filepath.Join(repo, libraryDir, "go.mod"))
	if err != nil || !strings.Contains(string(mod), "module "+libraryModule+"\n") {
		t.Fatalf("%s is not module %s: %v", libraryDir, libraryModule, err)
	}
}

// Each thing the library may not do is recognised, so the guard over its files
// does not pass by being blind to one.
func TestTheLibraryGuardRecognisesEachOffence(t *testing.T) {
	for _, src := range []string{
		`import _ "github.com/pedromvgomes/agentic-toolkit/internal/memory"`,
		`import "os"; var _ = os.Getenv("HOME")`,
		`import "syscall"; var _, _ = syscall.Getenv("HOME")`,
		`import "os"; var _, _ = os.ReadFile("f")`,
		`import "io/ioutil"; var _, _ = ioutil.ReadFile("f")`,
		`import "path/filepath"; var _, _ = filepath.Glob("*")`,
		`import "os/exec"; var _ = exec.Command("git")`,
		`import "fmt"; func f() { fmt.Println() }`,
		`import out "fmt"; func f() { out.Printf("") }`,
		`import . "fmt"; func f() { Println() }`,
		`import "log"; func f() { log.Print() }`,
		`import "log/slog"; func f() { slog.Info("") }`,
		`func f() { println() }`,
		`import "net/http"; var _, _ = http.Get("u")`,
		`import "text/template"; var _, _ = template.ParseFiles("f")`,
		`import "html/template"; var _, _ = template.ParseFiles("f")`,
		`import "archive/zip"; var _, _ = zip.OpenReader("f")`,
		`import "crypto/tls"; var _, _ = tls.LoadX509KeyPair("c", "k")`,
		`import "go/parser"; var _, _ = parser.ParseFile(nil, "f", nil, 0)`,
		`import "plugin"; var _, _ = plugin.Open("f")`,
		`import "time"; var _, _ = time.LoadLocation("Europe/Lisbon")`,
	} {
		if len(libraryOffences(parseLibrarySource(t, src))) == 0 {
			t.Errorf("no offence found in %s", src)
		}
	}
}

// What the library may do is not an offence: the allowed packages and its own.
func TestTheLibraryGuardAcceptsAllowedImports(t *testing.T) {
	src := `import (
		"context"
		"errors"
		"fmt"
		"io"
		"io/fs"
		"path"
		"path/filepath"
		"slices"
		"sort"
		"strconv"
		"strings"
		"time"

		_ "go.vipengele.org/agentic-toolkit"
		_ "go.vipengele.org/agentic-toolkit/sub"
	); var _ = fmt.Sprintf("")`
	if offences := libraryOffences(parseLibrarySource(t, src)); len(offences) != 0 {
		t.Errorf("offences found in allowed source: %v", offences)
	}
}

// parseLibrarySource parses src as the body of a Go file.
func parseLibrarySource(t *testing.T, src string) *ast.File {
	t.Helper()
	f, err := parser.ParseFile(token.NewFileSet(), "x.go", "package x; "+src, parser.SkipObjectResolution)
	if err != nil {
		t.Fatalf("parse %s: %v", src, err)
	}
	return f
}
