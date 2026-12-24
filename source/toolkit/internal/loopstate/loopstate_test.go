package loopstate

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/pedromvgomes/agentic-toolkit/internal/reviewgit"
)

// TestMain keeps the machine's git configuration out of every test, and git's
// background maintenance out of the directories a test removes when it ends.
// Git's own directory leads PATH because macOS's /usr/bin/git is a launcher
// that costs more than most of the calls made here.
func TestMain(m *testing.M) {
	execPath, err := exec.Command("git", "--exec-path").Output()
	if err != nil {
		panic(err)
	}
	for key, value := range map[string]string{
		"PATH":              strings.TrimSpace(string(execPath)) + string(os.PathListSeparator) + os.Getenv("PATH"),
		"GIT_CONFIG_GLOBAL": os.DevNull, "GIT_CONFIG_NOSYSTEM": "1",
		"GIT_CONFIG_COUNT": "1", "GIT_CONFIG_KEY_0": "maintenance.auto", "GIT_CONFIG_VALUE_0": "false",
	} {
		if err := os.Setenv(key, value); err != nil {
			panic(err)
		}
	}
	os.Exit(m.Run())
}

func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func writeFile(t *testing.T, path, body string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), mode); err != nil {
		t.Fatal(err)
	}
}

// newRemote is a bare repository whose main holds two commits.
func newRemote(t *testing.T) string {
	t.Helper()
	remote := filepath.Join(t.TempDir(), "remote.git")
	git(t, "", "init", "--quiet", "--bare", "-b", "main", remote)
	git(t, remote, "config", "user.name", "remote")
	git(t, remote, "config", "user.email", "remote@test")
	dir := clone(t, remote)
	git(t, dir, "commit", "--quiet", "--allow-empty", "-m", "one")
	writeFile(t, filepath.Join(dir, "sub", "a.txt"), "a\n", 0o600)
	git(t, dir, "add", "-A")
	git(t, dir, "commit", "--quiet", "-m", "two")
	git(t, dir, "push", "--quiet", "origin", "HEAD:refs/heads/main")
	return remote
}

func clone(t *testing.T, remote string, options ...string) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "clone")
	git(t, "", append(append([]string{"clone", "--quiet"}, options...), "file://"+remote, dir)...)
	git(t, dir, "config", "user.name", "t")
	git(t, dir, "config", "user.email", "t@test")
	return dir
}

func open(dir string) *Store { return Open(reviewgit.Repo{Dir: dir}) }

// hook installs a shell script as the remote's hook of that name.
func hook(t *testing.T, repo, name, script string) {
	t.Helper()
	writeFile(t, filepath.Join(repo, "hooks", name), "#!/bin/sh\n"+script+"\n", 0o700)
}

func wantRead(t *testing.T, s *Store, branch, want string) {
	t.Helper()
	data, found, err := s.Read(branch)
	if err != nil || !found || string(data) != want {
		t.Fatalf("Read(%q) = %q, %v, %v; want %q", branch, data, found, err, want)
	}
}

func wantAbsent(t *testing.T, s *Store, branch string) {
	t.Helper()
	data, found, err := s.Read(branch)
	if err != nil || found || data != nil {
		t.Fatalf("Read(%q) = %q, %v, %v; want nothing there", branch, data, found, err)
	}
}

func mustWrite(t *testing.T, s *Store, branch, data string) {
	t.Helper()
	if err := s.Write(branch, []byte(data)); err != nil {
		t.Fatalf("Write(%q, %q): %v", branch, data, err)
	}
}

// save reads branch's state in a new Store and replaces it.
func save(t *testing.T, dir, branch, data string) {
	t.Helper()
	s := open(dir)
	if _, _, err := s.Read(branch); err != nil {
		t.Fatal(err)
	}
	mustWrite(t, s, branch, data)
}

// wantRefusal checks err refuses the calling command and names each of parts.
func wantRefusal(t *testing.T, err error, parts ...string) {
	t.Helper()
	var refusal interface {
		error
		Refuses()
	}
	if !errors.As(err, &refusal) {
		t.Fatalf("err = %v, want a refusal", err)
	}
	for _, part := range parts {
		if !strings.Contains(refusal.Error(), part) {
			t.Errorf("err = %v, want it to hold %q", err, part)
		}
	}
}

func commits(t *testing.T, remote string) string {
	t.Helper()
	return git(t, remote, "rev-list", "--count", Branch)
}

func stateFiles(t *testing.T, remote string) string {
	t.Helper()
	return strings.TrimSuffix(strings.ReplaceAll(git(t, remote, "ls-tree", "-r", "-z", "--name-only", Branch), "\x00", " "), " ")
}

func TestEveryCloneReadsTheSameState(t *testing.T) {
	t.Parallel()
	remote := newRemote(t)
	a, b := clone(t, remote), clone(t, remote)
	const state = "  {\"round\": 1}\r\n\n"
	wantAbsent(t, open(b), "feat/x")
	save(t, a, "feat/x", state)
	wantRead(t, open(a), "feat/x", state)
	wantRead(t, open(b), "feat/x", state)
	wantAbsent(t, open(b), "feat")

	save(t, b, "feat/x", "")
	wantRead(t, open(a), "feat/x", "")
}

func TestTheFirstWriteCreatesABranchOfItsOwn(t *testing.T) {
	t.Parallel()
	remote := newRemote(t)
	save(t, clone(t, remote), "feat/x", "1")
	if got := commits(t, remote); got != "1" {
		t.Errorf("the state branch has %s commits, want 1", got)
	}
	if got := stateFiles(t, remote); got != "loops/feat/x/pr.json" {
		t.Errorf("the state branch holds %q", got)
	}
	if got := git(t, remote, "log", "-1", "--format=%B", Branch); got != "chore(loop): save the review loop of feat/x [skip ci]" {
		t.Errorf("commit message = %q", got)
	}
}

func TestAStoreUsesTheRemoteItNames(t *testing.T) {
	t.Parallel()
	remote := newRemote(t)
	dir := clone(t, remote, "--origin", "upstream")
	s := open(dir)
	s.remote = "upstream"
	wantAbsent(t, s, "feat")
	mustWrite(t, s, "feat", "1")
	wantRead(t, s, "feat", "1")
}

func TestAStaleWriteIsRefusedAndTheFirstStays(t *testing.T) {
	t.Parallel()
	for _, existing := range []bool{false, true} {
		t.Run(fmt.Sprintf("state existing %v", existing), func(t *testing.T) {
			t.Parallel()
			remote := newRemote(t)
			a, b := clone(t, remote), clone(t, remote)
			if existing {
				save(t, a, "feat", "0")
			}
			stale := open(b)
			if _, _, err := stale.Read("feat"); err != nil {
				t.Fatal(err)
			}
			save(t, a, "feat", "first")
			err := stale.Write("feat", []byte("second"))
			if !errors.Is(err, ErrMoved) {
				t.Fatalf("err = %v, want ErrMoved", err)
			}
			wantRefusal(t, err, "not saved", "another machine moved this review loop on")
			wantRead(t, open(b), "feat", "first")
		})
	}
}

func TestAWriteOverRemovedStateIsRefused(t *testing.T) {
	t.Parallel()
	remote := newRemote(t)
	dir := clone(t, remote)
	save(t, dir, "feat", "1")
	s := open(dir)
	wantRead(t, s, "feat", "1")
	git(t, remote, "update-ref", "-d", stateRef)
	if err := s.Write("feat", []byte("2")); !errors.Is(err, ErrMoved) {
		t.Fatalf("err = %v, want ErrMoved", err)
	}
	wantAbsent(t, open(dir), "feat")
}

func TestLoopsOfDifferentBranchesWritingAtOnceBothLand(t *testing.T) {
	t.Parallel()
	remote := newRemote(t)
	stores := map[string]*Store{"feat/a": open(clone(t, remote)), "feat/b": open(clone(t, remote))}
	for branch, s := range stores {
		git(t, remote, "branch", branch, "main")
		wantAbsent(t, s, branch)
	}
	var wg sync.WaitGroup
	for branch, s := range stores {
		wg.Go(func() {
			if err := s.Write(branch, []byte(branch)); err != nil {
				t.Errorf("Write(%q): %v", branch, err)
			}
		})
	}
	wg.Wait()
	for branch := range stores {
		wantRead(t, open(clone(t, remote)), branch, branch)
	}
	if got := commits(t, remote); got != "2" {
		t.Errorf("the state branch has %s commits, want 2", got)
	}
}

func TestAStoreWritesAgainOnItsOwnLastWrite(t *testing.T) {
	t.Parallel()
	remote := newRemote(t)
	dir := clone(t, remote)
	s := open(dir)
	wantAbsent(t, s, "feat")
	for _, data := range []string{"1", "2", "2", "3"} {
		mustWrite(t, s, "feat", data)
		if tip := git(t, remote, "rev-parse", Branch); s.tip != tip {
			t.Fatalf("after writing %q the next write leases on %s, and the remote is at %s", data, s.tip, tip)
		}
	}
	wantRead(t, open(dir), "feat", "3")
	if got := commits(t, remote); got != "3" {
		t.Errorf("the state branch has %s commits, want one per change", got)
	}
}

func TestAWriteNeedsAReadOfItsBranch(t *testing.T) {
	t.Parallel()
	remote := newRemote(t)
	s := open(clone(t, remote))
	wantRefusal(t, s.Write("feat", []byte("1")), `the state of "feat" is written before it was read`)
	wantAbsent(t, s, "other")
	wantRefusal(t, s.Write("feat", []byte("1")), "before it was read")
	wantAbsent(t, s, "feat")
}

func TestARefusedPushReturnsGitsComplaintOnce(t *testing.T) {
	t.Parallel()
	remote := newRemote(t)
	s := open(clone(t, remote))
	wantAbsent(t, s, "feat")
	hook(t, remote, "pre-receive", "echo try >>tries; echo the state branch is protected >&2; exit 1")
	err := s.Write("feat", []byte("1"))
	wantRefusal(t, err, "not saved", "the state branch is protected")
	if errors.Is(err, ErrMoved) {
		t.Errorf("err = %v, which reads as another machine's write", err)
	}
	if tries, _ := os.ReadFile(filepath.Join(remote, "tries")); string(tries) != "try\n" {
		t.Errorf("tries = %q, want one", tries)
	}
	wantAbsent(t, s, "feat")
}

// The remote's update hook takes the pushed commit itself and then refuses the
// push, so git reports a failure for a commit that landed.
func TestAPushThatLandedAndReportedFailureIsSaved(t *testing.T) {
	t.Parallel()
	for name, landed := range map[string]string{
		"as the tip":            `git update-ref "$1" "$3"`,
		"under another's write": `git update-ref "$1" "$(git commit-tree -p "$3" -m other "$3^{tree}")"`,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			remote := newRemote(t)
			dir := clone(t, remote)
			s := open(dir)
			wantAbsent(t, s, "feat")
			hook(t, remote, "update", landed+"; exit 1")
			mustWrite(t, s, "feat", "1")
			if err := os.Remove(filepath.Join(remote, "hooks", "update")); err != nil {
				t.Fatal(err)
			}
			mustWrite(t, s, "feat", "2")
			wantRead(t, open(dir), "feat", "2")
		})
	}
}

// The remote's update hook commits to the state branch before each of the
// first wins pushes, so each of those loses to another write.
func TestAWriteOutrunByOtherLoopsIsReappliedFiveTimes(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		wins  int
		saved bool
		tries int
	}{{4, true, 5}, {5, false, 5}} {
		t.Run(fmt.Sprintf("%d other writes", c.wins), func(t *testing.T) {
			t.Parallel()
			remote := newRemote(t)
			dir := clone(t, remote)
			save(t, dir, "feat", "1")
			s := open(dir)
			wantRead(t, s, "feat", "1")
			hook(t, remote, "update", fmt.Sprintf(`echo try >>tries
[ "$(grep -c try tries)" -gt %d ] || git update-ref "$1" "$(git commit-tree -p "$2" -m other "$2^{tree}")"`, c.wins))
			err := s.Write("feat", []byte("2"))
			want := "2"
			if !c.saved {
				want = "1"
				wantRefusal(t, err, "not saved", "other review loops wrote first 5 times in a row")
			} else if err != nil {
				t.Fatal(err)
			}
			tries, _ := os.ReadFile(filepath.Join(remote, "tries"))
			if got := strings.Count(string(tries), "try"); got != c.tries {
				t.Errorf("%d pushes, want %d", got, c.tries)
			}
			wantRead(t, open(dir), "feat", want)
		})
	}
}

func TestAnUnreachableRemoteIsAnErrorAndNeverAbsentState(t *testing.T) {
	t.Parallel()
	remote := newRemote(t)
	s := open(clone(t, remote))
	wantAbsent(t, s, "feat")
	if err := os.Rename(remote, remote+".gone"); err != nil {
		t.Fatal(err)
	}
	_, found, err := s.Read("feat")
	wantRefusal(t, err, "the shared review-loop state could not be read")
	if found {
		t.Error("an unreachable remote reads as found")
	}
	wantRefusal(t, s.Write("feat", []byte("1")), "not saved", "git push", "git ls-remote")
}

func TestTheRemoteIsNeverWaitedOnForAPassword(t *testing.T) {
	t.Parallel()
	dir := clone(t, newRemote(t))
	seen := filepath.Join(t.TempDir(), "seen")
	git(t, dir, "config", "core.sshCommand", `echo "prompt=$GIT_TERMINAL_PROMPT" >>'`+seen+`'; false`)
	git(t, dir, "config", "remote.origin.url", "ssh://host.invalid/repo.git")
	_, _, err := open(dir).Read("feat")
	wantRefusal(t, err, "could not be read")
	if got, _ := os.ReadFile(seen); strings.ReplaceAll(string(got), "prompt=0\n", "") != "" || len(got) == 0 {
		t.Errorf("the remote was reached with %q", got)
	}
}

// A ref named refs/agtk leaves no room for one under it, so the fetch fails
// while the remote still lists the branch.
func TestABranchThatIsListedButNotFetchedIsAnError(t *testing.T) {
	t.Parallel()
	remote := newRemote(t)
	dir := clone(t, remote)
	save(t, dir, "feat", "1")
	git(t, dir, "update-ref", "refs/agtk", "HEAD")
	_, _, err := open(dir).Read("feat")
	wantRefusal(t, err, "could not be read", "git fetch")
}

func TestARefusedPushNamesTheRemoteAndNotItsURL(t *testing.T) {
	t.Parallel()
	remote := newRemote(t)
	s := open(clone(t, remote))
	wantAbsent(t, s, "feat")
	hook(t, remote, "pre-receive", "exit 1")
	err := s.Write("feat", []byte("1"))
	command, _, _ := strings.Cut(fmt.Sprint(err), "\n")
	if !strings.Contains(command, " origin ") || strings.Contains(command, remote) {
		t.Errorf("err = %v, want the push to name origin and no URL", err)
	}
}

// failing puts a git on PATH that fails every call of one subcommand while the
// file it returns exists, and is the real git otherwise.
func failing(t *testing.T, subcommand string) (armed string) {
	t.Helper()
	real, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	armed = filepath.Join(dir, "armed")
	writeFile(t, filepath.Join(dir, "git"), fmt.Sprintf(`#!/bin/sh
if [ -e '%s' ]; then
	for arg; do
		[ "$arg" = %s ] && { echo "broken %s" >&2; exit 1; }
	done
fi
exec '%s' "$@"
`, armed, subcommand, subcommand, real), 0o700)
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return armed
}

func TestAGitFailureInAReadIsNeverAbsentState(t *testing.T) {
	dir := clone(t, newRemote(t))
	save(t, dir, "feat", "1")
	for _, subcommand := range []string{"rev-parse", "ls-tree", "cat-file"} {
		t.Run(subcommand, func(t *testing.T) {
			writeFile(t, failing(t, subcommand), "", 0o600)
			_, found, err := open(dir).Read("feat")
			wantRefusal(t, err, "could not be read", "broken "+subcommand)
			if found {
				t.Error("a failed read reads as found")
			}
		})
	}
}

func TestAGitFailureInAWriteSavesNothing(t *testing.T) {
	dir := clone(t, newRemote(t))
	save(t, dir, "feat", "1")
	for _, subcommand := range []string{"hash-object", "read-tree", "update-index", "write-tree", "commit-tree", "get-url"} {
		t.Run(subcommand, func(t *testing.T) {
			s := open(dir)
			wantRead(t, s, "feat", "1")
			armed := failing(t, subcommand)
			writeFile(t, armed, "", 0o600)
			wantRefusal(t, s.Write("feat", []byte("2")), "not saved", "broken "+subcommand)
			if err := os.Remove(armed); err != nil {
				t.Fatal(err)
			}
			wantRead(t, open(dir), "feat", "1")
		})
	}
}

func TestAMovedTipThatCannotBeReadIsNotOverwritten(t *testing.T) {
	remote := newRemote(t)
	dir := clone(t, remote)
	save(t, dir, "feat", "1")
	s := open(dir)
	wantRead(t, s, "feat", "1")
	save(t, clone(t, remote), "feat", "2")
	armed := failing(t, "ls-tree")
	writeFile(t, armed, "", 0o600)
	err := s.Write("feat", []byte("3"))
	wantRefusal(t, err, "not saved", "broken ls-tree")
	if errors.Is(err, ErrMoved) {
		t.Errorf("err = %v, which claims to know what the remote holds", err)
	}
	if err := os.Remove(armed); err != nil {
		t.Fatal(err)
	}
	wantRead(t, open(dir), "feat", "2")
}

func TestAWriteWithNowhereToBuildItsIndexIsRefused(t *testing.T) {
	s := open(clone(t, newRemote(t)))
	wantAbsent(t, s, "feat")
	t.Setenv("TMPDIR", filepath.Join(t.TempDir(), "none"))
	wantRefusal(t, s.Write("feat", []byte("1")), "not saved", "no such file or directory")
}

// snapshot is everything in the clone that is the user's: each ref, and each
// file git keeps the index, HEAD and the last fetch in, and the worktree.
func snapshot(t *testing.T, dir string) string {
	t.Helper()
	var b strings.Builder
	b.WriteString(git(t, dir, "for-each-ref"))
	for _, name := range []string{".git/index", ".git/HEAD", ".git/FETCH_HEAD", ".git/config", "staged.txt", "sub/a.txt", "untracked.txt"} {
		body, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		fmt.Fprintf(&b, "\n%s\n%s", name, body)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	fmt.Fprintf(&b, "\n%v", entries)
	return b.String()
}

func TestTheUsersRepositoryIsLeftAsItIs(t *testing.T) {
	t.Parallel()
	remote := newRemote(t)
	dir := clone(t, remote)
	git(t, dir, "fetch", "--quiet")
	writeFile(t, filepath.Join(dir, "staged.txt"), "staged\n", 0o600)
	git(t, dir, "add", "staged.txt")
	writeFile(t, filepath.Join(dir, "sub", "a.txt"), "edited\n", 0o600)
	writeFile(t, filepath.Join(dir, "untracked.txt"), "untracked\n", 0o600)
	hook(t, filepath.Join(dir, ".git"), "pre-push", "touch '"+filepath.Join(dir, "pre-push-ran")+"'; exit 1")
	before := snapshot(t, dir)

	// A directory below the root is where a relative path would go wrong.
	s := open(filepath.Join(dir, "sub"))
	wantAbsent(t, s, "feat")
	mustWrite(t, s, "feat", "1")
	mustWrite(t, s, "feat", "2")
	git(t, remote, "tag", "on-the-state-branch", Branch)
	wantRead(t, open(filepath.Join(dir, "sub")), "feat", "2")

	if after := snapshot(t, dir); after != before {
		t.Errorf("the clone changed\nbefore:\n%s\nafter:\n%s", before, after)
	}
	if got := stateFiles(t, remote); got != "loops/feat/pr.json" {
		t.Errorf("the state branch holds %q", got)
	}
}

func TestAShallowCloneSharesStateAndACompleteOneStaysComplete(t *testing.T) {
	t.Parallel()
	remote := newRemote(t)
	whole, shallow := clone(t, remote), clone(t, remote, "--depth=1")
	save(t, whole, "feat", "1")
	save(t, shallow, "feat", "2")
	save(t, whole, "feat", "3")
	wantRead(t, open(shallow), "feat", "3")
	for dir, want := range map[string]string{whole: "false", shallow: "true"} {
		if got := git(t, dir, "rev-parse", "--is-shallow-repository"); got != want {
			t.Errorf("shallow = %s, want %s", got, want)
		}
	}
	if got := git(t, shallow, "rev-list", "--count", "HEAD"); got != "1" {
		t.Errorf("the shallow clone's branch has %s commits, want 1", got)
	}
}

func TestCreatingStateRemovesTheStateOfBranchesTheRemoteDropped(t *testing.T) {
	t.Parallel()
	remote := newRemote(t)
	dir := clone(t, remote)
	for _, branch := range []string{"feat/live", "corre\u00e7\u00e3o/viva"} {
		git(t, remote, "branch", branch, "main")
		save(t, dir, branch, branch)
	}
	mine := open(dir)
	wantAbsent(t, mine, "feat/mine")
	mustWrite(t, mine, "feat/mine", "1")

	// Files no loop wrote, and the state of two branches nobody has.
	work := clone(t, remote, "--branch", Branch)
	for _, path := range []string{"README", "loops/notes.txt", "other/gone/pr.json", "loops/feat/gone/pr.json", "loops/corre\u00e7\u00e3o/morta/pr.json"} {
		writeFile(t, filepath.Join(work, filepath.FromSlash(path)), "x", 0o600)
	}
	git(t, work, "add", "-A")
	git(t, work, "commit", "--quiet", "-m", "more")
	git(t, work, "push", "--quiet", "origin", Branch)

	// feat/mine is on no remote branch either, and changing it removes nothing.
	save(t, dir, "feat/mine", "2")
	if got := stateFiles(t, remote); !strings.Contains(got, "loops/feat/gone/pr.json") {
		t.Errorf("a change to existing state removed files, leaving %q", got)
	}

	git(t, remote, "branch", "feat/mine", "main")
	save(t, dir, "feat/new", "1")
	want := "README loops/corre\u00e7\u00e3o/viva/pr.json loops/feat/live/pr.json loops/feat/mine/pr.json loops/feat/new/pr.json loops/notes.txt other/gone/pr.json"
	if got := stateFiles(t, remote); got != want {
		t.Errorf("the state branch holds\n%s\nwant\n%s", got, want)
	}
	wantRead(t, open(dir), "corre\u00e7\u00e3o/viva", "corre\u00e7\u00e3o/viva")
}

// Pushes go to pushurl, so the write lands while the branches cannot be listed.
func TestNoStateIsRemovedWhenTheBranchesCannotBeListed(t *testing.T) {
	t.Parallel()
	remote := newRemote(t)
	dir := clone(t, remote)
	save(t, dir, "feat/gone", "1")
	s := open(dir)
	wantAbsent(t, s, "feat/new")
	git(t, dir, "config", "remote.origin.pushurl", "file://"+remote)
	git(t, dir, "config", "remote.origin.url", "file://"+remote+".gone")
	mustWrite(t, s, "feat/new", "1")
	if got := stateFiles(t, remote); got != "loops/feat/gone/pr.json loops/feat/new/pr.json" {
		t.Errorf("the state branch holds %q", got)
	}
}
