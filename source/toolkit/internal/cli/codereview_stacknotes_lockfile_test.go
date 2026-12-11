package cli

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/pedromvgomes/agentic-toolkit/internal/reviewrun"
)

// A lockfile the base commits but the review cannot use yields no lockfile, and
// none is reported as the base's: only a lockfile actually read from the base
// is one whose failures send the repair to the base.
func TestAnUnusableLockfileAtTheBaseIsNotReportedAsTheBases(t *testing.T) {
	for name, commitLock := range map[string]func(t *testing.T, repo *notesRepo){
		"unparsable": func(t *testing.T, repo *notesRepo) {
			repo.write(LockFileName, "version: 2\nsurprise: true\n")
		},
		"withheld from the view": func(t *testing.T, repo *notesRepo) {
			writeLock(t, repo.dir, "file:///nowhere.git", "0123456789abcdef0123456789abcdef01234567")
			lock := filepath.Join(repo.dir, filepath.FromSlash(LockFileName))
			if err := os.Rename(lock, lock+".real"); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink("lock.yaml.real", lock); err != nil {
				t.Skipf("this filesystem does not do symlinks: %v", err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			repo := newNotesRepo(t)
			repo.write(ConfigFileName, "stacks: []\n")
			commitLock(t, repo)
			base := repo.commit("base")
			baseFS, err := reviewrun.NewBaseFS(repo.dir, base)
			if err != nil {
				t.Fatalf("open the base's tree: %v", err)
			}

			lock, fromBase, err := lockfileAtBase(repo.dir, base, baseFS)
			if err == nil {
				t.Fatalf("lockfileAtBase = %+v, want an error", lock)
			}
			if lock != nil || fromBase {
				t.Errorf("lockfileAtBase = (%+v, fromBase %v), want no lockfile and not the base's", lock, fromBase)
			}
		})
	}
}
