package tests

import (
	"strings"
	"testing"

	"github.com/pedromvgomes/agentic-toolkit/internal/lockfile"
	"github.com/pedromvgomes/agentic-toolkit/internal/sourceref"
	"github.com/pedromvgomes/agentic-toolkit/internal/sourcestore"
)

// lockFirstFixture is a repository whose main has moved one commit past the
// commit the lockfile pins it at.
func lockFirstFixture(t *testing.T) (provider *sourcestore.LockFirstProvider, url, pinned, head string) {
	t.Helper()
	url, pinned = fixtureRepo(t, map[string]string{"skills/foo/SKILL.md": "pinned foo"})
	head = commitSecond(t, strings.TrimPrefix(url, "file://"), map[string]string{"skills/foo/SKILL.md": "moved foo"})
	lock := &lockfile.Lockfile{
		Version: lockfile.Version,
		Sources: []lockfile.ResolvedSource{{URL: url, Ref: "main", SHA: pinned}},
	}
	return sourcestore.NewLockFirstProvider(sourcestore.NewCache(t.TempDir()), lock), url, pinned, head
}

// A ref the lockfile pins is read at its pin, not at where the remote has
// moved it since, and is not marked live.
func TestLockFirstProvider_PinnedRefKeepsItsLockedCommit(t *testing.T) {
	provider, url, pinned, _ := lockFirstFixture(t)

	for _, ref := range []string{"main", ""} {
		fsys, rr, err := provider.Provide(sourceref.Source{URL: url, Ref: ref})
		if err != nil {
			t.Fatalf("Provide(%q): %v", ref, err)
		}
		if rr.SHA != pinned || rr.Ref != "main" || rr.Live {
			t.Errorf("Provide(%q) = %+v, want main at the pin %s, not live", ref, rr, pinned)
		}
		if got := readFSFile(t, fsys, "skills/foo/SKILL.md"); got != "pinned foo" {
			t.Errorf("Provide(%q) content = %q, want the pinned commit's", ref, got)
		}
	}
}

// A source the lockfile does not pin, including a sub-path of a repository it
// pins whole, resolves against the remote as it is now and is marked live.
func TestLockFirstProvider_UnpinnedSourceResolvesLive(t *testing.T) {
	provider, url, _, head := lockFirstFixture(t)

	fsys, rr, err := provider.Provide(sourceref.Source{URL: url + "/skills/foo", Ref: "main"})
	if err != nil {
		t.Fatalf("Provide: %v", err)
	}
	if rr.SHA != head || !rr.Live {
		t.Errorf("rr = %+v, want the remote's head %s, live", rr, head)
	}
	if got := readFSFile(t, fsys, "SKILL.md"); got != "moved foo" {
		t.Errorf("content = %q, want the head commit's", got)
	}
}

// ProvideLive resolves against the remote even for a ref the lockfile pins.
func TestLockFirstProvider_ProvideLiveSkipsTheLockfile(t *testing.T) {
	provider, url, _, head := lockFirstFixture(t)

	_, rr, err := provider.ProvideLive(sourceref.Source{URL: url, Ref: "main"})
	if err != nil {
		t.Fatalf("ProvideLive: %v", err)
	}
	if rr.SHA != head || rr.Ref != "main" || !rr.Live {
		t.Errorf("rr = %+v, want main at the remote's head %s, live", rr, head)
	}
}

// A live resolution that fails returns the failure, never a pin or an empty
// filesystem.
func TestLockFirstProvider_UnreachableUnpinnedSourceFails(t *testing.T) {
	provider, _, _, _ := lockFirstFixture(t)

	fsys, _, err := provider.Provide(sourceref.Source{URL: "file://" + t.TempDir() + "/missing.git", Ref: "main"})
	if err == nil || fsys != nil {
		t.Fatalf("Provide = (%v, %v), want an error and no filesystem", fsys, err)
	}
}
