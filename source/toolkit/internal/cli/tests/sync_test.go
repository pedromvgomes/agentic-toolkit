package tests

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestSync_FromCleanState_LocksFetchesRenders runs `agtk sync` in a
// fresh workdir with no lockfile. Sync should resolve, write the
// lockfile, hydrate the cache, and render the .claude/ tree in one
// command — output equivalent to lock + render run separately.
func TestSync_FromCleanState_LocksFetchesRenders(t *testing.T) {
	url, _ := fixtureRepoFromDir(t, "testdata/primary")
	work := t.TempDir()
	cache := t.TempDir()

	writeEntryManifest(t, work, url, "main")

	if _, _, err := runCLI(t, work, "sync", "--cache", cache); err != nil {
		t.Fatalf("sync: %v", err)
	}

	lockPath := filepath.Join(work, ".agentic-toolkit", "lock.yaml")
	if _, err := os.Stat(lockPath); err != nil {
		t.Errorf("lockfile not written: %v", err)
	}
	skill := filepath.Join(work, ".claude/skills/foo/SKILL.md")
	if _, err := os.Stat(skill); err != nil {
		t.Errorf("skill not rendered: %v", err)
	}
}

// TestSync_FreshLockfile_NoRelock runs sync twice. The second run should
// see an up-to-date lockfile and skip the network re-lock.
func TestSync_FreshLockfile_NoRelock(t *testing.T) {
	url, _ := fixtureRepoFromDir(t, "testdata/primary")
	work := t.TempDir()
	cache := t.TempDir()

	writeEntryManifest(t, work, url, "main")
	if _, _, err := runCLI(t, work, "sync", "--cache", cache); err != nil {
		t.Fatalf("first sync: %v", err)
	}

	stdout, _, err := runCLI(t, work, "sync", "--cache", cache)
	if err != nil {
		t.Fatalf("second sync: %v", err)
	}
	if strings.Contains(stdout, "locking against the network") {
		t.Errorf("second sync should skip relock, got stdout: %q", stdout)
	}
}

// An edited manifest is what sends sync back to the network, and it does so
// however the edit left the file's timestamps.
func TestSync_EditedConfig_Relocks(t *testing.T) {
	url, _ := fixtureRepoFromDir(t, "testdata/primary")
	work := t.TempDir()
	cache := t.TempDir()

	writeEntryManifest(t, work, url, "main")
	if _, _, err := runCLI(t, work, "sync", "--cache", cache); err != nil {
		t.Fatalf("first sync: %v", err)
	}

	configPath := filepath.Join(work, ".agentic-toolkit", "manifest.yaml")
	raw, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(configPath, append(raw, "\n# an edit\n"...), 0o644); err != nil {
		t.Fatal(err)
	}
	// Backdated, so nothing about the edit is visible in the timestamps.
	past := time.Now().Add(-2 * time.Hour)
	if err := os.Chtimes(configPath, past, past); err != nil {
		t.Fatalf("chtimes: %v", err)
	}

	stdout, _, err := runCLI(t, work, "sync", "--cache", cache)
	if err != nil {
		t.Fatalf("second sync: %v", err)
	}
	if !strings.Contains(stdout, "locking against the network") {
		t.Errorf("an edited manifest did not trigger a relock, got: %q", stdout)
	}
}

// A newer timestamp over identical content is not a reason to reach the
// network. Re-locking is the only branch in sync that does, so an offline
// runner fails here on a repo whose committed lockfile was usable.
func TestSync_TouchedConfig_DoesNotRelock(t *testing.T) {
	url, _ := fixtureRepoFromDir(t, "testdata/primary")
	work := t.TempDir()
	cache := t.TempDir()

	writeEntryManifest(t, work, url, "main")
	if _, _, err := runCLI(t, work, "sync", "--cache", cache); err != nil {
		t.Fatalf("first sync: %v", err)
	}

	configPath := filepath.Join(work, ".agentic-toolkit", "manifest.yaml")
	future := time.Now().Add(2 * time.Second)
	if err := os.Chtimes(configPath, future, future); err != nil {
		t.Fatalf("chtimes: %v", err)
	}

	stdout, _, err := runCLI(t, work, "sync", "--cache", cache)
	if err != nil {
		t.Fatalf("second sync: %v", err)
	}
	if strings.Contains(stdout, "locking against the network") {
		t.Errorf("an untouched manifest with a bumped mtime went to the network, got: %q", stdout)
	}
}

// syncLocalStack is a project whose one remote ref sits in a local stack file,
// synced once at v1.0.0 of a remote that also tags v1.1.0.
func syncLocalStack(t *testing.T) (r bumpRemote, work, cache string) {
	t.Helper()
	r = fooRemote(t)
	r.release(30, "v1.1.0", map[string]string{".agentic-toolkit/catalog/skills/foo/SKILL.md": bumpSkill("foo", "two")})
	work, cache = t.TempDir(), t.TempDir()
	writeFile(t, filepath.Join(work, ".agentic-toolkit", "manifest.yaml"), "stacks:\n  - ./stacks/local.yaml\n")
	writeLocalStack(t, work, r, "v1.0.0")
	if _, _, err := runCLI(t, work, "sync", "--cache", cache); err != nil {
		t.Fatalf("first sync: %v", err)
	}
	return r, work, cache
}

func writeLocalStack(t *testing.T, work string, r bumpRemote, refs ...string) {
	t.Helper()
	body := "extends:\n"
	for _, ref := range refs {
		body += "  - " + strings.TrimSuffix(r.stackRef(ref), "@") + "\n"
	}
	writeFile(t, filepath.Join(work, "stacks", "local.yaml"), body)
}

func TestSync_ChangedRefInLocalStack_Relocks(t *testing.T) {
	r, work, cache := syncLocalStack(t)
	writeLocalStack(t, work, r, "v1.1.0")

	stdout, _, err := runCLI(t, work, "sync", "--cache", cache)
	if err != nil {
		t.Fatalf("sync: %v", err)
	}
	if n := strings.Count(stdout, "locking against the network"); n != 1 {
		t.Errorf("locked %d times, want once:\n%s", n, stdout)
	}
	if strings.Contains(stdout, "would write") {
		t.Errorf("a real sync previews: %s", stdout)
	}
	if lock := readFile(t, filepath.Join(work, ".agentic-toolkit", "lock.yaml")); !strings.Contains(lock, "ref: v1.1.0") {
		t.Errorf("the new ref is not pinned:\n%s", lock)
	}
	if skill := readFile(t, filepath.Join(work, ".claude/skills/foo/SKILL.md")); !strings.Contains(skill, "two") {
		t.Errorf("the new ref is not rendered:\n%s", skill)
	}
}

func TestSync_DryRun_ChangedRefInLocalStack_WritesNothing(t *testing.T) {
	r, work, cache := syncLocalStack(t)
	writeLocalStack(t, work, r, "v1.1.0")
	lockPath := filepath.Join(work, ".agentic-toolkit", "lock.yaml")
	skillPath := filepath.Join(work, ".claude/skills/foo/SKILL.md")
	lock, skill := readFile(t, lockPath), readFile(t, skillPath)

	stdout, _, err := runCLI(t, work, "sync", "--dry-run", "--cache", cache)
	if err != nil {
		t.Fatalf("sync --dry-run: %v", err)
	}
	for _, want := range []string{"would write " + lockPath + "\n", "would update " + skillPath + "\n"} {
		if !strings.Contains(stdout, want) {
			t.Errorf("stdout lacks %q:\n%s", want, stdout)
		}
	}
	if readFile(t, lockPath) != lock || readFile(t, skillPath) != skill {
		t.Error("a dry run changed the project")
	}
}

func TestSync_DryRun_StaleLockfileIsLeftAlone(t *testing.T) {
	_, work, cache := syncLocalStack(t)
	configPath := filepath.Join(work, ".agentic-toolkit", "manifest.yaml")
	writeFile(t, configPath, readFile(t, configPath)+"# an edit\n")
	lockPath := filepath.Join(work, ".agentic-toolkit", "lock.yaml")
	lock := readFile(t, lockPath)

	stdout, _, err := runCLI(t, work, "sync", "--dry-run", "--cache", cache)
	if err != nil {
		t.Fatalf("sync --dry-run: %v", err)
	}
	if !strings.Contains(stdout, "would write "+lockPath+"\n") {
		t.Errorf("the lockfile write is not previewed:\n%s", stdout)
	}
	if readFile(t, lockPath) != lock {
		t.Error("a dry run rewrote the lockfile")
	}
}

func TestSync_DryRun_NoLockfile_WritesNothing(t *testing.T) {
	url, _ := fixtureRepoFromDir(t, "testdata/primary")
	work := t.TempDir()
	writeFile(t, filepath.Join(work, ".agentic-toolkit", "manifest.yaml"),
		"stacks:\n  - "+url+"/.agentic-toolkit/catalog/stacks/default.yaml\n")
	lockPath := filepath.Join(work, ".agentic-toolkit", "lock.yaml")

	stdout, stderr, err := runCLI(t, work, "sync", "--dry-run", "--cache", t.TempDir())
	if err != nil {
		t.Fatalf("sync --dry-run: %v", err)
	}
	for _, want := range []string{"would write " + lockPath + "\n", "would write " + filepath.Join(work, ".claude/skills/foo/SKILL.md") + "\n"} {
		if !strings.Contains(stdout, want) {
			t.Errorf("stdout lacks %q:\n%s", want, stdout)
		}
	}
	if !strings.Contains(stderr, "diag: ") {
		t.Errorf("the lock's diagnostics are not reported: %q", stderr)
	}
	for _, p := range []string{lockPath, filepath.Join(work, ".claude")} {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Errorf("a dry run created %s: %v", p, err)
		}
	}
}

func TestSync_UnchangedLocalStack_SyncsOffline(t *testing.T) {
	r, work, cache := syncLocalStack(t)
	if err := os.RemoveAll(r.repo.Path()); err != nil {
		t.Fatal(err)
	}

	stdout, _, err := runCLI(t, work, "sync", "--cache", cache)
	if err != nil {
		t.Fatalf("offline sync: %v", err)
	}
	if strings.Contains(stdout, "locking against the network") {
		t.Errorf("an unchanged checkout went to the network:\n%s", stdout)
	}
}

// An edit to a local stack can leave every reference answered by a pin of the
// old lockfile, or ask for one no lookup can answer; either way the lockfile
// describes the stack as it was.
func TestSync_EditedLocalStack_LocksWhatItNames(t *testing.T) {
	for name, tc := range map[string]struct {
		before, after []string
		want          string
	}{
		"its ref dropped":                   {[]string{"v1.0.0"}, []string{""}, "head"},
		"a ref-less entry beside two refs":  {[]string{"v1.0.0", "v1.1.0"}, []string{"v1.0.0", "v1.1.0", ""}, "head"},
		"one of two refs dropped, the last": {[]string{"v1.0.0", "v1.1.0"}, []string{"v1.0.0"}, "one"},
	} {
		t.Run(name, func(t *testing.T) {
			r, work, cache := syncLocalStack(t)
			r.repo.Commit(bumpAgo(5), "head", map[string]string{".agentic-toolkit/catalog/skills/foo/SKILL.md": bumpSkill("foo", "head")})
			writeLocalStack(t, work, r, tc.before...)
			if _, _, err := runCLI(t, work, "sync", "--cache", cache); err != nil {
				t.Fatalf("sync: %v", err)
			}
			writeLocalStack(t, work, r, tc.after...)

			if _, _, err := runCLI(t, work, "sync", "--cache", cache); err != nil {
				t.Fatalf("sync after the edit: %v", err)
			}
			if skill := readFile(t, filepath.Join(work, ".claude/skills/foo/SKILL.md")); !strings.Contains(skill, tc.want) {
				t.Errorf("rendered %q, want the %q version", skill, tc.want)
			}
			if stdout, _, err := runCLI(t, work, "lock", "--frozen", "--cache", cache); err != nil {
				t.Errorf("sync left a lockfile `agtk lock` would change: %v\n%s", err, stdout)
			}
		})
	}
}

func TestSync_LocalStackLeavesAPinNobodyServes(t *testing.T) {
	r, work, _ := syncLocalStack(t)
	lockPath := filepath.Join(work, ".agentic-toolkit", "lock.yaml")
	lock := readFile(t, lockPath)
	gone := strings.Replace(lock, r.locked, strings.Repeat("a", 40), 1)
	if gone == lock {
		t.Fatalf("the lockfile does not pin %s:\n%s", r.locked, lock)
	}
	writeFile(t, lockPath, gone)
	writeLocalStack(t, work, r, "v1.1.0")

	if _, _, err := runCLI(t, work, "sync", "--cache", t.TempDir()); err != nil {
		t.Fatalf("sync: %v", err)
	}
	if skill := readFile(t, filepath.Join(work, ".claude/skills/foo/SKILL.md")); !strings.Contains(skill, "two") {
		t.Errorf("the new ref is not rendered:\n%s", skill)
	}
}

func TestSync_BrokenLocalStack_KeepsTheLockfile(t *testing.T) {
	_, work, cache := syncLocalStack(t)
	lockPath := filepath.Join(work, ".agentic-toolkit", "lock.yaml")
	lock := readFile(t, lockPath)
	writeFile(t, filepath.Join(work, "stacks", "local.yaml"), "nonsense: true\n")

	_, _, err := runCLI(t, work, "sync", "--cache", cache)
	if err == nil || !strings.Contains(err.Error(), "local.yaml") {
		t.Fatalf("error = %v, want one naming the broken stack", err)
	}
	if readFile(t, lockPath) != lock {
		t.Error("a sync that failed rewrote the lockfile")
	}
}

func TestSync_UnfetchablePin_DoesNotRelock(t *testing.T) {
	r, work, _ := syncLocalStack(t)
	if err := os.RemoveAll(r.repo.Path()); err != nil {
		t.Fatal(err)
	}

	stdout, _, err := runCLI(t, work, "sync", "--cache", t.TempDir())
	if err == nil || !strings.HasPrefix(err.Error(), "fetch: ") {
		t.Fatalf("error = %v, want the fetch failure", err)
	}
	if strings.Contains(stdout, "locking against the network") {
		t.Errorf("an unfetchable pin re-locked:\n%s", stdout)
	}
}
