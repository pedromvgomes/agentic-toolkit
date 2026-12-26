package tests

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

const (
	itemBranch  = "feat/backlog-12-upper"
	lowerBranch = "feat/backlog-11-lower"
)

// movedItem is a clone holding an item's branch, with a remote beside it. The
// item changes the top of shared.txt and the branch below it the bottom, twice,
// so replaying the lower commits onto their own result conflicts.
type movedItem struct {
	t                *testing.T
	home, work, repo string
}

func newMovedItem(t *testing.T) *movedItem {
	t.Helper()
	m := &movedItem{t: t, home: t.TempDir(), work: t.TempDir(), repo: filepath.Join(t.TempDir(), "clone")}
	config := "[user]\n\tname = Test\n\temail = test@example.com\n[commit]\n\tgpgSign = false\n[init]\n\tdefaultBranch = main\n"
	if err := os.WriteFile(filepath.Join(m.home, "gitconfig"), []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}
	remote := filepath.Join(t.TempDir(), "remote.git")
	m.in(m.home, "git init --quiet --bare "+remote)
	m.in(m.home, "git clone --quiet "+remote+" "+m.repo)
	m.run(`git checkout -q -b main
printf '%s\n' top a b c d e bottom >shared.txt; git add .; git commit -q -m base; git push -q origin main
git checkout -q -b ` + lowerBranch + `
sed -i.bak 's/^bottom$/draft/' shared.txt; rm shared.txt.bak; git commit -q -am 'lower one'
sed -i.bak 's/^draft$/lower/' shared.txt; rm shared.txt.bak; git commit -q -am 'lower two'
git push -q origin ` + lowerBranch)
	return m
}

// bash runs bash with args in dir, on a git configuration of its own.
func (m *movedItem) bash(dir string, args, env []string) (string, error) {
	m.t.Helper()
	cmd := exec.Command("bash", args...)
	cmd.Dir = dir
	cmd.Env = append([]string{"PATH=" + os.Getenv("PATH"), "HOME=" + m.home, "GIT_CONFIG_NOSYSTEM=1",
		"GIT_CONFIG_GLOBAL=" + filepath.Join(m.home, "gitconfig"), "GIT_TERMINAL_PROMPT=0"}, env...)
	out, err := cmd.CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

func (m *movedItem) in(dir, script string) string {
	m.t.Helper()
	out, err := m.bash(dir, []string{"-euo", "pipefail", "-c", script}, nil)
	if err != nil {
		m.t.Fatalf("%s\n%v\n%s", script, err, out)
	}
	return out
}

func (m *movedItem) run(script string) string {
	m.t.Helper()
	return m.in(m.repo, script)
}

// buildItem commits the item's two commits on a branch from start and pushes it.
func (m *movedItem) buildItem(start string) {
	m.t.Helper()
	m.run("git checkout -q --no-track -b " + itemBranch + " " + start + `
printf 'u\n' >upper.txt; git add .; git commit -q -m 'upper one'
sed -i.bak 's/^top$/item/' shared.txt; rm shared.txt.bak; git commit -q -am 'upper two'
git push -q -u origin ` + itemBranch)
}

func (m *movedItem) progress(lines ...string) {
	m.t.Helper()
	text := "<!-- agtk:backlog-progress -->\nBranch: `" + itemBranch + "`\n" + strings.Join(lines, "\n") + "\n"
	if err := os.WriteFile(filepath.Join(m.work, "progress.md"), []byte(text), 0o600); err != nil {
		m.t.Fatal(err)
	}
}

func (m *movedItem) move(base string) (string, error) {
	m.t.Helper()
	return m.bash(m.repo, []string{"-c", stackedMoveScript(m.t)},
		[]string{"work=" + m.work, "branch=" + itemBranch, "base=" + base})
}

// assertMoved holds the branch, here and on the remote, to the item's own two
// commits directly above base.
func (m *movedItem) assertMoved(base string) {
	m.t.Helper()
	want := "upper one\nupper two"
	if got := m.run("git log --reverse --format=%s origin/" + base + ".." + itemBranch); got != want {
		m.t.Errorf("above %s the branch holds\n%s\nwant\n%s", base, got, want)
	}
	if got := m.run("git merge-base origin/" + base + " " + itemBranch); got != m.run("git rev-parse origin/"+base) {
		m.t.Errorf("the branch does not continue %s", base)
	}
	if got := m.run("git diff --name-only origin/" + base + " " + itemBranch); got != "shared.txt\nupper.txt" {
		m.t.Errorf("the item changes %q", got)
	}
	remote := strings.Fields(m.run("git ls-remote origin refs/heads/" + itemBranch))
	if local := m.run("git rev-parse " + itemBranch); len(remote) == 0 || remote[0] != local {
		m.t.Errorf("the remote holds %v, not the moved branch %s", remote, local)
	}
}

var bashBlock = regexp.MustCompile("(?s)```bash\n(.*?)```")

// stackedMoveScript is every git command of the two sections of stacked.md a
// move follows, in the order they are written. They share one shell, so that
// variables carry over, and only the exit status of a whole block ends it: a
// session sees no more of a Bash call than that, so a check that fails in the
// middle of a block has to fail the block.
func stackedMoveScript(t *testing.T) string {
	t.Helper()
	text := readFile(t, filepath.Join(repoRoot(t), ".agentic-toolkit", "catalog",
		"skills", "implement-backlog-item", "references", "stacked.md"))
	var script []string
	for _, heading := range []string{"\n### The item's own commits\n", "\n### The move\n"} {
		_, body, ok := strings.Cut(text, heading)
		if !ok {
			t.Fatalf("stacked.md has no section %q", strings.TrimSpace(heading))
		}
		body, _, _ = strings.Cut(body, "\n### ")
		for _, block := range bashBlock.FindAllStringSubmatch(body, -1) {
			if !strings.Contains(block[1], "agtk ") {
				script = append(script, "{\n"+block[1]+"} || exit 1")
			}
		}
	}
	joined := strings.Join(script, "\n")
	for _, want := range []string{
		`git rebase --onto "origin/$base" "$base_commit" "$branch"`,
		`git push --force-with-lease="$branch:$pushed" origin "$branch"`,
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("stacked.md's move does not run %q:\n%s", want, joined)
		}
	}
	return joined
}

// A move carries exactly the item's own commits onto the branch to build on,
// whatever happened to the branch below since they were made.
func TestAStackedMoveCarriesOnlyTheItemsOwnCommits(t *testing.T) {
	t.Run("onto the branch below, from the source", func(t *testing.T) {
		m := newMovedItem(t)
		source := m.run("git rev-parse origin/main")
		m.buildItem("origin/main")
		m.progress("Source: `main` at `" + source + "`")
		if out, err := m.move(lowerBranch); err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		m.assertMoved(lowerBranch)
	})

	t.Run("onto the source, after the branch below was squash-merged", func(t *testing.T) {
		m := newMovedItem(t)
		lower := m.run("git rev-parse origin/" + lowerBranch)
		m.buildItem("origin/" + lowerBranch)
		m.progress("Source: `main` at `"+m.run("git rev-parse origin/main")+"`", "Base: `"+lowerBranch+"` at `"+lower+"`")
		m.run("git checkout -q main; git merge -q --squash " + lowerBranch + `; git commit -q -m 'lower (#5)'
git push -q origin main; git push -q origin --delete ` + lowerBranch)
		if out, err := m.move("main"); err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		m.assertMoved("main")
	})

	t.Run("onto the branch below, after it was rewritten", func(t *testing.T) {
		m := newMovedItem(t)
		lower := m.run("git rev-parse origin/" + lowerBranch)
		m.buildItem("origin/" + lowerBranch)
		m.progress("Source: `main` at `"+m.run("git rev-parse origin/main")+"`", "Base: `"+lowerBranch+"` at `"+lower+"`")
		m.run(`git checkout -q main; printf 'm\n' >main.txt; git add .; git commit -q -m 'main moved'; git push -q origin main
git checkout -q ` + lowerBranch + `; git rebase -q main
sed -i.bak 's/^lower$/reviewed/' shared.txt; rm shared.txt.bak; git commit -q -a --amend -m 'lower two, reworked'
git push -q -f origin ` + lowerBranch)
		if out, err := m.move(lowerBranch); err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		m.assertMoved(lowerBranch)
	})
}

// The recorded commit and the remote branch are checked before anything is
// rewritten: a wrong one drops or repeats commits, or overwrites a stranger's.
func TestAStackedMoveRefusesBeforeItRewrites(t *testing.T) {
	setUp := func(t *testing.T) (m *movedItem, source, lower string) {
		m = newMovedItem(t)
		source, lower = m.run("git rev-parse origin/main"), m.run("git rev-parse origin/"+lowerBranch)
		m.buildItem("origin/" + lowerBranch)
		m.progress("Source: `main` at `"+source+"`", "Base: `"+lowerBranch+"` at `"+lower+"`")
		return m, source, lower
	}
	for name, spoil := range map[string]func(m *movedItem, source, lower string){
		"a malformed base line, though the source line is well formed": func(m *movedItem, source, lower string) {
			m.progress("Source: `main` at `"+source+"`", "Base: `"+lowerBranch+"` at `"+strings.ToUpper(lower)+"`")
		},
		"an abbreviated commit": func(m *movedItem, source, lower string) {
			m.progress("Base: `" + lowerBranch + "` at `" + lower[:12] + "`")
		},
		"a commit that is no ancestor of the branch": func(m *movedItem, source, _ string) {
			stray := m.run("git commit-tree -m stray 'HEAD^{tree}'")
			m.progress("Source: `main` at `"+source+"`", "Base: `"+lowerBranch+"` at `"+stray+"`")
		},
		"a remote branch that holds a commit this clone lacks": func(m *movedItem, _, _ string) {
			m.run("git push -q origin $(git commit-tree -p HEAD -m theirs 'HEAD^{tree}'):refs/heads/" + itemBranch)
		},
	} {
		t.Run(name, func(t *testing.T) {
			m, source, lower := setUp(t)
			spoil(m, source, lower)
			state := "git rev-parse " + itemBranch + "; git ls-remote origin refs/heads/" + itemBranch
			before := m.run(state)
			if out, err := m.move("main"); err == nil {
				t.Errorf("the move ran:\n%s", out)
			}
			if after := m.run(state); !slices.Equal(strings.Fields(before), strings.Fields(after)) {
				t.Errorf("the branch was rewritten: before\n%s\nafter\n%s", before, after)
			}
		})
	}
}
