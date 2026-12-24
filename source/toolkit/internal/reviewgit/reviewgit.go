// Package reviewgit is how the review loop and the triage checker read git:
// the git executable on PATH, run in the repository under review. A git call
// that fails is an *Error, which refuses the command that made it.
package reviewgit

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"
)

// Repo is the repository git runs in.
type Repo struct {
	// Dir is the repository's directory; empty is the process's own.
	Dir string
}

// Error is a git call that failed, naming the call and git's own complaint.
type Error struct{ msg string }

func (e *Error) Error() string { return e.msg }

// Refuses marks Error as a refusal of the command whose git call failed.
func (*Error) Refuses() {}

func failed(format string, args ...any) error {
	return &Error{msg: fmt.Sprintf(format, args...)}
}

// Git runs git in the repository and returns its output, trimmed. A git that
// fails is an *Error naming the call and git's own complaint.
func (r Repo) Git(args ...string) (string, error) {
	out, err := r.Run(nil, nil, args...)
	return strings.TrimSpace(string(out)), err
}

// Run is Git with env added to the process's environment and stdin as git's
// input, its output returned byte for byte.
func (r Repo) Run(env []string, stdin []byte, args ...string) ([]byte, error) {
	return r.run(context.Background(), env, stdin, args...)
}

// run is Run, with git ended and refused once ctx ends.
func (r Repo) run(ctx context.Context, env []string, stdin []byte, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "git", args...) // #nosec G204 -- every call site passes a fixed git subcommand; refs and paths are its arguments, never a program to run
	cmd.Dir = r.Dir
	cmd.Env = append(cmd.Environ(), env...)
	// A git that is asked to end removes its lock files; one that is killed leaves
	// them, and the next git refuses to run beside them.
	cmd.Cancel = func() error { return cmd.Process.Signal(syscall.SIGTERM) }
	// It is killed when it does not end by then. A child git leaves behind, such as
	// ssh or a credential helper, can hold its output open that long too:
	// ErrWaitDelay says so of a git that succeeded.
	cmd.WaitDelay = 5 * time.Second
	var stdout, stderr bytes.Buffer
	cmd.Stdin, cmd.Stdout, cmd.Stderr = bytes.NewReader(stdin), &stdout, &stderr
	if err := cmd.Run(); err != nil && !errors.Is(err, exec.ErrWaitDelay) {
		if ctx.Err() != nil {
			return nil, failed("git %s: the remote took longer than allowed", strings.Join(args, " "))
		}
		var exit *exec.ExitError
		if !errors.As(err, &exit) {
			return nil, failed("git %s: %v", strings.Join(args, " "), err)
		}
		return nil, failed("git %s: %s", strings.Join(args, " "), strings.TrimSpace(stderr.String()))
	}
	return stdout.Bytes(), nil
}

// GitQuiet runs git and returns its output, trimmed, whether or not it
// succeeded.
func (r Repo) GitQuiet(args ...string) string {
	cmd := exec.Command("git", args...) // #nosec G204 -- every call site passes a fixed git subcommand; refs and paths are its arguments, never a program to run
	cmd.Dir = r.Dir
	out, _ := cmd.Output()
	return strings.TrimSpace(string(out))
}

// Head is the commit HEAD names.
func (r Repo) Head() (string, error) {
	return r.Git("rev-parse", "HEAD")
}

// keptForRemotes holds the value of each variable KeepForRemotes was given, by
// its name.
var keptForRemotes sync.Map

// KeepForRemotes remembers, in memory, the value of each named environment
// variable that is set, for Network to hand to git once the process's
// environment no longer holds it. A credential can so be taken out of the
// environment every child inherits and still reach the git calls that need it.
func KeepForRemotes(names ...string) {
	for _, name := range names {
		if value, set := os.LookupEnv(name); set {
			keptForRemotes.Store(name, value)
		}
	}
}

// networkLimit and historyLimit are how long one git command may talk to a remote,
// so that a connection that went silent ends. The second is for a fetch of a whole
// history. Both count a transfer that is still under way: a slower one is ended.
const (
	networkLimit = 5 * time.Minute
	historyLimit = time.Hour
)

// Network is Git for a command that talks to a remote, which fails where git
// would otherwise wait for a password, and after networkLimit. Git is given the
// variables KeepForRemotes kept, except one the process's environment holds, whose
// value there wins.
func (r Repo) Network(args ...string) (string, error) {
	return r.network(networkLimit, args...)
}

func (r Repo) network(limit time.Duration, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	defer cancel()
	env := []string{"GIT_TERMINAL_PROMPT=0"}
	keptForRemotes.Range(func(name, value any) bool {
		if _, set := os.LookupEnv(name.(string)); !set {
			env = append(env, fmt.Sprintf("%s=%s", name, value))
		}
		return true
	})
	out, err := r.run(ctx, env, nil, args...)
	return strings.TrimSpace(string(out)), err
}

// RemoteHead is the commit branch is at on remote, and "" when remote answers
// that it has no such branch.
func (r Repo) RemoteHead(remote, branch string) (string, error) {
	out, err := r.Network("ls-remote", remote, "refs/heads/"+branch)
	sha, _, _ := strings.Cut(out, "\t")
	return sha, err
}

// FetchCommit brings commit sha and its history from remote, unless the
// repository has it.
func (r Repo) FetchCommit(remote, sha string) error {
	if r.ResolveCommit(sha) != "" {
		return nil
	}
	return r.fetch(networkLimit, remote, sha)
}

// CompleteHistory brings from remote the history a shallow clone leaves out. A
// clone that holds its whole history asks remote for nothing.
func (r Repo) CompleteHistory(remote string) error {
	shallow, err := r.Git("rev-parse", "--is-shallow-repository")
	if err != nil || shallow != "true" {
		return err
	}
	path, err := r.Git("rev-parse", "--path-format=absolute", "--git-path", "shallow")
	if err != nil {
		return err
	}
	// The file lists the commits whose parents were left out.
	cut, err := os.ReadFile(path) // #nosec G304 -- git's own list of the commits its history stops at
	if err != nil {
		return failed("read where this shallow clone's history stops: %v", err)
	}
	return r.fetch(historyLimit, append([]string{"--unshallow", remote}, strings.Fields(string(cut))...)...)
}

// fetch brings commits named by their id and moves no ref of the user's: the
// empty refmap keeps the remote-tracking refs as they are.
func (r Repo) fetch(limit time.Duration, args ...string) error {
	_, err := r.network(limit, append([]string{"fetch", "--no-tags", "--no-write-fetch-head", "--refmap="}, args...)...)
	return err
}

// Worktree returns the tracked changes, as status lines, and the untracked
// files, sorted.
func (r Repo) Worktree() ([]string, []string, error) {
	out, err := r.Git("status", "--porcelain", "--untracked-files=all")
	if err != nil {
		return nil, nil, err
	}
	changed, untracked := []string{}, []string{}
	for _, line := range SplitLines(out) {
		if strings.HasPrefix(line, "??") {
			untracked = append(untracked, line[min(3, len(line)):])
		} else {
			changed = append(changed, line)
		}
	}
	sort.Strings(untracked)
	return changed, untracked, nil
}

// IsAncestor reports whether commit a is in the history of commit b.
func (r Repo) IsAncestor(a, b string) bool {
	cmd := exec.Command("git", "merge-base", "--is-ancestor", "--end-of-options", a, b) // #nosec G204 -- a and b follow --end-of-options, so neither is read as an option
	cmd.Dir = r.Dir
	return cmd.Run() == nil
}

// CommitsBetween is the commits after before up to after, oldest first.
func (r Repo) CommitsBetween(before, after string) ([]string, error) {
	out, err := r.Git("rev-list", "--reverse", "--end-of-options", before+".."+after)
	if err != nil {
		return nil, err
	}
	return strings.Fields(out), nil
}

// Touched is the set of files commit changes.
func (r Repo) Touched(commit string) (map[string]bool, error) {
	out, err := r.Git("diff-tree", "--no-commit-id", "--name-only", "-r", "--root", commit)
	if err != nil {
		return nil, err
	}
	files := map[string]bool{}
	for _, line := range SplitLines(out) {
		files[line] = true
	}
	return files, nil
}

// ChangedSince is the set of files that differ between the commit base names
// and HEAD, named as written, and an error when base names no commit. `-z`
// leaves names unquoted, so a non-ASCII name or one holding a tab, quote or
// newline matches the path a citation spells. `--end-of-options` keeps a base
// that reads as an option from being taken as one.
func (r Repo) ChangedSince(base string) (map[string]bool, error) {
	out, err := r.Git("diff", "--name-only", "-z", "--end-of-options", base+"^{commit}..HEAD")
	if err != nil {
		return nil, err
	}
	files := map[string]bool{}
	for _, name := range strings.Split(out, "\x00") {
		if name != "" {
			files[name] = true
		}
	}
	return files, nil
}

// ResolveCommit is the full sha of the commit ref names, or "" when it names
// none.
func (r Repo) ResolveCommit(ref string) string {
	return r.GitQuiet("rev-parse", "--verify", "--quiet", ref+"^{commit}")
}

// FileAt is what path holds at commit, and false when commit has no such file.
// commit is HEAD or a full sha, never text a report supplies.
func (r Repo) FileAt(commit, path string) ([]byte, bool) {
	cmd := exec.Command("git", "show", commit+":"+path) // #nosec G204 -- the commit: prefix makes the cited path an object name, so it cannot be read as an option
	cmd.Dir = r.Dir
	out, err := cmd.Output()
	return out, err == nil
}

// LineCommits is the commits that last wrote lines start to end of path as it
// stands at commit, a line moved within the file staying with the commit that
// wrote it. It is empty when commit names no commit, or one with no such file or
// line: the lines are a reviewer's claim, and one git cannot place was written by
// no commit. Blame is given the sha commit resolves to, since it would read an
// option in commit's place, and `--output` empties the file it names.
//
// No commit is ignored, whatever blame.ignoreRevsFile lists. Git reads that file
// before it can be told not to, and fails every blame where there is no such
// file, so a blame that failed is made again under no configuration: every fix
// would otherwise read as nobody's.
func (r Repo) LineCommits(commit, path string, start, end int64) map[string]bool {
	commits := map[string]bool{}
	sha := r.ResolveCommit(commit)
	if sha == "" {
		return commits
	}
	blame := func(env ...string) (string, error) {
		cmd := exec.Command("git", "blame", "--ignore-revs-file=", "--porcelain", "-M", fmt.Sprintf("-L%d,%d", start, end), sha, "--", path) // #nosec G204 -- the commit is a resolved sha and the path follows --, so neither is read as an option
		cmd.Dir, cmd.Env = r.Dir, append(os.Environ(), env...)
		out, err := cmd.Output()
		return string(out), err
	}
	out, err := blame()
	if err != nil {
		if env, done, bareErr := r.unconfigured(); bareErr == nil {
			out, _ = blame(env...)
			done()
		}
	}
	for _, line := range SplitLines(out) {
		if m := blamed.FindStringSubmatch(line); m != nil {
			commits[m[1]] = true
		}
	}
	return commits
}

// unconfigured is the environment in which git reads this repository's objects
// under no configuration, the repository's own included: git takes a
// configuration from a file and has no way to leave one out, so the objects are
// read from an empty repository. done removes it.
func (r Repo) unconfigured() (env []string, done func(), err error) {
	objects, err := r.Git("rev-parse", "--path-format=absolute", "--git-path", "objects")
	if err != nil {
		return nil, nil, err
	}
	format, err := r.Git("rev-parse", "--show-object-format")
	if err != nil {
		return nil, nil, err
	}
	dir, err := os.MkdirTemp("", "agtk-blame-")
	if err != nil {
		return nil, nil, err
	}
	done = func() { _ = os.RemoveAll(dir) }
	if _, err := r.Git("-c", "init.templateDir=", "init", "--quiet", "--bare", "--object-format="+format, dir); err != nil {
		done()
		return nil, nil, err
	}
	return []string{"GIT_CONFIG_GLOBAL=" + os.DevNull, "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_COUNT=0", "GIT_DIR=" + dir, "GIT_OBJECT_DIRECTORY=" + objects}, done, nil
}

// blamed is the line git blame --porcelain opens each blamed line with. The
// blamed text itself starts with a tab, so none of it is read as one.
var blamed = regexp.MustCompile(`^([0-9a-f]{40,64}) [0-9]+ [0-9]+`)

// SplitLines splits text at each line break, a carriage return included.
func SplitLines(text string) []string {
	if text == "" {
		return nil
	}
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	return strings.Split(strings.TrimSuffix(text, "\n"), "\n")
}
