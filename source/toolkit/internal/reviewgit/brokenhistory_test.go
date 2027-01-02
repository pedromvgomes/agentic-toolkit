package reviewgit

import (
	"os"
	"path/filepath"
	"testing"
)

// A history git cannot walk answers nothing about two commits it still holds: taken for
// "not in the history", it would have a phase lost or a step rejected.
func TestAHistoryDamagedBetweenTwoHeldCommitsIsAFailedRead(t *testing.T) {
	r := Repo{Dir: t.TempDir()}
	gitIn(t, r.Dir, "init", "--quiet")
	tree := gitIn(t, r.Dir, "write-tree")
	one := gitIn(t, r.Dir, "-c", "user.name=t", "-c", "user.email=t@example.com", "commit-tree", tree, "-m", "one")
	two := gitIn(t, r.Dir, "-c", "user.name=t", "-c", "user.email=t@example.com", "commit-tree", tree, "-m", "two", "-p", one)
	three := gitIn(t, r.Dir, "-c", "user.name=t", "-c", "user.email=t@example.com", "commit-tree", tree, "-m", "three", "-p", two)
	if held, err := r.InHistory(one, three); !held || err != nil {
		t.Fatalf("with every commit held, InHistory = %v, %v", held, err)
	}
	object := filepath.Join(r.Dir, ".git", "objects", two[:2], two[2:])
	// git keeps its objects read-only.
	if err := os.Remove(object); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(object, []byte("damaged"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, commit := range []string{one, three} {
		if sha, err := r.CommitOf(commit); sha != commit || err != nil {
			t.Fatalf("CommitOf(%s) = %q, %v; want it held", commit, sha, err)
		}
	}
	if held, err := r.InHistory(one, three); held || err == nil {
		t.Errorf("with its middle commit damaged, InHistory = %v, %v; want an error", held, err)
	}
	if r.IsAncestor(one, three) {
		t.Error("IsAncestor takes a question git could not answer for yes")
	}
}

// Outside a repository no read has an answer, and an empty one would say that the
// worktree is clean and that a commit changed nothing.
func TestAReadOutsideARepositoryIsAnError(t *testing.T) {
	nowhere := Repo{Dir: t.TempDir()}
	if changed, untracked, err := nowhere.Worktree(); err == nil {
		t.Errorf("the worktree read as %v and %v", changed, untracked)
	}
	if files, err := nowhere.Touched("HEAD"); err == nil {
		t.Errorf("the files touched read as %v", files)
	}
	if err := nowhere.CompleteHistory("origin"); err == nil {
		t.Error("the history was completed")
	}
}
