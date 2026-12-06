package sourcestore

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/pedromvgomes/agentic-toolkit/internal/gitfixture"
)

var failureEpoch = time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)

// stubGit puts a git on PATH that prints stdout and exits 0 whatever it is asked.
func stubGit(t *testing.T, stdout string) {
	t.Helper()
	bin := t.TempDir()
	script := "#!/bin/sh\nprintf '%s' '" + stdout + "'\n"
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
}

func TestCommitAndDateReturnsNothingWhenItFails(t *testing.T) {
	r := gitfixture.New(t)
	r.Commit(failureEpoch, "one", map[string]string{"a": "1"})

	sha, date, err := commitAndDate(r.Path(), "refs/heads/absent")
	if err == nil || sha != "" || !date.IsZero() {
		t.Errorf("commitAndDate of an absent ref = %q, %v, %v; want nothing and an error", sha, date, err)
	}

	for name, out := range map[string]string{
		"a single field": "deadbeef",
		"an unread date": "deadbeef notanumber",
		"three fields":   "deadbeef 1 2",
		"no output":      "",
	} {
		t.Run(name, func(t *testing.T) {
			stubGit(t, out)
			sha, date, err := commitAndDate(t.TempDir(), "HEAD")
			if err == nil || sha != "" || !date.IsZero() {
				t.Errorf("commitAndDate = %q, %v, %v; want nothing and an error", sha, date, err)
			}
		})
	}
}

func TestGitResolveRefReturnsNothingWhenItFails(t *testing.T) {
	r := gitfixture.New(t)
	r.Commit(failureEpoch, "one", map[string]string{"a": "1"})

	for name, tc := range map[string]struct{ url, ref string }{
		"an unreachable remote": {"file://" + filepath.Join(t.TempDir(), "gone.git"), ""},
		"an absent ref":         {r.URL(), "absent"},
	} {
		sha, ref, err := gitResolveRef(tc.url, tc.ref)
		if err == nil || sha != "" || ref != "" {
			t.Errorf("%s: gitResolveRef = %q, %q, %v; want nothing and an error", name, sha, ref, err)
		}
	}
}

func TestDefaultBranchOfADetachedRemoteIsAnErrorNamingNothing(t *testing.T) {
	r := gitfixture.New(t)
	sha := r.Commit(failureEpoch, "one", map[string]string{"a": "1"})
	if err := os.WriteFile(filepath.Join(r.Path(), "HEAD"), []byte(sha+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	branch, err := NewProber(NewCache(t.TempDir())).DefaultBranch(r.URL())
	if err == nil || branch != "" || !strings.Contains(err.Error(), "advertises no default branch") {
		t.Errorf("DefaultBranch = %q, %v; want no branch and the missing default named", branch, err)
	}
}

func TestCheckoutFetchHeadReturnsNothingWithoutAFetch(t *testing.T) {
	dir := t.TempDir()
	if _, err := runGit(dir, "init", "--quiet"); err != nil {
		t.Fatal(err)
	}
	if sha, err := checkoutFetchHead(dir); err == nil || sha != "" {
		t.Errorf("checkoutFetchHead = %q, %v; want nothing and an error", sha, err)
	}
}

func TestRunGitReturnsNoOutputWhenGitFails(t *testing.T) {
	dir := t.TempDir()
	if _, err := runGit(dir, "init", "--quiet"); err != nil {
		t.Fatal(err)
	}
	for name, args := range map[string][]string{
		"with a message on stderr": {"checkout", "--quiet", "absent-ref"},
		"with silent stderr":       {"config", "--get", "absent.key"},
	} {
		out, err := runGit(dir, args...)
		if err == nil || out != "" {
			t.Errorf("%s: runGit = %q, %v; want no output and an error", name, out, err)
		}
	}
}

func TestCheckoutFetchHeadReturnsNothingWhenTheLandedCommitCannotBeRead(t *testing.T) {
	bin := t.TempDir()
	script := "#!/bin/sh\n[ \"$1\" = rev-parse ] && exit 1\nexit 0\n"
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))

	if sha, err := checkoutFetchHead(t.TempDir()); err == nil || sha != "" {
		t.Errorf("checkoutFetchHead = %q, %v; want nothing and an error", sha, err)
	}
}

func TestScratchDirReturnsNoDirectoryWhenTheScratchAreaIsNotWritable(t *testing.T) {
	root := t.TempDir()
	scratch := filepath.Join(root, "scratch")
	if err := os.Mkdir(scratch, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(scratch, 0o700) })

	dir, err := NewCache(root).scratchDir()
	if os.Geteuid() == 0 {
		// Directory permissions do not bind root, so the directory is made.
		if err != nil || dir == "" {
			t.Errorf("scratchDir as root = %q, %v; want a directory", dir, err)
		}
		return
	}
	if err == nil || dir != "" || !strings.Contains(err.Error(), "mkdir scratch under") {
		t.Errorf("scratchDir = %q, %v; want no directory and the temp directory named", dir, err)
	}
}
