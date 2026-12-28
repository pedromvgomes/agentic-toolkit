package tests

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pedromvgomes/agentic-toolkit/internal/review"
)

// A branch commits the review manifest, so a link there is followed only to a
// file of the project.
func TestLoadFollowsNoManifestLinkOutOfTheProject(t *testing.T) {
	root := t.TempDir()
	outside := filepath.Join(t.TempDir(), "secret.yaml")
	inside := filepath.Join(root, "review.yaml")
	for _, path := range []string{outside, inside} {
		if err := os.WriteFile(path, review.DefaultManifestYAML(), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	link := review.ManifestPath(root)
	if err := os.MkdirAll(filepath.Dir(link), 0o750); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct{ target, refused string }{
		{outside, "absolute path"},
		{"../../gone.yaml", "does not exist"},
		{"../../review.yaml", ""},
	} {
		if err := os.Symlink(tc.target, link); err != nil {
			t.Fatal(err)
		}
		m, path, builtin, err := review.Load(root)
		if tc.refused == "" {
			if err != nil || builtin || m == nil || path != link {
				t.Errorf("link to %s: path %q, builtin %v, err %v; want the linked manifest", tc.target, path, builtin, err)
			}
		} else if err == nil || !strings.Contains(err.Error(), tc.refused) {
			t.Errorf("link to %s: err = %v, want a refusal saying %q", tc.target, err, tc.refused)
		}
		if err := os.Remove(link); err != nil {
			t.Fatal(err)
		}
	}
}
