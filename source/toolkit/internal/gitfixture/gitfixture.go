// Package gitfixture builds a bare file:// git remote whose commits, tags and
// branches carry controlled dates, for tests that depend on when a ref was
// made rather than only on what it points at.
package gitfixture

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/pedromvgomes/agentic-toolkit/internal/gitenv"
)

// Repo is a bare remote plus the working clone that feeds it. Every mutating
// method pushes to the remote before returning, so URL always reflects it.
type Repo struct {
	t    testing.TB
	work string
	bare string
}

// New creates an empty repository whose default branch is main. It isolates
// git from the host's configuration, hooks and signing setup, and from a
// repository named in the environment, for the rest of the test. It fails the
// test when git is not installed: every caller needs it.
func New(t testing.TB) *Repo {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Fatalf("git is required: %v", err)
	}
	// Setenv has the test restore each variable that Unset then removes.
	for _, name := range gitenv.Locating {
		t.Setenv(name, "")
	}
	gitenv.Unset()
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_TERMINAL_PROMPT", "0")
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))

	base := t.TempDir()
	r := &Repo{t: t, work: filepath.Join(base, "work"), bare: filepath.Join(base, "repo.git")}
	r.git(nil, "", "init", "--quiet", "--bare", "-b", "main", r.bare)
	r.git(nil, "", "init", "--quiet", "-b", "main", r.work)
	r.git(nil, r.work, "remote", "add", "origin", r.bare)
	return r
}

// URL is the file:// URL of the bare remote. The path ends in .git.
func (r *Repo) URL() string { return "file://" + r.bare }

// Path is the on-disk path of the bare remote.
func (r *Repo) Path() string { return r.bare }

// Commit writes files (path to content) on the current branch of the working
// clone and commits them with author and committer dates both set to when. It
// returns the commit's SHA.
func (r *Repo) Commit(when time.Time, msg string, files map[string]string) string {
	r.t.Helper()
	r.write(files)
	return r.commit(when, when, msg)
}

// CommitSplit is Commit with distinct author and committer dates.
func (r *Repo) CommitSplit(author, committer time.Time, msg string, files map[string]string) string {
	r.t.Helper()
	r.write(files)
	return r.commit(author, committer, msg)
}

// Branch points branch at sha on the remote, creating or moving it.
func (r *Repo) Branch(name, sha string) {
	r.t.Helper()
	r.git(nil, r.work, "push", "--quiet", "--force", "origin", sha+":refs/heads/"+name)
}

// Checkout switches the working clone to a new branch name at sha, so later
// commits land on it. The branch is pushed on the next commit or Branch call.
func (r *Repo) Checkout(name, sha string) {
	r.t.Helper()
	r.git(nil, r.work, "checkout", "--quiet", "-B", name, sha)
}

// Tag creates a lightweight tag at sha. A lightweight tag has no date of its
// own: its date is its commit's.
func (r *Repo) Tag(name, sha string) {
	r.t.Helper()
	r.git(nil, r.work, "tag", "--force", name, sha)
	r.git(nil, r.work, "push", "--quiet", "--force", "origin", "refs/tags/"+name)
}

// AnnotatedTag creates an annotated tag at sha with its tagger date set to
// when and returns the tag object's SHA, which differs from sha.
func (r *Repo) AnnotatedTag(name, sha string, when time.Time) string {
	r.t.Helper()
	env := []string{"GIT_COMMITTER_DATE=" + stamp(when)}
	r.git(env, r.work, "tag", "--force", "-a", "-m", name, name, sha)
	r.git(nil, r.work, "push", "--quiet", "--force", "origin", "refs/tags/"+name)
	return strings.TrimSpace(r.git(nil, r.work, "rev-parse", "refs/tags/"+name))
}

func (r *Repo) write(files map[string]string) {
	r.t.Helper()
	for rel, content := range files {
		full := filepath.Join(r.work, rel)
		if err := os.MkdirAll(filepath.Dir(full), 0o750); err != nil {
			r.t.Fatalf("mkdir %s: %v", filepath.Dir(full), err)
		}
		if err := os.WriteFile(full, []byte(content), 0o600); err != nil {
			r.t.Fatalf("write %s: %v", full, err)
		}
	}
}

func (r *Repo) commit(author, committer time.Time, msg string) string {
	r.t.Helper()
	env := []string{
		"GIT_AUTHOR_DATE=" + stamp(author),
		"GIT_COMMITTER_DATE=" + stamp(committer),
	}
	r.git(nil, r.work, "add", "-A")
	r.git(env, r.work,
		"-c", "user.email=t@t", "-c", "user.name=t", "-c", "commit.gpgsign=false",
		"commit", "--quiet", "--allow-empty", "-m", msg)
	sha := strings.TrimSpace(r.git(nil, r.work, "rev-parse", "HEAD"))
	branch := strings.TrimSpace(r.git(nil, r.work, "rev-parse", "--abbrev-ref", "HEAD"))
	r.git(nil, r.work, "push", "--quiet", "--force", "origin", "HEAD:refs/heads/"+branch)
	return sha
}

// stamp renders t in git's unambiguous raw date form.
func stamp(t time.Time) string {
	return fmt.Sprintf("%d %s", t.Unix(), t.Format("-0700"))
}

func (r *Repo) git(env []string, dir string, args ...string) string {
	r.t.Helper()
	cmd := exec.Command("git", args...) // #nosec G204 -- a test fixture: the arguments are literals written in this package
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t",
		"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
	cmd.Env = append(cmd.Env, env...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		r.t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return string(out)
}
