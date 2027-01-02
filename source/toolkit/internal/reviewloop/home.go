package reviewloop

import (
	"errors"
	"os"
	"path/filepath"
	"strings"

	"go.pedromvgomes.dev/agentic-toolkit/ledgerdoc"
	"go.pedromvgomes.dev/agentic-toolkit/reviewloop"

	"github.com/pedromvgomes/agentic-toolkit/internal/loopstate"
	"github.com/pedromvgomes/agentic-toolkit/internal/reviewgit"
)

// home is where a phase's ledger of one branch is kept, and the one place the
// phases differ in how they keep it: the local phase in a file of this
// repository (fileHome), the pr phase in the state every clone reads
// (sharedHome).
type home interface {
	// String names the place, as status prints it.
	String() string
	// lock holds the ledger for this process from its read to its last save,
	// and release drops it. Releasing twice does nothing.
	lock() error
	release()
	// current refuses unless HEAD is the commit the phase stands at.
	current() error
	// head is the commit the phase stands at.
	head() (string, error)
	// read is the stored ledger, nil when there is none, and lost why one that is
	// there cannot be read.
	read() (data []byte, lost string, err error)
	save(ledger obj) error
	// setAside makes room for the ledger that replaces a lost one.
	setAside() error
	// shared reports whether every clone of the repository reads the ledger.
	shared() bool
}

// homeOf is the home of the phase's ledger of branch, whatever is checked out.
//
// The pr phase asks whether commits other clones recorded are in the branch's
// history, which a shallow clone answers wrongly for each one it leaves out. So
// it reads the whole history first, and fails when that cannot be fetched.
func homeOf(git reviewgit.Repo, branch, phase string) (home, error) {
	if phase == "pr" {
		if err := git.CompleteHistory(loopstate.Remote); err != nil {
			return nil, err
		}
		return &sharedHome{git: git, store: loopstate.Open(git), branch: branch}, nil
	}
	path, err := branchLedgerPath(git, branch, phase)
	return &fileHome{git: git, path: path}, err
}

// homeHere is homeOf for the branch checked out, which it returns too.
func homeHere(git reviewgit.Repo, phase string) (h home, branch string, err error) {
	if branch, err = branchHere(git); err == nil {
		h, err = homeOf(git, branch, phase)
	}
	return h, branch, err
}

// fileHome is a ledger kept in a file of this repository, whose writers take
// turns by its lock.
type fileHome struct {
	git  reviewgit.Repo
	path string
	// at is the commit the phase is read as of, and HEAD when it is empty.
	at string
	// unlock releases the ledger's lock; it is nil while the lock is not held,
	// and then nothing is saved.
	unlock func()
}

func (f *fileHome) String() string { return f.path }

func (f *fileHome) lock() (err error) {
	f.unlock, err = lockLedger(f.path)
	return err
}

func (f *fileHome) release() {
	if f.unlock != nil {
		f.unlock()
		f.unlock = nil
	}
}

func (f *fileHome) current() error { return nil }

func (f *fileHome) head() (string, error) {
	if f.at != "" {
		return f.at, nil
	}
	return f.git.Head()
}

func (f *fileHome) read() (data []byte, lost string, err error) {
	if _, err := os.Stat(f.path); err != nil {
		return nil, lost, nil
	}
	data, err = os.ReadFile(f.path) // #nosec G304 -- the ledger at the path this package derives from the git common directory
	if err != nil {
		return nil, "unreadable: " + err.Error(), nil
	}
	return data, lost, nil
}

// errUnlocked is a save of a ledger whose lock is not held.
var errUnlocked = errors.New("the ledger is saved only under its lock")

// save refuses a ledger whose lock is not held: a write made without it can land
// between another writer's read and save and be lost.
func (f *fileHome) save(ledger obj) error {
	if f.unlock == nil {
		return errUnlocked
	}
	return save(f.path, ledger)
}

func (f *fileHome) setAside() error { return setAside(f.path) }

func (f *fileHome) shared() bool { return false }

// sharedHome is a ledger kept in the repository's shared state, which every
// clone reads. It takes no lock: a save replaces only what this command read, so
// one that another machine got ahead of is refused.
//
// The phase stands at the branch's head on GitHub, whatever is checked out: a
// clone that is behind it would otherwise read a commit another one recorded as
// gone from the history.
type sharedHome struct {
	git    reviewgit.Repo
	store  *loopstate.Store
	branch string
	// tip is the branch's head on GitHub, once it was asked for.
	tip string
}

func (s *sharedHome) String() string { return loopstate.Name(s.branch) }

func (s *sharedHome) lock() error { return nil }

func (s *sharedHome) release() {}

// remoteHead is the branch's head on GitHub.
func (s *sharedHome) remoteHead() (tip string, err error) {
	if s.tip == "" {
		s.tip, err = s.git.RemoteHead(loopstate.Remote, s.branch)
		if err == nil && s.tip == "" {
			err = ledgerdoc.Refuse("push first: %s is not on GitHub", s.branch)
		}
	}
	return s.tip, err
}

func (s *sharedHome) head() (string, error) {
	tip, err := s.remoteHead()
	if err == nil {
		err = s.git.FetchCommit(loopstate.Remote, tip)
	}
	return tip, err
}

func (s *sharedHome) current() error {
	tip, err := s.remoteHead()
	if err != nil {
		return err
	}
	head, err := s.git.Head()
	if err != nil {
		return err
	}
	if head == tip {
		return nil
	}
	first := "pull"
	if s.git.IsAncestor(tip, head) {
		first = "push"
	}
	return ledgerdoc.Refuse("%s first: %s is at %s on GitHub, and HEAD is %s",
		first, s.branch, ledgerdoc.Prefix(tip, 12), ledgerdoc.Prefix(head, 12))
}

func (s *sharedHome) read() (data []byte, lost string, err error) {
	data, found, err := s.store.Read(s.branch)
	if err != nil || !found {
		return nil, lost, err
	}
	// State that is there and empty is not absent.
	return append([]byte{}, data...), lost, nil
}

func (s *sharedHome) save(ledger obj) error {
	body, err := reviewloop.Encode(ledger)
	if err != nil {
		return err
	}
	err = s.store.Write(s.branch, body)
	if errors.Is(err, loopstate.ErrMoved) {
		return ledgerdoc.Refuse("%v: run `agtk code-review loop status --phase pr` and go on from what it answers", err)
	}
	return err
}

// setAside does nothing: the state branch's history keeps every ledger saved.
func (s *sharedHome) setAside() error { return nil }

func (s *sharedHome) shared() bool { return true }

// branchHere is the branch checked out.
func branchHere(git reviewgit.Repo) (branch string, err error) {
	branch = git.GitQuiet("symbolic-ref", "--quiet", "--short", "HEAD")
	if branch == "" {
		err = ledgerdoc.Refuse("HEAD is detached: the ledger is keyed by branch")
	}
	return branch, err
}

// ledgerPath is branchLedgerPath for the branch checked out.
func ledgerPath(git reviewgit.Repo, phase string) (path string, err error) {
	branch, err := branchHere(git)
	if err == nil {
		path, err = branchLedgerPath(git, branch, phase)
	}
	return path, err
}

// branchLedgerPath is the file of the phase's ledger of branch, whatever is
// checked out. The pr phase keeps no ledger there; its lock and the working
// files of its steps go beside that path all the same.
func branchLedgerPath(git reviewgit.Repo, branch, phase string) (string, error) {
	common, err := git.Git("rev-parse", "--path-format=absolute", "--git-common-dir")
	return filepath.Join(common, "agtk-review-ledger", branch, phase+".json"), err
}

// setAside moves a lost ledger to path.lost-<time>, beside where it was.
func setAside(path string) error {
	if _, err := os.Stat(path); err != nil {
		return nil
	}
	return os.Rename(path, path+".lost-"+strings.ReplaceAll(reviewloop.Now(), ":", ""))
}
