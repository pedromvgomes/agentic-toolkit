package sourcestore

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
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

	sha, date, err := commitAndDate(t.Context(), r.Path(), "refs/heads/absent")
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
			sha, date, err := commitAndDate(t.Context(), t.TempDir(), "HEAD")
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
		sha, ref, fullName, err := gitResolveRef(t.Context(), tc.url, tc.ref)
		if err == nil || sha != "" || ref != "" || fullName != "" {
			t.Errorf("%s: gitResolveRef = %q, %q, %q, %v; want nothing and an error", name, sha, ref, fullName, err)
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

func TestCheckoutReturnsNothingWithoutAFetch(t *testing.T) {
	dir := t.TempDir()
	if _, err := runGit(t.Context(), dir, "init", "--quiet"); err != nil {
		t.Fatal(err)
	}
	if sha, err := checkout(t.Context(), dir, "FETCH_HEAD"); err == nil || sha != "" {
		t.Errorf("checkout = %q, %v; want nothing and an error", sha, err)
	}
}

func TestRunGitReturnsNoOutputWhenGitFails(t *testing.T) {
	dir := t.TempDir()
	if _, err := runGit(t.Context(), dir, "init", "--quiet"); err != nil {
		t.Fatal(err)
	}
	for name, args := range map[string][]string{
		"with a message on stderr": {"checkout", "--quiet", "absent-ref"},
		"with silent stderr":       {"config", "--get", "absent.key"},
	} {
		out, err := runGit(t.Context(), dir, args...)
		if err == nil || out != "" {
			t.Errorf("%s: runGit = %q, %v; want no output and an error", name, out, err)
		}
	}
}

func TestCheckoutReturnsNothingWhenTheLandedCommitCannotBeRead(t *testing.T) {
	bin := t.TempDir()
	script := "#!/bin/sh\n[ \"$1\" = rev-parse ] && exit 1\nexit 0\n"
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))

	if sha, err := checkout(t.Context(), t.TempDir(), "FETCH_HEAD"); err == nil || sha != "" {
		t.Errorf("checkout = %q, %v; want nothing and an error", sha, err)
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

func TestLiveProviderResolveReturnsNothingWhenItFails(t *testing.T) {
	p := NewLiveProvider(NewCache(t.TempDir()))
	sha, ref, err := p.resolve("file://"+filepath.Join(t.TempDir(), "gone.git"), "main")
	if err == nil || sha != "" || ref != "" {
		t.Errorf("resolve = %q, %q, %v; want nothing and an error", sha, ref, err)
	}
}

// guardedTree holds a regular file, a link to it, a dangling link, a FIFO and
// a link to the FIFO. Every link in it stays inside it.
var guardedTree = fstest.MapFS{
	"dir/file.md":  &fstest.MapFile{Data: []byte("x")},
	"dir/link.md":  &fstest.MapFile{Data: []byte("file.md"), Mode: fs.ModeSymlink},
	"dir/gone.md":  &fstest.MapFile{Data: []byte("absent.md"), Mode: fs.ModeSymlink},
	"dir/pipe":     &fstest.MapFile{Mode: fs.ModeNamedPipe},
	"dir/pipelink": &fstest.MapFile{Data: []byte("pipe"), Mode: fs.ModeSymlink},
}

func TestLinkGuardResolutionReturnsNoNameWhenItRefuses(t *testing.T) {
	for name, tc := range map[string]struct {
		guard linkGuard
		name  string
	}{
		"a link to a strict guard":      {linkGuard{fsys: guardedTree, strict: true}, "dir/link.md"},
		"a .git name":                   {linkGuard{fsys: guardedTree}, ".git/config"},
		"a dangling link":               {linkGuard{fsys: guardedTree}, "dir/gone.md"},
		"a missing name":                {linkGuard{fsys: guardedTree}, "dir/absent.md"},
		"a link to a FIFO":              {linkGuard{fsys: guardedTree}, "dir/pipelink"},
		"a strict guard's missing name": {linkGuard{fsys: guardedTree, strict: true}, "dir/absent.md"},
	} {
		t.Run(name, func(t *testing.T) {
			if got, info, err := tc.guard.resolve("open", tc.name); err == nil {
				t.Errorf("resolve(%s) = %q, %v; want a refusal", tc.name, got, info)
			} else if got != "" || info != nil {
				t.Errorf("resolve(%s) returned %q, %v beside an error", tc.name, got, info)
			}
			got, err := tc.guard.resolveReadable("open", tc.name)
			if err == nil || got != "" {
				t.Errorf("resolveReadable(%s) = %q, %v; want no name and an error", tc.name, got, err)
			}
		})
	}
	if got, err := (linkGuard{fsys: guardedTree}).resolveReadable("open", "dir/pipe"); err == nil || got != "" ||
		!strings.Contains(err.Error(), "not a regular file or directory") {
		t.Errorf("resolveReadable(dir/pipe) = %q, %v; want no name and the FIFO refused", got, err)
	}
}

func TestLinkGuardReadLinkReturnsNoTargetWhenItRefuses(t *testing.T) {
	g := linkGuard{fsys: guardedTree}
	for _, name := range []string{".git/HEAD", "dir/link.md/x", "../x"} {
		if got, err := g.ReadLink(name); err == nil || got != "" {
			t.Errorf("ReadLink(%s) = %q, %v; want no target and an error", name, got, err)
		}
	}
}

// A name that resolves through a link is reported under the name asked for,
// as os.Stat reports a link; one with no link on it is reported as Lstat
// reports it.
func TestLinkGuardReportsAResolvedEntryUnderTheNameAskedFor(t *testing.T) {
	g := linkGuard{fsys: guardedTree}
	canonical, info, err := g.resolve("stat", "dir/link.md")
	if err != nil || canonical != "dir/file.md" || info.Name() != "link.md" {
		t.Errorf("resolve(dir/link.md) = %q, %v, %v; want dir/file.md named link.md", canonical, info, err)
	}
	canonical, info, err = g.resolve("stat", "dir/file.md")
	if err != nil || canonical != "dir/file.md" {
		t.Fatalf("resolve(dir/file.md) = %q, %v", canonical, err)
	}
	if _, wrapped := info.(namedInfo); wrapped || info.Name() != "file.md" {
		t.Errorf("resolve(dir/file.md) reports %T named %q; want Lstat's own info", info, info.Name())
	}
}
