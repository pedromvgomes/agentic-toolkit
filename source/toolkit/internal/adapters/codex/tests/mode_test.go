package tests

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/pedromvgomes/agentic-toolkit/internal/adapters/codex"
	"github.com/pedromvgomes/agentic-toolkit/internal/resolver"
)

func TestRenderedScriptsAreExecutableAndRepaired(t *testing.T) {
	src := fstest.MapFS{"run.sh": &fstest.MapFile{Data: []byte("#!/bin/sh\n"), Mode: 0o755}}
	d := pdSkill("s", "desc", "body\n", "skills/s", "default", src)
	d.EntryPath = "SKILL.md"
	plan := makePlan([]resolver.PlannedDefinition{d}, "default")
	tmp := t.TempDir()
	opts := codex.Options{Scope: codex.ScopeProject, ProjectRoot: tmp}
	script := filepath.Join(tmp, ".agents", "skills", "s", "run.sh")
	assertExecutable := func() {
		t.Helper()
		info, err := os.Stat(script)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm()&0o111 == 0 {
			t.Fatalf("mode = %o, want executable", info.Mode().Perm())
		}
	}

	if err := codex.Render(plan, opts); err != nil {
		t.Fatal(err)
	}
	assertExecutable()
	if err := os.Chmod(script, 0o644); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	dry := opts
	dry.DryRun, dry.Stdout = true, &out
	if err := codex.Render(plan, dry); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "would update "+script+"\n") {
		t.Errorf("dry run:\n%s", out.String())
	}
	if err := codex.Render(plan, opts); err != nil {
		t.Fatal(err)
	}
	assertExecutable()
}
