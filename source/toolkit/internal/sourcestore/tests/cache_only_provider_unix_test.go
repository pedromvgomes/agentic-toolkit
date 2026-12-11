//go:build unix

package tests

import (
	"errors"
	"io/fs"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/pedromvgomes/agentic-toolkit/internal/lockfile"
	"github.com/pedromvgomes/agentic-toolkit/internal/sourceref"
	"github.com/pedromvgomes/agentic-toolkit/internal/sourcestore"
)

// Git stores no FIFO, so the test places one in the cached worktree itself.
// Opening a FIFO blocks until a writer appears; the guard has to refuse it
// from its mode alone.
func TestCacheOnlyProvider_RefusesToOpenAFIFO(t *testing.T) {
	url, sha := fixtureRepo(t, map[string]string{"review-notes/ok.md": "the ok note"})
	cache := sourcestore.NewCache(t.TempDir())
	lock := &lockfile.Lockfile{
		Version: lockfile.Version,
		Sources: []lockfile.ResolvedSource{{URL: url, Ref: "main", SHA: sha}},
	}
	if err := sourcestore.NewFrozenProvider(cache, lock).Hydrate(); err != nil {
		t.Fatalf("Hydrate: %v", err)
	}
	worktrees, err := filepath.Glob(filepath.Join(cache.Root(), "sources", "*", sha))
	if err != nil || len(worktrees) != 1 {
		t.Fatalf("cached worktree for %s: %v, %v", sha, worktrees, err)
	}
	if err := syscall.Mkfifo(filepath.Join(worktrees[0], "review-notes", "pipe.md"), 0o600); err != nil {
		t.Skipf("mkfifo: %v", err)
	}
	fsys, _, err := sourcestore.NewCacheOnlyProvider(cache, lock).Provide(sourceref.Source{URL: url, Ref: "main"})
	if err != nil {
		t.Fatalf("Provide: %v", err)
	}

	done := make(chan error, 1)
	go func() {
		_, err := fs.ReadFile(fsys, "review-notes/pipe.md")
		done <- err
	}()
	select {
	case err := <-done:
		if err == nil || errors.Is(err, fs.ErrNotExist) {
			t.Errorf("ReadFile of a FIFO = %v, want a refusal", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("ReadFile of a FIFO blocked")
	}
}
