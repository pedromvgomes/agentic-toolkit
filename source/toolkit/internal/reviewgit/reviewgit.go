// Package reviewgit is how the review loop and the triage checker read git:
// the git executable on PATH, run in the repository under review. A git call
// that fails is an *Error, which refuses the command that made it.
package reviewgit

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"sort"
	"strings"
	"sync"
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
	cmd := exec.Command("git", args...) // #nosec G204 -- every call site passes a fixed git subcommand; refs and paths are its arguments, never a program to run
	cmd.Dir = r.Dir
	cmd.Env = append(cmd.Environ(), env...)
	var stdout, stderr bytes.Buffer
	cmd.Stdin, cmd.Stdout, cmd.Stderr = bytes.NewReader(stdin), &stdout, &stderr
	if err := cmd.Run(); err != nil {
		var exit *exec.ExitError
		if !errors.As(err, &exit) {
			return nil, failed("git %s: %v", strings.Join(args, " "), err)
		}
		return nil, failed("git %s: %s", strings.Join(args, " "), strings.TrimSpace(overwritten.ReplaceAllString(stderr.String(), "")))
	}
	return stdout.Bytes(), nil
}

// overwritten is the text a terminal replaces with what follows it on the line,
// as git writes each step of its progress.
var overwritten = regexp.MustCompile(`.*\r`)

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

// silenceLimit is the seconds a connection to a remote may carry no traffic
// before it is given up. The transport counts them, since only it sees the
// traffic: a transfer that still advances is never ended, however long it takes,
// and git ends by itself, removing its lock files.
//
// Over HTTP the limit is on a speed under 1 byte a second, the least git can
// ask for, and the 5 bytes a busy server sends after every 5 quiet seconds fall
// under it. So a server that sends nothing but those is given up too, which is why
// fetch asks for the server's progress.
const silenceLimit = 120

// sshCommand is the ssh git runs, which gives up once the server has been silent
// for silenceLimit. It joins no connection the user shares: one that went silent
// answers to the options it was opened with.
var sshCommand = fmt.Sprintf("ssh -o ControlPath=none -o ConnectTimeout=%d -o ServerAliveInterval=%d -o ServerAliveCountMax=4", silenceLimit, silenceLimit/4)

// Network is Git for a command that talks to a remote, which fails where git
// would otherwise wait for a password, and once the remote is silent for
// silenceLimit. An ssh command the user configured is run as it is, with the
// timeouts it sets. Git is given the variables KeepForRemotes kept, except one
// the process's environment holds, whose value there wins.
func (r Repo) Network(args ...string) (string, error) {
	return r.network(silenceLimit, args...)
}

// network is Network with the limit, in seconds, HTTP is held to.
func (r Repo) network(silence int, args ...string) (string, error) {
	env := []string{"GIT_TERMINAL_PROMPT=0", "GIT_HTTP_LOW_SPEED_LIMIT=1", fmt.Sprintf("GIT_HTTP_LOW_SPEED_TIME=%d", silence)}
	if !r.configuresSSH() {
		env = append(env, "GIT_SSH_COMMAND="+sshCommand)
	}
	keptForRemotes.Range(func(name, value any) bool {
		if _, set := os.LookupEnv(name.(string)); !set {
			env = append(env, fmt.Sprintf("%s=%s", name, value))
		}
		return true
	})
	out, err := r.Run(env, nil, args...)
	return strings.TrimSpace(string(out)), err
}

// configuresSSH reports whether the user names the ssh git runs, in any of the
// three places git reads it from. GIT_SSH_COMMAND overrides the other two.
func (r Repo) configuresSSH() bool {
	return os.Getenv("GIT_SSH_COMMAND") != "" || os.Getenv("GIT_SSH") != "" || r.GitQuiet("config", "core.sshCommand") != ""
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
	return r.fetch(remote, sha)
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
	return r.fetch(append([]string{"--unshallow", remote}, strings.Fields(string(cut))...)...)
}

// fetch brings commits named by their id and moves no ref of the user's: the
// empty refmap keeps the remote-tracking refs as they are. The server's progress is
// traffic while it prepares a long history, which would otherwise pass for silence.
func (r Repo) fetch(args ...string) error {
	_, err := r.Network(append([]string{"fetch", "--progress", "--no-tags", "--no-write-fetch-head", "--refmap="}, args...)...)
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
