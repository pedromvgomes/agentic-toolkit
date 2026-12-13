package tests

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/pedromvgomes/agentic-toolkit/internal/bump"
	"github.com/pedromvgomes/agentic-toolkit/internal/gitfixture"
	"github.com/pedromvgomes/agentic-toolkit/internal/lockfile"
	"github.com/pedromvgomes/agentic-toolkit/internal/sourcestore"
)

// side is one tagged commit of a linkedPinned remote: files to write and
// symbolic links to create, each a path to its content or target text.
type side struct {
	files map[string]string
	links map[string]string
}

// linkedPinned is newPinned for content that holds symbolic links, which
// gitfixture cannot commit: it commits base, tags it v1.0.0, then commits
// change on top and tags that v1.1.0.
func linkedPinned(t *testing.T, base, change side) pinned {
	t.Helper()
	r := gitfixture.New(t)
	work := t.TempDir()
	git := func(env []string, args ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-c", "user.email=t@t", "-c", "user.name=t", "-c", "commit.gpgsign=false"}, args...)...)
		cmd.Dir = work
		cmd.Env = append(os.Environ(), env...)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	git(nil, "clone", "--quiet", r.Path(), ".")
	git(nil, "checkout", "--quiet", "-B", "main")
	commit := func(s side, tag string, when time.Time) string {
		t.Helper()
		for rel, content := range s.files {
			full := filepath.Join(work, rel)
			if err := os.MkdirAll(filepath.Dir(full), 0o750); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(full, []byte(content), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		for rel, target := range s.links {
			full := filepath.Join(work, rel)
			if err := os.MkdirAll(filepath.Dir(full), 0o750); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(target, full); err != nil {
				t.Fatalf("create a symlink: %v", err)
			}
		}
		stamp := when.Format(time.RFC3339)
		git(nil, "add", "-A")
		git([]string{"GIT_AUTHOR_DATE=" + stamp, "GIT_COMMITTER_DATE=" + stamp}, "commit", "--quiet", "--allow-empty", "-m", tag)
		sha := git(nil, "rev-parse", "HEAD")
		git(nil, "tag", tag)
		git(nil, "push", "--quiet", "origin", "HEAD:refs/heads/main", "refs/tags/"+tag)
		return sha
	}
	locked := commit(base, "v1.0.0", ago(60))
	candidate := commit(change, "v1.1.0", ago(30))
	return pinned{repo: r, locked: locked, candidate: candidate}
}

func compareErr(t *testing.T, root bump.Root, move bump.Move, rows ...lockfile.ResolvedSource) error {
	t.Helper()
	cache := sourcestore.NewCache(t.TempDir())
	lock := &lockfile.Lockfile{Version: lockfile.Version, Sources: rows}
	_, err := bump.Compare(bump.Request{
		Root:   root,
		Lock:   lock,
		Frozen: sourcestore.NewFrozenProvider(cache, lock),
		Live:   bump.NewLive(sourcestore.NewProber(cache), compareNow, 7*24*time.Hour),
		Move:   move,
	})
	return err
}

const (
	fooDir = ".agentic-toolkit/catalog/skills/foo/"
	barDir = ".agentic-toolkit/catalog/skills/bar/"
)

// siblingLinked is a remote whose skill foo carries a companion link at link
// to a file of the sibling skill bar at target, and whose candidate changes
// only that file.
func siblingLinked(t *testing.T, link, target string) pinned {
	t.Helper()
	return linkedPinned(t,
		side{
			files: map[string]string{
				".agentic-toolkit/catalog/stacks/s.yaml": fooStack,
				fooDir + "SKILL.md":                      skillBody("foo", "one"),
				barDir + target:                          "one",
			},
			links: map[string]string{fooDir + link: "../bar/" + target},
		},
		side{files: map[string]string{barDir + target: "two"}})
}

func TestAChangeToAFileACompanionLinkNamesIsAChangeOfTheBundle(t *testing.T) {
	p := siblingLinked(t, "findings.md", "references/findings.md")

	c := compare(t, entryRoot(t, []string{p.stackURL() + "@v1.0.0"}, nil), p.move(), p.row())
	if !c.Changed || !hasChange(c.Changes, bump.ChangeDefinition, bump.ChangeModified, "foo") {
		t.Errorf("a change to the file foo's companion link resolves to is not a change of foo: %+v", c.Changes)
	}
}

func TestALinkedMarkdownFileWithNoExecutableBitIsNotAScript(t *testing.T) {
	p := siblingLinked(t, "findings.md", "references/findings.md")

	c := compare(t, entryRoot(t, []string{p.stackURL() + "@v1.0.0"}, nil), p.move(), p.row())
	for _, ch := range c.Changes {
		if ch.Script {
			t.Errorf("a linked markdown file counts as a script: %+v", ch)
		}
	}
	if len(c.Executable) != 0 {
		t.Errorf("Executable = %+v, want none for a linked markdown file", c.Executable)
	}
}

func TestAChangedNonMarkdownFileBehindACompanionLinkIsAScript(t *testing.T) {
	p := siblingLinked(t, "notes.md", "run.sh")

	c := compare(t, entryRoot(t, []string{p.stackURL() + "@v1.0.0"}, nil), p.move(), p.row())
	var script bool
	for _, ch := range c.Changes {
		if ch.Kind == bump.ChangeDefinition && ch.Name == "foo" {
			script = ch.Script
		}
	}
	if !script {
		t.Errorf("a changed script reached through a link named like markdown is not a script change: %+v", c.Changes)
	}
	if len(c.Executable) != 1 || c.Executable[0].Name != "foo" || c.Executable[0].Reason != bump.ReasonScriptContent {
		t.Errorf("Executable = %+v, want foo for its script content", c.Executable)
	}
}

func TestACandidateCompanionLinkRenderWouldRefuseFailsTheComparison(t *testing.T) {
	for name, target := range map[string]string{
		"leaves the tree":      "../../../../../outside.md",
		"absolute":             "/etc/hosts",
		"names a directory":    "../bar",
		"names git metadata":   "../../../../.git/HEAD",
		"names a missing file": "../bar/gone.md",
	} {
		t.Run(name, func(t *testing.T) {
			p := linkedPinned(t,
				side{files: map[string]string{
					".agentic-toolkit/catalog/stacks/s.yaml": fooStack,
					fooDir + "SKILL.md":                      skillBody("foo", "one"),
					barDir + "SKILL.md":                      skillBody("bar", "one"),
				}},
				side{links: map[string]string{fooDir + "link.md": target}})

			err := compareErr(t, entryRoot(t, []string{p.stackURL() + "@v1.0.0"}, nil), p.move(), p.row())
			if err == nil || !strings.Contains(err.Error(), "hash the candidate") {
				t.Errorf("a candidate link that %s compared: error = %v, want the candidate's hash to fail", name, err)
			}
		})
	}
}
