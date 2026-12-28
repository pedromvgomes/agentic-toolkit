package bump

import (
	"errors"
	"fmt"
	"io/fs"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/pedromvgomes/agentic-toolkit/internal/definitions"
	"github.com/pedromvgomes/agentic-toolkit/internal/execcontent"
	"github.com/pedromvgomes/agentic-toolkit/internal/lockfile"
	"github.com/pedromvgomes/agentic-toolkit/internal/resolver"
	"github.com/pedromvgomes/agentic-toolkit/internal/sourceref"
	"github.com/pedromvgomes/agentic-toolkit/internal/sourcestore"
	"github.com/pedromvgomes/agentic-toolkit/internal/stack"
)

// leafError is an error with an Unwrap that wraps nothing.
type leafError struct{}

func (leafError) Error() string { return "leaf" }
func (leafError) Unwrap() error { return nil }

// emptyJoin is an error whose Unwrap lists no errors.
type emptyJoin struct{}

func (emptyJoin) Error() string   { return "empty join" }
func (emptyJoin) Unwrap() []error { return nil }

func TestSplitUnfetchedSortsByURLThenRefAndDropsDuplicates(t *testing.T) {
	var errs []error
	for _, s := range []Source{
		{"https://b.example/r.git", "v1"}, {"https://a.example/r.git", "v9"}, {"https://a.example/r.git", "v2"},
		{"https://c.example/r.git", "v1"}, {"https://a.example/r.git", "v10"}, {"https://b.example/r.git", "v0"},
		{"https://d.example/r.git", "a"}, {"https://a.example/r.git", "v2"},
	} {
		errs = append(errs, fmt.Errorf("resolve: %w", &UnfetchedError{URL: s.URL, Ref: s.Ref}))
	}

	got, rest := splitUnfetched(errors.Join(errs...))
	want := []Source{
		{"https://a.example/r.git", "v10"}, {"https://a.example/r.git", "v2"}, {"https://a.example/r.git", "v9"},
		{"https://b.example/r.git", "v0"}, {"https://b.example/r.git", "v1"}, {"https://c.example/r.git", "v1"},
		{"https://d.example/r.git", "a"},
	}
	if len(got) != len(want) {
		t.Fatalf("sources = %+v, want %+v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("sources[%d] = %+v, want %+v", i, got[i], want[i])
		}
	}
	if len(rest) != 0 {
		t.Errorf("rest = %v, want none", rest)
	}
}

func TestSplitUnfetchedKeepsEveryOtherErrorAsALeaf(t *testing.T) {
	plain := errors.New("plain")
	_, rest := splitUnfetched(errors.Join(plain, &UnfetchedError{URL: "u", Ref: "r"}, leafError{}, fmt.Errorf("wrapped: %w", plain)))
	if len(rest) != 3 {
		t.Fatalf("rest = %v, want the plain error, the leaf and the wrapped plain error", rest)
	}
	if rest[1] != (leafError{}) {
		t.Errorf("an error whose Unwrap is nil was not kept as itself: %v", rest[1])
	}
}

func TestStackFileReadsTheSourceAndPathOfAFetchedStack(t *testing.T) {
	requested := map[srcKey]srcKey{
		{URL: "https://h/o/r.git", Ref: "v1"}: {URL: "https://h/o/r.git", Ref: "v1.0.0"},
		{URL: ".git", Ref: "v1"}:              {URL: ".git", Ref: "pinned"},
	}
	for _, tc := range []struct {
		id   string
		want srcKey
		path string
		ok   bool
	}{
		{"https://h/o/r.git/.agentic-toolkit/catalog/stacks/s.yaml@v1", srcKey{"https://h/o/r.git", "v1.0.0"}, ".agentic-toolkit/catalog/stacks/s.yaml", true},
		{"https://h/o/r.git/.agentic-toolkit/catalog/stacks/@v1", srcKey{"https://h/o/r.git", "v1.0.0"}, ".agentic-toolkit/catalog/stacks", true},
		{"https://h/o/r.git@v2:.agentic-toolkit/catalog/stacks/s.yaml", srcKey{"https://h/o/r.git", "v2"}, ".agentic-toolkit/catalog/stacks/s.yaml", true},
		{".git/.agentic-toolkit/catalog/stacks/s.yaml@v1", srcKey{".git", "pinned"}, ".agentic-toolkit/catalog/stacks/s.yaml", true},
		{"https://h/o/r.git/.agentic-toolkit/catalog/stacks/s.yaml", srcKey{}, "", false},
		{"https://h/o/r.git/@v1", srcKey{"https://h/o/r.git", "v1.0.0"}, "", true},
		{"https://u@h/o/r.git/.agentic-toolkit/catalog/stacks/s.yaml", srcKey{}, "", false},
		{"https://h/o/r.git/.agentic-toolkit/catalog/stacks/s.yaml@v9", srcKey{}, ".agentic-toolkit/catalog/stacks/s.yaml", false},
		{"https://h/o/r.git@v2", srcKey{"https://h/o/r.git", "v2"}, "", false},
		{".git@v2:.agentic-toolkit/catalog/stacks/s.yaml", srcKey{".git", "v2"}, ".agentic-toolkit/catalog/stacks/s.yaml", true},
		{"plain", srcKey{}, "", false},
		{"", srcKey{}, "", false},
		{"local:.agentic-toolkit/catalog/stacks/mine.yaml", srcKey{}, "", false},
	} {
		k, p, ok := stackFile(tc.id, requested)
		if k != tc.want || p != tc.path || ok != tc.ok {
			t.Errorf("stackFile(%q) = %+v, %q, %v; want %+v, %q, %v", tc.id, k, p, ok, tc.want, tc.path, tc.ok)
		}
	}
}

func TestRepoKeyCutsAtTheGitBoundary(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"https://h/o/r.git/.agentic-toolkit/catalog/stacks/s.yaml", "https://h/o/r.git"},
		{".git/.agentic-toolkit/catalog/stacks/s.yaml", ".git"},
		{"https://h/o/r", "https://h/o/r"},
	} {
		if got := repoKey(tc.in, "v1"); got != (srcKey{URL: tc.want, Ref: "v1"}) {
			t.Errorf("repoKey(%q) = %+v, want url %q", tc.in, got, tc.want)
		}
	}
}

func file(data string) *fstest.MapFile { return &fstest.MapFile{Data: []byte(data)} }

func TestHashTreeRecordsPathsRelativeToTheHashedDirectory(t *testing.T) {
	fsys := fstest.MapFS{
		"a/x/f.txt": file("same"), "a/g.txt": file("other"),
		"b/x/f.txt": file("same"), "b/g.txt": file("other"),
		"c/x/f.txt": file("same"), "c/g.txt": file("different"),
	}
	a, errA := hashTree(fsys, "a", nil)
	b, errB := hashTree(fsys, "b", nil)
	c, errC := hashTree(fsys, "c", nil)
	if errA != nil || errB != nil || errC != nil {
		t.Fatalf("hash errors: %v %v %v", errA, errB, errC)
	}
	if a != b {
		t.Error("the same tree under two directories hashes differently")
	}
	if a == c {
		t.Error("trees with different content hash alike")
	}
	sub, err := fs.Sub(fsys, "a")
	if err != nil {
		t.Fatal(err)
	}
	if rooted, err := hashTree(sub, ".", nil); err != nil || rooted != a {
		t.Errorf("hash of the directory as a root = %q, %v; want %q", rooted, err, a)
	}
}

func TestHashTreeOfAMissingPathIsMissingAndOfALinkedPathAnError(t *testing.T) {
	fsys := fstest.MapFS{
		"real/f.txt": file("x"),
		"link":       {Data: []byte("real"), Mode: fs.ModeSymlink},
	}
	if h, err := hashTree(fsys, "gone/f.txt", nil); err != nil || h != missing {
		t.Errorf("hash of an absent path = %q, %v; want %q", h, err, missing)
	}
	if h, err := hashTree(nil, "real", nil); err != nil || h != missing {
		t.Errorf("hash with no filesystem = %q, %v; want %q", h, err, missing)
	}
	h, err := hashTree(fsys, "link/f.txt", nil)
	if err == nil {
		t.Error("a path through a symbolic link was hashed")
	}
	if h != "" {
		t.Errorf("hash returned with an error = %q, want empty", h)
	}
}

func TestHashTreeSelectsFilesAndNamesAnEmptySelectionNone(t *testing.T) {
	fsys := fstest.MapFS{"d/readme.md": file("doc"), "empty": {Mode: fs.ModeDir | 0o755}}
	keepNothing := func(string, fs.FileMode) bool { return false }

	if h, err := hashTree(fsys, "d", keepNothing); err != nil || h != none {
		t.Errorf("a tree with no selected file = %q, %v; want %q", h, err, none)
	}
	if h, err := hashTree(fsys, "d/readme.md", keepNothing); err != nil || h != none {
		t.Errorf("a file that is not selected = %q, %v; want %q", h, err, none)
	}
	if h, err := hashTree(fsys, "empty", nil); err != nil || h == none || h == "" {
		t.Errorf("an empty directory with every file selected = %q, %v; want a content hash", h, err)
	}
	if h, err := hashTree(fsys, "empty", keepNothing); err != nil || h != none {
		t.Errorf("an empty directory with a filter = %q, %v; want %q", h, err, none)
	}
}

func TestHashTreeHashesALinkByItsTargetAndNeverFollowsIt(t *testing.T) {
	tree := func(target string) fstest.MapFS {
		return fstest.MapFS{
			"d/f.txt": file("x"),
			"d/link":  {Data: []byte(target), Mode: fs.ModeSymlink},
		}
	}
	without, err := hashTree(fstest.MapFS{"d/f.txt": file("x")}, "d", nil)
	if err != nil {
		t.Fatal(err)
	}
	one, err := hashTree(tree("one"), "d", nil)
	if err != nil {
		t.Fatal(err)
	}
	two, err := hashTree(tree("two"), "d", nil)
	if err != nil {
		t.Fatal(err)
	}
	if one == without || one == two {
		t.Errorf("a link does not change the hash: without %q, one %q, two %q", without, one, two)
	}
}

func TestHashTreeRefusesAFileOverTheSizeBound(t *testing.T) {
	atBound := fstest.MapFS{"f": file(strings.Repeat("x", maxHashedFile))}
	if _, err := hashTree(atBound, "f", nil); err != nil {
		t.Errorf("a file exactly at the bound was refused: %v", err)
	}
	over := fstest.MapFS{"f": file(strings.Repeat("x", maxHashedFile+1))}
	if _, err := hashTree(over, "f", nil); err == nil {
		t.Error("a file over the bound was hashed")
	}
}

func TestDiffListsChangesInKeyOrderWithTheirKind(t *testing.T) {
	mk := func(name, hash, scripts string) item {
		return item{hash: hash, scripts: scripts, change: Change{Kind: ChangeDefinition, Name: name}}
	}
	before, after := map[string]item{}, map[string]item{}
	for _, k := range []string{"g", "c", "i", "a", "e", "b", "h", "d", "f"} {
		before[k], after[k] = mk(k, "1", "s"), mk(k, "2", "s")
	}
	before["k"], after["k"] = mk("k", "1", "s"), mk("k", "1", "s")
	before["j"] = mk("j", "1", "s")
	before["z3"] = mk("z3", "1", "s")
	after["z0"] = mk("z0", "1", none)
	after["z1"] = mk("z1", "1", missing)
	after["z2"] = mk("z2", "1", "abc")
	before["z4"], after["z4"] = mk("z4", "1", "t"), mk("z4", "2", "s")

	got := diff(before, after)
	want := []struct {
		name   string
		op     ChangeOp
		script bool
	}{
		{"a", ChangeModified, false}, {"b", ChangeModified, false}, {"c", ChangeModified, false},
		{"d", ChangeModified, false}, {"e", ChangeModified, false}, {"f", ChangeModified, false},
		{"g", ChangeModified, false}, {"h", ChangeModified, false}, {"i", ChangeModified, false},
		{"j", ChangeRemoved, false},
		{"z0", ChangeAdded, false}, {"z1", ChangeAdded, false}, {"z2", ChangeAdded, true},
		{"z3", ChangeRemoved, false}, {"z4", ChangeModified, true},
	}
	if len(got) != len(want) {
		t.Fatalf("diff = %+v, want %d changes", got, len(want))
	}
	for i, w := range want {
		if got[i].Name != w.name || got[i].Op != w.op || got[i].Script != w.script {
			t.Errorf("diff[%d] = %s %s script=%v, want %s %s script=%v", i, got[i].Op, got[i].Name, got[i].Script, w.op, w.name, w.script)
		}
	}
}

func TestExecutableChangedFlagsTouchedExecutablesAndScriptBundles(t *testing.T) {
	hook := &definitions.Hook{Event: "PreToolUse", Handler: definitions.HookHandler{Type: definitions.HandlerCommand, Command: "x"}}
	plan := &resolver.Plan{Definitions: []resolver.PlannedDefinition{
		{Category: definitions.CategoryHook, Name: "guard", Definition: hook},
		{Category: definitions.CategorySkill, Name: "copier", Definition: &definitions.Skill{}},
		{Category: definitions.CategorySkill, Name: "plain", Definition: &definitions.Skill{}},
		{Category: definitions.CategorySkill, Name: "untouched", Definition: &definitions.Skill{}},
		{Category: definitions.CategorySkill, Name: "gone", Definition: hook},
	}}
	skill, hk := definitions.CategorySkill, definitions.CategoryHook
	got := executableChanged(plan, []Change{
		{Kind: ChangeDefinition, Op: ChangeModified, Category: hk, Name: "guard"},
		{Kind: ChangeCopy, Op: ChangeModified, Category: skill, Name: "copier", Script: true},
		{Kind: ChangeDefinition, Op: ChangeModified, Category: skill, Name: "plain", Script: false},
		{Kind: ChangeStackFile, Op: ChangeModified, Category: skill, Name: "untouched", Script: true},
		{Kind: ChangeDefinition, Op: ChangeRemoved, Category: skill, Name: "gone"},
	})
	if len(got) != 2 {
		t.Fatalf("executable = %+v, want the hook and the script-carrying skill", got)
	}
	if got[0].Name != "guard" || got[0].Reason != execcontent.ReasonHook {
		t.Errorf("executable[0] = %+v, want the changed hook", got[0])
	}
	if got[1].Name != "copier" || got[1].Reason != ReasonScriptContent {
		t.Errorf("executable[1] = %+v, want the skill whose copied file is a script", got[1])
	}
}

func TestShadowedListsOnlyDefinitionsLostToAnotherSource(t *testing.T) {
	const url = "https://h/o/r.git"
	skill, hook := definitions.CategorySkill, definitions.CategoryHook
	lost := func(c definitions.Category, name string) resolver.Diagnostic {
		return resolver.Diagnostic{Kind: resolver.DiagOverride, Category: c, Name: name, SourceURL: url}
	}
	def := func(c definitions.Category, name, srcURL, ref string) resolver.PlannedDefinition {
		return resolver.PlannedDefinition{Category: c, Name: name, SourceURL: srcURL, SourceRef: ref}
	}
	plan := &resolver.Plan{
		Definitions: []resolver.PlannedDefinition{
			def(skill, "bar", url, "v1"),
			def(hook, "foo", url, "v1"),
			def(skill, "foo", "", ""),
			def(skill, "same", url, "v1"),
			def(skill, "other-ref", url, "v2"),
			def(skill, "other-url", "https://elsewhere/o/r.git", "v1"),
			def(hook, "z", "", ""),
			def(skill, "b", "", ""),
			def(skill, "a", "", ""),
			def(hook, "y", "", ""),
		},
		Diagnostics: []resolver.Diagnostic{
			lost(skill, "foo"), lost(skill, "same"), lost(skill, "other-ref"), lost(skill, "other-url"),
			lost(hook, "z"), lost(skill, "b"), lost(skill, "a"), lost(hook, "y"), lost(skill, "no-winner"),
			{Kind: resolver.DiagOverride, Category: skill, Name: "foreign", SourceURL: "https://elsewhere/o/r.git"},
			{Kind: resolver.DiagImplicitSource, Category: skill, Name: "implicit", SourceURL: url},
		},
	}
	got := shadowed(url, map[*resolver.Plan]string{plan: "v1"})
	want := []DefinitionRef{
		{hook, "y"}, {hook, "z"}, {skill, "a"}, {skill, "b"}, {skill, "foo"}, {skill, "no-winner"}, {skill, "other-ref"}, {skill, "other-url"},
	}
	if len(got) != len(want) {
		t.Fatalf("shadowed = %+v, want %+v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("shadowed[%d] = %+v, want %+v", i, got[i], want[i])
		}
	}
}

func TestNewSourcesListsWhatOnlyTheCandidateReachesInOrder(t *testing.T) {
	src := func(url, ref string) resolver.PlannedSource { return resolver.PlannedSource{URL: url, Ref: ref} }
	base := &resolver.Plan{Sources: []resolver.PlannedSource{src("https://a", "v1"), src("https://old", "v1")}}
	cand := &resolver.Plan{Sources: []resolver.PlannedSource{
		src("https://b", "v2"), src("https://a", "v9"), src("https://old", "v1"), src("https://a", "v2"),
		src("https://moved", "v2"), src("https://a", "v10"), src("https://c", "v1"),
	}}
	got := newSources(base, cand, srcKey{URL: "https://moved", Ref: "v2"})
	want := []srcKey{{"https://a", "v10"}, {"https://a", "v2"}, {"https://a", "v9"}, {"https://b", "v2"}, {"https://c", "v1"}}
	if len(got) != len(want) {
		t.Fatalf("new sources = %+v, want %+v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("new sources[%d] = %+v, want %+v", i, got[i], want[i])
		}
	}
}

func TestAChildNoLiveResolutionBehindIsLockedWithTheCandidatesCommit(t *testing.T) {
	hook := &definitions.Hook{Event: "PreToolUse", Handler: definitions.HookHandler{Type: definitions.HandlerCommand, Command: "x"}}
	k := srcKey{URL: "https://c", Ref: "v1"}
	cand := &resolver.Plan{
		Sources: []resolver.PlannedSource{{URL: "https://other", Ref: "v1", SHA: "no"}, {URL: k.URL, Ref: k.Ref, SHA: "sha"}},
		Definitions: []resolver.PlannedDefinition{
			{Category: definitions.CategoryHook, Name: "in", Definition: hook, SourceURL: k.URL, SourceRef: k.Ref},
			{Category: definitions.CategoryHook, Name: "other-url", Definition: hook, SourceURL: "https://other", SourceRef: k.Ref},
			{Category: definitions.CategoryHook, Name: "other-ref", Definition: hook, SourceURL: k.URL, SourceRef: "v2"},
			{Category: definitions.CategorySkill, Name: "inert", Definition: &definitions.Skill{}, SourceURL: k.URL, SourceRef: k.Ref},
		},
	}
	c := childOf(cand, NewProvider(nil, nil, NewLive(nil, time.Time{}, 0), nil), k)
	if !c.Locked || c.Status != ReachEligible || c.SHA != "sha" || c.URL != k.URL || c.Ref != k.Ref {
		t.Errorf("child = %+v, want a locked eligible source at sha", c.Reached)
	}
	if len(c.Executable) != 1 || c.Executable[0].Name != "in" {
		t.Errorf("executable = %+v, want only the hook the child's own source provides", c.Executable)
	}
}

const pinURL = "https://h/o/r.git"

func rows(urls ...string) *lockfile.Lockfile {
	l := &lockfile.Lockfile{Version: lockfile.Version}
	for i, u := range urls {
		l.Sources = append(l.Sources, lockfile.ResolvedSource{URL: u, Ref: fmt.Sprintf("v%d", i+1), SHA: "s"})
	}
	return l
}

func entryOf(t *testing.T, stacks ...string) *stack.EntryManifest {
	t.Helper()
	m, err := stack.ParseEntryManifestBytes(".agentic-toolkit/manifest.yaml", []byte("stacks:\n  - "+strings.Join(stacks, "\n  - ")+"\n"))
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func stackOf(t *testing.T, raw string) *stack.Stack {
	t.Helper()
	st, err := stack.ParseBytes(".agentic-toolkit/catalog/stacks/root.yaml", []byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	return st
}

func originsOf(root Root, lock *lockfile.Lockfile, base *resolver.Plan, requested map[srcKey]srcKey) []string {
	prov := &Provider{requested: requested}
	req := Request{Root: root, Lock: lock, Move: Move{URL: pinURL, Ref: "v1"}}
	return origins(req, &Base{local: map[string][]srcKey{}}, base, prov)
}

func sameStrings(got, want []string) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range got {
		if got[i] != want[i] {
			return false
		}
	}
	return true
}

func TestOriginsAreSortedAndTakenFromEveryKindOfReference(t *testing.T) {
	fsys := fstest.MapFS{
		".agentic-toolkit/catalog/stacks/b.yaml": file("extends:\n  - " + pinURL + "/.agentic-toolkit/catalog/stacks/s.yaml@v1\n"),
		".agentic-toolkit/catalog/stacks/a.yaml": file("skills:\n  - " + pinURL + "/.agentic-toolkit/catalog/skills/foo@v1\n"),
		".agentic-toolkit/catalog/stacks/c.yaml": file("extends:\n  - https://elsewhere/o/r.git/.agentic-toolkit/catalog/stacks/s.yaml@v1\n"),
	}
	base := &resolver.Plan{
		StackOrder: []string{"local:.agentic-toolkit/catalog/stacks/c.yaml", "local:.agentic-toolkit/catalog/stacks/b.yaml", "local:.agentic-toolkit/catalog/stacks/a.yaml", "", "https://up/o/r.git/.agentic-toolkit/catalog/stacks/u.yaml@v1"},
		Diagnostics: []resolver.Diagnostic{
			{Kind: resolver.DiagImplicitSource, SourceURL: pinURL, StackName: "z-implicit"},
			{Kind: resolver.DiagImplicitSource, SourceURL: "https://elsewhere/o/r.git", StackName: "not-this-url"},
			{Kind: resolver.DiagOverride, SourceURL: pinURL, StackName: "not-an-implicit-source"},
		},
		Definitions: []resolver.PlannedDefinition{
			{SourceURL: pinURL, SourceRef: "v1", StackName: "https://up/o/r.git/.agentic-toolkit/catalog/stacks/u.yaml@v1"},
			{SourceURL: pinURL, SourceRef: "v1", StackName: pinURL + "/.agentic-toolkit/catalog/stacks/s.yaml@v1"},
			{SourceURL: "https://elsewhere/o/r.git", SourceRef: "v1", StackName: "from-another-url"},
			{SourceURL: pinURL, SourceRef: "v2", StackName: "from-another-ref"},
		},
	}
	requested := map[srcKey]srcKey{{URL: pinURL, Ref: "v1"}: {URL: pinURL, Ref: "v1"}}
	root := Root{Entry: entryOf(t, pinURL+"/.agentic-toolkit/catalog/stacks/s.yaml@v1", "./.agentic-toolkit/catalog/stacks/a.yaml"), FS: fsys, Path: ".agentic-toolkit/manifest.yaml"}

	got := originsOf(root, rows(pinURL, "https://elsewhere/o/r.git", "https://up/o/r.git"), base, requested)
	want := []string{"", "https://up/o/r.git/.agentic-toolkit/catalog/stacks/u.yaml@v1", "local:.agentic-toolkit/catalog/stacks/a.yaml", "local:.agentic-toolkit/catalog/stacks/b.yaml", "z-implicit"}
	if !sameStrings(got, want) {
		t.Errorf("origins = %q, want %q", got, want)
	}
}

func TestARootNamingThePinIsAnOriginWithoutAnImplicitSource(t *testing.T) {
	two := rows(pinURL, pinURL)
	two.Sources[1].Ref = "v2"
	empty := &resolver.Plan{}
	for name, root := range map[string]Root{
		"entry":       {Entry: entryOf(t, pinURL+"/.agentic-toolkit/catalog/stacks/s.yaml@v1")},
		"stack":       {Stack: stackOf(t, "extends:\n  - "+pinURL+"/.agentic-toolkit/catalog/stacks/s.yaml@v1\n")},
		"stack-skill": {Stack: stackOf(t, "skills:\n  - "+pinURL+"/.agentic-toolkit/catalog/skills/foo@v1\n")},
	} {
		if got := originsOf(root, two, empty, nil); !sameStrings(got, []string{""}) {
			t.Errorf("%s root: origins = %q, want the root", name, got)
		}
	}
	if got := originsOf(Root{Entry: entryOf(t, pinURL+"/.agentic-toolkit/catalog/stacks/s.yaml@v2")}, two, empty, nil); len(got) != 0 {
		t.Errorf("a root naming another ref of the url: origins = %q, want none", got)
	}
	if got := originsOf(Root{Entry: entryOf(t, "./.agentic-toolkit/catalog/stacks/local.yaml")}, two, empty, nil); len(got) != 0 {
		t.Errorf("a root naming a local stack only: origins = %q, want none", got)
	}
}

func TestARefLessReferenceNamesThePinOnlyWhenTheURLHasOneLockRow(t *testing.T) {
	one := rows(pinURL, "https://elsewhere/o/r.git", "https://third/o/r.git")
	two := rows(pinURL, pinURL)
	two.Sources[1].Ref = "v2"
	root := Root{Entry: entryOf(t, pinURL+"/.agentic-toolkit/catalog/stacks/s.yaml")}
	empty := &resolver.Plan{}

	if got := originsOf(root, one, empty, nil); !sameStrings(got, []string{""}) {
		t.Errorf("one row: origins = %q, want the root", got)
	}
	if got := originsOf(root, two, empty, nil); len(got) != 0 {
		t.Errorf("two rows: origins = %q, want none", got)
	}
	if got := originsOf(root, nil, empty, nil); len(got) != 0 {
		t.Errorf("no lockfile: origins = %q, want none", got)
	}
	implicit := &resolver.Plan{Diagnostics: []resolver.Diagnostic{{Kind: resolver.DiagImplicitSource, SourceURL: pinURL, StackName: "s"}}}
	if got := originsOf(Root{}, one, implicit, nil); !sameStrings(got, []string{"s"}) {
		t.Errorf("an implicit source beside unrelated rows: origins = %q, want [s]", got)
	}
	if got := originsOf(Root{}, two, implicit, nil); len(got) != 0 {
		t.Errorf("an implicit source with two rows for its url: origins = %q, want none", got)
	}
}

func TestALocalStackIsParsedOnceWhoeverAsksAndAnUnparsableOneNamesNothing(t *testing.T) {
	fsys := fstest.MapFS{
		".agentic-toolkit/catalog/stacks/ok.yaml":  file("extends:\n  - " + pinURL + "/.agentic-toolkit/catalog/stacks/s.yaml@v1\n"),
		".agentic-toolkit/catalog/stacks/bad.yaml": file("extends: [not a list of stacks\n"),
	}
	b := &Base{local: map[string][]srcKey{}}
	first := b.localRefs(fsys, ".agentic-toolkit/catalog/stacks/ok.yaml")
	if len(first) != 1 || first[0] != (srcKey{URL: pinURL, Ref: "v1"}) {
		t.Fatalf("refs = %+v, want the one pinned source", first)
	}
	delete(fsys, ".agentic-toolkit/catalog/stacks/ok.yaml")
	if again := b.localRefs(fsys, ".agentic-toolkit/catalog/stacks/ok.yaml"); len(again) != 1 {
		t.Errorf("a file already parsed was read again: %+v", again)
	}
	if bad := b.localRefs(fsys, ".agentic-toolkit/catalog/stacks/bad.yaml"); len(bad) != 0 {
		t.Errorf("an unparsable stack names %+v", bad)
	}
	if _, cached := b.local[".agentic-toolkit/catalog/stacks/bad.yaml"]; !cached {
		t.Error("an unparsable stack is parsed again on every ask")
	}
	root := Root{Entry: entryOf(t, "./.agentic-toolkit/catalog/stacks/bad.yaml")}
	root.FS = nil
	base := &resolver.Plan{StackOrder: []string{"local:.agentic-toolkit/catalog/stacks/ok.yaml"}}
	if got := originsOf(root, rows(pinURL), base, nil); len(got) != 0 {
		t.Errorf("a local stack with no filesystem to read: origins = %q, want none", got)
	}
}

func TestARootThatIsNeitherOrBothIsRefused(t *testing.T) {
	if _, err := (Root{}).resolve(nil); err == nil {
		t.Error("a root with neither an entry manifest nor a stack resolved")
	}
	both := Root{Entry: entryOf(t, "./x.yaml"), Stack: stackOf(t, "skills:\n  - foo\n")}
	if _, err := both.resolve(nil); err == nil {
		t.Error("a root with both an entry manifest and a stack resolved")
	}
}

func TestUpstreamOnlyNeedsAReachedPinWithOnlyForeignOrigins(t *testing.T) {
	for _, tc := range []struct {
		reached bool
		origins []string
		want    bool
	}{
		{true, []string{"https://up/o/r.git/.agentic-toolkit/catalog/stacks/u.yaml@v1"}, true},
		{true, []string{"https://up/o/r.git/.agentic-toolkit/catalog/stacks/u.yaml@v1", "local:.agentic-toolkit/catalog/stacks/a.yaml"}, false},
		{true, []string{"", "https://up/o/r.git/.agentic-toolkit/catalog/stacks/u.yaml@v1"}, false},
		{true, nil, false},
		{false, []string{"https://up/o/r.git/.agentic-toolkit/catalog/stacks/u.yaml@v1"}, false},
	} {
		if got := upstreamOnly(tc.reached, tc.origins); got != tc.want {
			t.Errorf("upstreamOnly(%v, %q) = %v, want %v", tc.reached, tc.origins, got, tc.want)
		}
	}
}

func TestSplitUnfetchedOfNoErrorIsEmpty(t *testing.T) {
	got, rest := splitUnfetched(nil)
	if len(got) != 0 || len(rest) != 0 {
		t.Errorf("splitUnfetched(nil) = %v, %v", got, rest)
	}
	_, rest = splitUnfetched(emptyJoin{})
	if len(rest) != 0 {
		t.Errorf("an error that joins nothing has leaves: %v", rest)
	}
}

var _ = sourceref.Source{}
var _ = sourcestore.RemoteRefs{}

// fakeProber serves candidate trees by commit and fails the way a test tells
// it to.
type fakeProber struct {
	trees      map[string]fs.FS
	fetchErr   map[string]error
	refs       sourcestore.RemoteRefs
	refsErr    error
	defaultErr error
	branchErr  error
	dateErr    error
}

func (f *fakeProber) ListRefs(string) (sourcestore.RemoteRefs, error) { return f.refs, f.refsErr }
func (f *fakeProber) DefaultBranch(string) (string, error)            { return "main", f.defaultErr }
func (f *fakeProber) DateTag(string, string) (sourcestore.TagDate, error) {
	return sourcestore.TagDate{}, f.dateErr
}
func (f *fakeProber) DateTags(string, []string) (map[string]sourcestore.TagDate, error) {
	return nil, f.dateErr
}
func (f *fakeProber) FindBranchCandidate(string, string, string, time.Time) (sourcestore.BranchCandidate, error) {
	return sourcestore.BranchCandidate{}, f.branchErr
}
func (f *fakeProber) DateCommit(string, string) (time.Time, error) {
	return time.Time{}, f.dateErr
}
func (f *fakeProber) Fetch(_, _, sha string) (fs.FS, error) {
	if err := f.fetchErr[sha]; err != nil {
		return nil, err
	}
	return f.trees[sha], nil
}

// treeProvider is a frozen provider over in-memory trees keyed by url and ref.
type treeProvider map[srcKey]fs.FS

func (p treeProvider) Provide(s sourceref.Source) (fs.FS, resolver.ResolvedRef, error) {
	fsys, ok := p[srcKey{URL: s.URL, Ref: s.Ref}]
	if !ok {
		return nil, resolver.ResolvedRef{}, fmt.Errorf("no tree for %s@%s", s.URL, s.Ref)
	}
	return fsys, resolver.ResolvedRef{Ref: s.Ref, SHA: "sha-" + s.Ref}, nil
}

func skillTree(extra map[string]*fstest.MapFile) fstest.MapFS {
	fsys := fstest.MapFS{
		".agentic-toolkit/catalog/stacks/s.yaml":       file("skills:\n  - foo\n"),
		".agentic-toolkit/catalog/skills/foo/SKILL.md": file("---\nname: foo\ndescription: d\n---\n\nbody\n"),
	}
	for k, v := range extra {
		fsys[k] = v
	}
	return fsys
}

const (
	oldRef = "v1"
	newRef = "v2"
	newSHA = "sha-new"
)

func compareRequest(t *testing.T, locked, candidate fs.FS) (Request, *fakeProber) {
	t.Helper()
	prober := &fakeProber{trees: map[string]fs.FS{newSHA: candidate}, fetchErr: map[string]error{}}
	lock := &lockfile.Lockfile{Version: lockfile.Version, Sources: []lockfile.ResolvedSource{{URL: pinURL, Ref: oldRef, SHA: "sha-" + oldRef}}}
	frozen := treeProvider{{URL: pinURL, Ref: oldRef}: locked}
	return Request{
		Root:   Root{Entry: entryOf(t, pinURL+"/.agentic-toolkit/catalog/stacks/s.yaml@"+oldRef), FS: fstest.MapFS{}, Path: ".agentic-toolkit/manifest.yaml"},
		Lock:   lock,
		Frozen: frozen,
		Live:   NewLive(prober, time.Unix(0, 0), time.Hour),
		Move:   Move{URL: pinURL, Ref: oldRef, CandidateRef: newRef, CandidateSHA: newSHA},
	}, prober
}

func TestCompareRefusesWhatItCannotResolveOrHash(t *testing.T) {
	pipe := map[string]*fstest.MapFile{".agentic-toolkit/catalog/skills/foo/pipe": {Mode: fs.ModeNamedPipe}}
	t.Run("no live", func(t *testing.T) {
		req, _ := compareRequest(t, skillTree(nil), skillTree(nil))
		req.Live = nil
		if _, err := Compare(req); err == nil {
			t.Error("Compare without a Live succeeded")
		}
	})
	t.Run("no frozen provider", func(t *testing.T) {
		req, _ := compareRequest(t, skillTree(nil), skillTree(nil))
		req.Frozen = nil
		if _, err := Compare(req); err == nil {
			t.Error("Compare without a frozen provider succeeded")
		}
	})
	t.Run("locked side does not resolve", func(t *testing.T) {
		req, _ := compareRequest(t, skillTree(nil), skillTree(nil))
		req.Frozen = treeProvider{}
		_, err := Compare(req)
		if err == nil || !strings.Contains(err.Error(), "resolve at the locked commit") {
			t.Errorf("error = %v, want the locked resolution named", err)
		}
	})
	t.Run("candidate error that wraps nothing", func(t *testing.T) {
		req, prober := compareRequest(t, skillTree(nil), skillTree(nil))
		prober.fetchErr[newSHA] = emptyJoin{}
		_, err := Compare(req)
		if err == nil || !strings.Contains(err.Error(), "empty join") || !strings.Contains(err.Error(), newSHA) {
			t.Errorf("error = %v, want the candidate and its own error named", err)
		}
	})
	t.Run("locked content cannot be hashed", func(t *testing.T) {
		req, _ := compareRequest(t, skillTree(pipe), skillTree(nil))
		_, err := Compare(req)
		if err == nil || !strings.Contains(err.Error(), "hash the locked commit") {
			t.Errorf("error = %v, want the locked hash named", err)
		}
	})
	t.Run("candidate content cannot be hashed", func(t *testing.T) {
		req, _ := compareRequest(t, skillTree(nil), skillTree(pipe))
		_, err := Compare(req)
		if err == nil || !strings.Contains(err.Error(), "hash the candidate") {
			t.Errorf("error = %v, want the candidate hash named", err)
		}
	})
}

func TestCompareRefusesContentAnotherRowProvidesWhenItCannotBeHashed(t *testing.T) {
	pipe := fstest.MapFS{
		".agentic-toolkit/catalog/stacks/t.yaml":       file("skills:\n  - foo\n"),
		".agentic-toolkit/catalog/skills/foo/SKILL.md": file("---\nname: foo\ndescription: d\n---\n\nbody\n"),
		".agentic-toolkit/catalog/skills/foo/pipe":     {Mode: fs.ModeNamedPipe},
	}
	req, _ := compareRequest(t, skillTree(nil), skillTree(nil))
	req.Root = Root{Entry: entryOf(t, pinURL+"/.agentic-toolkit/catalog/stacks/s.yaml@"+oldRef, pinURL+"/.agentic-toolkit/catalog/stacks/t.yaml@"+newRef), FS: fstest.MapFS{}, Path: ".agentic-toolkit/manifest.yaml"}
	req.Lock.Sources = append(req.Lock.Sources, lockfile.ResolvedSource{URL: pinURL, Ref: newRef, SHA: newSHA})
	req.Frozen = treeProvider{{URL: pinURL, Ref: oldRef}: skillTree(nil), {URL: pinURL, Ref: newRef}: pipe}
	_, err := Compare(req)
	if err == nil || !strings.Contains(err.Error(), "hash the locked commit") {
		t.Errorf("error = %v, want the other row's hash named", err)
	}
}

func TestProvideReportsNothingLiveWhenItFails(t *testing.T) {
	boom := errors.New("boom")
	src := sourceref.Source{URL: "https://other/o/r.git", Ref: "v1"}
	lock := &lockfile.Lockfile{Version: lockfile.Version, Sources: []lockfile.ResolvedSource{
		{URL: pinURL, Ref: oldRef, SHA: "sha-old"}, {URL: src.URL, Ref: "v0", SHA: "sha-0"},
	}}
	move := Move{URL: pinURL, Ref: oldRef, CandidateRef: newRef, CandidateSHA: newSHA}
	live := func(p *fakeProber) *Live { return NewLive(p, time.Unix(0, 0), time.Hour) }

	t.Run("candidate fetch", func(t *testing.T) {
		p := NewProvider(treeProvider{}, lock, live(&fakeProber{fetchErr: map[string]error{newSHA: boom}}), &move)
		if _, _, isLive, err := p.provide(sourceref.Source{URL: pinURL, Ref: oldRef}); !errors.Is(err, boom) || isLive {
			t.Errorf("provide = live %v, %v; want the fetch error and not live", isLive, err)
		}
	})
	t.Run("introduced by a waiting candidate", func(t *testing.T) {
		wait := move
		wait.Waiting = true
		p := NewProvider(treeProvider{}, lock, live(&fakeProber{}), &wait)
		_, _, isLive, err := p.provide(src)
		var unfetched *UnfetchedError
		if !errors.As(err, &unfetched) || isLive {
			t.Errorf("provide = live %v, %v; want an UnfetchedError and not live", isLive, err)
		}
	})
	t.Run("live resolution", func(t *testing.T) {
		p := NewProvider(treeProvider{}, lock, live(&fakeProber{refsErr: boom}), nil)
		if _, _, isLive, err := p.provide(src); !errors.Is(err, boom) || isLive {
			t.Errorf("provide = live %v, %v; want the resolution error and not live", isLive, err)
		}
	})
	t.Run("live fetch", func(t *testing.T) {
		prober := &fakeProber{
			refs:     sourcestore.RemoteRefs{Tags: []sourcestore.RemoteRef{{Name: "v1", SHA: "sha-v1"}}},
			fetchErr: map[string]error{"": boom},
		}
		p := NewProvider(treeProvider{}, lock, live(prober), nil)
		if _, _, isLive, err := p.provide(src); !errors.Is(err, boom) || isLive {
			t.Errorf("provide = live %v, %v; want the fetch error and not live", isLive, err)
		}
	})
}
