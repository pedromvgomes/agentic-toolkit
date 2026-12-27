package tests

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/pedromvgomes/agentic-toolkit/internal/adapters/codex"
	"github.com/pedromvgomes/agentic-toolkit/internal/resolver"
)

func TestAProjectRenderRefusesALinkThatLeavesTheProject(t *testing.T) {
	skill := func(src fstest.MapFS) *resolver.Plan {
		d := pdSkill("s", "desc", "body\n", "skills/s", "default", src)
		d.EntryPath = "SKILL.md"
		return makePlan([]resolver.PlannedDefinition{d}, "default")
	}
	for _, tc := range []struct {
		name, at, target, refused string
		sidecar                   bool
		src                       fstest.MapFS
	}{
		{name: "config", at: ".codex/config.toml", target: "../../home/config.toml", refused: ".codex/config.toml"},
		{name: "sidecar", at: ".agents/.agtk-manifest.json", target: "../../home/manifest", refused: ".agents/.agtk-manifest.json", sidecar: true},
		{name: "agents root out", at: ".agents", target: "../home", refused: ".agents/.agtk-manifest.json", sidecar: true},
		{name: "agents root into .git", at: ".agents", target: ".git", refused: ".agents/.agtk-manifest.json", sidecar: true},
		{name: "bundle holding .git", refused: ".agents/skills/s/.git/config", src: fstest.MapFS{".git/config": &fstest.MapFile{Data: []byte("x")}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			base, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			project, home := filepath.Join(base, "project"), filepath.Join(base, "home")
			for _, d := range []string{home, filepath.Join(project, ".git"), filepath.Join(project, ".codex")} {
				if err := os.MkdirAll(d, 0o755); err != nil {
					t.Fatal(err)
				}
			}
			if tc.at != "" {
				at := filepath.Join(project, tc.at)
				if err := os.MkdirAll(filepath.Dir(at), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(tc.target, at); err != nil {
					t.Fatal(err)
				}
			}
			opts := codex.Options{Scope: codex.ScopeProject, ProjectRoot: project}
			dry := opts
			dry.DryRun = true
			errs := []error{codex.Render(skill(tc.src), opts), codex.Render(skill(tc.src), dry)}
			if _, err := codex.Ephemeral(opts); tc.sidecar {
				errs = append(errs, err)
			} else if err != nil {
				t.Errorf("ephemeral: %v", err)
			}
			want := "codex: " + filepath.Join(project, tc.refused) + " leads outside the project or into a .git directory; remove the symbolic link on that path, or the .git folder from the definition that has it"
			for _, err := range errs {
				if err == nil || !slices.Contains(strings.Split(err.Error(), "\n"), want) {
					t.Errorf("err = %v, want %q", err, want)
				}
			}
			for _, dir := range []string{home, filepath.Join(project, ".git")} {
				if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
					t.Errorf("%s holds %v, %v", dir, entries, err)
				}
			}
			if _, err := os.Stat(filepath.Join(project, ".agents", "skills")); err == nil && tc.name == "config" {
				t.Error("a refused render wrote a skill")
			}
		})
	}
}

func TestAUserScopeRenderRemovesAStaleFileThroughTheUsersLink(t *testing.T) {
	home := t.TempDir()
	dotfiles := filepath.Join(home, "dotfiles")
	if err := os.MkdirAll(dotfiles, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(home, ".agents"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../dotfiles", filepath.Join(home, ".agents", "skills")); err != nil {
		t.Fatal(err)
	}
	opts := codex.Options{Scope: codex.ScopeUser, ProjectRoot: home}
	if err := codex.Render(scriptPlan(), opts); err != nil {
		t.Fatal(err)
	}
	if err := codex.Render(makePlan(nil), opts); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dotfiles, "s", "SKILL.md")); !os.IsNotExist(err) {
		t.Errorf("the stale file is still there: %v", err)
	}
}
