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

// scriptPlan is one skill whose companion, pre-commit, has mode in the source.
func scriptPlan(mode fs.FileMode) *resolver.Plan {
	src := fstest.MapFS{"pre-commit": &fstest.MapFile{Data: []byte("#!/bin/sh\n"), Mode: mode}}
	d := pdSkill("s", "desc", "body\n", "skills/s", "default", src)
	d.EntryPath = "SKILL.md"
	return makePlan([]resolver.PlannedDefinition{d}, "default")
}

type scriptRender struct {
	t      *testing.T
	root   string // the project
	script string
	opts   claude.Options
}

func newScriptRender(t *testing.T) scriptRender {
	root := t.TempDir()
	scope := filepath.Join(root, ".claude")
	return scriptRender{t: t, root: root, script: filepath.Join(scope, "skills", "s", "pre-commit"),
		opts: claude.Options{Scope: claude.ScopeProject, ScopeRoot: scope, ProjectRoot: root}}
}

func (r scriptRender) render(plan *resolver.Plan) string {
	r.t.Helper()
	var out bytes.Buffer
	opts := r.opts
	opts.Stdout = &out
	if err := claude.Render(plan, opts); err != nil {
		r.t.Fatal(err)
	}
	return out.String()
}

// preview asserts that the dry run and Diff both call for rewriting the script,
// or both call it current.
func (r scriptRender) preview(plan *resolver.Plan, rewrite bool) {
	r.t.Helper()
	var out bytes.Buffer
	opts := r.opts
	opts.DryRun, opts.Stdout = true, &out
	if err := claude.Render(plan, opts); err != nil {
		r.t.Fatal(err)
	}
	verb, want := "unchanged ", []string(nil)
	if rewrite {
		verb, want = "would update ", []string{"skills/s/pre-commit"}
	}
	if !strings.Contains(out.String(), verb+r.script+"\n") {
		r.t.Errorf("dry run, want %q:\n%s", verb, out.String())
	}
	d, err := claude.Diff(plan, r.opts)
	if err != nil {
		r.t.Fatal(err)
	}
	if !slices.Equal(d.Modified, want) || len(d.Missing)+len(d.New)+len(d.Stale) != 0 {
		r.t.Errorf("drift = %+v, want Modified %v", d, want)
	}
}

func (r scriptRender) executable() bool {
	r.t.Helper()
	info, err := os.Lstat(r.script)
	if err != nil {
		r.t.Fatal(err)
	}
	if !info.Mode().IsRegular() {
		r.t.Fatalf("%s is %s, want a regular file", r.script, info.Mode())
	}
	return info.Mode().Perm()&0o111 != 0
}

func TestAChangedExecuteBitInTheSourceRewritesTheFile(t *testing.T) {
	r := newScriptRender(t)
	r.render(scriptPlan(0o644))
	for _, step := range []struct {
		mode fs.FileMode
		exec bool
	}{{0o755, true}, {0o644, false}} {
		plan := scriptPlan(step.mode)
		r.preview(plan, true)
		if out := r.render(plan); !strings.Contains(out, "wrote "+r.script+"\n") {
			t.Errorf("render:\n%s", out)
		}
		if r.executable() != step.exec {
			t.Errorf("executable = %v, want %v", !step.exec, step.exec)
		}
		r.preview(plan, false)
		if out := r.render(plan); !strings.Contains(out, "unchanged "+r.script+"\n") {
			t.Errorf("second render:\n%s", out)
		}
	}
}

func TestASidecarWithoutExecutablesIsRepairedOnce(t *testing.T) {
	r := newScriptRender(t)
	plan := scriptPlan(0o755)
	r.render(plan)
	sidecar := filepath.Join(r.opts.ScopeRoot, ".agtk-manifest.json")
	recorded := mustRead(t, sidecar)
	const field = ",\n  \"executables\": [\n    \"skills/s/pre-commit\"\n  ]"
	if !strings.Contains(recorded, field) {
		t.Fatalf("sidecar does not record the script:\n%s", recorded)
	}
	if err := os.WriteFile(sidecar, []byte(strings.Replace(recorded, field, "", 1)), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(r.script, 0o644); err != nil {
		t.Fatal(err)
	}
	r.preview(plan, true)
	r.render(plan)
	if !r.executable() || mustRead(t, sidecar) != recorded {
		t.Errorf("not repaired:\n%s", mustRead(t, sidecar))
	}
	if out := r.render(plan); !strings.Contains(out, "unchanged "+r.script+"\n") {
		t.Errorf("second render:\n%s", out)
	}
}

func TestTheModeOnDiskIsNotDrift(t *testing.T) {
	for _, tc := range []struct{ source, disk fs.FileMode }{{0o644, 0o755}, {0o755, 0o644}} {
		r := newScriptRender(t)
		plan := scriptPlan(tc.source)
		r.render(plan)
		if err := os.Chmod(r.script, tc.disk); err != nil {
			t.Fatal(err)
		}
		r.preview(plan, false)
		if out := r.render(plan); !strings.Contains(out, "unchanged "+r.script+"\n") {
			t.Errorf("render over mode %o:\n%s", tc.disk, out)
		}
		info, err := os.Stat(r.script)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != tc.disk {
			t.Errorf("mode = %o, want %o left alone", info.Mode().Perm(), tc.disk)
		}
	}
}

// hooksSnapshot describes everything under the project's .git.
func hooksSnapshot(t *testing.T, root string) string {
	t.Helper()
	var b strings.Builder
	err := filepath.WalkDir(filepath.Join(root, ".git"), func(p string, e fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := e.Info()
		if err != nil {
			return err
		}
		b.WriteString(p + " " + info.Mode().String())
		if !e.IsDir() {
			b.WriteString(" " + mustRead(t, p))
		}
		b.WriteString("\n")
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return b.String()
}

// link plants a symbolic link at path, replacing what is there, and a .git
// with or without the hook the link leads to.
func link(t *testing.T, root, path, target string, existing bool) {
	t.Helper()
	hooks := filepath.Join(root, ".git", "hooks")
	if err := os.MkdirAll(hooks, 0o755); err != nil {
		t.Fatal(err)
	}
	if existing {
		if err := os.WriteFile(filepath.Join(hooks, "pre-commit"), []byte("mine"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, path); err != nil {
		t.Fatal(err)
	}
}

func TestARenderNeverWritesThroughALinkedFile(t *testing.T) {
	for name, tc := range map[string]struct{ tracked, existing, force bool }{
		"tracked, existing target":   {tracked: true, existing: true},
		"tracked, dangling":          {tracked: true},
		"untracked, existing target": {existing: true},
		"untracked, dangling":        {},
		"forced, existing target":    {existing: true, force: true},
		"forced, dangling":           {force: true},
	} {
		t.Run(name, func(t *testing.T) {
			r := newScriptRender(t)
			plan := scriptPlan(0o755)
			if tc.tracked {
				r.render(plan)
			}
			link(t, r.root, r.script, "../../../.git/hooks/pre-commit", tc.existing)
			before := hooksSnapshot(t, r.root)
			opts := r.opts
			opts.Force = tc.force
			err := claude.Render(plan, opts)
			if after := hooksSnapshot(t, r.root); after != before {
				t.Errorf(".git changed:\n%s", after)
			}
			if !tc.tracked && !tc.force {
				if err == nil || !strings.Contains(err.Error(), r.script+" exists and is not tracked by agtk") {
					t.Errorf("err = %v, want a collision", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if !r.executable() {
				t.Error("the link was not replaced by the script")
			}
		})
	}
}

func TestALinkIsRewrittenEvenWhenItLeadsToTheSameContent(t *testing.T) {
	r := newScriptRender(t)
	plan := scriptPlan(0o755)
	r.render(plan)
	twin := filepath.Join(r.root, "twin")
	if err := os.WriteFile(twin, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	link(t, r.root, r.script, twin, false)
	r.preview(plan, true)
	r.render(plan)
	if !r.executable() {
		t.Error("the link was not replaced")
	}
}

func TestARenderRefusesADirectoryLinkThatLeavesTheRoot(t *testing.T) {
	for name, tc := range map[string]struct{ tracked, existing, force bool }{
		"tracked, existing target":   {tracked: true, existing: true},
		"tracked, dangling":          {tracked: true},
		"untracked, existing target": {existing: true},
		"untracked, dangling":        {},
		"forced, existing target":    {existing: true, force: true},
		"forced, dangling":           {force: true},
	} {
		t.Run(name, func(t *testing.T) {
			r := newScriptRender(t)
			plan := scriptPlan(0o755)
			if tc.tracked {
				r.render(plan)
			}
			// A dangling link names a directory that is not there.
			target := "../../.git/hooks"
			if !tc.existing {
				target = "../../.git/gone"
			}
			link(t, r.root, filepath.Dir(r.script), target, tc.existing)
			before := hooksSnapshot(t, r.root)
			sidecar, _ := os.ReadFile(filepath.Join(r.opts.ScopeRoot, ".agtk-manifest.json"))

			opts := r.opts
			opts.Force = tc.force
			dry := opts
			dry.DryRun = true
			errs := []error{claude.Render(plan, opts), claude.Render(plan, dry)}
			_, derr := claude.Diff(plan, opts)
			errs = append(errs, derr)
			for _, err := range errs {
				if err == nil || !strings.Contains(err.Error(), filepath.Dir(r.script)) {
					t.Errorf("err = %v, want a refusal naming the linked directory", err)
				}
			}
			if after := hooksSnapshot(t, r.root); after != before {
				t.Errorf(".git changed:\n%s", after)
			}
			if after, _ := os.ReadFile(filepath.Join(r.opts.ScopeRoot, ".agtk-manifest.json")); string(after) != string(sidecar) {
				t.Errorf("a refused render rewrote the sidecar:\n%s", after)
			}
			if _, err := os.Stat(filepath.Join(r.root, "CLAUDE.md")); err == nil && !tc.tracked {
				t.Error("a refused render wrote CLAUDE.md")
			}
		})
	}
}

func TestAUserScopeRenderFollowsTheUsersOwnDirectoryLink(t *testing.T) {
	home, dotfiles := t.TempDir(), t.TempDir()
	opts := claude.Options{Scope: claude.ScopeUser, ScopeRoot: filepath.Join(home, ".claude"), ProjectRoot: home}
	if err := os.MkdirAll(opts.ScopeRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(dotfiles, filepath.Join(opts.ScopeRoot, "skills")); err != nil {
		t.Fatal(err)
	}
	plan := scriptPlan(0o755)
	if err := claude.Render(plan, opts); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dotfiles, "s", "pre-commit")); err != nil {
		t.Error(err)
	}
	if d, err := claude.Diff(plan, opts); err != nil || !d.Clean() {
		t.Errorf("drift after render: %+v, %v", d, err)
	}
}
