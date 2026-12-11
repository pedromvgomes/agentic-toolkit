package tests

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// --config names its manifest itself, whatever the file is called, so a
// manifest named like the root-level one is read rather than refused. It sits
// outside any .agentic-toolkit/ directory, so its lockfile is named after it
// and the paths it names resolve from its own directory.
func TestAnExplicitConfigNamedLikeTheRootLevelManifestIsRead(t *testing.T) {
	work := t.TempDir()
	config := filepath.Join(work, ".agentic-toolkit.yaml")
	writeFile(t, config, "root: agentic\nstacks: []\n")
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
	writeFile(t, config, "root: agentic\nstacks: []\n")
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
