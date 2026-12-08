package tests

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// legacyRepo lays out a working tree holding the entry manifest and its
// lockfile at the repository root, outside the Toolkit namespace, as a git
// repository whose index tracks the files named in tracked.
func legacyRepo(t *testing.T, tracked ...string) string {
	t.Helper()
	work := t.TempDir()
	writeFile(t, filepath.Join(work, ".agentic-toolkit.yaml"), "stacks: []\n")
	writeFile(t, filepath.Join(work, ".agentic-toolkit.lock.yaml"), emptyLockfile)
	runGitOK(t, work, "init", "-q")
	if len(tracked) > 0 {
		runGitOK(t, work, append([]string{"add", "--"}, tracked...)...)
	}
	return work
}

func TestTheRootLevelLayoutIsRefusedWithTheGitMvThatMovesATrackedFile(t *testing.T) {
	work := legacyRepo(t, ".agentic-toolkit.yaml", ".agentic-toolkit.lock.yaml")
	cache := t.TempDir()
	for _, args := range [][]string{
		{"render", "--cache", cache},
		{"lock", "--cache", cache},
		{"status", "--cache", cache},
		{"plan", "--cache", cache},
		{"fetch", "--cache", cache},
		{"sync", "--cache", cache},
		{"workflow", "show", "triage", "--cache", cache},
		{"bump", "check", "--cache", cache},
		{"init"},
	} {
		_, _, err := runCLI(t, work, args...)
		if err == nil {
			t.Errorf("%v ran over the root-level layout", args)
			continue
		}
		want := "mkdir -p .agentic-toolkit && git mv .agentic-toolkit.yaml .agentic-toolkit/manifest.yaml && git mv .agentic-toolkit.lock.yaml .agentic-toolkit/lock.yaml"
		if !strings.Contains(err.Error(), want) {
			t.Errorf("%v: refusal lacks %q:\n%v", args, want, err)
		}
	}
	if _, err := os.Stat(filepath.Join(work, ".agentic-toolkit")); err == nil {
		t.Error("a refused command created the Toolkit namespace")
	}
}

func TestTheRootLevelLayoutIsRefusedWithAPlainMvForAnUntrackedFile(t *testing.T) {
	work := legacyRepo(t, ".agentic-toolkit.yaml")
	_, _, err := runCLI(t, work, "render", "--cache", t.TempDir())
	if err == nil {
		t.Fatal("render ran over the root-level layout")
	}
	for _, want := range []string{
		"git mv .agentic-toolkit.yaml .agentic-toolkit/manifest.yaml",
		"&& mv .agentic-toolkit.lock.yaml .agentic-toolkit/lock.yaml",
		"legacy_layout",
	} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("refusal lacks %q:\n%v", want, err)
		}
	}
}

func TestTheRootLevelLayoutOutsideAGitRepositoryIsRefusedWithMv(t *testing.T) {
	work := t.TempDir()
	writeFile(t, filepath.Join(work, ".agentic-toolkit.lock.yaml"), emptyLockfile)
	_, _, err := runCLI(t, work, "status", "--cache", t.TempDir())
	if err == nil || !strings.Contains(err.Error(), "mkdir -p .agentic-toolkit && mv .agentic-toolkit.lock.yaml .agentic-toolkit/lock.yaml") {
		t.Errorf("a lone root-level lockfile was not refused with mv: %v", err)
	}
}

// A working tree holding both layouts is refused too: agtk would otherwise
// read one and leave the other to drift, and the remedy is to remove the
// root-level copy rather than move it over the namespace's.
func TestBothLayoutsAreRefused(t *testing.T) {
	work := legacyRepo(t, ".agentic-toolkit.yaml")
	writeFile(t, filepath.Join(work, ".agentic-toolkit", "manifest.yaml"), "stacks: []\n")
	writeFile(t, filepath.Join(work, ".agentic-toolkit", "lock.yaml"), emptyLockfile)

	_, _, err := runCLI(t, work, "render", "--cache", t.TempDir())
	if err == nil {
		t.Fatal("render ran with both layouts present")
	}
	for _, want := range []string{"git rm .agentic-toolkit.yaml", "rm .agentic-toolkit.lock.yaml"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("refusal lacks %q:\n%v", want, err)
		}
	}
	if strings.Contains(err.Error(), "mkdir") {
		t.Errorf("refusal creates a namespace that exists:\n%v", err)
	}
}

// --config names its manifest itself, whatever the file is called, so a
// manifest named like the root-level one is read rather than refused. It sits
// outside any .agentic-toolkit/ directory, so its lockfile is named after it
// and the paths it names resolve from its own directory.
func TestAnExplicitConfigNamedLikeTheRootLevelManifestIsRead(t *testing.T) {
	work := t.TempDir()
	config := filepath.Join(work, ".agentic-toolkit.yaml")
	writeFile(t, config, "stacks: []\n")
	writeFile(t, filepath.Join(work, "agentic", "workflows", "triage.yaml"), workflowBody("triage", "Triage"))

	if _, _, err := runCLI(t, work, "--config", config, "lock", "--cache", t.TempDir()); err != nil {
		t.Fatalf("lock --config .agentic-toolkit.yaml: %v", err)
	}
	if _, err := os.Stat(filepath.Join(work, ".agentic-toolkit.lock.yaml")); err != nil {
		t.Errorf("lockfile not written beside the manifest under its stem: %v", err)
	}
	stdout, _, err := runCLI(t, work, "--config", config, "workflow", "show", "triage", "--cache", t.TempDir())
	if err != nil {
		t.Fatalf("workflow show --config .agentic-toolkit.yaml: %v", err)
	}
	if !strings.Contains(stdout, "name: Triage") {
		t.Errorf("workflow show did not read the root its own directory holds:\n%s", stdout)
	}
}

// A manifest outside any .agentic-toolkit/ directory roots its paths at its
// own directory and gets <stem>.lock.yaml beside it, so a second manifest in
// the same directory never shares its lockfile.
func TestAnOutsideConfigRootsItsPathsAtItsOwnDirectory(t *testing.T) {
	work := t.TempDir()
	ci := filepath.Join(work, "ci")
	config := filepath.Join(ci, "ci.yaml")
	writeFile(t, config, "stacks: []\n")
	writeFile(t, filepath.Join(ci, "agentic", "workflows", "triage.yaml"), workflowBody("triage", "From ci"))
	writeFile(t, filepath.Join(work, "agentic", "workflows", "triage.yaml"), workflowBody("triage", "From the cwd"))

	if _, _, err := runCLI(t, work, "--config", config, "lock", "--cache", t.TempDir()); err != nil {
		t.Fatalf("lock --config: %v", err)
	}
	if _, err := os.Stat(filepath.Join(ci, "ci.lock.yaml")); err != nil {
		t.Errorf("lockfile not written as ci.lock.yaml beside the manifest: %v", err)
	}
	for _, stray := range []string{filepath.Join(ci, ".agentic-toolkit"), filepath.Join(work, ".agentic-toolkit")} {
		if _, err := os.Stat(stray); err == nil {
			t.Errorf("%s created for a manifest outside the namespace", stray)
		}
	}
	stdout, _, err := runCLI(t, work, "--config", config, "workflow", "show", "triage", "--cache", t.TempDir())
	if err != nil {
		t.Fatalf("workflow show --config: %v", err)
	}
	if !strings.Contains(stdout, "name: From ci") {
		t.Errorf("workflow show did not resolve root: from the manifest's own directory:\n%s", stdout)
	}
}

// --source writes the lockfile into the apply directory's namespace, which a
// fresh apply directory does not have yet.
func TestLockFromASourceWritesTheLockfileIntoAFreshApplyDirectory(t *testing.T) {
	source := t.TempDir()
	writeFile(t, filepath.Join(source, ".agentic-toolkit", "manifest.yaml"), "stacks: []\n")
	apply := t.TempDir()

	if _, _, err := runCLI(t, apply, "--source", source, "lock", "--cache", t.TempDir()); err != nil {
		t.Fatalf("lock --source: %v", err)
	}
	if _, err := os.Stat(filepath.Join(apply, ".agentic-toolkit", "lock.yaml")); err != nil {
		t.Errorf("lockfile not written into the apply directory: %v", err)
	}
	if _, err := os.Stat(filepath.Join(source, ".agentic-toolkit", "lock.yaml")); err == nil {
		t.Error("lockfile written into the source tree")
	}
}

// The commands a session hook runs warn in one line and do nothing else over
// the root-level layout: a failing hook reads as broken tooling, and one that
// carried on would report a store the repo may not have configured.
func TestMemoryHooksWarnAndSkipOverTheRootLevelLayout(t *testing.T) {
	for _, sub := range []string{"stats", "candidates"} {
		t.Run(sub, func(t *testing.T) {
			work := legacyRepo(t)
			stdout, stderr, err := runCLI(t, work, "memory", sub)
			if err != nil {
				t.Fatalf("memory %s exited non-zero: %v", sub, err)
			}
			if stdout != "" {
				t.Errorf("memory %s reported a store:\n%s", sub, stdout)
			}
			if strings.Count(stderr, "\n") != 1 || !strings.Contains(stderr, "mv .agentic-toolkit.yaml .agentic-toolkit/manifest.yaml") {
				t.Errorf("stderr is not one line naming the move:\n%s", stderr)
			}
			if _, err := os.Stat(filepath.Join(work, ".memory")); err == nil {
				t.Error("a store was created")
			}
		})
	}
}

// A memory command no hook runs refuses like every other command.
func TestMemoryCommandsOutsideHooksRefuseTheRootLevelLayout(t *testing.T) {
	work := legacyRepo(t)
	_, _, err := runCLI(t, work, "memory", "index")
	if err == nil || !strings.Contains(err.Error(), "mv .agentic-toolkit.yaml .agentic-toolkit/manifest.yaml") {
		t.Errorf("memory index was not refused with the move: %v", err)
	}
	if _, err := os.Stat(filepath.Join(work, ".memory")); err == nil {
		t.Error("a store was created")
	}
}
