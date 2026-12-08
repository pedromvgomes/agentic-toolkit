package bump

import (
	"io/fs"
	"reflect"
	"testing"
	"testing/fstest"

	"github.com/pedromvgomes/agentic-toolkit/internal/definitions"
	"github.com/pedromvgomes/agentic-toolkit/internal/lockfile"
	"github.com/pedromvgomes/agentic-toolkit/internal/resolver"
)

var cacheSrc = srcKey{URL: "https://h/o/r.git", Ref: "v1"}

// openOnly is a repository tree that offers nothing but Open, as a source's
// checkout does, so fs.Sub over it yields a plain subtree.
type openOnly struct{ fs.FS }

// cacheSkills is a source's tree: one bundle per name, each with its own text.
func cacheSkills(texts map[string]string) *openOnly {
	fsys := fstest.MapFS{}
	for name, text := range texts {
		fsys[name+"/SKILL.md"] = file(text)
	}
	return &openOnly{fsys}
}

// cacheBase is the locked side of a root that selects the named skills from
// cacheSrc, read at sha, without resolving anything.
func cacheBase(t *testing.T, cache *HashCache, sha string, tree *openOnly, names ...string) *Base {
	t.Helper()
	plan := &resolver.Plan{}
	for _, n := range names {
		sub, err := fs.Sub(tree, n)
		if err != nil {
			t.Fatal(err)
		}
		plan.Definitions = append(plan.Definitions, resolver.PlannedDefinition{
			Category: definitions.CategorySkill, Name: n, SourceURL: cacheSrc.URL, SourceRef: cacheSrc.Ref,
			SourceFS: sub, RepoFS: tree, EntryPath: "SKILL.md",
		})
	}
	b := NewBase(Root{}, nil, nil, nil, cache)
	b.plan, b.done = plan, true
	b.prov.lockedRows[cacheSrc] = lockfile.ResolvedSource{URL: cacheSrc.URL, Ref: cacheSrc.Ref, SHA: sha}
	return b
}

func hashed(t *testing.T, b *Base) map[string]item {
	t.Helper()
	c, err := b.content(cacheSrc)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestRootsSelectingTheSameDefinitionsShareOneHash(t *testing.T) {
	tree := cacheSkills(map[string]string{"a": "1", "b": "2"})
	cache := NewHashCache()
	first := hashed(t, cacheBase(t, cache, "s1", tree, "a", "b"))
	second := hashed(t, cacheBase(t, cache, "s1", tree, "b", "a"))
	if cache.hashed != 1 {
		t.Errorf("the source was hashed %d times, want once", cache.hashed)
	}
	if !reflect.DeepEqual(first, second) {
		t.Error("two roots selecting the same set got different content")
	}
}

func TestRootsSelectingDifferentDefinitionsDoNotShareAHash(t *testing.T) {
	tree := cacheSkills(map[string]string{"a": "1", "b": "2"})
	cache := NewHashCache()
	both := hashed(t, cacheBase(t, cache, "s1", tree, "a", "b"))
	one := hashed(t, cacheBase(t, cache, "s1", tree, "a"))
	if cache.hashed != 2 {
		t.Errorf("the source was hashed %d times, want once per selection", cache.hashed)
	}
	if len(both) != 2 || len(one) != 1 {
		t.Errorf("content sizes = %d and %d, want 2 and 1", len(both), len(one))
	}
}

func TestRootsReadingDifferentCommitsDoNotShareAHash(t *testing.T) {
	old, updated := cacheSkills(map[string]string{"a": "1"}), cacheSkills(map[string]string{"a": "2"})
	cache := NewHashCache()
	a := hashed(t, cacheBase(t, cache, "s1", old, "a"))
	b := hashed(t, cacheBase(t, cache, "s2", updated, "a"))
	if cache.hashed != 2 || reflect.DeepEqual(a, b) {
		t.Errorf("hashed %d times; roots at different commits got equal content: %v", cache.hashed, reflect.DeepEqual(a, b))
	}
}

func TestSharedHashesEqualUnsharedOnes(t *testing.T) {
	tree := cacheSkills(map[string]string{"a": "1", "b": "2", "c": "3"})
	roots := []struct {
		sha   string
		names []string
	}{{"s1", []string{"a", "b"}}, {"s1", []string{"a"}}, {"s1", []string{"b", "a"}}, {"s2", []string{"a", "b"}}, {"s1", []string{"a", "b", "c"}}}
	shared := NewHashCache()
	for i, r := range roots {
		got := hashed(t, cacheBase(t, shared, r.sha, tree, r.names...))
		want := hashed(t, cacheBase(t, nil, r.sha, tree, r.names...))
		if !reflect.DeepEqual(got, want) {
			t.Errorf("root %d: shared content differs from unshared content", i)
		}
	}
}

// bundleBase is the locked side of a root that selects one skill named foo from
// cacheSrc at sha, read from the bundle directory dir of tree.
func bundleBase(t *testing.T, cache *HashCache, tree *openOnly, dir string) *Base {
	t.Helper()
	sub, err := fs.Sub(tree, dir)
	if err != nil {
		t.Fatal(err)
	}
	b := NewBase(Root{}, nil, nil, nil, cache)
	b.plan = &resolver.Plan{Definitions: []resolver.PlannedDefinition{{
		Category: definitions.CategorySkill, Name: "foo", SourceURL: cacheSrc.URL, SourceRef: cacheSrc.Ref,
		SourceFS: sub, RepoFS: tree, EntryPath: "SKILL.md",
	}}}
	b.done = true
	b.prov.lockedRows[cacheSrc] = lockfile.ResolvedSource{URL: cacheSrc.URL, Ref: cacheSrc.Ref, SHA: "s1"}
	return b
}

func TestSameNamedBundlesAtDifferentPathsDoNotShareAHash(t *testing.T) {
	tree := &openOnly{fstest.MapFS{
		"skills/foo/SKILL.md":              file("stable"),
		"experimental/skills/foo/SKILL.md": file("experimental"),
	}}
	cache := NewHashCache()
	stable := hashed(t, bundleBase(t, cache, tree, "skills/foo"))
	experimental := hashed(t, bundleBase(t, cache, tree, "experimental/skills/foo"))
	if cache.hashed != 2 {
		t.Errorf("the source was hashed %d times, want once per bundle path", cache.hashed)
	}
	if reflect.DeepEqual(stable, experimental) {
		t.Error("bundles at different paths got the same content")
	}
	want := hashed(t, bundleBase(t, nil, tree, "experimental/skills/foo"))
	if !reflect.DeepEqual(experimental, want) {
		t.Error("the second root's content differs from hashing it unshared")
	}
}

func TestBundlesAtTheSamePathShareAHash(t *testing.T) {
	tree := &openOnly{fstest.MapFS{"skills/foo/SKILL.md": file("stable")}}
	cache := NewHashCache()
	hashed(t, bundleBase(t, cache, tree, "skills/foo"))
	hashed(t, bundleBase(t, cache, tree, "skills/foo"))
	if cache.hashed != 1 {
		t.Errorf("the source was hashed %d times, want once", cache.hashed)
	}
}
