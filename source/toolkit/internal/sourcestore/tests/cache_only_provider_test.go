package tests

import (
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/pedromvgomes/agentic-toolkit/internal/lockfile"
	"github.com/pedromvgomes/agentic-toolkit/internal/sourceref"
	"github.com/pedromvgomes/agentic-toolkit/internal/sourcestore"
)

// The pin names a repository a fetch would reach, so only the provider's
// refusal to fetch keeps the cache empty.
func TestCacheOnlyProvider_ColdCacheErrorsWithoutFetching(t *testing.T) {
	url, sha := fixtureRepo(t, map[string]string{"README.md": "x"})
	cacheRoot := t.TempDir()
	lock := &lockfile.Lockfile{
		Version: lockfile.Version,
		Sources: []lockfile.ResolvedSource{{URL: url, Ref: "main", SHA: sha}},
	}
	provider := sourcestore.NewCacheOnlyProvider(sourcestore.NewCache(cacheRoot), lock)

	_, _, err := provider.Provide(sourceref.Source{URL: url, Ref: "main"})
	if !errors.Is(err, sourcestore.ErrSourceNotCached) {
		t.Fatalf("expected ErrSourceNotCached, got %v", err)
	}
	for _, want := range []string{url, "main", sha, "agtk sync"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not mention %q", err, want)
		}
	}
	entries, err := os.ReadDir(cacheRoot)
	if err != nil {
		t.Fatalf("read cache root: %v", err)
	}
	if len(entries) != 0 {
		t.Errorf("cache root gained %d entries; a cache-only provider must not fetch", len(entries))
	}
	if sourcestore.NewCache(cacheRoot).HasSource(url, sha) {
		t.Error("the pinned commit reached the cache")
	}
}

// The remote is moved away before Provide, so a warm-cache read that tried
// the network would fail.
func TestCacheOnlyProvider_ServesAWarmCacheWithTheRemoteGone(t *testing.T) {
	url, sha := fixtureRepo(t, map[string]string{
		"skills/foo/SKILL.md": "the foo skill",
	})
	directURL := url + "/skills/foo"
	cache := sourcestore.NewCache(t.TempDir())
	lock := &lockfile.Lockfile{
		Version: lockfile.Version,
		Sources: []lockfile.ResolvedSource{{URL: directURL, Ref: "main", SHA: sha}},
	}
	if err := sourcestore.NewFrozenProvider(cache, lock).Hydrate(); err != nil {
		t.Fatalf("Hydrate: %v", err)
	}
	bare := strings.TrimPrefix(url, "file://")
	moved := bare + ".gone"
	if err := os.Rename(bare, moved); err != nil {
		t.Fatalf("rename: %v", err)
	}
	defer os.Rename(moved, bare)

	provider := sourcestore.NewCacheOnlyProvider(cache, lock)
	fsys, rr, err := provider.Provide(sourceref.Source{URL: directURL})
	if err != nil {
		t.Fatalf("Provide: %v", err)
	}
	if rr.SHA != sha || rr.Ref != "main" {
		t.Errorf("rr = %+v, want sha=%s ref=main", rr, sha)
	}
	if got := readFSFile(t, fsys, "SKILL.md"); got != "the foo skill" {
		t.Errorf("SKILL.md content: %q", got)
	}
}

func TestCacheOnlyProvider_UnpinnedSourceErrorsNamingIt(t *testing.T) {
	url, sha := fixtureRepo(t, map[string]string{"README.md": "x"})
	lock := &lockfile.Lockfile{
		Version: lockfile.Version,
		Sources: []lockfile.ResolvedSource{{URL: url, Ref: "main", SHA: sha}},
	}
	provider := sourcestore.NewCacheOnlyProvider(sourcestore.NewCache(t.TempDir()), lock)

	_, _, err := provider.Provide(sourceref.Source{URL: "github.com/other/repo", Ref: "v1"})
	if !errors.Is(err, sourcestore.ErrPinNotFound) {
		t.Fatalf("expected ErrPinNotFound, got %v", err)
	}
	for _, want := range []string{"github.com/other/repo@v1", "agtk sync"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not mention %q", err, want)
		}
	}
}
