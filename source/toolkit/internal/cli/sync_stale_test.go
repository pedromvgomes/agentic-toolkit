package cli

import (
	"os"
	"path/filepath"
	"testing"
	"testing/fstest"
	"time"

	"github.com/pedromvgomes/agentic-toolkit/internal/lockfile"
	"github.com/pedromvgomes/agentic-toolkit/internal/stack"
)

// Staleness is a question about content: does this lockfile describe this
// manifest? Answered from mtimes it has two silent failure directions — a
// checkout that happens to write the manifest last re-locks against the
// network on a repo whose committed lockfile was perfectly usable, and an
// mtime-preserving restore renders from a lockfile that no longer matches.
func TestFreshLock_ComparesContentNotModTime(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.yaml")
	lockPath := filepath.Join(dir, "lock.yaml")
	cfg := []byte("version: 1\nsources: []\n")

	if err := os.WriteFile(cfgPath, cfg, 0o644); err != nil {
		t.Fatal(err)
	}
	writeLockFor(t, lockPath, cfg)

	// The manifest is newer than the lockfile and unchanged. mtime calls
	// that stale; content does not.
	touch(t, cfgPath, time.Now().Add(time.Hour))

	lock, err := freshLock(digestOf(t, cfgPath), lockPath)
	if err != nil {
		t.Fatalf("freshLock: %v", err)
	}
	if lock == nil {
		t.Error("an unchanged manifest was called stale, forcing a needless network re-lock")
	}
}

func TestFreshLock_EditedManifestIsStaleEvenWithAnOlderModTime(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.yaml")
	lockPath := filepath.Join(dir, "lock.yaml")

	if err := os.WriteFile(cfgPath, []byte("version: 1\nsources: []\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	writeLockFor(t, lockPath, []byte("version: 1\nsources: []\n"))

	if err := os.WriteFile(cfgPath, []byte("version: 1\nsources: [changed]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// An mtime-preserving restore leaves the edited manifest looking older
	// than the lockfile it no longer matches.
	touch(t, cfgPath, time.Now().Add(-time.Hour))

	lock, err := freshLock(digestOf(t, cfgPath), lockPath)
	if err != nil {
		t.Fatalf("freshLock: %v", err)
	}
	if lock != nil {
		t.Error("an edited manifest was called fresh; sync would render from a lockfile that does not match it")
	}
}

// A lockfile written before the digest existed records nothing to compare
// against. Treating that as fresh would carry the mtime-era ambiguity
// forward indefinitely; treating it as stale costs one re-lock and then
// converges.
func TestFreshLock_ALockfileWithNoDigestIsStale(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.yaml")
	lockPath := filepath.Join(dir, "lock.yaml")

	if err := os.WriteFile(cfgPath, []byte("version: 1\nsources: []\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(lockPath, []byte("version: 2\nsources: []\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	lock, err := freshLock(digestOf(t, cfgPath), lockPath)
	if err != nil {
		t.Fatalf("freshLock: %v", err)
	}
	if lock != nil {
		t.Error("a lockfile recording no manifest digest was called fresh")
	}
}

func TestFreshLock_MissingLockfileIsStale(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(cfgPath, []byte("version: 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	lock, err := freshLock(digestOf(t, cfgPath), filepath.Join(dir, "absent.yaml"))
	if err != nil {
		t.Fatalf("freshLock: %v", err)
	}
	if lock != nil {
		t.Error("a missing lockfile is not stale")
	}
}

// A lockfile that does not parse is no reason to lock over what is there.
func TestFreshLock_ReportsALockfileThatDoesNotParse(t *testing.T) {
	lockPath := filepath.Join(t.TempDir(), "lock.yaml")
	if err := os.WriteFile(lockPath, []byte("sources: [\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if lock, err := freshLock("sha256:any", lockPath); err == nil || lock != nil {
		t.Errorf("a lockfile that does not parse: %v, %v", lock, err)
	}
}

// A project with no local stack records the digest of its manifest alone, so
// its lockfile does not depend on how local stacks are folded in.
func TestDigest_WithoutLocalStacksIsTheManifests(t *testing.T) {
	cfg := []byte("stacks: []\n")
	target := &resolveInput{raw: cfg, manifest: &stack.EntryManifest{}}
	if got, want := target.digest(), lockfile.Digest(cfg); got != want {
		t.Errorf("digest = %s, want %s", got, want)
	}
}

func TestDigest_FollowsLocalStacks(t *testing.T) {
	local := []stack.ExtendsRef{{Kind: stack.RefPath, Path: "./a.yaml"}}
	for name, target := range map[string]func(fstest.MapFS) *resolveInput{
		"entry manifest": func(f fstest.MapFS) *resolveInput {
			return &resolveInput{fsys: f, manifest: &stack.EntryManifest{Stacks: []stack.ExtendsRef{{Kind: stack.RefPath, Path: "./stacks/a.yaml"}}}}
		},
		"single stack": func(f fstest.MapFS) *resolveInput {
			return &resolveInput{fsys: f, name: "stacks/entry.yaml", single: &stack.Stack{Extends: local}}
		},
	} {
		t.Run(name, func(t *testing.T) {
			digest := func(a string) string {
				return target(fstest.MapFS{"stacks/a.yaml": {Data: []byte(a)}}).digest()
			}
			if digest("skills: [a]\n") == digest("skills: [b]\n") {
				t.Error("an edited local stack leaves the digest unchanged")
			}
			if first, second := digest("skills: [a]\n"), digest("skills: [a]\n"); first != second {
				t.Error("the digest of the same files differs")
			}
		})
	}
}

func digestOf(t *testing.T, configPath string) string {
	t.Helper()
	raw, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	return lockfile.Digest(raw)
}

func writeLockFor(t *testing.T, path string, config []byte) {
	t.Helper()
	body := "version: 2\nsources: []\nconfig_digest: " + lockfile.Digest(config) + "\n"
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func touch(t *testing.T, path string, at time.Time) {
	t.Helper()
	if err := os.Chtimes(path, at, at); err != nil {
		t.Fatal(err)
	}
}
