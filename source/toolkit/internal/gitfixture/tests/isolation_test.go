package tests

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/pedromvgomes/agentic-toolkit/internal/gitfixture"
)

// helperRecorder notes which functions call Helper, so a test can tell that
// every fixture method marks itself a helper and failures point at the caller.
type helperRecorder struct {
	testing.TB
	mu      sync.Mutex
	callers map[string]bool
}

func (h *helperRecorder) Helper() {
	h.TB.Helper()
	pc, _, _, ok := runtime.Caller(1)
	if !ok {
		return
	}
	name := runtime.FuncForPC(pc).Name()
	h.mu.Lock()
	defer h.mu.Unlock()
	h.callers[name[strings.LastIndex(name, "/")+1:]] = true
}

func TestEveryFixtureMethodMarksItselfAHelper(t *testing.T) {
	h := &helperRecorder{TB: t, callers: map[string]bool{}}
	r := gitfixture.New(h)
	when := time.Date(2024, 1, 2, 3, 4, 5, 0, time.UTC)
	sha := r.Commit(when, "c", map[string]string{"a": "1"})
	r.CommitSplit(when, when, "d", map[string]string{"b": "2"})
	r.Branch("side", sha)
	r.Checkout("other", sha)
	r.Tag("v1", sha)
	r.AnnotatedTag("v2", sha, when)

	for _, fn := range []string{"New", "Commit", "CommitSplit", "Branch", "Checkout", "Tag", "AnnotatedTag", "write", "commit", "git"} {
		found := false
		for caller := range h.callers {
			if strings.HasSuffix(caller, "."+fn) {
				found = true
			}
		}
		if !found {
			t.Errorf("%s never called Helper; recorded %v", fn, h.callers)
		}
	}
}

func TestNewIsolatesGitFromTheHost(t *testing.T) {
	home := os.Getenv("HOME")
	gitfixture.New(t)

	if got := os.Getenv("GIT_CONFIG_NOSYSTEM"); got != "1" {
		t.Errorf("GIT_CONFIG_NOSYSTEM = %q, want 1", got)
	}
	if got := os.Getenv("GIT_TERMINAL_PROMPT"); got != "0" {
		t.Errorf("GIT_TERMINAL_PROMPT = %q, want 0", got)
	}
	got := os.Getenv("HOME")
	if got == "" || got == home {
		t.Errorf("HOME = %q, want a fresh directory distinct from %q", got, home)
	}
	if info, err := os.Stat(got); err != nil || !info.IsDir() {
		t.Errorf("HOME %q is not a directory: %v", got, err)
	}
	if want := filepath.Join(got, ".config"); os.Getenv("XDG_CONFIG_HOME") != want {
		t.Errorf("XDG_CONFIG_HOME = %q, want %q", os.Getenv("XDG_CONFIG_HOME"), want)
	}
}

func TestCommitWritesItsFilesIntoTheCommit(t *testing.T) {
	r := gitfixture.New(t)
	sha := r.Commit(time.Unix(1700000000, 0).UTC(), "c", map[string]string{"dir/a.txt": "alpha", "b.txt": "beta"})

	if got := gitOut(t, r.Path(), "show", sha+":dir/a.txt"); got != "alpha" {
		t.Errorf("dir/a.txt = %q, want alpha", got)
	}
	if got := gitOut(t, r.Path(), "show", sha+":b.txt"); got != "beta" {
		t.Errorf("b.txt = %q, want beta", got)
	}
}

func TestCommitSplitWritesItsFilesIntoTheCommit(t *testing.T) {
	r := gitfixture.New(t)
	when := time.Unix(1700000000, 0).UTC()
	sha := r.CommitSplit(when, when.Add(time.Hour), "c", map[string]string{"sub/c.txt": "gamma"})

	if got := gitOut(t, r.Path(), "show", sha+":sub/c.txt"); got != "gamma" {
		t.Errorf("sub/c.txt = %q, want gamma", got)
	}
}
