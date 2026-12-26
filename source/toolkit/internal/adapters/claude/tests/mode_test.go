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

func TestRenderedScriptsFollowTheSourceExecuteBit(t *testing.T) {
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

	for _, step := range []struct {
		name string
		plan *resolver.Plan
		exec bool
	}{
		{"the script lost its bit on disk", scriptPlan(0o755), true},
		{"the script lost its bit in the source", scriptPlan(0o644), false},
	} {
		if err := claude.Render(step.plan, opts); err != nil {
			t.Fatal(err)
		}
		if executable() != step.exec {
			t.Fatalf("%s: executable = %v after render", step.name, !step.exec)
		}
		if d := drift(step.plan); !d.Clean() {
			t.Fatalf("%s: drift after render: %+v", step.name, d)
		}

		wrong := fs.FileMode(0o755)
		if step.exec {
			wrong = 0o644
		}
		if err := os.Chmod(script, wrong); err != nil {
			t.Fatal(err)
		}
		if d := drift(step.plan); !slices.Equal(d.Modified, []string{"skills/s/run.sh"}) {
			t.Errorf("%s: Modified = %v", step.name, d.Modified)
		}
		var out bytes.Buffer
		dry := opts
		dry.DryRun, dry.Stdout = true, &out
		if err := claude.Render(step.plan, dry); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(out.String(), "would update "+script+"\n") {
			t.Errorf("%s: dry run:\n%s", step.name, out.String())
		}
		if err := claude.Render(step.plan, opts); err != nil {
			t.Fatal(err)
		}
		if executable() != step.exec {
			t.Errorf("%s: the next render left the wrong bit", step.name)
		}
	}
}

func TestDriftNamesAHandEditedScriptWithAWrongBitOnce(t *testing.T) {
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
