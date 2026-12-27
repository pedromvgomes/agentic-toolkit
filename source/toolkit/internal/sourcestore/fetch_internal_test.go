package sourcestore

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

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
		if err := gitFetch(r.URL(), "main", sha, dest); err != nil {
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
	err := gitFetch(r.URL(), "main", sha, dest)
	if err == nil || !strings.HasPrefix(err.Error(), "rename ") || !strings.Contains(err.Error(), " -> "+dest+": ") {
		t.Errorf("gitFetch = %v, want the rename onto %s to fail", err, dest)
	}
}
