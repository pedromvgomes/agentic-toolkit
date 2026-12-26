package tests

import (
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/pedromvgomes/agentic-toolkit/internal/adapters/claude"
	"github.com/pedromvgomes/agentic-toolkit/internal/resolver"
)

func scriptPlan(mode fs.FileMode) *resolver.Plan {
	src := fstest.MapFS{"run.sh": &fstest.MapFile{Data: []byte("#!/bin/sh\n"), Mode: mode}}
	d := pdSkill("s", "desc", "body\n", "skills/s", "default", src)
	d.EntryPath = "SKILL.md"
	return makePlan([]resolver.PlannedDefinition{d}, "default")
}

func TestRenderedScriptsKeepTheSourceExecuteBit(t *testing.T) {
	tmp := t.TempDir()
	opts := claude.Options{Scope: claude.ScopeProject, ScopeRoot: filepath.Join(tmp, ".claude"), ProjectRoot: tmp}
	script := filepath.Join(opts.ScopeRoot, "skills", "s", "run.sh")
	executable := func() bool {
		t.Helper()
		info, err := os.Stat(script)
		if err != nil {
			t.Fatal(err)
		}
		return info.Mode().Perm()&0o111 != 0
	}
	drift := func(plan *resolver.Plan) claude.Drift {
		t.Helper()
		d, err := claude.Diff(plan, opts)
		if err != nil {
			t.Fatal(err)
		}
		return d
	}

	plan := scriptPlan(0o755)
	if err := claude.Render(plan, opts); err != nil {
		t.Fatal(err)
	}
	if !executable() {
		t.Fatal("the script is not executable after a render")
	}
	if d := drift(plan); !d.Clean() {
		t.Fatalf("drift after render: %+v", d)
	}

	if err := os.Chmod(script, 0o644); err != nil {
		t.Fatal(err)
	}
	if d := drift(plan); !slices.Equal(d.Modified, []string{"skills/s/run.sh"}) {
		t.Errorf("Modified = %v", d.Modified)
	}
	var out bytes.Buffer
	dry := opts
	dry.DryRun, dry.Stdout = true, &out
	if err := claude.Render(plan, dry); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "would update "+script+"\n") {
		t.Errorf("dry run:\n%s", out.String())
	}
	if err := claude.Render(plan, opts); err != nil {
		t.Fatal(err)
	}
	if !executable() {
		t.Error("the next render left the script without its execute bit")
	}
}

// On a mount that shows every file as executable, status still has to be clean
// after a render.
func TestAnExtraExecuteBitIsNoDrift(t *testing.T) {
	tmp := t.TempDir()
	opts := claude.Options{Scope: claude.ScopeProject, ScopeRoot: filepath.Join(tmp, ".claude"), ProjectRoot: tmp}
	plan := scriptPlan(0o644)
	if err := claude.Render(plan, opts); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"SKILL.md", "run.sh"} {
		if err := os.Chmod(filepath.Join(opts.ScopeRoot, "skills", "s", f), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	d, err := claude.Diff(plan, opts)
	if err != nil {
		t.Fatal(err)
	}
	if !d.Clean() {
		t.Errorf("drift: %+v", d)
	}
}

func TestDriftNamesAHandEditedScriptWithNoExecuteBitOnce(t *testing.T) {
	tmp := t.TempDir()
	opts := claude.Options{Scope: claude.ScopeProject, ScopeRoot: filepath.Join(tmp, ".claude"), ProjectRoot: tmp}
	plan := scriptPlan(0o755)
	if err := claude.Render(plan, opts); err != nil {
		t.Fatal(err)
	}
	script := filepath.Join(opts.ScopeRoot, "skills", "s", "run.sh")
	if err := os.WriteFile(script, []byte("edited"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(script, 0o644); err != nil {
		t.Fatal(err)
	}
	d, err := claude.Diff(plan, opts)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(d.Modified, []string{"skills/s/run.sh"}) {
		t.Errorf("Modified = %v", d.Modified)
	}
}
