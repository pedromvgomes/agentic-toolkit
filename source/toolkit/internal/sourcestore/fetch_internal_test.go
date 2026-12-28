package sourcestore

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/pedromvgomes/agentic-toolkit/internal/gitfixture"
)

// The loser of two processes fetching one commit finds dest filled: its own
// copy is dropped and the one in place serves.
func TestGitFetchSucceedsWhenAnotherFetchFilledDestFirst(t *testing.T) {
	r := gitfixture.New(t)
	sha := r.Commit(failureEpoch, "one", map[string]string{"a": "1"})
	parent := t.TempDir()
	dest := filepath.Join(parent, sha)
	for i := range 2 {
		if err := gitFetch(t.Context(), r.URL(), "main", sha, dest); err != nil {
			t.Fatalf("fetch %d: %v", i, err)
		}
	}
	entries, err := os.ReadDir(parent)
	if err != nil || len(entries) != 1 || entries[0].Name() != sha {
		t.Errorf("cache holds %v, %v; want only %s", entries, err, sha)
	}
}

func TestGitFetchFailsWhenDestIsNotADirectory(t *testing.T) {
	r := gitfixture.New(t)
	sha := r.Commit(failureEpoch, "one", map[string]string{"a": "1"})
	dest := filepath.Join(t.TempDir(), sha)
	if err := os.WriteFile(dest, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	err := gitFetch(t.Context(), r.URL(), "main", sha, dest)
	if err == nil || !strings.HasPrefix(err.Error(), "rename ") || !strings.Contains(err.Error(), " -> "+dest+": ") {
		t.Errorf("gitFetch = %v, want the rename onto %s to fail", err, dest)
	}
}

// A pin the ref has moved past is looked for by commit. An interrupt while the
// remote is asked for it is not an answer that the pin is gone.
func TestGitFetchReportsAnInterruptWhileLookingForAMovedPin(t *testing.T) {
	r := gitfixture.New(t)
	pin := r.Commit(failureEpoch, "one", map[string]string{"a": "1"})
	r.Commit(failureEpoch.Add(time.Hour), "two", map[string]string{"a": "2"})
	git, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	asked := filepath.Join(bin, "asked")
	script := "#!/bin/sh\ncase \"$*\" in fetch*" + pin + ") : > '" + asked + "'; exec sleep 60;; esac\nexec '" + git + "' \"$@\"\n"
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	go func() {
		for ctx.Err() == nil {
			if _, err := os.Stat(asked); err == nil {
				cancel()
			}
			time.Sleep(20 * time.Millisecond)
		}
	}()
	parent := t.TempDir()
	if err := gitFetch(ctx, r.URL(), "main", pin, filepath.Join(parent, pin)); !errors.Is(err, context.Canceled) || errors.Is(err, ErrSHAMismatch) {
		t.Errorf("gitFetch = %v, want the interrupt", err)
	}
	if entries, _ := os.ReadDir(parent); len(entries) != 0 {
		t.Errorf("an interrupted fetch left %v in the cache", entries)
	}
}

// git's own helper does the talking to a remote, and outlives a git that is
// killed alone.
func TestAnInterruptEndsTheHelpersOfGit(t *testing.T) {
	if tty, err := os.Open("/dev/tty"); err == nil {
		_ = tty.Close()
		t.Skip("at a terminal the helpers stay in its foreground group")
	}
	bin := t.TempDir()
	beat := filepath.Join(bin, "beat")
	script := "#!/bin/sh\n(i=0; while [ $i -lt 100 ]; do echo >> '" + beat + "'; sleep 0.1; i=$((i+1)); done) &\nwait\n"
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	time.AfterFunc(500*time.Millisecond, cancel)
	if _, err := runProbeGit(ctx, "", "ls-remote"); !errors.Is(err, context.Canceled) {
		t.Fatalf("runProbeGit = %v, want the interrupt", err)
	}
	ended, err := os.ReadFile(beat)
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(500 * time.Millisecond)
	if later, _ := os.ReadFile(beat); len(later) != len(ended) {
		t.Errorf("the helper went on after git was ended: %d beats, then %d", len(ended), len(later))
	}
}
