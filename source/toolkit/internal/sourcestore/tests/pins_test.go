package tests

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/pedromvgomes/agentic-toolkit/internal/gitfixture"
	"github.com/pedromvgomes/agentic-toolkit/internal/lockfile"
	"github.com/pedromvgomes/agentic-toolkit/internal/sourceref"
	"github.com/pedromvgomes/agentic-toolkit/internal/sourcestore"
)

var pinEpoch = time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)

// twoCommits returns a remote whose main holds "old" then "new".
func twoCommits(t *testing.T) (r *gitfixture.Repo, older, newer string) {
	t.Helper()
	r = gitfixture.New(t)
	older = r.Commit(pinEpoch, "one", map[string]string{"f": "old"})
	newer = r.Commit(pinEpoch.Add(time.Hour), "two", map[string]string{"f": "new"})
	return r, older, newer
}

// refuseUnadvertised has git's client and server refuse a commit no ref
// points at, and checks that git does refuse sha.
func refuseUnadvertised(t *testing.T, r *gitfixture.Repo, sha string) {
	t.Helper()
	runGitOK(t, r.Path(), "config", "uploadpack.allowAnySHA1InWant", "false")
	runGitOK(t, r.Path(), "config", "uploadpack.allowReachableSHA1InWant", "false")
	t.Setenv("GIT_CONFIG_COUNT", "1")
	t.Setenv("GIT_CONFIG_KEY_0", "protocol.version")
	t.Setenv("GIT_CONFIG_VALUE_0", "0")
	probe := t.TempDir()
	runGitOK(t, probe, "init", "--quiet")
	cmd := exec.Command("git", "fetch", "--depth", "1", r.URL(), sha)
	cmd.Dir = probe
	if out, err := cmd.CombinedOutput(); err == nil || !strings.Contains(string(out), "unadvertised object") {
		t.Fatalf("git serves the unadvertised commit: %v: %s", err, out)
	}
}

// logGit records every git call of the test as "<LC_ALL> <arguments>" and
// returns a reader of the calls made so far.
func logGit(t *testing.T) func() []string {
	t.Helper()
	real, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	log := filepath.Join(bin, "log")
	script := "#!/bin/sh\necho \"$LC_ALL $*\" >>'" + log + "'\nexec '" + real + "' \"$@\"\n"
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	return func() []string {
		raw, err := os.ReadFile(log)
		if err != nil {
			t.Fatal(err)
		}
		return strings.Split(strings.TrimSuffix(string(raw), "\n"), "\n")
	}
}

func count(calls []string, verb string) int {
	n := 0
	for _, c := range calls {
		if strings.HasPrefix(c, "C "+verb+" ") {
			n++
		}
	}
	return n
}

func TestARefIsResolvedByItsFullName(t *testing.T) {
	r, older, newer := twoCommits(t)
	for ref, sha := range map[string]string{
		"refs/tags/modA/v1.2.0": older, "refs/heads/feature/main": older, "refs/heads/v2": older,
		"refs/tags/v1.2.0": newer, "refs/tags/v2": newer, "refs/tags/tags/v1.2.0": older,
	} {
		runGitOK(t, r.Path(), "update-ref", ref, sha)
	}
	annotated := time.Date(2024, 2, 1, 0, 0, 0, 0, time.UTC)
	r.AnnotatedTag("rel", older, annotated)
	r.AnnotatedTag("x/rel", newer, annotated)

	for ref, want := range map[string]struct{ sha, content string }{
		"v1.2.0":           {newer, "new"},
		"main":             {newer, "new"},
		"v2":               {newer, "new"},
		"heads/v2":         {older, "old"},
		"tags/v1.2.0":      {newer, "new"},
		"refs/heads/v2":    {older, "old"},
		"modA/v1.2.0":      {older, "old"},
		"rel":              {older, "old"},
		"":                 {newer, "new"},
		"HEAD":             {newer, "new"},
		"feature/main":     {older, "old"},
		"refs/tags/v1.2.0": {newer, "new"},
	} {
		t.Run(ref, func(t *testing.T) {
			p := sourcestore.NewLiveProvider(sourcestore.NewCache(t.TempDir()))
			fsys, rr, err := p.Provide(sourceref.Source{URL: r.URL(), Ref: ref})
			if err != nil {
				t.Fatal(err)
			}
			wantRef := ref
			if ref == "" || ref == "HEAD" {
				wantRef = "main"
			}
			if got := readFSFile(t, fsys, "f"); rr.SHA != want.sha || rr.Ref != wantRef || got != want.content {
				t.Errorf("Provide(%q) = %s at %s holding %q; want %s at %s holding %q", ref, rr.Ref, rr.SHA, got, wantRef, want.sha, want.content)
			}
		})
	}
}

func TestARefNoFullNameMatchesIsNotFound(t *testing.T) {
	r, older, _ := twoCommits(t)
	runGitOK(t, r.Path(), "update-ref", "refs/heads/feature/only", older)
	runGitOK(t, r.Path(), "update-ref", "refs/tags/HEAD", older)
	runGitOK(t, r.Path(), "symbolic-ref", "HEAD", "refs/heads/unborn")

	for ref, probe := range map[string]string{"only": "only", "": "HEAD", "HEAD": "HEAD"} {
		p := sourcestore.NewLiveProvider(sourcestore.NewCache(t.TempDir()))
		_, _, err := p.Provide(sourceref.Source{URL: r.URL(), Ref: ref})
		want := "ls-remote " + r.URL() + ": ref \"" + probe + "\" not found at " + r.URL()
		if err == nil || err.Error() != want {
			t.Errorf("Provide(%q) = %v, want %q", ref, err, want)
		}
	}
}

func TestTheDefaultBranchOfACloneIsItsOwnHEAD(t *testing.T) {
	r, _, _ := twoCommits(t)
	clone := filepath.Join(t.TempDir(), "clone.git")
	runGitOK(t, "", "clone", "--quiet", r.URL(), clone)
	runGitOK(t, clone, "checkout", "--quiet", "-b", "work")

	got, err := sourcestore.NewProber(sourcestore.NewCache(t.TempDir())).DefaultBranch("file://" + clone)
	if err != nil || got != "work" {
		t.Errorf("DefaultBranch = %q, %v; want work", got, err)
	}
}

func TestACommitPinIsResolvedWithoutAskingTheRemoteForRefs(t *testing.T) {
	for name, refuse := range map[string]bool{"a server of any commit": false, "a server of advertised commits": true} {
		t.Run(name, func(t *testing.T) {
			r, older, _ := twoCommits(t)
			if refuse {
				refuseUnadvertised(t, r, older)
			}
			calls := logGit(t)
			cache := sourcestore.NewCache(t.TempDir())
			fsys, rr, err := sourcestore.NewLiveProvider(cache).Provide(sourceref.Source{URL: r.URL(), Ref: older})
			if err != nil {
				t.Fatal(err)
			}
			if got := readFSFile(t, fsys, "f"); rr.Ref != older || rr.SHA != older || got != "old" {
				t.Errorf("Provide = %+v holding %q; want ref and sha %s holding old", rr, got, older)
			}
			if n := count(calls(), "ls-remote"); n != 0 {
				t.Errorf("ls-remote ran %d times, want none", n)
			}

			frozen := sourcestore.NewFrozenProvider(sourcestore.NewCache(t.TempDir()),
				&lockfile.Lockfile{Sources: []lockfile.ResolvedSource{{URL: r.URL(), Ref: older, SHA: older}}})
			if err := frozen.Hydrate(); err != nil {
				t.Errorf("Hydrate = %v", err)
			}
		})
	}
}

// A pin whose ref is gone is fetched by its commit, asked for directly or
// found in the history of the refs that remain.
func TestAPinIsServedWhenItsRefIsGone(t *testing.T) {
	for name, tc := range map[string]struct {
		ref    string
		gone   func(t *testing.T, r *gitfixture.Repo, older, newer string)
		refuse bool
	}{
		"a renamed branch": {ref: "gone", gone: func(t *testing.T, r *gitfixture.Repo, older, _ string) {
			r.Branch("gone", older)
			runGitOK(t, r.Path(), "branch", "-m", "gone", "trunk")
		}},
		"a deleted tag": {ref: "v1", gone: func(t *testing.T, r *gitfixture.Repo, older, _ string) {
			r.Tag("v1", older)
			runGitOK(t, r.Path(), "tag", "-d", "v1")
		}},
		"a commit in a branch's history, not served": {ref: "gone", refuse: true},
		"a commit in a tag's history, not served": {ref: "gone", refuse: true, gone: func(t *testing.T, r *gitfixture.Repo, _, newer string) {
			r.Tag("keep", newer)
			runGitOK(t, r.Path(), "symbolic-ref", "HEAD", "refs/heads/unborn")
			runGitOK(t, r.Path(), "update-ref", "-d", "refs/heads/main")
		}},
	} {
		t.Run(name, func(t *testing.T) {
			r, older, newer := twoCommits(t)
			if tc.gone != nil {
				tc.gone(t, r, older, newer)
			}
			if tc.refuse {
				refuseUnadvertised(t, r, older)
			}
			lock := &lockfile.Lockfile{Sources: []lockfile.ResolvedSource{{URL: r.URL(), Ref: tc.ref, SHA: older}}}
			fsys, rr, err := sourcestore.NewFrozenProvider(sourcestore.NewCache(t.TempDir()), lock).
				Provide(sourceref.Source{URL: r.URL(), Ref: tc.ref})
			if err != nil {
				t.Fatal(err)
			}
			if got := readFSFile(t, fsys, "f"); rr.SHA != older || got != "old" {
				t.Errorf("Provide = %+v holding %q; want %s holding old", rr, got, older)
			}
		})
	}
}

func TestAPinNothingServesKeepsTheFirstFetchError(t *testing.T) {
	r, _, newer := twoCommits(t)
	object := r.AnnotatedTag("gone", newer, pinEpoch)
	runGitOK(t, r.Path(), "tag", "keep", object)
	runGitOK(t, r.Path(), "update-ref", "-d", "refs/tags/gone")
	absent := strings.Repeat("a", 40)

	for name, tc := range map[string]struct{ ref, sha, want string }{
		"no such commit":             {"gone", absent, "couldn't find remote ref gone"},
		"a tag object, not a commit": {"gone", object, "couldn't find remote ref gone"},
		"a commit pin of no commit":  {absent, absent, "not our ref " + absent},
	} {
		t.Run(name, func(t *testing.T) {
			lock := &lockfile.Lockfile{Sources: []lockfile.ResolvedSource{{URL: r.URL(), Ref: tc.ref, SHA: tc.sha}}}
			err := sourcestore.NewFrozenProvider(sourcestore.NewCache(t.TempDir()), lock).Hydrate()
			prefix := "hydrate " + r.URL() + "@" + tc.ref + ": fetch " + r.URL() + " ref \"" + tc.ref + "\": git fetch --quiet --depth 1 -- " + r.URL() + " " + tc.ref + ": "
			if err == nil || !strings.HasPrefix(err.Error(), prefix) || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("Hydrate = %v; want %q... naming %q", err, prefix, tc.want)
			}
		})
	}
}

func TestAnUnreachableRemoteIsAskedOnce(t *testing.T) {
	gitfixture.New(t)
	url := "file://" + filepath.Join(t.TempDir(), "gone.git")
	calls := logGit(t)
	sha := strings.Repeat("a", 40)
	lock := &lockfile.Lockfile{Sources: []lockfile.ResolvedSource{{URL: url, Ref: "main", SHA: sha}}}

	if err := sourcestore.NewFrozenProvider(sourcestore.NewCache(t.TempDir()), lock).Hydrate(); err == nil {
		t.Fatal("Hydrate = nil, want the fetch to fail")
	}
	if n := count(calls(), "fetch"); n != 1 {
		t.Errorf("fetch ran %d times, want 1: %q", n, calls())
	}
}

func TestGitRunsInTheCLocale(t *testing.T) {
	r, _, _ := twoCommits(t)
	t.Setenv("LC_ALL", "de_DE.UTF-8")
	calls := logGit(t)
	if _, _, err := sourcestore.NewLiveProvider(sourcestore.NewCache(t.TempDir())).Provide(sourceref.Source{URL: r.URL()}); err != nil {
		t.Fatal(err)
	}
	if got := calls(); slices.ContainsFunc(got, func(c string) bool { return !strings.HasPrefix(c, "C ") }) {
		t.Errorf("git calls = %q, want every one under LC_ALL=C", got)
	}
}

// A hook exports GIT_DIR, which outranks the directory git runs in. Fetching a
// source then leaves the repository it names alone, and settings handed down
// through the environment still apply.
func TestFetchingASourceIgnoresTheRepositoryAHookNames(t *testing.T) {
	r, _, newer := twoCommits(t)
	victim := filepath.Join(t.TempDir(), "victim")
	runGitOK(t, "", "init", "--quiet", "-b", "main", victim)
	state := func() string {
		var out strings.Builder
		for _, name := range []string{"HEAD", "config"} {
			raw, err := os.ReadFile(filepath.Join(victim, ".git", name))
			if err != nil {
				t.Fatal(err)
			}
			out.Write(raw)
		}
		entries, err := os.ReadDir(filepath.Join(victim, ".git"))
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range entries {
			out.WriteString(e.Name() + "\n")
		}
		return out.String()
	}
	before := state()
	t.Setenv("GIT_DIR", filepath.Join(victim, ".git"))
	t.Setenv("GIT_WORK_TREE", victim)
	t.Setenv("GIT_INDEX_FILE", filepath.Join(victim, ".git", "index"))
	t.Setenv("GIT_CONFIG_COUNT", "1")
	t.Setenv("GIT_CONFIG_KEY_0", "url.file://.insteadOf")
	t.Setenv("GIT_CONFIG_VALUE_0", "rewritten://")

	url := "rewritten://" + r.Path()
	fsys, rr, err := sourcestore.NewLiveProvider(sourcestore.NewCache(t.TempDir())).Provide(sourceref.Source{URL: url})
	if err != nil {
		t.Fatal(err)
	}
	if got := readFSFile(t, fsys, "f"); rr.SHA != newer || got != "new" {
		t.Errorf("Provide = %+v holding %q; want %s holding new", rr, got, newer)
	}
	for _, name := range []string{"GIT_DIR", "GIT_WORK_TREE", "GIT_INDEX_FILE"} {
		if err := os.Unsetenv(name); err != nil {
			t.Fatal(err)
		}
	}
	if after := state(); after != before {
		t.Errorf("the repository GIT_DIR named changed:\n%s\nwas:\n%s", after, before)
	}
}

func TestDateCommitReadsTheCommittersDate(t *testing.T) {
	r, older, _ := twoCommits(t)
	p := sourcestore.NewProber(sourcestore.NewCache(t.TempDir()))

	if got, err := p.DateCommit(r.URL(), older); err != nil || !got.Equal(pinEpoch) {
		t.Errorf("DateCommit = %v, %v; want %v", got, err, pinEpoch)
	}
	absent := strings.Repeat("a", 40)
	if got, err := p.DateCommit(r.URL(), absent); err == nil || !got.IsZero() ||
		!strings.HasPrefix(err.Error(), "fetch "+r.URL()+" ref \""+absent+"\": ") {
		t.Errorf("DateCommit of no commit = %v, %v; want no date and the fetch error", got, err)
	}
}
