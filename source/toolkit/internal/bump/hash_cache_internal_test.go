package bump

import (
	"reflect"
	"testing"
	"testing/fstest"

	"github.com/pedromvgomes/agentic-toolkit/internal/definitions"
	"github.com/pedromvgomes/agentic-toolkit/internal/lockfile"
	"github.com/pedromvgomes/agentic-toolkit/internal/resolver"
)

var cacheSrc = srcKey{URL: "https://h/o/r.git", Ref: "v1"}

// cacheSkills is a source's tree: one bundle per name, each with its own text.
func cacheSkills(texts map[string]string) fstest.MapFS {
	fsys := fstest.MapFS{}
	for name, text := range texts {
		fsys[name+"/SKILL.md"] = file(text)
	}
	return fsys
}

// cacheBase is the locked side of a root that selects the named skills from
// cacheSrc, read at sha, without resolving anything.
func cacheBase(t *testing.T, cache *HashCache, sha string, tree fstest.MapFS, names ...string) *Base {
	t.Helper()
	plan := &resolver.Plan{}
	for _, n := range names {
		sub := fstest.MapFS{"SKILL.md": tree[n+"/SKILL.md"]}
		plan.Definitions = append(plan.Definitions, resolver.PlannedDefinition{
			Category: definitions.CategorySkill, Name: n, SourceURL: cacheSrc.URL, SourceRef: cacheSrc.Ref,
			SourceFS: sub, EntryPath: "SKILL.md",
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
