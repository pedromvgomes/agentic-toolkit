package tests

import (
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pedromvgomes/agentic-toolkit/internal/adapters/claude"
	"github.com/pedromvgomes/agentic-toolkit/internal/definitions"
	"github.com/pedromvgomes/agentic-toolkit/internal/resolver"
	"github.com/pedromvgomes/agentic-toolkit/internal/stack"
)

const foreignFrontmatter = `---
name: taste
description: A third party skill.
version: 2.5.1
audiences: [designer, engineer]
disable-model-invocation: false
requires:
  - shared/x.md
hooks:
  Stop:
    - hooks:
        - type: command
          command: 'node "$DIR/gate.mjs" --hook claude'
          timeout: 600
---

body text
`

func foreignSkill(t *testing.T) definitions.Definition {
	t.Helper()
	def, err := definitions.ParseForeignSkill(makeFS(map[string]string{"SKILL.md": foreignFrontmatter}), "taste")
	if err != nil {
		t.Fatal(err)
	}
	return def
}

func copyAction(from, to string) stack.Action {
	return stack.Action{Copy: &stack.CopyAction{From: from, To: to}}
}

// skillWithActions is a plan entry whose files come from a repository tree
// that holds more than the skill's own directory.
func skillWithActions(actions ...stack.Action) resolver.PlannedDefinition {
	repo := makeFS(map[string]string{
		"skills/s/SKILL.md": "x",
		"skills/s/own.md":   "own",
		"shared/a.md":       "shared a",
		"shared/deep/b.md":  "shared b",
		"policies/p.md":     "policy",
	})
	d := pdSkill("s", "desc", "body\n", "skills/s", "default", mustSub(repo, "skills/s"))
	d.EntryPath = "SKILL.md"
	d.RepoFS = repo
	d.Actions = actions
	return d
}

func render(t *testing.T, tmp string, plan *resolver.Plan, stdout *bytes.Buffer) error {
	t.Helper()
	opts := claude.Options{Scope: claude.ScopeProject, ScopeRoot: filepath.Join(tmp, ".claude"), ProjectRoot: tmp}
	if stdout != nil {
		opts.Stdout = stdout
	}
	return claude.Render(plan, opts)
}

func TestCopyActionsLandInsideTheSkillDirectory(t *testing.T) {
	tmp := t.TempDir()
	plan := makePlan([]resolver.PlannedDefinition{
		skillWithActions(copyAction("shared", "shared"), copyAction("policies", "policies"), copyAction("shared/a.md", "single.md")),
	}, "default")
	if err := render(t, tmp, plan, nil); err != nil {
		t.Fatal(err)
	}
	base := filepath.Join(tmp, ".claude/skills", "s")
	expectFile(t, filepath.Join(base, "own.md"), "own")
	expectFile(t, filepath.Join(base, "shared/a.md"), "shared a")
	expectFile(t, filepath.Join(base, "shared/deep/b.md"), "shared b")
	expectFile(t, filepath.Join(base, "policies/p.md"), "policy")
	expectFile(t, filepath.Join(base, "single.md"), "shared a")
	if strings.Contains(mustRead(t, filepath.Join(base, "SKILL.md")), "shared a") {
		t.Error("SKILL.md was altered by a copy")
	}
	manifest := mustRead(t, filepath.Join(tmp, ".claude", ".agtk-manifest.json"))
	for _, rel := range []string{"s/shared/a.md", "s/shared/deep/b.md", "s/policies/p.md", "s/single.md"} {
		if !strings.Contains(manifest, rel) {
			t.Errorf("manifest does not track %s:\n%s", rel, manifest)
		}
	}
}

func TestCopyActionsAreReportedByADryRunAndWriteNothing(t *testing.T) {
	tmp := t.TempDir()
	plan := makePlan([]resolver.PlannedDefinition{skillWithActions(copyAction("shared", "shared"))}, "default")
	var out bytes.Buffer
	opts := claude.Options{Scope: claude.ScopeProject, ScopeRoot: filepath.Join(tmp, ".claude"), ProjectRoot: tmp, Stdout: &out, DryRun: true}
	if err := claude.Render(plan, opts); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), filepath.Join("s", "shared", "a.md")) {
		t.Errorf("dry run does not list the copied file:\n%s", out.String())
	}
	if _, err := os.Stat(filepath.Join(tmp, ".claude/skills")); err == nil {
		t.Error("a dry run wrote files")
	}
}

func TestCopyActionsAreRefusedOnCollisions(t *testing.T) {
	cases := map[string][]stack.Action{
		"a file the skill ships":                {copyAction("shared/a.md", "own.md")},
		"another action's file":                 {copyAction("shared", "x"), copyAction("policies/p.md", "x/a.md")},
		"the entry file":                        {copyAction("shared/a.md", "SKILL.md")},
		"a directory the skill uses":            {copyAction("shared/a.md", "own.md/inner")},
		"a file the skill ships as a directory": {copyAction("shared", "own.md")},
	}
	for name, actions := range cases {
		t.Run(name, func(t *testing.T) {
			tmp := t.TempDir()
			plan := makePlan([]resolver.PlannedDefinition{skillWithActions(actions...)}, "default")
			err := render(t, tmp, plan, nil)
			if err == nil || !strings.Contains(err.Error(), "refusing to overwrite") {
				t.Fatalf("err = %v, want an overwrite refusal", err)
			}
		})
	}
}

func TestCopyActionsFromAMissingPathFail(t *testing.T) {
	plan := makePlan([]resolver.PlannedDefinition{skillWithActions(copyAction("nope", "nope"))}, "default")
	if err := render(t, t.TempDir(), plan, nil); err == nil {
		t.Fatal("expected an error for a missing source path")
	}
}

func TestCopiedFilesArePrunedWhenTheActionIsRemoved(t *testing.T) {
	tmp := t.TempDir()
	with := makePlan([]resolver.PlannedDefinition{skillWithActions(copyAction("shared", "shared"))}, "default")
	if err := render(t, tmp, with, nil); err != nil {
		t.Fatal(err)
	}
	copied := filepath.Join(tmp, ".claude/skills", "s", "shared", "a.md")
	if _, err := os.Stat(copied); err != nil {
		t.Fatal(err)
	}
	without := makePlan([]resolver.PlannedDefinition{skillWithActions()}, "default")
	if err := render(t, tmp, without, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(copied); err == nil {
		t.Error("the copied file survived removal of its action")
	}
	expectFile(t, filepath.Join(tmp, ".claude/skills", "s", "own.md"), "own")
}

func TestACopyDoesNotOverwriteAnUntrackedFile(t *testing.T) {
	tmp := t.TempDir()
	dest := filepath.Join(tmp, ".claude/skills", "s", "shared", "a.md")
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dest, []byte("mine"), 0o644); err != nil {
		t.Fatal(err)
	}
	plan := makePlan([]resolver.PlannedDefinition{skillWithActions(copyAction("shared", "shared"))}, "default")
	if err := render(t, tmp, plan, nil); err == nil {
		t.Fatal("expected a collision error")
	}
	if got := mustRead(t, dest); got != "mine" {
		t.Errorf("file overwritten: %q", got)
	}
}

func mustSub(fsys fs.FS, dir string) fs.FS {
	sub, err := fs.Sub(fsys, dir)
	if err != nil {
		panic(err)
	}
	return sub
}

func TestForeignSkillKeysAreWrittenBackVerbatim(t *testing.T) {
	tmp := t.TempDir()
	d := pdSkill("taste", "A third party skill.", "body text\n", "skills/taste", "default", makeFS(map[string]string{"SKILL.md": "x"}))
	d.Definition = foreignSkill(t)
	d.EntryPath = "SKILL.md"
	if err := render(t, tmp, makePlan([]resolver.PlannedDefinition{d}, "default"), nil); err != nil {
		t.Fatal(err)
	}
	got := mustRead(t, filepath.Join(tmp, ".claude/skills/taste/SKILL.md"))
	for _, want := range []string{
		"name: taste\n",
		"version: 2.5.1\n",
		"audiences:\n- designer\n- engineer\n",
		"disable-model-invocation: false\n",
		"requires:\n- shared/x.md\n",
		"hooks:\n  Stop:\n  - hooks:\n    - type: command\n",
		"timeout: 600\n",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("frontmatter lacks %q:\n%s", want, got)
		}
	}
	if !strings.Contains(got, `$DIR/gate.mjs`) || !strings.Contains(got, "--hook claude") {
		t.Errorf("the hook command was altered:\n%s", got)
	}
	// Modelled keys come first, foreign keys follow in source order.
	if !(strings.Index(got, "description:") < strings.Index(got, "version:") &&
		strings.Index(got, "version:") < strings.Index(got, "hooks:")) {
		t.Errorf("key order is wrong:\n%s", got)
	}
	if !strings.HasSuffix(got, "body text\n") {
		t.Errorf("body lost:\n%s", got)
	}
}

func TestAForeignKeyIsNotWrittenTwice(t *testing.T) {
	def, err := definitions.ParseForeignSkill(makeFS(map[string]string{"SKILL.md": "---\nname: t\ndescription: d\nplatforms: [claude]\nextensions:\n  claude:\n    disable_model_invocation: true\ndisable-model-invocation: false\n---\nb\n"}), "t")
	if err != nil {
		t.Fatal(err)
	}
	tmp := t.TempDir()
	d := pdSkill("t", "d", "b\n", "skills/t", "default", makeFS(map[string]string{"SKILL.md": "x"}))
	d.Definition = def
	d.EntryPath = "SKILL.md"
	if err := render(t, tmp, makePlan([]resolver.PlannedDefinition{d}, "default"), nil); err != nil {
		t.Fatal(err)
	}
	out := mustRead(t, filepath.Join(tmp, ".claude/skills/t/SKILL.md"))
	if n := strings.Count(out, "disable-model-invocation"); n != 1 {
		t.Errorf("disable-model-invocation written %d times:\n%s", n, out)
	}
}
