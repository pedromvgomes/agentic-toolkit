package tests

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/pedromvgomes/agentic-toolkit/internal/gitfixture"
	"github.com/pedromvgomes/agentic-toolkit/internal/sourcestore"
)

var probeEpoch = time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)

func day(n int) time.Time { return probeEpoch.AddDate(0, 0, n) }

// filteringRepo is a fixture remote that honours the blob filter, so a probe
// against it takes the blobless path rather than the server ignoring it.
func filteringRepo(t *testing.T) *gitfixture.Repo {
	t.Helper()
	r := gitfixture.New(t)
	runGitOK(t, r.Path(), "config", "uploadpack.allowFilter", "true")
	return r
}

// assertNoScratchLeft fails when a probe left a scratch repository behind.
func assertNoScratchLeft(t *testing.T, cacheRoot string) {
	t.Helper()
	entries, err := os.ReadDir(filepath.Join(cacheRoot, "scratch"))
	if err != nil && !os.IsNotExist(err) {
		t.Fatalf("read scratch: %v", err)
	}
	if len(entries) != 0 {
		t.Errorf("scratch repositories left behind: %v", entries)
	}
}

func TestListRefsPeelsAnnotatedTagsAndListsHeads(t *testing.T) {
	r := filteringRepo(t)
	first := r.Commit(day(0), "one", map[string]string{"a": "1"})
	second := r.Commit(day(1), "two", map[string]string{"a": "2"})
	r.Tag("v1.0.0", first)
	tagObj := r.AnnotatedTag("v1.1.0", second, day(2))
	r.Branch("release", first)

	refs, err := sourcestore.NewProber(sourcestore.NewCache(t.TempDir())).ListRefs(r.URL())
	if err != nil {
		t.Fatalf("ListRefs: %v", err)
	}
	wantTags := []sourcestore.RemoteRef{{Name: "v1.0.0", SHA: first}, {Name: "v1.1.0", SHA: second}}
	wantHeads := []sourcestore.RemoteRef{{Name: "main", SHA: second}, {Name: "release", SHA: first}}
	if !equalRefs(refs.Tags, wantTags) {
		t.Errorf("Tags = %v, want %v (annotated tag object %s must be peeled)", refs.Tags, wantTags, tagObj)
	}
	if !equalRefs(refs.Heads, wantHeads) {
		t.Errorf("Heads = %v, want %v", refs.Heads, wantHeads)
	}
}

func equalRefs(a, b []sourcestore.RemoteRef) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestAnAnnotatedTagIsAsYoungAsTheTagWhenItIsLaterThanItsCommit(t *testing.T) {
	r := filteringRepo(t)
	sha := r.Commit(day(0), "c", map[string]string{"a": "1"})
	r.AnnotatedTag("v1.0.0", sha, day(30))
	root := t.TempDir()

	d, err := sourcestore.NewProber(sourcestore.NewCache(root)).DateTag(r.URL(), "v1.0.0")
	if err != nil {
		t.Fatalf("DateTag: %v", err)
	}
	if d.SHA != sha {
		t.Errorf("SHA = %s, want the commit %s", d.SHA, sha)
	}
	if !d.Committed.Equal(day(0)) || !d.Tagged.Equal(day(30)) {
		t.Errorf("Committed, Tagged = %v, %v, want %v, %v", d.Committed, d.Tagged, day(0), day(30))
	}
	if !d.Date().Equal(day(30)) {
		t.Errorf("Date = %v, want the tag date %v", d.Date(), day(30))
	}
	assertNoScratchLeft(t, root)
}

func TestAnAnnotatedTagIsAsYoungAsItsCommitWhenTheCommitIsLater(t *testing.T) {
	r := filteringRepo(t)
	sha := r.Commit(day(30), "c", map[string]string{"a": "1"})
	r.AnnotatedTag("v1.0.0", sha, day(0))

	d, err := sourcestore.NewProber(sourcestore.NewCache(t.TempDir())).DateTag(r.URL(), "v1.0.0")
	if err != nil {
		t.Fatalf("DateTag: %v", err)
	}
	if !d.Date().Equal(day(30)) {
		t.Errorf("Date = %v, want the commit date %v", d.Date(), day(30))
	}
}

func TestALightweightTagIsDatedByItsCommit(t *testing.T) {
	r := filteringRepo(t)
	sha := r.CommitSplit(day(0), day(5), "c", map[string]string{"a": "1"})
	r.Tag("v1.0.0", sha)

	d, err := sourcestore.NewProber(sourcestore.NewCache(t.TempDir())).DateTag(r.URL(), "v1.0.0")
	if err != nil {
		t.Fatalf("DateTag: %v", err)
	}
	if d.SHA != sha {
		t.Errorf("SHA = %s, want %s", d.SHA, sha)
	}
	if !d.Tagged.IsZero() {
		t.Errorf("Tagged = %v, want zero for a lightweight tag", d.Tagged)
	}
	if !d.Date().Equal(day(5)) {
		t.Errorf("Date = %v, want the committer date %v", d.Date(), day(5))
	}
}

func TestABranchWhoseHeadIsInsideTheWindowOffersTheNewestOlderCommit(t *testing.T) {
	r := filteringRepo(t)
	r.Commit(day(0), "one", map[string]string{"a": "1"})
	eligible := r.Commit(day(3), "two", map[string]string{"a": "2"})
	head := r.Commit(day(9), "three", map[string]string{"a": "3"})
	root := t.TempDir()

	c, err := sourcestore.NewProber(sourcestore.NewCache(root)).FindBranchCandidate(r.URL(), "main", "", day(7))
	if err != nil {
		t.Fatalf("FindBranchCandidate: %v", err)
	}
	if c.Head != head || !c.HeadCommitted.Equal(day(9)) {
		t.Errorf("Head = %s at %v, want %s at %v", c.Head, c.HeadCommitted, head, day(9))
	}
	if c.SHA != eligible || !c.Committed.Equal(day(3)) {
		t.Errorf("candidate = %s at %v, want %s at %v", c.SHA, c.Committed, eligible, day(3))
	}
	assertNoScratchLeft(t, root)
}

func TestACommitAtTheCutoffIsEligible(t *testing.T) {
	r := filteringRepo(t)
	head := r.Commit(day(7), "one", map[string]string{"a": "1"})

	c, err := sourcestore.NewProber(sourcestore.NewCache(t.TempDir())).FindBranchCandidate(r.URL(), "main", "", day(7))
	if err != nil {
		t.Fatalf("FindBranchCandidate: %v", err)
	}
	if c.SHA != head {
		t.Errorf("candidate = %q, want the head %s committed exactly at the cutoff", c.SHA, head)
	}
}

func TestABranchWithNoCommitOldEnoughOffersNothing(t *testing.T) {
	r := filteringRepo(t)
	head := r.Commit(day(9), "one", map[string]string{"a": "1"})

	c, err := sourcestore.NewProber(sourcestore.NewCache(t.TempDir())).FindBranchCandidate(r.URL(), "main", "", day(7))
	if err != nil {
		t.Fatalf("FindBranchCandidate: %v", err)
	}
	if c.Head != head {
		t.Errorf("Head = %s, want %s", c.Head, head)
	}
	if c.SHA != "" || !c.Committed.IsZero() {
		t.Errorf("candidate = %q at %v, want none", c.SHA, c.Committed)
	}
}

// A side-branch commit dated before the cutoff but merged after it was never
// what the branch pointed at before the cutoff, so it is not a candidate.
func TestAMergedSideBranchCommitIsNeverTheCandidate(t *testing.T) {
	r := filteringRepo(t)
	base := r.Commit(day(0), "base", map[string]string{"a": "1"})
	r.Checkout("side", base)
	side := r.Commit(day(3), "side", map[string]string{"b": "2"})

	bare := r.Path()
	cmd := exec.Command("git", "commit-tree", side+"^{tree}", "-p", base, "-p", side, "-m", "merge")
	cmd.Dir = bare
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t",
		"GIT_AUTHOR_DATE="+day(9).Format(time.RFC3339), "GIT_COMMITTER_DATE="+day(9).Format(time.RFC3339))
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("commit-tree: %v", err)
	}
	merge := strings.TrimSpace(string(out))
	runGitOK(t, bare, "update-ref", "refs/heads/main", merge)

	c, err := sourcestore.NewProber(sourcestore.NewCache(t.TempDir())).FindBranchCandidate(r.URL(), "main", "", day(7))
	if err != nil {
		t.Fatalf("FindBranchCandidate: %v", err)
	}
	if c.Head != merge {
		t.Errorf("Head = %s, want the merge %s", c.Head, merge)
	}
	if c.SHA != base {
		t.Errorf("candidate = %s, want the first-parent commit %s, not the side commit %s", c.SHA, base, side)
	}
}

// installFilterRefusingGit puts a git on PATH that fails any fetch asking for
// a filter, as a host refusing partial clone does, and records each refusal
// in the returned file.
func installFilterRefusingGit(t *testing.T) (refusals string) {
	t.Helper()
	real, err := exec.LookPath("git")
	if err != nil {
		t.Fatalf("git is required: %v", err)
	}
	bin := t.TempDir()
	refusals = filepath.Join(bin, "refusals")
	script := "#!/bin/sh\n" +
		"for a in \"$@\"; do case \"$a\" in --filter=*) echo refused >> '" + refusals + "'; " +
		"echo 'fatal: filter refused by host' >&2; exit 128;; esac; done\n" +
		"exec '" + real + "' \"$@\"\n"
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte(script), 0o755); err != nil {
		t.Fatalf("write git wrapper: %v", err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	return refusals
}

func TestAHostRefusingTheFilterGetsTheFullFetch(t *testing.T) {
	r := gitfixture.New(t)
	r.Commit(day(0), "one", map[string]string{"a": "1"})
	eligible := r.Commit(day(3), "two", map[string]string{"a": "2"})
	r.Commit(day(9), "three", map[string]string{"a": "3"})
	r.AnnotatedTag("v1.0.0", eligible, day(4))
	refusals := installFilterRefusingGit(t)
	root := t.TempDir()
	p := sourcestore.NewProber(sourcestore.NewCache(root))

	c, err := p.FindBranchCandidate(r.URL(), "main", "", day(7))
	if err != nil {
		t.Fatalf("FindBranchCandidate: %v", err)
	}
	if c.SHA != eligible {
		t.Errorf("candidate = %s, want %s", c.SHA, eligible)
	}
	d, err := p.DateTag(r.URL(), "v1.0.0")
	if err != nil {
		t.Fatalf("DateTag: %v", err)
	}
	if !d.Date().Equal(day(4)) {
		t.Errorf("Date = %v, want %v", d.Date(), day(4))
	}
	b, err := os.ReadFile(refusals)
	if err != nil || strings.Count(string(b), "refused") != 2 {
		t.Errorf("want one refused filtered fetch per probe, got %q (%v)", b, err)
	}
	assertNoScratchLeft(t, root)
}

// installFetchRecordingGit puts a git on PATH that appends the arguments of
// every fetch to the returned file, one line per fetch.
func installFetchRecordingGit(t *testing.T) (log string) {
	t.Helper()
	return installFetchGit(t, "")
}

// installFetchGit is installFetchRecordingGit that also fails, after
// recording it, any fetch naming refuse as an argument, as a host that will
// not serve a commit nobody advertises does. An empty refuse refuses nothing.
func installFetchGit(t *testing.T, refuse string) (log string) {
	t.Helper()
	real, err := exec.LookPath("git")
	if err != nil {
		t.Fatalf("git is required: %v", err)
	}
	bin := t.TempDir()
	log = filepath.Join(bin, "fetches")
	script := "#!/bin/sh\n" +
		"for a in \"$@\"; do case \"$a\" in fetch) echo \"$*\" >> '" + log + "'; " +
		"for b in \"$@\"; do [ -n '" + refuse + "' ] && [ \"$b\" = '" + refuse + "' ] && exit 128; done; break;; esac; done\n" +
		"exec '" + real + "' \"$@\"\n"
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte(script), 0o755); err != nil {
		t.Fatalf("write git wrapper: %v", err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	return log
}

func TestABranchFetchIsBoundedByADateWindowBeforeTheCutoff(t *testing.T) {
	r := filteringRepo(t)
	r.Commit(day(0), "one", map[string]string{"a": "1"})
	r.Commit(day(100), "two", map[string]string{"a": "2"})
	eligible := r.Commit(day(110), "three", map[string]string{"a": "3"})
	r.Commit(day(120), "four", map[string]string{"a": "4"})
	fetches := installFetchRecordingGit(t)

	c, err := sourcestore.NewProber(sourcestore.NewCache(t.TempDir())).FindBranchCandidate(r.URL(), "main", "", day(115))
	if err != nil {
		t.Fatalf("FindBranchCandidate: %v", err)
	}
	if c.SHA != eligible {
		t.Errorf("candidate = %s, want %s", c.SHA, eligible)
	}
	b, _ := os.ReadFile(fetches)
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	if len(lines) != 1 || !strings.Contains(lines[0], "--shallow-since=") || strings.Contains(lines[0], "--unshallow") {
		t.Errorf("want one date-bounded fetch, got %q", lines)
	}
}

func TestABranchQuietBeyondTheWindowIsDeepenedUntilACandidateAppears(t *testing.T) {
	r := filteringRepo(t)
	old := r.Commit(day(0), "one", map[string]string{"a": "1"})
	r.Commit(day(1000), "two", map[string]string{"a": "2"})
	head := r.Commit(day(1010), "three", map[string]string{"a": "3"})

	c, err := sourcestore.NewProber(sourcestore.NewCache(t.TempDir())).FindBranchCandidate(r.URL(), "main", old, day(1005))
	if err != nil {
		t.Fatalf("FindBranchCandidate: %v", err)
	}
	if c.Head != head {
		t.Errorf("Head = %s, want %s", c.Head, head)
	}
	if c.SHA == "" || !c.Committed.Equal(day(1000)) {
		t.Errorf("candidate = %q at %v, want the commit at %v", c.SHA, c.Committed, day(1000))
	}

	// Only the root is old enough, and it lies beyond every window.
	c, err = sourcestore.NewProber(sourcestore.NewCache(t.TempDir())).FindBranchCandidate(r.URL(), "main", "", day(2500))
	if err != nil {
		t.Fatalf("FindBranchCandidate: %v", err)
	}
	if c.SHA != head {
		t.Errorf("candidate = %s, want the head %s", c.SHA, head)
	}
}

func TestFetchCachesACommitBehindTheBranchHead(t *testing.T) {
	r := filteringRepo(t)
	eligible := r.Commit(day(0), "one", map[string]string{"skills/foo/SKILL.md": "old"})
	r.Commit(day(9), "two", map[string]string{"skills/foo/SKILL.md": "new"})
	cache := sourcestore.NewCache(t.TempDir())
	p := sourcestore.NewProber(cache)

	fsys, err := p.Fetch(r.URL()+"/skills", "main", eligible)
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if got := readFSFile(t, fsys, "foo/SKILL.md"); got != "old" {
		t.Errorf("SKILL.md = %q, want the candidate's content", got)
	}
	if !cache.HasSource(r.URL(), eligible) {
		t.Error("the candidate is not in the source cache")
	}
}

func TestFetchServesATagCandidateFromTheCache(t *testing.T) {
	r := filteringRepo(t)
	sha := r.Commit(day(0), "one", map[string]string{"a": "tagged"})
	r.AnnotatedTag("v1.0.0", sha, day(1))
	r.Commit(day(2), "two", map[string]string{"a": "later"})
	cache := sourcestore.NewCache(t.TempDir())
	p := sourcestore.NewProber(cache)

	if _, err := p.Fetch(r.URL(), "v1.0.0", sha); err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	// The remote is gone, so a second Fetch can only succeed from the cache.
	if err := os.RemoveAll(r.Path()); err != nil {
		t.Fatalf("remove remote: %v", err)
	}
	fsys, err := p.Fetch(r.URL(), "v1.0.0", sha)
	if err != nil {
		t.Fatalf("Fetch from cache: %v", err)
	}
	if got := readFSFile(t, fsys, "a"); got != "tagged" {
		t.Errorf("a = %q, want %q", got, "tagged")
	}
}

func TestDefaultBranchNamesTheBranchHeadPointsAt(t *testing.T) {
	r := filteringRepo(t)
	sha := r.Commit(day(0), "one", map[string]string{"a": "1"})
	r.Branch("release", sha)

	got, err := sourcestore.NewProber(sourcestore.NewCache(t.TempDir())).DefaultBranch(r.URL())
	if err != nil {
		t.Fatalf("DefaultBranch: %v", err)
	}
	if got != "main" {
		t.Errorf("DefaultBranch = %q, want main", got)
	}
}

func TestDateTagsDatesEveryTagInOneCall(t *testing.T) {
	r := filteringRepo(t)
	first := r.Commit(day(0), "c1", map[string]string{"a": "1"})
	r.Tag("v1.0.0", first)
	second := r.Commit(day(5), "c2", map[string]string{"a": "2"})
	r.AnnotatedTag("v1.1.0", second, day(9))

	dates, err := sourcestore.NewProber(sourcestore.NewCache(t.TempDir())).DateTags(r.URL(), []string{"v1.0.0", "v1.1.0"})
	if err != nil {
		t.Fatalf("DateTags: %v", err)
	}
	if got := dates["v1.0.0"]; got.SHA != first || !got.Date().Equal(day(0)) {
		t.Errorf("v1.0.0 = %+v, want commit %s dated %v", got, first, day(0))
	}
	if got := dates["v1.1.0"]; got.SHA != second || !got.Date().Equal(day(9)) {
		t.Errorf("v1.1.0 = %+v, want commit %s dated %v", got, second, day(9))
	}
}

func TestDateTagsSkipsATagThatDoesNotPointAtACommit(t *testing.T) {
	r := filteringRepo(t)
	first := r.Commit(day(0), "c1", map[string]string{"a": "1"})
	r.Tag("v1.0.0", first)
	tree, err := exec.Command("git", "-C", r.Path(), "rev-parse", first+"^{tree}").Output()
	if err != nil {
		t.Fatalf("rev-parse: %v", err)
	}
	if out, err := exec.Command("git", "-C", r.Path(), "tag", "v1.1.0", strings.TrimSpace(string(tree))).CombinedOutput(); err != nil {
		t.Fatalf("tag a tree: %v\n%s", err, out)
	}

	p := sourcestore.NewProber(sourcestore.NewCache(t.TempDir()))
	dates, err := p.DateTags(r.URL(), []string{"v1.0.0", "v1.1.0"})
	if err != nil {
		t.Fatalf("DateTags: %v", err)
	}
	if _, ok := dates["v1.1.0"]; ok {
		t.Errorf("a tag of a tree was dated: %+v", dates["v1.1.0"])
	}
	if got := dates["v1.0.0"]; got.SHA != first {
		t.Errorf("v1.0.0 = %+v, want commit %s", got, first)
	}
	if _, err := p.DateTag(r.URL(), "v1.1.0"); err == nil || !strings.Contains(err.Error(), "does not point at a commit") {
		t.Errorf("DateTag error = %v, want a refusal naming the missing commit", err)
	}
}

func TestAStalledGitCallFailsAtTheDeadlineInsteadOfHanging(t *testing.T) {
	bin := t.TempDir()
	script := "#!/bin/sh\nexec sleep 60\n"
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv(sourcestore.GitTimeoutEnv, "300ms")

	start := time.Now()
	_, err := sourcestore.NewProber(sourcestore.NewCache(t.TempDir())).ListRefs("github.com/o/r.git")
	if err == nil {
		t.Fatal("a stalled remote produced no error")
	}
	if elapsed := time.Since(start); elapsed > 10*time.Second {
		t.Errorf("the stalled call outlived its deadline: %v", elapsed)
	}
}

func TestAContentFetchIsNotBoundByTheProbeDeadline(t *testing.T) {
	bin := t.TempDir()
	script := "#!/bin/sh\nsleep 1\nexit 1\n"
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv(sourcestore.GitTimeoutEnv, "200ms")

	start := time.Now()
	_, err := sourcestore.NewProber(sourcestore.NewCache(t.TempDir())).Fetch("github.com/o/r.git", "v1", strings.Repeat("a", 40))
	if err == nil {
		t.Fatal("the stand-in git failed and the fetch reported no error")
	}
	if strings.Contains(err.Error(), "killed") {
		t.Errorf("the content fetch was cut off by the probe deadline: %v", err)
	}
	if elapsed := time.Since(start); elapsed < time.Second {
		t.Errorf("the content fetch returned after %v, before the stand-in git finished", elapsed)
	}
}

func TestAStalledContentFetchFailsAtTheFetchDeadlineInsteadOfHanging(t *testing.T) {
	bin := t.TempDir()
	script := "#!/bin/sh\nexec sleep 60\n"
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv(sourcestore.GitFetchTimeoutEnv, "300ms")

	start := time.Now()
	_, err := sourcestore.NewProber(sourcestore.NewCache(t.TempDir())).Fetch("github.com/o/r.git", "v1", strings.Repeat("a", 40))
	if err == nil {
		t.Fatal("a stalled remote produced no error")
	}
	if elapsed := time.Since(start); elapsed > 10*time.Second {
		t.Errorf("the stalled fetch outlived its deadline: %v", elapsed)
	}
}

func TestASourceURLThatLooksLikeAnOptionIsRefusedBeforeGitSeesIt(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "ran")
	url := "--upload-pack=touch " + marker + " #://x.git"
	prober := sourcestore.NewProber(sourcestore.NewCache(t.TempDir()))

	if _, err := prober.ListRefs(url); err == nil || !strings.Contains(err.Error(), "begins with '-'") {
		t.Errorf("ListRefs error = %v, want a refusal", err)
	}
	if _, err := prober.DateTag(url, "v1"); err == nil || !strings.Contains(err.Error(), "begins with '-'") {
		t.Errorf("DateTag error = %v, want a refusal", err)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Error("git ran the URL as an option")
	}
}

func TestFindBranchCandidateRefusesALockedValueGitCouldReadAsAnOption(t *testing.T) {
	r := filteringRepo(t)
	r.Commit(day(0), "one", map[string]string{"a": "1"})
	out := filepath.Join(t.TempDir(), "injected")

	_, err := sourcestore.NewProber(sourcestore.NewCache(t.TempDir())).
		FindBranchCandidate(r.URL(), "main", "--output="+out, day(5))
	if err == nil {
		t.Fatal("FindBranchCandidate accepted an option-shaped locked value")
	}
	if _, statErr := os.Stat(out); statErr == nil {
		t.Errorf("git wrote %s from a locked value", out)
	}
}

func TestAForcePushedBranchReportsItsLockedCommitAsDiverged(t *testing.T) {
	r := filteringRepo(t)
	base := r.Commit(day(0), "base", map[string]string{"a": "1"})
	locked := r.Commit(day(10), "locked", map[string]string{"a": "2"})
	r.Checkout("rewritten", base)
	older := r.Commit(day(5), "rewritten", map[string]string{"a": "3"})
	r.Commit(day(20), "head", map[string]string{"a": "4"})
	r.Branch("main", "rewritten")

	c, err := sourcestore.NewProber(sourcestore.NewCache(t.TempDir())).FindBranchCandidate(r.URL(), "main", locked, day(7))
	if err != nil {
		t.Fatalf("FindBranchCandidate: %v", err)
	}
	if c.SHA != older {
		t.Fatalf("candidate = %s, want %s", c.SHA, older)
	}
	if !c.LockedDiverged {
		t.Error("LockedDiverged = false, want true for a locked commit the branch no longer contains")
	}
}

func TestABranchThatStillContainsItsLockedCommitIsNotDiverged(t *testing.T) {
	r := filteringRepo(t)
	locked := r.Commit(day(0), "locked", map[string]string{"a": "1"})
	r.Commit(day(1000), "next", map[string]string{"a": "2"})
	r.Commit(day(1010), "head", map[string]string{"a": "3"})

	c, err := sourcestore.NewProber(sourcestore.NewCache(t.TempDir())).FindBranchCandidate(r.URL(), "main", locked, day(1005))
	if err != nil {
		t.Fatalf("FindBranchCandidate: %v", err)
	}
	if c.LockedDiverged {
		t.Error("LockedDiverged = true for a locked commit that lies beyond the window but on the branch")
	}
	if !c.LockedCommitted.Equal(day(0)) {
		t.Errorf("LockedCommitted = %v, want %v after the branch was deepened", c.LockedCommitted, day(0))
	}
}

func TestARemoteAdvertisingNothingListsNoRefs(t *testing.T) {
	r := filteringRepo(t)

	refs, err := sourcestore.NewProber(sourcestore.NewCache(t.TempDir())).ListRefs(r.URL())
	if err != nil {
		t.Fatalf("ListRefs: %v", err)
	}
	if len(refs.Tags) != 0 || len(refs.Heads) != 0 {
		t.Errorf("refs = %+v, want none", refs)
	}
}

func TestDefaultBranchOfAnUnreachableRemoteIsAnError(t *testing.T) {
	missing := "file://" + filepath.Join(t.TempDir(), "gone.git")

	branch, err := sourcestore.NewProber(sourcestore.NewCache(t.TempDir())).DefaultBranch(missing)
	if err == nil || !strings.Contains(err.Error(), "resolve default branch of") {
		t.Errorf("DefaultBranch error = %v, want one naming the default branch lookup", err)
	}
	if branch != "" {
		t.Errorf("DefaultBranch = %q on failure, want empty", branch)
	}
}

func TestDateTagsOfNoTagsContactsNothing(t *testing.T) {
	missing := "file://" + filepath.Join(t.TempDir(), "gone.git")

	dates, err := sourcestore.NewProber(sourcestore.NewCache(t.TempDir())).DateTags(missing, nil)
	if err != nil || len(dates) != 0 {
		t.Errorf("DateTags = %v, %v; want nothing and no error", dates, err)
	}
}

func TestDateTagsOfATagTheRemoteLacksIsAnError(t *testing.T) {
	r := filteringRepo(t)
	r.Tag("v1.0.0", r.Commit(day(0), "one", map[string]string{"a": "1"}))
	cache := t.TempDir()

	_, err := sourcestore.NewProber(sourcestore.NewCache(cache)).DateTags(r.URL(), []string{"v1.0.0", "v9.9.9"})
	if err == nil || !strings.Contains(err.Error(), "fetch 2 tags from") {
		t.Errorf("DateTags error = %v, want the failed fetch named", err)
	}
	assertNoScratchLeft(t, cache)
}

func TestFindBranchCandidateOfABranchTheRemoteLacksIsAnError(t *testing.T) {
	r := filteringRepo(t)
	r.Commit(day(0), "one", map[string]string{"a": "1"})
	cache := t.TempDir()

	_, err := sourcestore.NewProber(sourcestore.NewCache(cache)).FindBranchCandidate(r.URL(), "gone", "", day(5))
	if err == nil || !strings.Contains(err.Error(), `fetch branch "gone" from`) {
		t.Errorf("FindBranchCandidate error = %v, want the branch fetch named", err)
	}
	assertNoScratchLeft(t, cache)
}

func TestAProbeThatCannotMakeItsScratchDirectoryFails(t *testing.T) {
	r := filteringRepo(t)
	r.Tag("v1.0.0", r.Commit(day(0), "one", map[string]string{"a": "1"}))

	t.Run("the cache root is a file", func(t *testing.T) {
		file := filepath.Join(t.TempDir(), "file")
		if err := os.WriteFile(file, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		_, err := sourcestore.NewProber(sourcestore.NewCache(file)).DateTags(r.URL(), []string{"v1.0.0"})
		if err == nil || !strings.Contains(err.Error(), "mkdir") {
			t.Errorf("DateTags error = %v, want the directory creation named", err)
		}
	})
}

func TestAnOptionShapedURLIsRefusedByEveryProbeThatContactsARemote(t *testing.T) {
	url := "--upload-pack=true #://x.git"
	prober := sourcestore.NewProber(sourcestore.NewCache(t.TempDir()))

	if _, err := prober.DefaultBranch(url); err == nil || !strings.Contains(err.Error(), "begins with '-'") {
		t.Errorf("DefaultBranch error = %v, want a refusal", err)
	}
	if _, err := prober.Fetch(url, "v1", strings.Repeat("a", 40)); err == nil || !strings.Contains(err.Error(), "begins with '-'") {
		t.Errorf("Fetch error = %v, want a refusal", err)
	}
	if _, err := prober.DateTags(url, []string{"v1"}); err == nil || !strings.Contains(err.Error(), "begins with '-'") {
		t.Errorf("DateTags error = %v, want a refusal", err)
	}
}

func TestALockedCommitInsideTheWindowIsDated(t *testing.T) {
	r := filteringRepo(t)
	r.Commit(day(0), "one", map[string]string{"a": "1"})
	r.Commit(day(3), "two", map[string]string{"a": "2"})
	locked := r.Commit(day(9), "three", map[string]string{"a": "3"})

	c, err := sourcestore.NewProber(sourcestore.NewCache(t.TempDir())).FindBranchCandidate(r.URL(), "main", locked, day(7))
	if err != nil {
		t.Fatalf("FindBranchCandidate: %v", err)
	}
	if !c.LockedCommitted.Equal(day(9)) {
		t.Errorf("LockedCommitted = %v, want %v", c.LockedCommitted, day(9))
	}
	if c.LockedDiverged {
		t.Error("LockedDiverged = true for a locked commit that is the head")
	}

	c, err = sourcestore.NewProber(sourcestore.NewCache(t.TempDir())).FindBranchCandidate(r.URL(), "main", "", day(7))
	if err != nil {
		t.Fatalf("FindBranchCandidate: %v", err)
	}
	if !c.LockedCommitted.IsZero() {
		t.Errorf("LockedCommitted = %v with no locked commit, want zero", c.LockedCommitted)
	}
}

func TestAPinBehindTheRefIsFetchedByItsOwnCommitAtDepthOne(t *testing.T) {
	r := filteringRepo(t)
	pin := r.Commit(day(0), "one", map[string]string{"a": "old"})
	r.Commit(day(9), "two", map[string]string{"a": "new"})
	fetches := installFetchRecordingGit(t)

	fsys, err := sourcestore.NewProber(sourcestore.NewCache(t.TempDir())).Fetch(r.URL(), "main", pin)
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if got := readFSFile(t, fsys, "a"); got != "old" {
		t.Errorf("a = %q, want the pin's content", got)
	}
	b, _ := os.ReadFile(fetches)
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	if len(lines) != 2 || !strings.HasSuffix(lines[0], " main") || !strings.HasSuffix(lines[1], " "+pin) {
		t.Fatalf("want a fetch of the ref then a fetch of the pin, got %q", lines)
	}
	for _, l := range lines {
		if !strings.Contains(l, "--depth 1") {
			t.Errorf("fetch %q is not shallow", l)
		}
	}
}

func TestAPinTheHostWillNotServeByCommitIsFetchedFromItsRef(t *testing.T) {
	r := filteringRepo(t)
	pin := r.Commit(day(0), "one", map[string]string{"a": "old"})
	r.Commit(day(9), "two", map[string]string{"a": "new"})
	fetches := installFetchGit(t, pin)

	fsys, err := sourcestore.NewProber(sourcestore.NewCache(t.TempDir())).Fetch(r.URL(), "main", pin)
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if got := readFSFile(t, fsys, "a"); got != "old" {
		t.Errorf("a = %q, want the pin's content", got)
	}
	b, _ := os.ReadFile(fetches)
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	if len(lines) != 3 || !strings.Contains(lines[2], "--depth 2147483647") {
		t.Errorf("want the ref, the refused pin, then the ref's whole history, got %q", lines)
	}
}

func TestALockedCommitBeyondTheWindowIsDatedOnAHostWithoutPartialClone(t *testing.T) {
	r := filteringRepo(t)
	locked := r.Commit(day(0), "locked", map[string]string{"a": "1"})
	r.Commit(day(1000), "next", map[string]string{"a": "2"})
	r.Commit(day(1010), "head", map[string]string{"a": "3"})
	installFilterRefusingGit(t)

	c, err := sourcestore.NewProber(sourcestore.NewCache(t.TempDir())).FindBranchCandidate(r.URL(), "main", locked, day(1005))
	if err != nil {
		t.Fatalf("FindBranchCandidate: %v", err)
	}
	if c.LockedDiverged {
		t.Error("LockedDiverged = true for a locked commit that is on the branch")
	}
	if !c.LockedCommitted.Equal(day(0)) {
		t.Errorf("LockedCommitted = %v, want %v once the branch was deepened", c.LockedCommitted, day(0))
	}
}
