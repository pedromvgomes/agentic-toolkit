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

// libraryModule is the library's module path, and agtkModule the one it must
// not depend on.
const (
	libraryModule = "go.vipengele.org/agentic-toolkit"
	agtkModule    = "github.com/pedromvgomes/agentic-toolkit"
)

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

// libraryBannedImports are the packages that read the environment or a file,
// start a program or print. The errors a library needs from os are in io/fs.
var libraryBannedImports = []string{
	"os", "os/exec", "os/user", "io/ioutil", "syscall", "log", "log/slog", "golang.org/x/sys",
}

// libraryBannedCalls are the functions that print, or read the terminal or the
// filesystem, in packages the library may otherwise use.
var libraryBannedCalls = map[string][]string{
	"fmt":           {"Print", "Printf", "Println", "Scan", "Scanf", "Scanln"},
	"path/filepath": {"Abs", "EvalSymlinks", "Glob", "Walk", "WalkDir"},
}

// libraryOffences returns what f does that the library may not. It judges the
// file's own imports and calls, not what a dependency does.
func libraryOffences(f *ast.File) []string {
	var offences []string
	locals := map[string][]string{}
	for _, imp := range f.Imports {
		path, _ := strconv.Unquote(imp.Path.Value)
		if path == agtkModule || strings.HasPrefix(path, agtkModule+"/") {
			offences = append(offences, "imports agtk's "+path)
		}
		if slices.Contains(libraryBannedImports, path) || strings.HasPrefix(path, "golang.org/x/sys/") {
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
	} {
		f, err := parser.ParseFile(token.NewFileSet(), "x.go", "package x; "+src, parser.SkipObjectResolution)
		if err != nil {
			t.Fatalf("parse %s: %v", src, err)
		}
		if len(libraryOffences(f)) == 0 {
			t.Errorf("no offence found in %s", src)
		}
	}
}
