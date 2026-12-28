package tests

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/pedromvgomes/agentic-toolkit/internal/adapters/codex"
	"github.com/pedromvgomes/agentic-toolkit/internal/resolver"
)

func scriptPlan() *resolver.Plan {
	src := fstest.MapFS{"pre-commit": &fstest.MapFile{Data: []byte("#!/bin/sh\n"), Mode: 0o755}}
	d := pdSkill("s", "desc", "body\n", "skills/s", "default", src)
	d.EntryPath = "SKILL.md"
	return makePlan([]resolver.PlannedDefinition{d}, "default")
}

// Codex tracks files relative to the project, so a link into .git stays inside
// the tracked root and is refused for where it leads.
func TestARenderNeverWritesIntoGitHooksThroughALink(t *testing.T) {
	for name, tc := range map[string]struct {
		dir, tracked, existing, force bool
	}{
		"file, tracked, existing":        {tracked: true, existing: true},
		"file, tracked, dangling":        {tracked: true},
		"file, untracked, existing":      {existing: true},
		"file, untracked, dangling":      {},
		"file, forced, existing":         {existing: true, force: true},
		"file, forced, dangling":         {force: true},
		"directory, tracked, existing":   {dir: true, tracked: true, existing: true},
		"directory, tracked, dangling":   {dir: true, tracked: true},
		"directory, untracked, existing": {dir: true, existing: true},
		"directory, untracked, dangling": {dir: true},
		"directory, forced, existing":    {dir: true, existing: true, force: true},
		"directory, forced, dangling":    {dir: true, force: true},
	} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			opts := codex.Options{Scope: codex.ScopeProject, ProjectRoot: root}
			script := filepath.Join(root, ".agents", "skills", "s", "pre-commit")
			if tc.tracked {
				if err := codex.Render(scriptPlan(), opts); err != nil {
					t.Fatal(err)
				}
			}
			hooks := filepath.Join(root, ".git", "hooks")
			if err := os.MkdirAll(hooks, 0o755); err != nil {
				t.Fatal(err)
			}
			if tc.existing {
				if err := os.WriteFile(filepath.Join(hooks, "pre-commit"), []byte("mine"), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			at, target := script, "../../../.git/hooks/pre-commit"
			if tc.dir {
				at, target = filepath.Dir(script), "../../.git/hooks"
				if !tc.existing {
					target = "../../.git/gone"
				}
			}
			if err := os.MkdirAll(filepath.Dir(at), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.RemoveAll(at); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(target, at); err != nil {
				t.Fatal(err)
			}
			before := gitSnapshot(t, root)

			opts.Force = tc.force
			dry := opts
			dry.DryRun = true
			dryErr := codex.Render(scriptPlan(), dry)
			err := codex.Render(scriptPlan(), opts)
			if after := gitSnapshot(t, root); after != before {
				t.Errorf(".git changed:\n%s", after)
			}
			switch {
			case tc.dir:
				for _, e := range []error{err, dryErr} {
					if e == nil || !strings.Contains(e.Error(), at) {
						t.Errorf("err = %v, want a refusal naming %s", e, at)
					}
				}
			case !tc.tracked && !tc.force:
				if err == nil || !strings.Contains(err.Error(), script+" exists and is not tracked by agtk") {
					t.Errorf("err = %v, want a collision", err)
				}
			default:
				if err != nil {
					t.Fatal(err)
				}
				info, lerr := os.Lstat(script)
				if lerr != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0o111 == 0 {
					t.Errorf("the link was not replaced by the script: %v %v", info, lerr)
				}
			}
		})
	}
}

// gitSnapshot describes everything under the project's .git.
func gitSnapshot(t *testing.T, root string) string {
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
			raw, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			b.WriteString(" " + string(raw))
		}
		b.WriteString("\n")
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return b.String()
}

func TestAUserScopeRenderFollowsTheUsersOwnDirectoryLink(t *testing.T) {
	src := fstest.MapFS{"run.sh": &fstest.MapFile{Data: []byte("x"), Mode: 0o755}}
	d := pdSkill("s", "desc", "body\n", "skills/s", "default", src)
	d.EntryPath = "SKILL.md"
	home, dotfiles := t.TempDir(), t.TempDir()
	if err := os.Symlink(dotfiles, filepath.Join(home, ".agents")); err != nil {
		t.Fatal(err)
	}
	if err := codex.Render(makePlan([]resolver.PlannedDefinition{d}, "default"), codex.Options{Scope: codex.ScopeUser, ProjectRoot: home}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dotfiles, "skills", "s", "run.sh")); err != nil {
		t.Error(err)
	}
}
