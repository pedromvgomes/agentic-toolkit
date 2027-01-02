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
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// Repo is the repository git runs in.
type Repo struct {
	// Dir is the repository's directory; empty is the process's own.
	Dir string
	// Context, when set, kills a git Run has started once it ends; nil runs git
	// for as long as it takes.
	Context context.Context
}

// Error is a git call that failed, naming the call and git's own complaint.
type Error struct {
	msg string
	// status is what git exited with, and 0 when it did not run.
	status int
}

func (e *Error) Error() string { return e.msg }

// Refuses marks Error as a refusal of the command whose git call failed.
func (*Error) Refuses() {}

// exitStatus is what git exited with when err is its failure, and 0 otherwise.
func exitStatus(err error) int {
	var e *Error
	if errors.As(err, &e) {
		return e.status
	}
	return 0
}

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
	ctx := r.Context
	if ctx == nil {
		ctx = context.Background()
	}
	cmd := exec.CommandContext(ctx, "git", args...) // #nosec G204 -- every call site passes a fixed git subcommand; refs and paths are its arguments, never a program to run
	cmd.Dir = r.Dir
	cmd.Env = append(cmd.Environ(), env...)
	// A child of a killed git holds the output pipes open, and without this Run
	// waits for that child however long it lives.
	if ctx.Done() != nil {
		cmd.WaitDelay = time.Second
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdin, cmd.Stdout, cmd.Stderr = bytes.NewReader(stdin), &stdout, &stderr
	if err := cmd.Run(); err != nil {
		// git's own complaint names only the signal that killed it.
		if ctx.Err() != nil {
			return nil, fmt.Errorf("git %s: %w", strings.Join(args, " "), ctx.Err())
		}
		var exit *exec.ExitError
		if !errors.As(err, &exit) {
			return nil, failed("git %s: %v", strings.Join(args, " "), err)
		}
		return nil, &Error{status: exit.ExitCode(),
			msg: fmt.Sprintf("git %s: %s", strings.Join(args, " "), strings.TrimSpace(stderr.String()))}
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

// Network is Git for a command that talks to a remote, which fails where git
// would otherwise ask for a password. What ssh asks, and a remote that goes
// silent, hold it until Context ends. Git is given the variables
// KeepForRemotes kept, except one the process's environment holds, whose value
// there wins.
func (r Repo) Network(args ...string) (string, error) {
	env := []string{"GIT_TERMINAL_PROMPT=0"}
	keptForRemotes.Range(func(name, value any) bool {
		if _, set := os.LookupEnv(name.(string)); !set {
			env = append(env, fmt.Sprintf("%s=%s", name, value))
		}
		return true
	})
	out, err := r.Run(env, nil, args...)
	return strings.TrimSpace(string(out)), err
}

// RemoteHead is the commit branch is at on remote, and "" when remote answers
// that it has no such branch.
func (r Repo) RemoteHead(remote, branch string) (string, error) {
	return r.RemoteRef(remote, "refs/heads/"+branch)
}

// RemoteRef is the commit the ref named in full is at on remote, and "" when
// remote answers that it has no such ref. ls-remote matches a ref's tail, so it
// also lists a branch named a/refs/heads/<branch>, which anyone who can push may
// create: only the ref with exactly the name counts.
func (r Repo) RemoteRef(remote, ref string) (string, error) {
	out, err := r.Network("ls-remote", remote, ref)
	if err != nil {
		return "", err
	}
	for _, line := range SplitLines(out) {
		if sha, name, _ := strings.Cut(line, "\t"); name == ref {
			return sha, nil
		}
	}
	return "", nil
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
// empty refmap keeps the remote-tracking refs as they are.
func (r Repo) fetch(args ...string) error {
	_, err := r.Network(append([]string{"fetch", "--no-tags", "--no-write-fetch-head", "--refmap="}, args...)...)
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

// IsAncestor is InHistory for a caller that takes a question git could not answer
// for no.
func (r Repo) IsAncestor(a, b string) bool {
	held, err := r.InHistory(a, b)
	return err == nil && held
}

// InHistory reports whether commit a is in the history of commit b, which is no when
// the repository does not hold one of them, and an error when git could not say.
func (r Repo) InHistory(a, b string) (bool, error) {
	_, err := r.Git("merge-base", "--is-ancestor", "--end-of-options", a, b)
	if err == nil {
		return true, nil
	}
	if exitStatus(err) == 1 {
		return false, nil
	}
	// git fails alike on a commit it does not have and on a repository it cannot read.
	for _, commit := range []string{a, b} {
		if sha, readErr := r.CommitOf(commit); readErr != nil || sha == "" {
			return false, readErr
		}
	}
	return false, err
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

// diff is git diff with args, showing every change wherever Dir is in the
// repository. Neither the change under review, through its .gitattributes and
// .gitmodules, nor the reader's configuration can blank a changed line, fold a
// renamed file into its new name, or leave out a file or a moved submodule.
func (r Repo) diff(args ...string) (string, error) {
	out, err := r.Run(nil, nil, append([]string{"diff", "--no-relative", "--no-renames", "--ignore-submodules=none", "--submodule=short",
		"--no-ext-diff", "--no-textconv", "--no-color", "--text"}, args...)...)
	return string(out), err
}

// Patch is the diff from commit base to commit head, to be read as text. Every
// changed file is named in it, and a text file's changed lines are all there,
// whatever .gitattributes calls the file. hidden names, once each and from the
// repository root, every changed file that cannot be read in full from patch: one
// whose diff is not readable text, which keeps its header lines and has one line
// stand for its contents, and a submodule or a Git LFS pointer, whose diff is in
// patch but holds only the commits or the pointer.
func (r Repo) Patch(base, head string) (patch string, hidden []string, err error) {
	// The prefixes are fixed so that a header can be read for its file's name,
	// whatever the reader's configuration.
	out, err := r.diff("--src-prefix=a/", "--dst-prefix=b/", "--end-of-options", base, head)
	if err != nil {
		return "", nil, err
	}
	var b strings.Builder
	for out != "" {
		// diff shows every line of content behind +, - or a space, so a line
		// that starts with the header is always the next file's.
		section := out
		if next := strings.Index(out, "\ndiff --git "); next >= 0 {
			section = out[:next+1]
		}
		out = out[len(section):]
		header, contents := section, ""
		if at := strings.Index(section, "\n@@"); at >= 0 {
			header, contents = section[:at+1], section[at+1:]
		}
		readable := readableText(contents)
		// A file's own lines can spell a submodule's header, so only the header is asked.
		// A text file that holds an LFS oid line rates high too, which only raises the level.
		if !readable || gitlink.MatchString(header) || lfsOID.MatchString(contents) {
			// A file that changes type has two sections.
			if name := headerName(section); !slices.Contains(hidden, name) {
				hidden = append(hidden, name)
			}
		}
		if !readable {
			section = fmt.Sprintf("%sBinary file: its contents are not shown (%d bytes of diff left out).\n", header, len(contents))
		}
		b.WriteString(section)
	}
	return b.String(), hidden, nil
}

// readableText reports whether contents is valid UTF-8 with no NUL byte. In any
// other encoding, or a compressed payload, a model is given garbled characters.
func readableText(contents string) bool {
	return utf8.ValidString(contents) && strings.IndexByte(contents, 0) < 0
}

// gitlink is the header line that gives a file of a diff the mode of a submodule:
// one moved, added or removed.
var gitlink = regexp.MustCompile(`(?m)^(?:index [0-9a-f]+\.\.[0-9a-f]+|new file mode|deleted file mode) 160000$`)

// lfsOID is a changed line of a Git LFS pointer, which names the content the
// repository does not hold.
var lfsOID = regexp.MustCompile(`(?m)^[-+]oid sha256:`)

// headerName is the file a section of a diff without renames is of. Its first
// line names the file twice, as `a/name b/name`, both quoted when the name
// needs it, so the second half is one whole name whatever spaces it holds.
func headerName(section string) string {
	line, _, _ := strings.Cut(section, "\n")
	names := strings.TrimPrefix(line, "diff --git ")
	name := names[len(names)/2+1:]
	if unquoted, err := strconv.Unquote(name); err == nil {
		name = unquoted
	}
	return strings.TrimPrefix(name, "b/")
}

// Hunk is one changed region of a file: Added lines from line First at HEAD, in
// place of Removed ones. With none added, the removed ones followed line First.
type Hunk struct{ First, Added, Removed int64 }

// hunks is where git diff with args says a file changed. It holds no line's text.
func (r Repo) hunks(args ...string) ([]Hunk, error) {
	out, err := r.diff(append([]string{"--unified=0", "--inter-hunk-context=0", "--end-of-options"}, args...)...)
	if err != nil {
		return nil, err
	}
	var found []Hunk
	for _, line := range strings.Split(out, "\n") {
		if m := hunk.FindStringSubmatch(line); m != nil {
			first, _ := strconv.ParseInt(m[2], 10, 64)
			found = append(found, Hunk{First: first, Added: lineCount(m[3]), Removed: lineCount(m[1])})
		}
	}
	return found, nil
}

// hunk is the line git diff opens each changed region with, whose groups are how
// many lines it took out, and the first line it covers after the change and how
// many.
var hunk = regexp.MustCompile(`^@@ -[0-9]+(?:,([0-9]+))? \+([0-9]+)(?:,([0-9]+))? @@`)

// lineCount is a count of a hunk, which git leaves out when it is one.
func lineCount(s string) int64 {
	if s == "" {
		return 1
	}
	n, _ := strconv.ParseInt(s, 10, 64)
	return n
}

// ChangedLines is where path, read from the repository root, changed between the
// commit base names and HEAD, and an error when base names no commit.
func (r Repo) ChangedLines(base, path string) ([]Hunk, error) {
	return r.hunks(base+"^{commit}..HEAD", "--", ":(top,literal)"+path)
}

// ChangedSince is the set of files that differ between the commit base names
// and HEAD, named as written, and an error when base names no commit. `-z`
// leaves names unquoted, so a non-ASCII name or one holding a tab, quote or
// newline matches the path a citation spells. `--end-of-options` keeps a base
// that reads as an option from being taken as one.
func (r Repo) ChangedSince(base string) (map[string]bool, error) {
	out, err := r.diff("--name-only", "-z", "--end-of-options", base+"^{commit}..HEAD")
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

// ChangedBetween is every path that differs between the trees of commits base
// and head, read from the repository root: a deleted file and both names of a
// renamed one included. It is plumbing with rename detection off, so no diff
// configuration or .gitmodules setting leaves a path out.
func (r Repo) ChangedBetween(base, head string) ([]string, error) {
	out, err := r.Run(nil, nil, "diff-tree", "-r", "-z", "--name-only", "--no-renames", "--ignore-submodules=none",
		"--end-of-options", base, head)
	if err != nil {
		return nil, err
	}
	return strings.FieldsFunc(string(out), func(c rune) bool { return c == 0 }), nil
}

// Blob is what the file at path, read from the repository root, holds at commit.
// found is false only when the commit's tree has no such path, so a git that
// cannot read it is an error and never an absent file.
func (r Repo) Blob(commit, path string) (content []byte, found bool, err error) {
	entry, err := r.Git("ls-tree", "--full-tree", "--end-of-options", commit, "--", path)
	if err != nil || entry == "" {
		return nil, false, err
	}
	fields := strings.Fields(entry)
	content, err = r.Run(nil, nil, "cat-file", "blob", fields[2])
	return content, err == nil, err
}

// Unchanged reports whether lines start to end of path are, at HEAD, what they were
// at base: none was written since, and no line between two of them or directly beside
// them was taken out, whether or not another took its place. path is read from the repository root. It
// is false when either commit has no such file, or git cannot compare.
func (r Repo) Unchanged(base, path string, start, end int64) bool {
	changed, err := r.hunks(base+"^{commit}:"+path, "HEAD:"+path, "--")
	if err != nil {
		return false
	}
	for _, h := range changed {
		first, last := h.First, h.First+h.Added-1
		if h.Added == 0 {
			// Lines only taken out were between line First and the next.
			first, last = h.First+1, h.First
		}
		// Lines only added beside the cited ones took nothing from them.
		beside := int64(1)
		if h.Removed == 0 {
			beside = 0
		}
		if first <= end+beside && last >= start-beside {
			return false
		}
	}
	return true
}

// ResolveCommit is CommitOf for a caller that takes a commit git could not look for
// for none.
func (r Repo) ResolveCommit(ref string) string {
	sha, _ := r.CommitOf(ref)
	return sha
}

// CommitOf is the full sha of the commit ref names, "" when it names none, and an
// error when git could not look.
func (r Repo) CommitOf(ref string) (string, error) {
	sha, err := r.Git("rev-parse", "--verify", "--quiet", ref+"^{commit}")
	if exitStatus(err) == 1 {
		return "", nil
	}
	return sha, err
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
