package reviewloop

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// repo is a git repository on branch feat whose first commit holds a.go, ten
// lines long.
//
// The process environment is narrowed for the test: git reads no
// configuration of the developer's own, and PATH holds git and nothing else.
// No test that uses one runs in parallel.
type repo struct {
	t   *testing.T
	dir string
}

func newRepo(t *testing.T) *repo {
	t.Helper()
	git, err := exec.LookPath("git")
	if err != nil {
		t.Fatal("these tests run git: it is not on PATH")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(home, "gitconfig"))
	t.Setenv("GIT_TERMINAL_PROMPT", "0")
	for _, who := range []string{"AUTHOR", "COMMITTER"} {
		t.Setenv("GIT_"+who+"_NAME", "t")
		t.Setenv("GIT_"+who+"_EMAIL", "t@t")
	}
	// git reports a checkout's directory with symlinks resolved, and the
	// tests compare paths it prints to r.dir, so r.dir is resolved too (macOS
	// keeps its temporary directory behind a symlink).
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	r := &repo{t: t, dir: dir}
	bin := t.TempDir()
	// git runs the last two by name for a remote kept in a directory.
	for _, name := range []string{"git", "git-upload-pack", "git-receive-pack"} {
		if err := os.Symlink(git, filepath.Join(bin, name)); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin)
	r.git("init", "--quiet", "-b", "feat")
	r.commit("a.go", 0)
	return r
}

// share gives r a bare remote holding its branch, as origin, and returns it.
func (r *repo) share() string {
	r.t.Helper()
	remote := filepath.Join(r.t.TempDir(), "remote.git")
	r.git("init", "--quiet", "--bare", "-b", "main", remote)
	r.git("remote", "add", "origin", "file://"+remote)
	r.push()
	return remote
}

// push publishes HEAD as the branch's head, whatever the remote's was.
func (r *repo) push() {
	r.t.Helper()
	r.git("push", "--quiet", "--force", "origin", "HEAD:refs/heads/feat")
}

// clone is another machine's checkout of remote's feat.
func (r *repo) clone(remote string, options ...string) *repo {
	r.t.Helper()
	dir := filepath.Join(r.t.TempDir(), "clone")
	r.git(append(append([]string{"clone", "--quiet", "-b", "feat"}, options...), "file://"+remote, dir)...)
	dir, err := filepath.EvalSymlinks(dir)
	if err != nil {
		r.t.Fatal(err)
	}
	return &repo{t: r.t, dir: dir}
}

func (r *repo) git(args ...string) string {
	r.t.Helper()
	cmd := exec.Command("git", append([]string{"-c", "user.email=t@t", "-c", "user.name=t", "-c", "commit.gpgsign=false"}, args...)...)
	cmd.Dir = r.dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		r.t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func (r *repo) writeFile(rel, body string) {
	r.t.Helper()
	path := filepath.Join(r.dir, rel)
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		r.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		r.t.Fatal(err)
	}
}

// commitFile commits path holding body and returns the commit's sha.
func (r *repo) commitFile(path, body string) string {
	r.t.Helper()
	r.writeFile(path, body)
	r.git("add", "-A")
	r.git("commit", "--quiet", "-m", "fix: change "+path)
	return r.git("rev-parse", "HEAD")
}

// commit rewrites path as ten lines tagged with n, commits it and returns the
// commit's sha.
func (r *repo) commit(path string, n int) string {
	r.t.Helper()
	var body strings.Builder
	for line := 1; line <= 10; line++ {
		fmt.Fprintf(&body, "// %d.%d\n", n, line)
	}
	return r.commitFile(path, body.String())
}

func (r *repo) head() string {
	r.t.Helper()
	return r.git("rev-parse", "HEAD")
}

// result is what one command printed and the status it exited with.
type result struct {
	code           int
	stdout, stderr string
}

// out is the JSON the command printed.
func (res result) out(t *testing.T) map[string]any {
	t.Helper()
	var out map[string]any
	if err := json.Unmarshal([]byte(res.stdout), &out); err != nil {
		t.Fatalf("the command printed no JSON: %v\n%s%s", err, res.stdout, res.stderr)
	}
	return out
}

func (r *repo) run(f func(Options) (int, error)) result {
	r.t.Helper()
	var stdout, stderr bytes.Buffer
	code, err := f(Options{Dir: r.dir, Stdout: &stdout, Stderr: &stderr})
	if err != nil {
		r.t.Fatalf("the command failed: %v", err)
	}
	return result{code, stdout.String(), stderr.String()}
}

func (r *repo) begin(b BeginOptions) result {
	r.t.Helper()
	if b.Phase == "" {
		b.Phase = "local"
	}
	if b.Step == "" {
		b.Step = "pass"
	}
	if b.Max == 0 {
		b.Max = DefaultMax
	}
	return r.run(func(o Options) (int, error) { return Begin(o, b) })
}

// mustBegin opens step, fails the test unless it opened, and returns what
// begin printed.
func (r *repo) mustBegin(step string) map[string]any {
	r.t.Helper()
	res := r.begin(BeginOptions{Step: step})
	if res.code != 0 || res.stderr != "" {
		r.t.Fatalf("begin %s exited %d:\n%s", step, res.code, res.stderr)
	}
	return res.out(r.t)
}

func (r *repo) status() map[string]any {
	r.t.Helper()
	res := r.run(func(o Options) (int, error) { return Status(o, "local") })
	if res.code != 0 {
		r.t.Fatalf("status exited %d:\n%s", res.code, res.stderr)
	}
	return res.out(r.t)
}

func (r *repo) ledgerFile() string {
	return filepath.Join(r.dir, ".git", "agtk-review-ledger", "feat", "local.json")
}

// ledger is the ledger as it is stored.
func (r *repo) ledger() map[string]any {
	r.t.Helper()
	data, err := os.ReadFile(r.ledgerFile())
	if err != nil {
		r.t.Fatal(err)
	}
	var out map[string]any
	if err := json.Unmarshal(data, &out); err != nil {
		r.t.Fatal(err)
	}
	return out
}

// wantFailure fails unless res exited 1 printing exactly stderr and nothing
// on stdout.
func wantFailure(t *testing.T, what string, res result, stderr string) {
	t.Helper()
	if res.code != 1 || res.stderr != stderr || res.stdout != "" {
		t.Errorf("%s exited %d\nstdout: %s\nstderr:\n%s\nwant stderr:\n%s", what, res.code, res.stdout, res.stderr, stderr)
	}
}

func wantFields(t *testing.T, what string, got map[string]any, want map[string]any) {
	t.Helper()
	for k, v := range want {
		gv, ok := got[k]
		if !ok {
			t.Errorf("%s has no %q, want %v", what, k, v)
			continue
		}
		if !reflect.DeepEqual(gv, v) {
			t.Errorf("%s %q = %#v, want %#v", what, k, gv, v)
		}
	}
}

func (r *repo) raise(max int) result {
	r.t.Helper()
	return r.run(func(o Options) (int, error) { return Raise(o, RaiseOptions{Phase: "local", Max: max}) })
}

// accept records the owner's acceptance of fp in the open step at HEAD, as
// the triage checker's accept does, and fails the test unless it was saved.
func (r *repo) accept(fp string) {
	r.t.Helper()
	ledger, lost, err := Load(r.dir, "local")
	if err != nil || ledger == nil {
		r.t.Fatalf("the ledger did not load: %v %q", err, lost)
	}
	defer ledger.Release()
	open, _ := ledger.Open()
	ledger.AddAcceptance(fp, r.head(), open)
	if err := ledger.Save(); err != nil {
		r.t.Fatal(err)
	}
}
