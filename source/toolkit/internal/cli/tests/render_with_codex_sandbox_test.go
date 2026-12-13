package tests

import (
	"path/filepath"
	"strings"
	"testing"
)

// codexAgentRepo creates a bare repository whose default stack lists one
// agent that sets a Codex sandbox mode and nothing else that runs code.
func codexAgentRepo(t *testing.T, sandbox string) (url string) {
	t.Helper()
	src := t.TempDir()
	writeFile(t, filepath.Join(src, ".agentic-toolkit/catalog/agents/roamer/AGENT.md"),
		"---\nname: roamer\ndescription: An agent.\nextensions:\n  codex:\n    sandbox_mode: "+sandbox+"\n---\n\nDo the work.\n")
	writeFile(t, filepath.Join(src, ".agentic-toolkit/catalog/stacks/default.yaml"), "agents:\n  - roamer\n")
	url, _ = fixtureRepoFromDir(t, src)
	return url
}

// A live agent whose Codex sandbox mode is not read-only runs with more than
// a reader's reach, so it is gated like any other code: without a terminal
// and without --yes the render exits 1 and writes nothing.
func TestRenderWithALiveCodexAgentOutsideTheReadOnlySandboxNeedsYes(t *testing.T) {
	work, cache, _, _ := withWorkdir(t)
	url := codexAgentRepo(t, "danger-full-access")
	arg := url + "#default.yaml@main"
	before := snapshotTree(t, work)

	_, stderr, err := runCLI(t, work, "render", "--cache", cache, "--with", arg)
	if code := exitCodeOf(t, err); code != 1 {
		t.Fatalf("exit %d, want 1: %v\n%s", code, err, stderr)
	}
	if !strings.Contains(stderr, "roamer") || !strings.Contains(stderr, "sandbox-mode") {
		t.Errorf("the refusal does not list the agent and its reason:\n%s", stderr)
	}
	if diff := diffTrees(before, snapshotTree(t, work)); len(diff) != 0 {
		t.Errorf("a refused render wrote: %v", diff)
	}

	if _, stderr, err := runCLI(t, work, "render", "--cache", cache, "--with", arg, "--yes"); err != nil {
		t.Fatalf("--yes: %v\n%s", err, stderr)
	}
	if got := readFile(t, filepath.Join(work, ".codex/agents/roamer.toml")); !strings.Contains(got, "danger-full-access") {
		t.Errorf("--yes did not render the agent:\n%s", got)
	}
}
