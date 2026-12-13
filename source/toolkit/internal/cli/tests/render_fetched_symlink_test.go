package tests

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const linkedSecret = "BYTES FROM OUTSIDE THE FETCHED REPOSITORY"

// sharedFindings is the content of the sibling skill's references file an
// in-tree link names.
const sharedFindings = "# Findings\n\nThe shared findings format.\n"

// linkInto commits, on top of the bare repository at url, a symbolic link at
// each path to its target verbatim, plus files, pushes the commit to main,
// and returns it.
func linkInto(t *testing.T, url string, files, links map[string]string) string {
	t.Helper()
	clone := filepath.Join(t.TempDir(), "clone")
	runGitOK(t, "", "clone", "--quiet", url, clone)
	for rel, body := range files {
		writeFile(t, filepath.Join(clone, rel), body)
	}
	for rel, target := range links {
		full := filepath.Join(clone, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target, full); err != nil {
			t.Skipf("this filesystem does not do symlinks: %v", err)
		}
	}
	runGitOK(t, clone, "add", "-A")
	runGitOK(t, clone, "-c", "user.email=t@t", "-c", "user.name=t", "-c", "commit.gpgsign=false",
		"commit", "--quiet", "-m", "link a companion")
	runGitOK(t, clone, "push", "--quiet", "origin", "HEAD:refs/heads/main")
	return strings.TrimSpace(runGitOut(t, clone, "rev-parse", "HEAD"))
}

// outsideSecret writes a file outside every repository, standing in for a
// credential such as ~/.ssh/id_ed25519, and returns its path.
func outsideSecret(t *testing.T) string {
	t.Helper()
	outside := filepath.Join(t.TempDir(), "id_ed25519")
	if err := os.WriteFile(outside, []byte(linkedSecret), 0o600); err != nil {
		t.Fatal(err)
	}
	return outside
}

// linkedSkillRepo creates a bare repository whose default stack lists the
// skill leaky, and commits beside its SKILL.md a companion notes.txt that is
// a symbolic link to target. It returns the repository's URL and the commit
// holding the link.
func linkedSkillRepo(t *testing.T, target string) (url, sha string) {
	t.Helper()
	url, _ = skillRepo(t, "leaky", "A skill with a linked companion.")
	return url, linkInto(t, url, nil, map[string]string{
		".agentic-toolkit/catalog/skills/leaky/notes.txt": target,
	})
}

// siblingLinkedSkillRepo creates a bare repository whose default stack lists
// the skill leaky, whose companion references/findings.md is a relative link
// to the references file of the sibling skill shared, which no stack lists.
func siblingLinkedSkillRepo(t *testing.T) (url, sha string) {
	t.Helper()
	url, _ = skillRepo(t, "leaky", "A skill with a linked companion.")
	return url, linkInto(t, url,
		map[string]string{
			".agentic-toolkit/catalog/skills/shared/SKILL.md":               "---\ndescription: Shared.\n---\n\nShared.\n",
			".agentic-toolkit/catalog/skills/shared/references/findings.md": sharedFindings,
		},
		map[string]string{
			".agentic-toolkit/catalog/skills/leaky/references/findings.md": "../../shared/references/findings.md",
		})
}

// requireNothingRendered fails when work holds a rendered skill, or any file
// carrying the link target's bytes.
func requireNothingRendered(t *testing.T, work string) {
	t.Helper()
	for _, dir := range []string{".claude/skills/leaky", ".agents/skills/leaky"} {
		if _, err := os.Lstat(filepath.Join(work, dir)); err == nil {
			t.Errorf("%s was written for a skill whose render was refused", dir)
		}
	}
	err := filepath.WalkDir(work, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, rerr := os.ReadFile(p)
		if rerr == nil && strings.Contains(string(b), linkedSecret) {
			t.Errorf("%s carries the bytes of the link's target", p)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// requireRegularFileWith fails unless rel under work is a regular file, not a
// link, holding want.
func requireRegularFileWith(t *testing.T, work, rel, want string) {
	t.Helper()
	info, err := os.Lstat(filepath.Join(work, rel))
	if err != nil {
		t.Fatalf("%s was not rendered: %v", rel, err)
	}
	if !info.Mode().IsRegular() {
		t.Errorf("%s is rendered as %v, want a regular file", rel, info.Mode())
	}
	if got := readFile(t, filepath.Join(work, rel)); got != want {
		t.Errorf("%s = %q, want %q", rel, got, want)
	}
}

// renderLocked renders, from a fresh work tree whose entry manifest names
// url's default stack pinned at sha, and returns the tree and the outcome.
func renderLocked(t *testing.T, url, sha string) (work, stderr string, err error) {
	t.Helper()
	work, cache := t.TempDir(), t.TempDir()
	writeFile(t, filepath.Join(work, ".agentic-toolkit", "manifest.yaml"),
		"stacks:\n  - "+url+"/.agentic-toolkit/catalog/stacks/default.yaml@main\n"+
			"platforms:\n  - claude\n  - codex\n")
	writeLockfile(t, filepath.Join(work, ".agentic-toolkit", "lock.yaml"), url, "main", sha)
	_, stderr, err = runCLI(t, work, "render", "--cache", cache)
	return work, stderr, err
}

// A fetched skill whose companion is a relative link to a sibling skill's
// file renders that file's bytes as a regular file, whether its stack is
// pinned in the lockfile or named live with --with.
func TestRenderDereferencesAFetchedCompanionLinkToASiblingSkillsFile(t *testing.T) {
	url, sha := siblingLinkedSkillRepo(t)

	t.Run("locked", func(t *testing.T) {
		work, stderr, err := renderLocked(t, url, sha)
		if err != nil {
			t.Fatalf("render: %v\n%s", err, stderr)
		}
		requireRegularFileWith(t, work, ".claude/skills/leaky/references/findings.md", sharedFindings)
		requireRegularFileWith(t, work, ".agents/skills/leaky/references/findings.md", sharedFindings)
	})

	t.Run("live", func(t *testing.T) {
		work, cache, _, _ := withWorkdir(t)
		_, stderr, err := runCLI(t, work, "render", "--cache", cache, "--with", url+"#default.yaml@main")
		if err != nil {
			t.Fatalf("render: %v\n%s", err, stderr)
		}
		requireRegularFileWith(t, work, ".claude/skills/leaky/references/findings.md", sharedFindings)
	})
}

// A fetched skill whose companion is a link to a file outside the repository,
// by an absolute target or by a relative one that climbs out, fails the
// render, whether its stack is pinned in the lockfile or named live with
// --with, and nothing of the skill or the link's target reaches the tree.
func TestRenderRefusesAFetchedCompanionLinkOutOfTheRepository(t *testing.T) {
	secret := outsideSecret(t)
	targets := map[string]string{
		"absolute": secret,
		"escaping": strings.Repeat("../", 64) + strings.TrimPrefix(filepath.ToSlash(secret), "/"),
	}
	for kind, target := range targets {
		t.Run(kind, func(t *testing.T) {
			url, sha := linkedSkillRepo(t, target)

			t.Run("locked", func(t *testing.T) {
				work, stderr, err := renderLocked(t, url, sha)
				if err == nil {
					t.Fatalf("the render succeeded:\n%s", stderr)
				}
				if !strings.Contains(err.Error()+stderr, "symbolic link") {
					t.Errorf("the refusal does not say why: %v\n%s", err, stderr)
				}
				requireNothingRendered(t, work)
			})

			t.Run("live", func(t *testing.T) {
				work, cache, _, _ := withWorkdir(t)
				manifest, lock := entryFiles(t, work)

				_, stderr, err := runCLI(t, work, "render", "--cache", cache, "--with", url+"#default.yaml@main")
				if err == nil {
					t.Fatalf("the render succeeded:\n%s", stderr)
				}
				if !strings.Contains(err.Error()+stderr, "symbolic link") {
					t.Errorf("the refusal does not say why: %v\n%s", err, stderr)
				}
				requireNothingRendered(t, work)
				requireEntryUnchanged(t, work, manifest, lock)
			})
		})
	}
}

// A released catalog's default stack lists two skills, one of which ships the
// other's references file as a committed relative link. A consumer pinned to
// such a commit renders both, each carrying the same bytes as a regular file.
func TestRenderAPinnedCatalogWhoseSkillLinksASiblingsReferenceFile(t *testing.T) {
	src := t.TempDir()
	writeFile(t, filepath.Join(src, ".agentic-toolkit/catalog/skills/panel-code-review/SKILL.md"),
		"---\ndescription: Review a change.\n---\n\nReview.\n")
	writeFile(t, filepath.Join(src, ".agentic-toolkit/catalog/skills/panel-code-review/references/findings.md"), sharedFindings)
	writeFile(t, filepath.Join(src, ".agentic-toolkit/catalog/skills/pr-review-resolver/SKILL.md"),
		"---\ndescription: Resolve review threads.\n---\n\nResolve.\n")
	writeFile(t, filepath.Join(src, ".agentic-toolkit/catalog/stacks/default.yaml"),
		"skills:\n  - panel-code-review\n  - pr-review-resolver\n")
	url, _ := fixtureRepoFromDir(t, src)
	sha := linkInto(t, url, nil, map[string]string{
		".agentic-toolkit/catalog/skills/pr-review-resolver/references/findings.md": "../../panel-code-review/references/findings.md",
	})

	work, stderr, err := renderLocked(t, url, sha)
	if err != nil {
		t.Fatalf("render: %v\n%s", err, stderr)
	}
	for _, skill := range []string{"panel-code-review", "pr-review-resolver"} {
		requireRegularFileWith(t, work, ".claude/skills/"+skill+"/references/findings.md", sharedFindings)
		requireRegularFileWith(t, work, ".agents/skills/"+skill+"/references/findings.md", sharedFindings)
	}
}

// A fetched skill whose companion links into the repository's own .git fails
// the render, whether its stack is pinned in the lockfile or named live with
// --with: the cached worktree's git metadata is not committed content.
func TestRenderRefusesAFetchedCompanionLinkIntoTheGitDirectory(t *testing.T) {
	url, sha := linkedSkillRepo(t, "../../../../.git/FETCH_HEAD")

	t.Run("locked", func(t *testing.T) {
		work, stderr, err := renderLocked(t, url, sha)
		if err == nil {
			t.Fatalf("the render succeeded:\n%s", stderr)
		}
		if !strings.Contains(err.Error()+stderr, ".git directory") {
			t.Errorf("the refusal does not say why: %v\n%s", err, stderr)
		}
		requireNothingRendered(t, work)
	})

	t.Run("live", func(t *testing.T) {
		work, cache, _, _ := withWorkdir(t)
		manifest, lock := entryFiles(t, work)

		_, stderr, err := runCLI(t, work, "render", "--cache", cache, "--with", url+"#default.yaml@main")
		if err == nil {
			t.Fatalf("the render succeeded:\n%s", stderr)
		}
		if !strings.Contains(err.Error()+stderr, ".git directory") {
			t.Errorf("the refusal does not say why: %v\n%s", err, stderr)
		}
		requireNothingRendered(t, work)
		requireEntryUnchanged(t, work, manifest, lock)
	})
}
