package reviewgit

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func gitIn(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// newRemote is a bare repository whose main holds three commits, and those
// commits, oldest first.
func newRemote(t *testing.T) (string, []string) {
	t.Helper()
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	dir := t.TempDir()
	gitIn(t, dir, "init", "--quiet", "-b", "main")
	var commits []string
	for _, body := range []string{"one\n", "two\n", "three\n"} {
		commits = append(commits, commitFile(t, dir, body))
	}
	remote := filepath.Join(t.TempDir(), "remote.git")
	gitIn(t, dir, "clone", "--quiet", "--bare", dir, remote)
	return remote, commits
}

func cloneOf(t *testing.T, remote string, options ...string) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "clone")
	gitIn(t, "", append(append([]string{"clone", "--quiet"}, options...), "file://"+remote, dir)...)
	return dir
}

func TestRemoteHeadIsTheBranchOnTheRemote(t *testing.T) {
	remote, commits := newRemote(t)
	repo := Repo{Dir: cloneOf(t, remote)}
	gitIn(t, remote, "update-ref", "refs/heads/main", commits[1])
	if got, err := repo.RemoteHead("origin", "main"); err != nil || got != commits[1] {
		t.Errorf("RemoteHead = %q, %v; want %s", got, err, commits[1])
	}
	if got, err := repo.RemoteHead("origin", "gone"); err != nil || got != "" {
		t.Errorf("RemoteHead of a branch the remote lacks = %q, %v", got, err)
	}
	if got, err := repo.RemoteHead("nowhere", "main"); err == nil || got != "" {
		t.Errorf("RemoteHead of an unreachable remote = %q, %v", got, err)
	}
}

// Anyone who can push may create a branch whose name ends like another ref's.
func TestAHeadIsReadFromTheRefItselfAndNotFromOneThatEndsLikeIt(t *testing.T) {
	remote, commits := newRemote(t)
	repo := Repo{Dir: cloneOf(t, remote)}
	gitIn(t, remote, "update-ref", "refs/heads/a/refs/heads/main", commits[0])
	gitIn(t, remote, "update-ref", "refs/heads/HEAD", commits[0])
	if got, err := repo.RemoteHead("origin", "main"); err != nil || got != commits[2] {
		t.Errorf("RemoteHead = %q, %v; want %s", got, err, commits[2])
	}
	if got, err := repo.DefaultHead("origin"); err != nil || got != commits[2] {
		t.Errorf("DefaultHead = %q, %v; want %s", got, err, commits[2])
	}
	gitIn(t, remote, "symbolic-ref", "HEAD", "refs/heads/none")
	if got, err := repo.DefaultHead("origin"); err == nil {
		t.Errorf("DefaultHead of a remote with no default branch = %q", got)
	}
}

// A shallow clone gets the history it leaves out and no ref moves, though its
// remote's branch moved on.
func TestCompleteHistoryBringsWhatAShallowCloneLeavesOut(t *testing.T) {
	remote, commits := newRemote(t)
	repo := Repo{Dir: cloneOf(t, remote, "--depth", "1")}
	if repo.ResolveCommit(commits[0]) != "" {
		t.Fatal("the clone is not shallow")
	}
	gitIn(t, remote, "update-ref", "refs/heads/main", commits[1])
	refs := gitIn(t, repo.Dir, "for-each-ref")
	if err := repo.CompleteHistory("origin"); err != nil {
		t.Fatal(err)
	}
	if !repo.IsAncestor(commits[0], commits[2]) {
		t.Error("the history left out was not fetched")
	}
	if got := gitIn(t, repo.Dir, "for-each-ref"); got != refs {
		t.Errorf("the refs moved from\n%s\nto\n%s", refs, got)
	}
}

func TestCompleteHistoryFailsWhenTheHistoryCannotBeFetched(t *testing.T) {
	remote, _ := newRemote(t)
	repo := Repo{Dir: cloneOf(t, remote, "--depth", "1")}
	if err := repo.CompleteHistory("nowhere"); err == nil {
		t.Error("an unreachable remote completed the history")
	}
	if err := (Repo{Dir: t.TempDir()}).CompleteHistory("origin"); err == nil {
		t.Error("a directory that is no repository has a complete history")
	}
}

// A clone that holds its whole history asks no remote, so none need be there.
func TestCompleteHistoryAsksNothingOfTheRemoteOfACompleteClone(t *testing.T) {
	remote, _ := newRemote(t)
	if err := (Repo{Dir: cloneOf(t, remote)}).CompleteHistory("nowhere"); err != nil {
		t.Errorf("a complete clone asked its remote: %v", err)
	}
}

func TestFetchCommitBringsOnlyACommitTheRepositoryLacks(t *testing.T) {
	remote, commits := newRemote(t)
	repo := Repo{Dir: cloneOf(t, remote)}
	other := cloneOf(t, remote)
	pushed := commitFile(t, other, "four\n")
	gitIn(t, other, "push", "--quiet", "origin", "HEAD:main")
	if err := repo.FetchCommit("nowhere", commits[0]); err != nil {
		t.Errorf("a commit that is here was fetched: %v", err)
	}
	if err := repo.FetchCommit("nowhere", pushed); err == nil {
		t.Error("a commit nobody has was found")
	}
	refs := gitIn(t, repo.Dir, "for-each-ref")
	if err := repo.FetchCommit("origin", pushed); err != nil || !repo.IsAncestor(commits[2], pushed) {
		t.Errorf("the pushed commit was not fetched: %v", err)
	}
	if got := gitIn(t, repo.Dir, "for-each-ref"); got != refs {
		t.Errorf("the refs moved from\n%s\nto\n%s", refs, got)
	}
}

// A kept variable reaches only the git that talks to a remote, and only while
// the process's environment does not hold it.
func TestOnlyNetworkIsHandedAKeptVariable(t *testing.T) {
	const name, second, unset = "AGTK_TEST_KEPT", "AGTK_TEST_KEPT_TOO", "AGTK_TEST_NEVER_SET"
	t.Setenv(name, "kept")
	t.Setenv(second, "too")
	KeepForRemotes(name, second, unset)
	r := Repo{Dir: t.TempDir()}
	show := []string{"-c", "alias.show-kept=!echo \"${" + name + "-unset} ${" + second + "-unset} ${" + unset + "-unset}\"", "show-kept"}
	want := func(what, want string, run func(...string) (string, error)) {
		t.Helper()
		if got, err := run(show...); err != nil || got != want {
			t.Errorf("%s: git saw %q, %v, want %q", what, got, err, want)
		}
	}

	if err := errors.Join(os.Unsetenv(name), os.Unsetenv(second)); err != nil {
		t.Fatal(err)
	}
	want("Network with the variable gone", "kept too unset", r.Network)
	want("Git with the variable gone", "unset unset unset", r.Git)
	if _, set := os.LookupEnv(name); set {
		t.Errorf("%s is back in the process's environment", name)
	}

	t.Setenv(name, "current")
	want("Network with the variable set", "current too unset", r.Network)
}
