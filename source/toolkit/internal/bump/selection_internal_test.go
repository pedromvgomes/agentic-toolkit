package bump

import (
	"io/fs"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/pedromvgomes/agentic-toolkit/internal/definitions"
	"github.com/pedromvgomes/agentic-toolkit/internal/lockfile"
	"github.com/pedromvgomes/agentic-toolkit/internal/resolver"
	"github.com/pedromvgomes/agentic-toolkit/internal/stack"
)

func TestSelectionNamesACopyActionsSource(t *testing.T) {
	tree := cacheSkills(map[string]string{"a": "1"})
	sub, err := fs.Sub(tree, "a")
	if err != nil {
		t.Fatal(err)
	}
	def := func(actions ...stack.Action) *resolver.Plan {
		return &resolver.Plan{Definitions: []resolver.PlannedDefinition{{
			Category: definitions.CategorySkill, Name: "a", SourceURL: cacheSrc.URL, SourceRef: cacheSrc.Ref,
			SourceFS: sub, RepoFS: tree, EntryPath: "SKILL.md", Actions: actions,
		}}}
	}
	with, ok := selection(def(stack.Action{Copy: &stack.CopyAction{From: "docs/x.md"}}, stack.Action{}), &Provider{}, cacheSrc)
	if !ok || !strings.Contains(with, "docs/x.md") {
		t.Errorf("selection = %q (%v), want the copy action's source in it", with, ok)
	}
	without, _ := selection(def(), &Provider{}, cacheSrc)
	if with == without {
		t.Error("a copy action does not change the selection")
	}
}

func TestSelectionNamesOnlyTheStackFilesOfItsSource(t *testing.T) {
	other := srcKey{URL: "https://h/o/other.git", Ref: "v1"}
	prov := &Provider{requested: map[srcKey]srcKey{
		{URL: cacheSrc.URL, Ref: "v1"}:   cacheSrc,
		{URL: other.URL, Ref: other.Ref}: other,
	}}
	plan := &resolver.Plan{StackOrder: []string{
		cacheSrc.URL + "/stacks/mine.yaml@v1",
		other.URL + "/stacks/theirs.yaml@v1",
	}}
	got, ok := selection(plan, prov, cacheSrc)
	if !ok || !strings.Contains(got, "stacks/mine.yaml") || strings.Contains(got, "theirs.yaml") {
		t.Errorf("selection = %q (%v), want only the stack file of the source", got, ok)
	}
}

func TestLocationInReadsTheDirectoryOfASubtree(t *testing.T) {
	tree := &openOnly{fstest.MapFS{"a/b/SKILL.md": file("x")}}
	sub, err := fs.Sub(tree, "a/b")
	if err != nil {
		t.Fatal(err)
	}
	if dir, ok := locationIn(sub, tree); !ok || dir != "a/b" {
		t.Errorf("locationIn = %q, %v, want a/b", dir, ok)
	}
	if dir, ok := locationIn(tree, tree); !ok || dir != "." {
		t.Errorf("locationIn of the repository itself = %q, %v, want .", dir, ok)
	}
	nested, err := fs.Sub(&openOnly{sub}, "c")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := locationIn(nested, tree); ok {
		t.Error("a subtree over a different filesystem is located in the repository")
	}
}

type comparableFS struct{ id int }

func (comparableFS) Open(string) (fs.File, error) { return nil, fs.ErrNotExist }

func TestSameFSComparesComparableValuesByEquality(t *testing.T) {
	if !sameFS(comparableFS{1}, comparableFS{1}) {
		t.Error("equal comparable filesystems differ")
	}
	if sameFS(comparableFS{1}, comparableFS{2}) {
		t.Error("different comparable filesystems are the same")
	}
	if sameFS(nil, comparableFS{1}) || sameFS(comparableFS{1}, nil) {
		t.Error("a nil filesystem is the same as another")
	}
	m := fstest.MapFS{}
	if !sameFS(m, m) || sameFS(m, fstest.MapFS{}) {
		t.Error("maps are not compared by identity")
	}
}

func TestOriginsCountsLockRowsFromTheConsumerOnlyWhenItHoldsThePinsRow(t *testing.T) {
	const url = "https://h/o/r.git"
	base := &resolver.Plan{Diagnostics: []resolver.Diagnostic{{Kind: resolver.DiagImplicitSource, SourceURL: url, StackName: "git:stack"}}}
	row := func(ref string) lockfile.ResolvedSource { return lockfile.ResolvedSource{URL: url, Ref: ref, SHA: "s"} }
	move := Move{URL: url, Ref: "v1"}
	for _, tc := range []struct {
		name     string
		consumer []lockfile.ResolvedSource
		want     []string
	}{
		{"the consumer lacks the pin's row", []lockfile.ResolvedSource{row("v2"), row("v3")}, []string{"git:stack"}},
		{"the consumer holds the pin's row among others", []lockfile.ResolvedSource{row("v1"), row("v2")}, nil},
	} {
		req := Request{
			Lock:     &lockfile.Lockfile{Sources: []lockfile.ResolvedSource{row("v1")}},
			Consumer: &lockfile.Lockfile{Sources: tc.consumer},
			Move:     move,
		}
		got := origins(req, nil, base, &Provider{})
		if strings.Join(got, ",") != strings.Join(tc.want, ",") {
			t.Errorf("%s: origins = %v, want %v", tc.name, got, tc.want)
		}
	}
}

type unsharedFS struct{ s []int }

func (unsharedFS) Open(string) (fs.File, error) { return nil, fs.ErrNotExist }

func TestSameFSTreatsUncomparableValuesAsDifferent(t *testing.T) {
	a := unsharedFS{s: []int{1}}
	if sameFS(a, a) {
		t.Error("an uncomparable filesystem value is the same as itself")
	}
	if _, ok := locationIn(comparableFS{1}, comparableFS{2}); ok {
		t.Error("a value that is not a subtree is located")
	}
}

func TestAHashIsKeyedOnlyWhenTheCommitAndTheDirectoriesAreKnown(t *testing.T) {
	tree := cacheSkills(map[string]string{"a": "1"})
	b := cacheBase(t, NewHashCache(), "s1", tree, "a")
	if _, ok := b.hashKey(srcKey{URL: "https://h/o/unknown.git", Ref: "v1"}); ok {
		t.Error("a source read at no known commit is keyed")
	}
	if _, ok := b.hashKey(cacheSrc); !ok {
		t.Error("a source read at a known commit is not keyed")
	}
	b.plan.Definitions[0].SourceFS = fstest.MapFS{}
	if _, ok := b.hashKey(cacheSrc); ok {
		t.Error("a Definition outside the repository's tree is keyed")
	}
}

func TestLocationInReturnsNoDirectoryWhenItCannotLocateTheSubtree(t *testing.T) {
	tree := &openOnly{fstest.MapFS{"a/SKILL.md": file("x")}}
	sub, err := fs.Sub(tree, "a")
	if err != nil {
		t.Fatal(err)
	}
	nested, err := fs.Sub(&openOnly{sub}, "c")
	if err != nil {
		t.Fatal(err)
	}
	for name, got := range map[string]fs.FS{"not a subtree": comparableFS{1}, "a subtree over another filesystem": nested} {
		if dir, ok := locationIn(got, tree); ok || dir != "" {
			t.Errorf("%s: locationIn = %q, %v, want an empty directory and false", name, dir, ok)
		}
	}
}

func TestSelectionIsEmptyWhenADefinitionCannotBeLocated(t *testing.T) {
	tree := cacheSkills(map[string]string{"a": "1"})
	plan := &resolver.Plan{Definitions: []resolver.PlannedDefinition{{
		Category: definitions.CategorySkill, Name: "a", SourceURL: cacheSrc.URL, SourceRef: cacheSrc.Ref,
		SourceFS: fstest.MapFS{}, RepoFS: tree, EntryPath: "SKILL.md",
	}}}
	if sel, ok := selection(plan, &Provider{}, cacheSrc); ok || sel != "" {
		t.Errorf("selection = %q, %v, want an empty selection and false", sel, ok)
	}
}

func TestCountCatalogDefinitionsCountsNothingWhenTheCatalogFails(t *testing.T) {
	fsys := fstest.MapFS{"definitions/skills/bad/SKILL.md": file("---\nname: [unterminated\n---\n")}
	if n, err := countCatalogDefinitions(fsys, "definitions"); err == nil || n != 0 {
		t.Errorf("count = %d, err = %v, want 0 and an error", n, err)
	}
	ok := fstest.MapFS{"definitions/skills/a/SKILL.md": file("---\nname: a\ndescription: d\n---\nbody\n")}
	if n, err := countCatalogDefinitions(ok, "definitions"); err != nil || n != 1 {
		t.Errorf("count = %d, err = %v, want 1", n, err)
	}
}
