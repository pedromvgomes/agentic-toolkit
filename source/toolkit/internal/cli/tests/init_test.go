package tests

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/pedromvgomes/agentic-toolkit/internal/stack"
)

func TestInit_WritesScaffold(t *testing.T) {
	work := t.TempDir()
	stdout, _, err := runCLI(t, work, "init")
	if err != nil {
		t.Fatalf("init: %v", err)
	}
	configPath := filepath.Join(work, ".agentic-toolkit", "manifest.yaml")
	body := readFile(t, configPath)
	if !strings.Contains(stdout, configPath) {
		t.Errorf("stdout should mention written path: %q", stdout)
	}
	if !strings.Contains(body, "TODO") {
		t.Errorf("default scaffold should carry a TODO placeholder; got:\n%s", body)
	}
	if !strings.Contains(body, "stacks:") {
		t.Errorf("scaffold should seed a stacks list; got:\n%s", body)
	}
}

// The placeholder scaffold points at a stack in the Toolkit namespace's
// catalog, both in the comment that shows a real URL and in the entry the
// user replaces.
func TestInit_PlaceholderNamesAStackInTheNamespaceCatalog(t *testing.T) {
	work := t.TempDir()
	if _, _, err := runCLI(t, work, "init"); err != nil {
		t.Fatalf("init: %v", err)
	}
	body := readFile(t, filepath.Join(work, ".agentic-toolkit", "manifest.yaml"))
	for _, want := range []string{
		"\n#       (e.g. github.com/your-org/agentic-toolkit.git/.agentic-toolkit/catalog/stacks/default.yaml@main),\n",
		"\nstacks:\n  - TODO/replace-with-stack-url.git/.agentic-toolkit/catalog/stacks/default.yaml@main\n",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("scaffold lacks %q; got:\n%s", want, body)
		}
	}
}

func TestInit_ScaffoldParsesAsEntryManifest(t *testing.T) {
	work := t.TempDir()
	if _, _, err := runCLI(t, work, "init"); err != nil {
		t.Fatalf("init: %v", err)
	}
	configPath := filepath.Join(work, ".agentic-toolkit", "manifest.yaml")
	body := readFile(t, configPath)
	if _, err := stack.ParseEntryManifestBytes(configPath, []byte(body)); err != nil {
		t.Fatalf("scaffold does not parse as an EntryManifest: %v\n%s", err, body)
	}
}

func TestInit_WithStacksFlag_SeedsURL(t *testing.T) {
	work := t.TempDir()
	url := "github.com/owner/repo.git/stacks/default.yaml@main"
	_, _, err := runCLI(t, work, "init", "--stacks", url)
	if err != nil {
		t.Fatalf("init: %v", err)
	}
	configPath := filepath.Join(work, ".agentic-toolkit", "manifest.yaml")
	body := readFile(t, configPath)
	if !strings.Contains(body, url) {
		t.Errorf("--stacks should seed the stacks entry; got:\n%s", body)
	}
	if strings.Contains(body, "TODO") {
		t.Errorf("explicit --stacks should suppress TODO placeholder; got:\n%s", body)
	}
	if _, err := stack.ParseEntryManifestBytes(configPath, []byte(body)); err != nil {
		t.Fatalf("scaffold does not parse as an EntryManifest: %v\n%s", err, body)
	}
}

func TestInit_RefusesOverwrite_WithoutForce(t *testing.T) {
	work := t.TempDir()
	configPath := filepath.Join(work, ".agentic-toolkit", "manifest.yaml")
	writeFile(t, configPath, "existing: content\n")

	_, _, err := runCLI(t, work, "init")
	if err == nil {
		t.Fatal("expected error when file exists without --force")
	}
	if !strings.Contains(err.Error(), "already exists") {
		t.Errorf("error should explain the conflict: %v", err)
	}
	// File should be untouched.
	if got := readFile(t, configPath); got != "existing: content\n" {
		t.Errorf("file was modified without --force: %q", got)
	}
}

func TestInit_OverwritesWithForce(t *testing.T) {
	work := t.TempDir()
	configPath := filepath.Join(work, ".agentic-toolkit", "manifest.yaml")
	writeFile(t, configPath, "existing: content\n")

	url := "github.com/x/y.git/stacks/default.yaml@main"
	if _, _, err := runCLI(t, work, "init", "--force", "--stacks", url); err != nil {
		t.Fatalf("init --force: %v", err)
	}
	body := readFile(t, configPath)
	if !strings.Contains(body, url) {
		t.Errorf("--force should overwrite the file; got:\n%s", body)
	}
}
