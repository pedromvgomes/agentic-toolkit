package cli

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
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
		"a directory": func(t *testing.T, repo *notesRepo) {
			repo.write(LockFileName+"/inside", "not a lockfile\n")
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

			lock, fromBase, err := lockfileAtBase(repo.dir, base, "origin base", baseFS)
			if err == nil {
				t.Fatalf("lockfileAtBase = %+v, want an error", lock)
			}
			if lock != nil || fromBase {
				t.Errorf("lockfileAtBase = (%+v, fromBase %v), want no lockfile and not the base's", lock, fromBase)
			}
		})
	}
}

// A base that names no commit is neither a tree with the Entry manifest nor
// one without it: the error comes back alone, with no manifest reported.
func TestAnUnresolvableBaseReportsNoEntryManifest(t *testing.T) {
	repo := newNotesRepo(t)
	repo.write(ConfigFileName, "stacks: []\n")
	repo.commit("base")

	present, err := entryManifestAt(repo.dir, "no-such-base", "origin base")
	if err == nil {
		t.Fatalf("entryManifestAt = %v, want an error", present)
	}
	if present {
		t.Errorf("entryManifestAt reported a manifest beside the error %v", err)
	}
}

// A message about a lockfile read at a rules base sends its repair there, not
// to the branch the change is compared with.
func TestALockfileRemedyNamesTheCommitItIsReadAt(t *testing.T) {
	cause := errors.New("cause")
	for at, want := range map[string]string{
		"origin base": "repaired at the base itself, for example by landing a re-locked " + LockFileName + " on the base branch;",
		"rules base":  "repaired at the rules base itself, for example by landing a re-locked " + LockFileName + " on the branch the rules base is taken from;",
	} {
		if got := unusableBaseLockfile(cause, at).Error(); !strings.Contains(got, want) {
			t.Errorf("%s: %q omits %q", at, got, want)
		}
	}
}
