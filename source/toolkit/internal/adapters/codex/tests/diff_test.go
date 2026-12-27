package tests

import (
	"io"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pedromvgomes/agentic-toolkit/internal/adapters/codex"
	"github.com/pedromvgomes/agentic-toolkit/internal/resolver"
)

func TestDiff_RefusesWhatItCannotCompare(t *testing.T) {
	if _, err := codex.Diff(nil, codex.Options{}); err == nil || err.Error() != "codex: nil plan" {
		t.Errorf("nil plan: err = %v", err)
	}

	tmp := t.TempDir()
	mustWrite(t, filepath.Join(tmp, ".agents", ".agtk-manifest.json"), "not json")
	_, err := codex.Diff(makePlan(nil, "default"), codex.Options{Scope: codex.ScopeProject, ProjectRoot: tmp})
	if err == nil || !strings.Contains(err.Error(), ".agtk-manifest.json") {
		t.Errorf("unreadable sidecar: err = %v, want one naming it", err)
	}
}

// A subagent bundle that cannot be listed fails the render and the diff alike,
// since either would say nothing of files it leaves out.
func TestAnAgentBundleThatCannotBeListedFails(t *testing.T) {
	d := pdAgent("reviewer", "d", "b\n", "", "default", nil)
	d.SourceFS, d.EntryPath = makeFS(map[string]string{"other.md": "x"}), "reviewer/AGENT.md"
	plan := makePlan([]resolver.PlannedDefinition{d}, "default")
	opts := codex.Options{Scope: codex.ScopeProject, ProjectRoot: t.TempDir(), Stdout: io.Discard}

	const want = `codex: agent "reviewer": list companion files: `
	if err := codex.Render(plan, opts); err == nil || !strings.HasPrefix(err.Error(), want) {
		t.Errorf("Render: err = %v, want one opening %q", err, want)
	}
	if _, err := codex.Diff(plan, opts); err == nil || !strings.HasPrefix(err.Error(), want) {
		t.Errorf("Diff: err = %v, want one opening %q", err, want)
	}
}
