package reviewgit

import (
	"strings"
	"testing"
)

// A commit the repository does not hold is in no history and no error, while a
// repository git cannot read answers nothing.
func TestACommitNobodyHoldsIsToldFromAFailedRead(t *testing.T) {
	for _, name := range []string{"AUTHOR", "COMMITTER"} {
		t.Setenv("GIT_"+name+"_NAME", "t")
		t.Setenv("GIT_"+name+"_EMAIL", "t@t")
	}
	r := Repo{Dir: t.TempDir()}
	git := func(args ...string) string {
		t.Helper()
		out, err := r.Git(args...)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	git("init", "--quiet")
	tree := git("write-tree")
	one := git("commit-tree", tree, "-m", "one")
	two := git("commit-tree", tree, "-m", "two", "-p", one)
	nobodys := strings.Repeat("1", 40)

	for _, c := range []struct {
		a, b string
		want bool
	}{{one, two, true}, {one, one, true}, {two, one, false}, {nobodys, two, false}, {one, nobodys, false}, {"--all", two, false}} {
		if got, err := r.InHistory(c.a, c.b); got != c.want || err != nil {
			t.Errorf("InHistory(%q, %q) = %v, %v; want %v", c.a, c.b, got, err, c.want)
		}
	}
	for ref, want := range map[string]string{one[:12]: one, nobodys: "", "none": "", tree: "", "--all": ""} {
		if got, err := r.CommitOf(ref); got != want || err != nil {
			t.Errorf("CommitOf(%q) = %q, %v; want %q", ref, got, err, want)
		}
	}

	nowhere := Repo{Dir: t.TempDir()}
	if got, err := nowhere.InHistory(one, two); got || err == nil || nowhere.IsAncestor(one, two) {
		t.Errorf("InHistory outside a repository = %v, %v; want an error", got, err)
	}
	if got, err := nowhere.CommitOf(one); got != "" || err == nil || nowhere.ResolveCommit(one) != "" {
		t.Errorf("CommitOf outside a repository = %q, %v; want an error", got, err)
	}
}

// A path the commit's tree does not hold is not found, and a tree that cannot be
// read finds nothing either, with an error.
func TestABlobThatIsNotThereIsNotFound(t *testing.T) {
	dir := t.TempDir()
	gitIn(t, dir, "init", "--quiet")
	gitIn(t, dir, "config", "user.email", "t@example.com")
	gitIn(t, dir, "config", "user.name", "t")
	gitIn(t, dir, "commit", "--quiet", "--allow-empty", "-m", "c")
	r := Repo{Dir: dir}

	if content, found, err := r.Blob("HEAD", "absent"); found || content != nil || err != nil {
		t.Errorf("Blob of an absent path = %q, %v, %v; want not found", content, found, err)
	}
	if content, found, err := r.Blob(strings.Repeat("1", 40), "absent"); found || content != nil || err == nil {
		t.Errorf("Blob at a commit nobody holds = %q, %v, %v; want an error", content, found, err)
	}
}
