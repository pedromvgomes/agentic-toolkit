package tests

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/pedromvgomes/agentic-toolkit/internal/gitfixture"
)

func gitOut(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return strings.TrimSpace(string(out))
}

func TestCommitDatesAreControlledAndIndependent(t *testing.T) {
	r := gitfixture.New(t)
	author := time.Date(2024, 1, 2, 3, 4, 5, 0, time.UTC)
	committer := time.Date(2025, 6, 7, 8, 9, 10, 0, time.UTC)
	sha := r.CommitSplit(author, committer, "c", map[string]string{"a.txt": "a"})

	got := gitOut(t, r.Path(), "log", "-1", "--format=%at %ct", sha)
	want := "1704164645 1749283750"
	if got != want {
		t.Errorf("dates = %q, want %q", got, want)
	}
}

func TestBranchesAndTagsAreVisibleOnTheRemote(t *testing.T) {
	r := gitfixture.New(t)
	d := time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)
	first := r.Commit(d, "one", map[string]string{"a": "1"})
	second := r.Commit(d.Add(time.Hour), "two", map[string]string{"a": "2"})
	r.Branch("release", first)
	r.Tag("v1", first)
	tagObj := r.AnnotatedTag("v2", second, d.Add(48*time.Hour))

	refs := gitOut(t, r.Path(), "for-each-ref", "--format=%(refname) %(objectname)")
	for _, want := range []string{
		"refs/heads/main " + second,
		"refs/heads/release " + first,
		"refs/tags/v1 " + first,
		"refs/tags/v2 " + tagObj,
	} {
		if !strings.Contains(refs, want) {
			t.Errorf("remote refs missing %q in:\n%s", want, refs)
		}
	}
	if tagObj == second {
		t.Error("annotated tag SHA equals its commit; expected a tag object")
	}
	if got := gitOut(t, r.Path(), "rev-parse", "v2^{}"); got != second {
		t.Errorf("v2 peels to %s, want %s", got, second)
	}
}

func TestAnnotatedTagCarriesItsOwnDate(t *testing.T) {
	r := gitfixture.New(t)
	commitDate := time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)
	tagDate := time.Date(2024, 3, 1, 0, 0, 0, 0, time.UTC)
	sha := r.Commit(commitDate, "c", map[string]string{"a": "1"})
	r.AnnotatedTag("v1", sha, tagDate)

	got := gitOut(t, r.Path(), "for-each-ref", "--format=%(taggerdate:unix)", "refs/tags/v1")
	if want := "1709251200"; got != want {
		t.Errorf("tagger date = %s, want %s", got, want)
	}
}

func TestCheckoutLetsACommitLandOnAnotherBranch(t *testing.T) {
	r := gitfixture.New(t)
	d := time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)
	base := r.Commit(d, "base", map[string]string{"a": "1"})
	r.Checkout("side", base)
	side := r.Commit(d.Add(time.Hour), "side", map[string]string{"b": "2"})

	if got := gitOut(t, r.Path(), "rev-parse", "refs/heads/side"); got != side {
		t.Errorf("side = %s, want %s", got, side)
	}
	if got := gitOut(t, r.Path(), "rev-parse", "refs/heads/main"); got != base {
		t.Errorf("main = %s, want %s", got, base)
	}
}

// A hook exports GIT_DIR, which outranks the directory git runs in: the
// fixture's commands must not reach the repository it names.
func TestNewKeepsTheRepositoryAHookNamesOutOfReach(t *testing.T) {
	victim := t.TempDir()
	config := filepath.Join(victim, "config")
	gitOut(t, "", "init", "--quiet", "--bare", "-b", "main", victim)
	before, err := os.ReadFile(config)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("GIT_DIR", victim)

	t.Run("fixture", func(t *testing.T) {
		r := gitfixture.New(t)
		r.Commit(time.Unix(1700000000, 0).UTC(), "c", map[string]string{"a": "1"})
		if v, ok := os.LookupEnv("GIT_DIR"); ok {
			t.Errorf("GIT_DIR = %q, want unset", v)
		}
	})

	if got := os.Getenv("GIT_DIR"); got != victim {
		t.Errorf("GIT_DIR = %q after the test, want it restored", got)
	}
	if after, err := os.ReadFile(config); err != nil || string(after) != string(before) {
		t.Errorf("config = %s, %v; want it unchanged", after, err)
	}
	if refs := gitOut(t, victim, "--git-dir="+victim, "for-each-ref"); refs != "" {
		t.Errorf("refs = %s, want none", refs)
	}
}
