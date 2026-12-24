package reviewgit

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/cgi"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func gitIn(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// newRemote is a bare repository whose main holds three commits, and those
// commits, oldest first.
func newRemote(t *testing.T) (string, []string) {
	t.Helper()
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	dir := t.TempDir()
	gitIn(t, dir, "init", "--quiet", "-b", "main")
	var commits []string
	for _, body := range []string{"one\n", "two\n", "three\n"} {
		commits = append(commits, commitFile(t, dir, body))
	}
	remote := filepath.Join(t.TempDir(), "remote.git")
	gitIn(t, dir, "clone", "--quiet", "--bare", dir, remote)
	return remote, commits
}

func cloneOf(t *testing.T, remote string, options ...string) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "clone")
	gitIn(t, "", append(append([]string{"clone", "--quiet"}, options...), "file://"+remote, dir)...)
	return dir
}

func TestRemoteHeadIsTheBranchOnTheRemote(t *testing.T) {
	remote, commits := newRemote(t)
	repo := Repo{Dir: cloneOf(t, remote)}
	gitIn(t, remote, "update-ref", "refs/heads/main", commits[1])
	if got, err := repo.RemoteHead("origin", "main"); err != nil || got != commits[1] {
		t.Errorf("RemoteHead = %q, %v; want %s", got, err, commits[1])
	}
	if got, err := repo.RemoteHead("origin", "gone"); err != nil || got != "" {
		t.Errorf("RemoteHead of a branch the remote lacks = %q, %v", got, err)
	}
	if got, err := repo.RemoteHead("nowhere", "main"); err == nil || got != "" {
		t.Errorf("RemoteHead of an unreachable remote = %q, %v", got, err)
	}
}

// A shallow clone gets the history it leaves out and no ref moves, though its
// remote's branch moved on.
func TestCompleteHistoryBringsWhatAShallowCloneLeavesOut(t *testing.T) {
	remote, commits := newRemote(t)
	repo := Repo{Dir: cloneOf(t, remote, "--depth", "1")}
	if repo.ResolveCommit(commits[0]) != "" {
		t.Fatal("the clone is not shallow")
	}
	gitIn(t, remote, "update-ref", "refs/heads/main", commits[1])
	refs := gitIn(t, repo.Dir, "for-each-ref")
	if err := repo.CompleteHistory("origin"); err != nil {
		t.Fatal(err)
	}
	if !repo.IsAncestor(commits[0], commits[2]) {
		t.Error("the history left out was not fetched")
	}
	if got := gitIn(t, repo.Dir, "for-each-ref"); got != refs {
		t.Errorf("the refs moved from\n%s\nto\n%s", refs, got)
	}
}

// The remote is asked for its progress: while it prepares a long history it sends
// nothing else that HTTP's limit on silence counts.
func TestCompleteHistoryAsksTheRemoteForItsProgress(t *testing.T) {
	remote, _ := newRemote(t)
	repo := Repo{Dir: cloneOf(t, remote, "--depth", "1")}
	dir := t.TempDir()
	hook, asked, config := filepath.Join(dir, "hook"), filepath.Join(dir, "asked"), filepath.Join(dir, "config")
	script := fmt.Sprintf("#!/bin/sh\necho \"$*\" >'%s'\nexec \"$@\"\n", asked)
	if err := os.WriteFile(hook, []byte(script), 0o755); err != nil { // #nosec G306 -- a program has to be executable
		t.Fatal(err)
	}
	gitIn(t, "", "config", "--file", config, "uploadpack.packObjectsHook", hook)
	t.Setenv("GIT_CONFIG_GLOBAL", config)
	if err := repo.CompleteHistory("origin"); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(asked); err != nil || !strings.Contains(string(got), " --progress") {
		t.Errorf("the remote packed with %q, %v, want its progress", got, err)
	}
}

func TestCompleteHistoryFailsWhenTheHistoryCannotBeFetched(t *testing.T) {
	remote, _ := newRemote(t)
	repo := Repo{Dir: cloneOf(t, remote, "--depth", "1")}
	if err := repo.CompleteHistory("nowhere"); err == nil {
		t.Error("an unreachable remote completed the history")
	}
	if err := (Repo{Dir: t.TempDir()}).CompleteHistory("origin"); err == nil {
		t.Error("a directory that is no repository has a complete history")
	}
}

// A clone that holds its whole history asks no remote, so none need be there.
func TestCompleteHistoryAsksNothingOfTheRemoteOfACompleteClone(t *testing.T) {
	remote, _ := newRemote(t)
	if err := (Repo{Dir: cloneOf(t, remote)}).CompleteHistory("nowhere"); err != nil {
		t.Errorf("a complete clone asked its remote: %v", err)
	}
}

func TestFetchCommitBringsOnlyACommitTheRepositoryLacks(t *testing.T) {
	remote, commits := newRemote(t)
	repo := Repo{Dir: cloneOf(t, remote)}
	other := cloneOf(t, remote)
	pushed := commitFile(t, other, "four\n")
	gitIn(t, other, "push", "--quiet", "origin", "HEAD:main")
	if err := repo.FetchCommit("nowhere", commits[0]); err != nil {
		t.Errorf("a commit that is here was fetched: %v", err)
	}
	if err := repo.FetchCommit("nowhere", pushed); err == nil {
		t.Error("a commit nobody has was found")
	}
	refs := gitIn(t, repo.Dir, "for-each-ref")
	if err := repo.FetchCommit("origin", pushed); err != nil || !repo.IsAncestor(commits[2], pushed) {
		t.Errorf("the pushed commit was not fetched: %v", err)
	}
	if got := gitIn(t, repo.Dir, "for-each-ref"); got != refs {
		t.Errorf("the refs moved from\n%s\nto\n%s", refs, got)
	}
}

// A kept variable reaches only the git that talks to a remote, and only while
// the process's environment does not hold it.
func TestOnlyNetworkIsHandedAKeptVariable(t *testing.T) {
	const name, unset = "AGTK_TEST_KEPT", "AGTK_TEST_NEVER_SET"
	t.Setenv(name, "kept")
	KeepForRemotes(name, unset)
	r := Repo{Dir: t.TempDir()}
	show := []string{"-c", "alias.show-kept=!echo \"${" + name + "-unset} ${" + unset + "-unset}\"", "show-kept"}
	want := func(what, want string, run func(...string) (string, error)) {
		t.Helper()
		if got, err := run(show...); err != nil || got != want {
			t.Errorf("%s: git saw %q, %v, want %q", what, got, err, want)
		}
	}

	if err := os.Unsetenv(name); err != nil {
		t.Fatal(err)
	}
	want("Network with the variable gone", "kept unset", r.Network)
	want("Git with the variable gone", "unset unset", r.Git)
	if _, set := os.LookupEnv(name); set {
		t.Errorf("%s is back in the process's environment", name)
	}

	t.Setenv(name, "current")
	want("Network with the variable set", "current unset", r.Network)
}

// A server that accepts a request and never answers it ends the command.
func TestAnHTTPRemoteThatGoesSilentEndsGit(t *testing.T) {
	t.Parallel()
	server := serve(t, func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() })
	_, err := Repo{Dir: t.TempDir()}.network(1, "ls-remote", server)
	var refused *Error
	if !errors.As(err, &refused) || !strings.Contains(err.Error(), "Operation too slow") {
		t.Errorf("err = %v, want a refusal that names the silence", err)
	}
}

// The limit is on silence and not on the whole transfer: an answer that takes
// several times as long, a few bytes at a time, arrives.
func TestAnHTTPRemoteThatStillSendsIsNotEnded(t *testing.T) {
	t.Parallel()
	const sha = "1111111111111111111111111111111111111111"
	answer := "001e# service=git-upload-pack\n0000" + "003d" + sha + " refs/heads/main\n" + "0000"
	server := serve(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/x-git-upload-pack-advertisement")
		for rest := answer; rest != ""; rest = rest[min(3, len(rest)):] {
			_, _ = io.WriteString(w, rest[:min(3, len(rest))])
			w.(http.Flusher).Flush()
			time.Sleep(100 * time.Millisecond)
		}
	})
	out, err := Repo{Dir: t.TempDir()}.network(1, "ls-remote", server)
	if err != nil || out != sha+"\trefs/heads/main" {
		t.Errorf("ls-remote = %q, %v", out, err)
	}
}

// A remote that goes silent partway through a history leaves no lock behind: one
// left there would stop every later fetch of that history.
func TestAnUnshallowThatGoesSilentLeavesNoLock(t *testing.T) {
	remote, commits := newRemote(t)
	dir := cloneOf(t, remote, "--depth", "1")
	lock := filepath.Join(dir, ".git", "shallow.lock")
	execPath := gitIn(t, "", "--exec-path")
	var held atomic.Bool
	server := serve(t, func(w http.ResponseWriter, r *http.Request) {
		answer := httptest.NewRecorder()
		(&cgi.Handler{Path: filepath.Join(execPath, "git-http-backend"), Env: []string{"GIT_PROJECT_ROOT=" + filepath.Dir(remote), "GIT_HTTP_EXPORT_ALL=1"}}).ServeHTTP(answer, r)
		body, pack := answer.Body.Bytes(), bytes.Index(answer.Body.Bytes(), []byte("PACK"))
		maps.Copy(w.Header(), answer.Header())
		if pack < 0 {
			_, _ = w.Write(body)
			return
		}
		_, _ = w.Write(body[:pack+4])
		w.(http.Flusher).Flush()
		for r.Context().Err() == nil {
			if _, err := os.Stat(lock); err == nil {
				held.Store(true)
			}
			time.Sleep(10 * time.Millisecond)
		}
	})
	if _, err := (Repo{Dir: dir}).network(1, "fetch", "--unshallow", server+"/remote.git", commits[2]); err == nil {
		t.Fatal("a history cut short was fetched")
	}
	if !held.Load() {
		t.Error("git held no lock while it fetched, so none could be left")
	}
	if _, err := os.Stat(lock); !os.IsNotExist(err) {
		t.Errorf("the lock is still there: %v", err)
	}
}

func serve(t *testing.T, handler http.HandlerFunc) string {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	return server.URL
}

// Every command that talks to a remote is held to the limit, over HTTP and over
// ssh.
func TestNetworkGivesEachTransportTheLimit(t *testing.T) {
	calls := fakeSSH(t, "ssh")
	r := Repo{Dir: t.TempDir()}
	gitIn(t, r.Dir, "init", "--quiet")
	if got, err := r.Network("-c", `alias.limits=!echo "$GIT_HTTP_LOW_SPEED_LIMIT $GIT_HTTP_LOW_SPEED_TIME"`, "limits"); err != nil || got != "1 120" {
		t.Errorf("HTTP is given %q, %v", got, err)
	}
	if _, err := r.Network("ls-remote", "git@host:r.git"); err == nil {
		t.Error("the fake ssh answered")
	}
	want := "ssh -o ControlPath=none -o ConnectTimeout=120 -o ServerAliveInterval=30 -o ServerAliveCountMax=4 "
	if got := calls(); !strings.HasPrefix(got, want) {
		t.Errorf("git ran %q, want %q", got, want)
	}
}

func TestTheUsersOwnSSHCommandIsRunAsItIs(t *testing.T) {
	for name, configure := range map[string]func(t *testing.T, dir string){
		"GIT_SSH_COMMAND": func(t *testing.T, _ string) { t.Setenv("GIT_SSH_COMMAND", "own-ssh") },
		"GIT_SSH":         func(t *testing.T, _ string) { t.Setenv("GIT_SSH", "own-ssh") },
		"core.sshCommand": func(t *testing.T, dir string) { gitIn(t, dir, "config", "core.sshCommand", "own-ssh") },
	} {
		t.Run(name, func(t *testing.T) {
			calls := fakeSSH(t, "own-ssh")
			r := Repo{Dir: t.TempDir()}
			gitIn(t, r.Dir, "init", "--quiet")
			configure(t, r.Dir)
			if _, err := r.Network("ls-remote", "git@host:r.git"); err == nil {
				t.Error("the fake ssh answered")
			}
			if got := calls(); !strings.HasPrefix(got, "own-ssh ") || strings.Contains(got, "ServerAlive") {
				t.Errorf("git ran %q, want the user's own command alone", got)
			}
		})
	}
}

// fakeSSH puts a program called name first on PATH, in an environment that
// configures no ssh. It connects to nothing, and calls is how it was last run.
func fakeSSH(t *testing.T, name string) (calls func() string) {
	t.Helper()
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	for _, unset := range []string{"GIT_SSH_COMMAND", "GIT_SSH"} {
		t.Setenv(unset, "") // restores the variable once the test ends
		if err := os.Unsetenv(unset); err != nil {
			t.Fatal(err)
		}
	}
	dir := t.TempDir()
	seen := filepath.Join(dir, "seen")
	script := fmt.Sprintf("#!/bin/sh\necho \"%s $*\" >'%s'\nexit 1\n", name, seen)
	if err := os.WriteFile(filepath.Join(dir, name), []byte(script), 0o755); err != nil { // #nosec G306 -- a program has to be executable
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return func() string {
		out, err := os.ReadFile(seen)
		if err != nil {
			t.Fatal(err)
		}
		return string(out)
	}
}
