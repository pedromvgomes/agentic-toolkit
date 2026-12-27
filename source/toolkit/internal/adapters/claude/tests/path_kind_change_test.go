package tests

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pedromvgomes/agentic-toolkit/internal/adapters/claude"
	"github.com/pedromvgomes/agentic-toolkit/internal/resolver"
)

// renderSkill renders a skill "s" holding the companion files into dir.
func renderSkill(dir string, force, dry bool, companions ...string) error {
	files := map[string]string{"SKILL.md": "x"}
	for _, name := range companions {
		files[name] = "content of " + name
	}
	d := pdSkill("s", "desc", "body\n", "skills/s", "default", makeFS(files))
	d.EntryPath = "SKILL.md"
	return claude.Render(makePlan([]resolver.PlannedDefinition{d}, "default"),
		claude.Options{Scope: claude.ScopeProject, ScopeRoot: filepath.Join(dir, ".claude"), ProjectRoot: dir, Force: force, DryRun: dry})
}

// skillFiles lists what the rendered skill directory holds below it,
// directories marked by a trailing slash.
func skillFiles(t *testing.T, dir string) string {
	t.Helper()
	root := filepath.Join(dir, ".claude", "skills", "s")
	var names []string
	err := filepath.WalkDir(root, func(p string, e fs.DirEntry, err error) error {
		if err != nil || p == root {
			return err
		}
		rel, err := filepath.Rel(root, p)
		if e.IsDir() {
			rel += "/"
		}
		names = append(names, filepath.ToSlash(rel))
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return strings.Join(names, " ")
}

func TestACompanionThatChangesBetweenDirectoryAndFileRendersInOneRun(t *testing.T) {
	for name, tc := range map[string]struct {
		before, after []string
		want          string
	}{
		"directory to file":   {[]string{"ref/a.md"}, []string{"ref"}, "SKILL.md ref"},
		"nested tree to file": {[]string{"ref/a.md", "ref/x/y/b.md", "ref/x/c.md"}, []string{"ref"}, "SKILL.md ref"},
		"file to directory":   {[]string{"ref"}, []string{"ref/a.md"}, "SKILL.md ref/ ref/a.md"},
		"file to nested tree": {[]string{"ref"}, []string{"ref/x/y/b.md"}, "SKILL.md ref/ ref/x/ ref/x/y/ ref/x/y/b.md"},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			if err := renderSkill(dir, false, false, tc.before...); err != nil {
				t.Fatalf("first render: %v", err)
			}
			if err := renderSkill(dir, false, true, tc.after...); err != nil {
				t.Fatalf("dry run: %v", err)
			}
			if err := renderSkill(dir, false, false, tc.after...); err != nil {
				t.Fatalf("second render: %v", err)
			}
			if got := skillFiles(t, dir); got != tc.want {
				t.Errorf("skill holds %q, want %q", got, tc.want)
			}
		})
	}
}

func TestAnEmptyDirectoryWhereAFileBelongsIsReplaced(t *testing.T) {
	for name, tracked := range map[string]bool{"tracked": true, "untracked": false} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			var before []string
			if tracked {
				before = []string{"ref"}
			}
			if err := renderSkill(dir, false, false, before...); err != nil {
				t.Fatalf("first render: %v", err)
			}
			ref := filepath.Join(filepath.Join(dir, ".claude", "skills", "s"), "ref")
			if err := os.RemoveAll(ref); err != nil {
				t.Fatal(err)
			}
			if err := os.MkdirAll(filepath.Join(ref, "x"), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := renderSkill(dir, false, false, "ref"); err != nil {
				t.Fatalf("render: %v", err)
			}
			if got := mustRead(t, ref); got != "content of ref" {
				t.Errorf("ref = %q", got)
			}
		})
	}
}

func TestADirectoryHoldingTheUsersFileIsRefusedEvenWithForce(t *testing.T) {
	for _, force := range []bool{false, true} {
		for _, dry := range []bool{false, true} {
			dir := t.TempDir()
			if err := renderSkill(dir, false, false, "ref/a.md"); err != nil {
				t.Fatalf("first render: %v", err)
			}
			ref := filepath.Join(filepath.Join(dir, ".claude", "skills", "s"), "ref")
			mine := filepath.Join(ref, "mine.md")
			if err := os.WriteFile(mine, []byte("mine"), 0o644); err != nil {
				t.Fatal(err)
			}
			err := renderSkill(dir, force, dry, "ref")
			want := "claude: cannot replace directory " + ref + " with a file: it holds " + mine + ", which agtk did not write; move it elsewhere and render again"
			if err == nil || err.Error() != want {
				t.Errorf("force=%v dry=%v: error = %v, want %q", force, dry, err, want)
			}
			if got := skillFiles(t, dir); got != "SKILL.md ref/ ref/a.md ref/mine.md" {
				t.Errorf("force=%v dry=%v: a refused render changed the skill: %q", force, dry, got)
			}
			if got := mustRead(t, mine); got != "mine" {
				t.Errorf("force=%v dry=%v: the user's file = %q", force, dry, got)
			}
		}
	}
}

func TestAUsersFileWhereADirectoryBelongsIsRefusedBeforeAnythingIsWritten(t *testing.T) {
	for _, force := range []bool{false, true} {
		for _, dry := range []bool{false, true} {
			dir := t.TempDir()
			if err := renderSkill(dir, false, false, "old.md"); err != nil {
				t.Fatalf("first render: %v", err)
			}
			skill := filepath.Join(dir, ".claude", "skills", "s")
			mine := filepath.Join(skill, "ref")
			if err := os.WriteFile(mine, []byte("mine"), 0o644); err != nil {
				t.Fatal(err)
			}
			err := renderSkill(dir, force, dry, "ref/x/a.md")
			want := "claude: cannot write " + filepath.Join(mine, "x", "a.md") + ": " + mine + " is a file agtk did not write; move it elsewhere and render again"
			if err == nil || err.Error() != want {
				t.Errorf("force=%v dry=%v: error = %v, want %q", force, dry, err, want)
			}
			if got := skillFiles(t, dir); got != "SKILL.md old.md ref" {
				t.Errorf("force=%v dry=%v: a refused render changed the skill: %q", force, dry, got)
			}
			if got, err := os.ReadFile(mine); err != nil || string(got) != "mine" {
				t.Errorf("force=%v dry=%v: the user's file = %q, %v", force, dry, got, err)
			}
		}
	}
}
