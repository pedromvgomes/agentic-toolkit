package bump

import (
	"io/fs"
	"slices"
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

// narrowedPlan is a plan whose skill "a" from cacheSrc is a winner with the
// given fallbacks, each a bundle of tree named by its directory.
func narrowedPlan(t *testing.T, tree *openOnly, fallbacks map[definitions.Platform]string) *resolver.Plan {
	t.Helper()
	def := func(dir, stackName string) resolver.PlannedDefinition {
		sub, err := fs.Sub(tree, dir)
		if err != nil {
			t.Fatal(err)
		}
		return resolver.PlannedDefinition{
			Category: definitions.CategorySkill, Name: "a", SourceURL: cacheSrc.URL, SourceRef: cacheSrc.Ref,
			SourceFS: sub, RepoFS: tree, EntryPath: "SKILL.md", StackName: stackName,
		}
	}
	winner := def("a", "winner")
	winner.Fallbacks = map[definitions.Platform]resolver.PlannedDefinition{}
	for p, dir := range fallbacks {
		winner.Fallbacks[p] = def(dir, "stack-"+dir)
	}
	return &resolver.Plan{Definitions: []resolver.PlannedDefinition{winner}}
}

// A fallback's part of the selection names the platform it renders for, so
// the same fallback standing in on another platform selects differently.
func TestSelectionNamesThePlatformAFallbackRendersFor(t *testing.T) {
	tree := cacheSkills(map[string]string{"a": "winner", "b": "fallback"})
	codex, ok := selection(narrowedPlan(t, tree, map[definitions.Platform]string{definitions.PlatformCodex: "b"}), &Provider{}, cacheSrc)
	if !ok || !strings.Contains(codex, "fallback\x00codex\x00") {
		t.Fatalf("selection = %q (%v), want the fallback named with codex", codex, ok)
	}
	cursor, _ := selection(narrowedPlan(t, tree, map[definitions.Platform]string{definitions.PlatformCursor: "b"}), &Provider{}, cacheSrc)
	if codex == cursor {
		t.Errorf("a fallback for codex and one for cursor select the same: %q", codex)
	}
}

// Fallbacks for different platforms are hashed under keys of their own, so
// neither displaces the other or the winner.
func TestContentOfKeysEachFallbackByItsPlatform(t *testing.T) {
	tree := cacheSkills(map[string]string{"a": "winner", "b": "for cursor", "c": "for codex"})
	plan := narrowedPlan(t, tree, map[definitions.Platform]string{
		definitions.PlatformCursor: "b",
		definitions.PlatformCodex:  "c",
	})
	got, err := contentOf(plan, &Provider{}, map[srcKey]bool{cacheSrc: true}, true)
	if err != nil {
		t.Fatal(err)
	}
	var keys []string
	for k := range got {
		keys = append(keys, strings.ReplaceAll(k, "\x00", "/"))
	}
	for _, want := range []string{"definition/skill/a", "definition/fallback/cursor/skill/a", "definition/fallback/codex/skill/a"} {
		if !slices.Contains(keys, want) {
			t.Errorf("keys = %v, want %s among them", keys, want)
		}
	}
	if len(keys) != 3 {
		t.Errorf("keys = %v, want the winner's and one per fallback", keys)
	}
}

// A hook a source provides both as a narrowed winner and as the fallback it
// displaced is one executable definition of that source, listed once.
func TestChildOfListsAnExecutableWinnerAndItsFallbackOnce(t *testing.T) {
	hook := func(stackName string) resolver.PlannedDefinition {
		return resolver.PlannedDefinition{
			Category: definitions.CategoryHook, Name: "guard", Definition: &definitions.Hook{},
			SourceURL: cacheSrc.URL, SourceRef: cacheSrc.Ref, StackName: stackName,
		}
	}
	winner := hook("narrowed")
	winner.Fallbacks = map[definitions.Platform]resolver.PlannedDefinition{definitions.PlatformCodex: hook("everywhere")}
	plan := &resolver.Plan{Definitions: []resolver.PlannedDefinition{winner}}

	got := childOf(plan, &Provider{}, cacheSrc).Executable
	if len(got) != 1 || got[0].Name != "guard" {
		t.Errorf("Executable = %+v, want guard once", got)
	}
}
