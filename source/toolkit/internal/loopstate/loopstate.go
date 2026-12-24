// Package loopstate keeps the state of each pull request's review loop on one
// git branch of the shared remote, so every clone of the repository reads the
// same state. What the state holds is the caller's: this package carries bytes.
//
// Git runs through reviewgit. The user's worktree, index, HEAD, FETCH_HEAD and
// branches stay as they are; git may keep a remote-tracking ref of Branch, as it
// does for any branch it pushes.
package loopstate

import (
	"bytes"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/pedromvgomes/agentic-toolkit/internal/reviewgit"
)

const (
	// Branch is the branch the state is kept on.
	Branch = "agtk-state"
	// Remote is the git remote that holds Branch.
	Remote = "origin"

	stateRef = "refs/heads/" + Branch
	// attempts is how many pushes one Write makes while other loops keep
	// writing first.
	attempts = 5
)

// Error is shared state that could not be read or saved.
type Error struct {
	msg string
	err error
}

func (e *Error) Error() string { return e.msg }

// Unwrap is the error this one reports, nil when it reports none.
func (e *Error) Unwrap() error { return e.err }

// Refuses marks Error as a refusal of the command that needed the state.
func (*Error) Refuses() {}

// ErrMoved is what a Write matches, by errors.Is, when the branch's state on
// the remote is not the state this Store last read or saved.
var ErrMoved error = &Error{msg: "another machine moved this review loop on"}

func refuse(err error, format string, args ...any) error {
	return &Error{msg: fmt.Sprintf(format, args...) + ": " + err.Error(), err: err}
}

// Store is the shared state as one command sees it, for one branch. It
// remembers what it last read or saved, which is what a Write may replace.
type Store struct {
	repo   reviewgit.Repo
	remote string
	// branch is the branch last read, empty before any Read.
	branch string
	// tip is the state branch's commit, empty when the remote has no such
	// branch.
	tip string
	// blob is the object holding branch's state at tip, empty when there is
	// none.
	blob string
}

// Open is the shared state of repo's remote. It reads nothing.
func Open(repo reviewgit.Repo) *Store {
	return &Store{repo: repo, remote: Remote}
}

// Name is where branch's state is kept, as git show takes it once Branch is
// fetched.
func Name(branch string) string { return Branch + ":" + Path(branch) }

// Read is branch's state on the remote, and false when it has none. State that
// could not be read is an error, never false.
func (s *Store) Read(branch string) ([]byte, bool, error) {
	data, found, err := s.read(branch)
	if err != nil {
		return nil, false, refuse(err, "the shared review-loop state could not be read")
	}
	return data, found, nil
}

func (s *Store) read(branch string) (data []byte, found bool, err error) {
	tip, err := s.remoteTip()
	if err != nil {
		return
	}
	blob, err := s.blobAt(tip, Path(branch))
	if err != nil {
		return
	}
	if blob != "" {
		if data, err = s.repo.Run(nil, nil, "cat-file", "blob", blob); err != nil {
			return
		}
	}
	s.branch, s.tip, s.blob = branch, tip, blob
	return data, blob != "", nil
}

// Write saves data as branch's state, replacing only what this Store last read
// or saved: state another machine wrote since is an ErrMoved and stays.
func (s *Store) Write(branch string, data []byte) error {
	if err := s.write(branch, data); err != nil {
		return refuse(err, "the review-loop state was not saved")
	}
	return nil
}

func (s *Store) write(branch string, data []byte) error {
	if s.branch != branch {
		return fmt.Errorf("the state of %q is written before it was read", branch)
	}
	out, err := s.repo.Run(nil, data, "hash-object", "-w", "--stdin")
	if err != nil {
		return err
	}
	blob := strings.TrimSpace(string(out))
	if blob == s.blob {
		return nil
	}
	for range attempts {
		commit, err := s.commit(blob)
		if err != nil {
			return err
		}
		saved, err := s.push(commit)
		if err != nil {
			return err
		}
		if saved {
			s.tip, s.blob = commit, blob
			return nil
		}
	}
	return fmt.Errorf("other review loops wrote first %d times in a row", attempts)
}

// push offers commit as the state branch's next tip and reports whether the
// remote has it. False with no error is another loop's write having come first,
// with tip moved on to it. Git's exit code alone says a push succeeded, and a
// push that failed may still have landed, so what the remote holds decides.
func (s *Store) push(commit string) (saved bool, err error) {
	pushErr := s.offer(commit)
	if pushErr == nil {
		return true, nil
	}
	tip, err := s.remoteTip()
	if err != nil {
		return saved, errors.Join(pushErr, err)
	}
	if s.repo.IsAncestor(commit, tip) {
		return true, nil
	}
	return false, s.moveOn(tip, pushErr)
}

// moveOn takes tip as the state branch's, after pushErr, so the write can be
// made again on it. It is an error when the branch has not moved, when what it
// holds cannot be read, and when this branch's state on it is another's write.
func (s *Store) moveOn(tip string, pushErr error) error {
	if tip == s.tip {
		return pushErr
	}
	blob, err := s.blobAt(tip, Path(s.branch))
	if err != nil {
		return err
	}
	if blob != s.blob {
		return ErrMoved
	}
	s.tip = tip
	return nil
}

// offer pushes commit to the state branch if that is still at tip.
func (s *Store) offer(commit string) error {
	_, err := s.repo.Network("push", "--no-verify", "--no-follow-tags", "--recurse-submodules=no",
		"--force-with-lease="+stateRef+":"+s.tip, s.remote, commit+":"+stateRef)
	return err
}

// commit is a new commit on tip that sets the branch's state to blob. One that
// creates the state also removes the state of branches the remote has dropped.
func (s *Store) commit(blob string) (commit string, err error) {
	dir, err := os.MkdirTemp("", "agtk-loopstate-")
	if err != nil {
		return
	}
	defer func() { _ = os.RemoveAll(dir) }()
	index := []string{"GIT_INDEX_FILE=" + filepath.Join(dir, "index")}

	base, parent := "--empty", []string(nil)
	if s.tip != "" {
		base, parent = s.tip, []string{"-p", s.tip}
	}
	if _, err = s.repo.Run(index, nil, "read-tree", base); err != nil {
		return
	}
	if _, err = s.repo.Run(index, s.changes(blob), "update-index", "-z", "--index-info"); err != nil {
		return
	}
	tree, err := s.repo.Run(index, nil, "write-tree")
	if err != nil {
		return
	}
	message := "chore(loop): save the review loop of " + s.branch + " [skip ci]"
	return s.repo.Git(append([]string{"commit-tree", strings.TrimSpace(string(tree)), "-m", message}, parent...)...)
}

// changes is the commit's changes to tip, as git update-index -z --index-info
// reads them.
func (s *Store) changes(blob string) []byte {
	var b bytes.Buffer
	if s.blob == "" && s.tip != "" {
		for _, path := range s.stale() {
			fmt.Fprintf(&b, "0 %s\t%s\x00", strings.Repeat("0", len(blob)), path)
		}
	}
	fmt.Fprintf(&b, "100644 %s\t%s\x00", blob, Path(s.branch))
	return b.Bytes()
}

// stale is the state files at tip whose branch the remote does not have. It is
// empty when either cannot be listed: a branch nobody could list is not a
// branch that is gone. The branches are listed after tip was read, so a loop
// that started since is not taken for a stale one.
func (s *Store) stale() []string {
	files, filesErr := s.repo.Run(nil, nil, "ls-tree", "-r", "-z", "--name-only", "--full-tree", s.tip)
	heads, headsErr := s.repo.Network("ls-remote", "--heads", s.remote)
	if filesErr != nil || headsErr != nil {
		return nil
	}
	live := map[string]bool{Path(s.branch): true}
	for line := range strings.SplitSeq(heads, "\n") {
		_, ref, _ := strings.Cut(line, "\t")
		live[Path(strings.TrimPrefix(ref, "refs/heads/"))] = true
	}
	var stale []string
	for path := range strings.SplitSeq(string(files), "\x00") {
		if isState(path) && !live[path] {
			stale = append(stale, path)
		}
	}
	return stale
}

// remoteTip is the state branch's commit on the remote, its objects fetched,
// and empty when the remote answers that it has no such branch.
//
// The fetch goes to a ref of its own, because worktrees share refs and two may
// fetch at once. It names no depth: that would make the repository shallow.
func (s *Store) remoteTip() (tip string, err error) {
	ref := "refs/agtk/loopstate-" + rand.Text()
	defer s.repo.GitQuiet("update-ref", "-d", ref)
	// The empty refmap keeps git from updating the user's remote-tracking ref.
	_, fetchErr := s.repo.Network("fetch", "--no-tags", "--no-write-fetch-head", "--refmap=", s.remote, "+"+stateRef+":"+ref)
	if fetchErr == nil {
		return s.repo.Git("rev-parse", "--verify", ref)
	}
	listed, err := s.repo.Network("ls-remote", s.remote, stateRef)
	if err == nil && listed != "" {
		err = fetchErr
	}
	return
}

// blobAt is the object holding path at commit, and empty when commit has no
// such file or is itself empty.
func (s *Store) blobAt(commit, path string) (string, error) {
	if commit == "" {
		return "", nil
	}
	out, err := s.repo.Git("ls-tree", "--full-tree", commit, "--", path)
	if out == "" {
		return "", err
	}
	return strings.Fields(out)[2], nil // <mode> <type> <object>	<path>
}

const (
	stateDir  = "loops/"
	stateFile = "/pr.json"
)

// Path is the file of Branch that holds branch's state.
func Path(branch string) string { return stateDir + branch + stateFile }

func isState(path string) bool {
	return strings.HasPrefix(path, stateDir) && strings.HasSuffix(path, stateFile)
}
