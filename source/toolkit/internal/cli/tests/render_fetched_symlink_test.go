package tests

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const linkedSecret = "BYTES FROM OUTSIDE THE FETCHED REPOSITORY"

// linkedSkillRepo creates a bare repository whose default stack lists the
// skill leaky, and commits beside its SKILL.md a companion notes.txt that is
// a symbolic link to a file outside the repository. It returns the
// repository's URL and the commit holding the link.
func linkedSkillRepo(t *testing.T) (url, sha string) {
	t.Helper()
	outside := filepath.Join(t.TempDir(), "id_ed25519")
	if err := os.WriteFile(outside, []byte(linkedSecret), 0o600); err != nil {
		t.Fatal(err)
	}
	url, _ = skillRepo(t, "leaky", "A skill with a linked companion.")
	clone := filepath.Join(t.TempDir(), "clone")
	runGitOK(t, "", "clone", "--quiet", url, clone)
	if err := os.Symlink(outside, filepath.Join(clone, ".agentic-toolkit/catalog/skills/leaky/notes.txt")); err != nil {
		t.Skipf("this filesystem does not do symlinks: %v", err)
	}
	runGitOK(t, clone, "add", "-A")
	runGitOK(t, clone, "-c", "user.email=t@t", "-c", "user.name=t", "-c", "commit.gpgsign=false",
		"commit", "--quiet", "-m", "link a companion")
	runGitOK(t, clone, "push", "--quiet", "origin", "HEAD:refs/heads/main")
	return url, strings.TrimSpace(runGitOut(t, clone, "rev-parse", "HEAD"))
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

// A fetched skill whose companion is committed as a symbolic link fails the
// render, whether its stack is pinned in the lockfile or named live with
// --with, and nothing of the skill or the link's target reaches the tree.
func TestRenderRefusesAFetchedSkillWithASymlinkedCompanion(t *testing.T) {
	url, sha := linkedSkillRepo(t)

	t.Run("locked", func(t *testing.T) {
		work, cache := t.TempDir(), t.TempDir()
		writeFile(t, filepath.Join(work, ".agentic-toolkit", "manifest.yaml"),
			"stacks:\n  - "+url+"/.agentic-toolkit/catalog/stacks/default.yaml@main\n"+
				"platforms:\n  - claude\n  - codex\n")
		writeLockfile(t, filepath.Join(work, ".agentic-toolkit", "lock.yaml"), url, "main", sha)

		_, stderr, err := runCLI(t, work, "render", "--cache", cache)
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
}
