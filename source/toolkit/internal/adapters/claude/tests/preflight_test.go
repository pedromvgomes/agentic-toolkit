package tests

import (
	"fmt"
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

// place is a project beside a home directory, in one tree a test can compare.
type place struct {
	t                   *testing.T
	base, project, home string
	opts                claude.Options
}

func newPlace(t *testing.T) place {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	p := place{t: t, base: base, project: filepath.Join(base, "project"), home: filepath.Join(base, "home")}
	p.mkdir("project", "home/.claude")
	p.opts = claude.Options{Scope: claude.ScopeProject, ScopeRoot: filepath.Join(p.project, ".claude"), ProjectRoot: p.project}
	return p
}

func (p place) mkdir(dirs ...string) {
	p.t.Helper()
	for _, d := range dirs {
		if err := os.MkdirAll(filepath.Join(p.base, d), 0o755); err != nil {
			p.t.Fatal(err)
		}
	}
}

func (p place) write(name, content string) {
	p.t.Helper()
	p.mkdir(filepath.Dir(name))
	if err := os.WriteFile(filepath.Join(p.base, name), []byte(content), 0o644); err != nil {
		p.t.Fatal(err)
	}
}

func (p place) link(name, target string) {
	p.t.Helper()
	p.mkdir(filepath.Dir(name))
	if err := os.Symlink(target, filepath.Join(p.base, name)); err != nil {
		p.t.Fatal(err)
	}
}

// snapshot describes every entry of the tree and what it holds.
func (p place) snapshot() string {
	p.t.Helper()
	var b strings.Builder
	err := filepath.WalkDir(p.base, func(path string, e fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		var holds string
		switch {
		case e.Type()&fs.ModeSymlink != 0:
			holds, err = os.Readlink(path)
		case !e.IsDir():
			var raw []byte
			raw, err = os.ReadFile(path)
			holds = string(raw)
		}
		fmt.Fprintf(&b, "%s %s %q\n", path, e.Type(), holds)
		return err
	})
	if err != nil {
		p.t.Fatal(err)
	}
	return b.String()
}

func refusal(prefix, path string) string {
	return prefix + ": " + path + " leads outside the project or into a .git directory; remove the symbolic link on that path, or the .git folder from the definition that has it"
}

// refused asserts that render, dry run, Diff and Ephemeral all fail naming
// path, and that nothing in the tree changes. Ephemeral reads the sidecar only,
// so it fails when sidecar says the sidecar itself is refused.
func (p place) refused(plan *resolver.Plan, want string, sidecar bool) {
	p.t.Helper()
	before := p.snapshot()
	dry := p.opts
	dry.DryRun = true
	forced := p.opts
	forced.Force = true
	_, derr := claude.Diff(plan, p.opts)
	errs := map[string]error{"render": claude.Render(plan, p.opts), "forced": claude.Render(plan, forced), "dry run": claude.Render(plan, dry), "diff": derr}
	if _, err := claude.Ephemeral(p.opts); sidecar {
		errs["ephemeral"] = err
	} else if err != nil {
		p.t.Errorf("ephemeral: %v", err)
	}
	for name, err := range errs {
		if err == nil || !slices.Contains(strings.Split(err.Error(), "\n"), want) {
			p.t.Errorf("%s: err = %v, want %q", name, err, want)
		}
	}
	if after := p.snapshot(); after != before {
		p.t.Errorf("the tree changed:\n%s", after)
	}
}

func everything() *resolver.Plan {
	skill := pdSkill("s", "desc", "body\n", "skills/s", "default", fstest.MapFS{})
	skill.EntryPath = "SKILL.md"
	return makePlan([]resolver.PlannedDefinition{
		skill,
		pdHook("h", "d", "PreToolUse", "Bash", "echo", "default"),
		pdMCPStdio("m", "d", "echo", nil, "default"),
		pdInstruction("i", "d", "be kind\n", "default"),
	}, "default")
}

func TestAProjectRenderRefusesALinkedFileThatLeavesTheProject(t *testing.T) {
	for _, tc := range []struct{ name, at, target string }{
		{"settings, dangling", "project/.claude/settings.json", "home/.claude/settings.json"},
		{"settings, existing", "project/.claude/settings.json", "home/existing"},
		{"mcp", "project/.mcp.json", "home/existing"},
		{"instructions", "project/CLAUDE.md", "home/existing"},
		{"instructions into .git", "project/CLAUDE.md", "project/.git/config"},
		{"instructions into .GIT", "project/CLAUDE.md", "project/.GIT/config"},
		{"sidecar, existing", "project/.claude/.agtk-manifest.json", "home/existing"},
		{"sidecar, dangling", "project/.claude/.agtk-manifest.json", "home/gone"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := newPlace(t)
			p.write("home/existing", `{"version":1,"files":{}}`)
			p.write("project/.git/config", "[core]\n")
			p.link(tc.at, filepath.Join(p.base, tc.target))
			p.refused(everything(), refusal("claude", filepath.Join(p.base, tc.at)), strings.Contains(tc.at, "agtk-manifest"))
		})
	}
}

func TestAProjectRenderRefusesAScopeRootThatLeavesTheProject(t *testing.T) {
	for name, target := range map[string]string{"the user's own": "../home/.claude", "git's": ".git"} {
		t.Run(name, func(t *testing.T) {
			p := newPlace(t)
			p.write("project/.git/config", "[core]\n")
			// A sidecar at the far end names a file a render would remove.
			p.write("home/.claude/.agtk-manifest.json", `{"version":1,"files":{"mine.md":"x"}}`)
			p.write("home/.claude/mine.md", "mine")
			p.link("project/.claude", target)
			p.refused(everything(), refusal("claude", filepath.Join(p.project, ".claude", ".agtk-manifest.json")), true)
		})
	}
}

// A .git directory is refused whether or not an earlier render could have made
// it, so the first render answers as the second would.
func TestABundleHoldingAGitDirectoryIsRefusedFromTheFirstRender(t *testing.T) {
	p := newPlace(t)
	src := fstest.MapFS{".git/config": &fstest.MapFile{Data: []byte("[core]\n")}}
	d := pdSkill("s", "desc", "body\n", "skills/s", "default", src)
	d.EntryPath = "SKILL.md"
	plan := makePlan([]resolver.PlannedDefinition{d}, "default")
	want := refusal("claude", filepath.Join(p.project, ".claude", "skills", "s", ".git", "config"))
	p.refused(plan, want, false)
}

func TestASidecarEntryThatLeavesItsRootFailsUntilItIsDeleted(t *testing.T) {
	p := newPlace(t)
	p.write("project/keep.md", "keep")
	p.write("project/.claude/.agtk-manifest.json", `{"version":1,"files":{"../keep.md":"x"}}`)
	sidecar := filepath.Join(p.project, ".claude", ".agtk-manifest.json")
	p.refused(everything(), fmt.Sprintf("claude: %s: entry %q leaves %s or names a .git directory; delete the entry", sidecar, "../keep.md", p.opts.ScopeRoot), false)
}

func TestLinksThatStayInTheProjectKeepWorking(t *testing.T) {
	for name, tc := range map[string]struct{ at, target, lands string }{
		"instructions":   {"project/CLAUDE.md", "AGENTS.md", "project/AGENTS.md"},
		"skills":         {"project/.claude/skills", "../.agents/skills", "project/.agents/skills/s/SKILL.md"},
		"the scope root": {"project/.claude", "config", "project/config/skills/s/SKILL.md"},
		"settings":       {"project/.claude/settings.json", "../shared.json", "project/shared.json"},
	} {
		t.Run(name, func(t *testing.T) {
			p := newPlace(t)
			p.mkdir("project/.agents/skills", "project/config")
			p.link(tc.at, tc.target)
			if err := claude.Render(everything(), p.opts); err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(filepath.Join(p.base, tc.lands)); err != nil {
				t.Error(err)
			}
			d, err := claude.Diff(everything(), p.opts)
			if err != nil || !d.Clean() {
				t.Errorf("drift %+v, %v", d, err)
			}
		})
	}
}

func TestAProjectReachedThroughALinkRenders(t *testing.T) {
	p := newPlace(t)
	p.link("alias", "project")
	alias := filepath.Join(p.base, "alias")
	opts := claude.Options{Scope: claude.ScopeProject, ScopeRoot: filepath.Join(alias, ".claude"), ProjectRoot: alias}
	if err := claude.Render(everything(), opts); err != nil {
		t.Fatal(err)
	}
}

// A tracked name that is a link is drift, and what it leads to is never read:
// here it holds exactly what the sidecar records.
func TestDriftDoesNotReadThroughALinkAtATrackedName(t *testing.T) {
	p := newPlace(t)
	if err := claude.Render(everything(), p.opts); err != nil {
		t.Fatal(err)
	}
	script := filepath.Join(p.opts.ScopeRoot, "skills", "s", "SKILL.md")
	p.write("home/twin", mustRead(t, script))
	if err := os.Remove(script); err != nil {
		t.Fatal(err)
	}
	p.link("project/.claude/skills/s/SKILL.md", filepath.Join(p.home, "twin"))
	d, err := claude.Diff(makePlan(nil), p.opts)
	if err != nil || !slices.Equal(d.Modified, []string{"skills/s/SKILL.md"}) {
		t.Errorf("Modified = %v, %v", d.Modified, err)
	}
}

func TestAUserScopeRenderRemovesAStaleFileThroughTheUsersLink(t *testing.T) {
	p := newPlace(t)
	p.mkdir("home/dotfiles/skills")
	p.link("home/.claude/skills", "../dotfiles/skills")
	opts := claude.Options{Scope: claude.ScopeUser, ScopeRoot: filepath.Join(p.home, ".claude"), ProjectRoot: p.home}
	if err := claude.Render(everything(), opts); err != nil {
		t.Fatal(err)
	}
	if err := claude.Render(makePlan(nil), opts); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(p.home, "dotfiles", "skills", "s", "SKILL.md")); !os.IsNotExist(err) {
		t.Errorf("the stale file is still there: %v", err)
	}
}
