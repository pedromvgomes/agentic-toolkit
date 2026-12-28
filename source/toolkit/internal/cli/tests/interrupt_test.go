package tests

import (
	"bytes"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	core "go.vipengele.org/cli/core"
	"go.vipengele.org/cli/spec"

	"github.com/pedromvgomes/agentic-toolkit/internal/cli"
	"github.com/pedromvgomes/agentic-toolkit/internal/gitfixture"
)

// stalledGit puts a git first on the PATH that never answers a command
// contacting a remote, and returns the file it creates once it is asked.
func stalledGit(t *testing.T) string {
	t.Helper()
	real, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	asked := filepath.Join(bin, "asked")
	script := "#!/bin/sh\ncase \" $* \" in *' ls-remote '*|*' fetch '*) : > '" + asked + "'; exec sleep 60;; esac\nexec '" + real + "' \"$@\"\n"
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	return asked
}

// The first interrupt ends the git call a command waits for, and the command
// exits 130 with nothing written.
func TestAnInterruptEndsACommandWaitingForGit(t *testing.T) {
	url, _ := fixtureRepoFromDir(t, "testdata/primary")
	work := t.TempDir()
	writeFile(t, filepath.Join(work, ".agentic-toolkit", "manifest.yaml"),
		"stacks:\n  - "+url+"/.agentic-toolkit/catalog/stacks/default.yaml\n")
	if _, _, err := runCLI(t, work, "lock", "--cache", t.TempDir()); err != nil {
		t.Fatal(err)
	}
	lock := filepath.Join(work, ".agentic-toolkit", "lock.yaml")
	pinned := readFile(t, lock)
	asked := stalledGit(t)

	for _, tc := range []struct {
		args     []string
		unlocked bool
		stdout   string
	}{
		{args: []string{"lock"}},
		{args: []string{"fetch"}},
		{args: []string{"plan"}},
		{args: []string{"render"}},
		{args: []string{"status"}},
		{args: []string{"sync"}},
		{args: []string{"sync"}, unlocked: true, stdout: "sync: locking against the network\n"},
		{args: []string{"bump", "check"}},
		{args: []string{"workflow", "show", "any"}},
	} {
		if err := os.WriteFile(lock, []byte(pinned), 0o644); err != nil {
			t.Fatal(err)
		}
		if tc.unlocked {
			if err := os.Remove(lock); err != nil {
				t.Fatal(err)
			}
		}
		_ = os.Remove(asked)
		before := listTree(t, work)

		interrupts := make(chan struct{}, 1)
		go func() {
			for range 600 {
				if _, err := os.Stat(asked); err == nil {
					break
				}
				time.Sleep(50 * time.Millisecond)
			}
			interrupts <- struct{}{}
		}()
		var stdout, stderr bytes.Buffer
		env := isolatedEnv(t, work, strings.NewReader(""), &stdout, &stderr)
		env.Interrupts = interrupts
		start := time.Now()
		code := cli.ExecuteApp(cli.Options{Env: env}, append(tc.args, "--cache", t.TempDir()))
		if code != core.ExitInterrupted || time.Since(start) > 40*time.Second {
			t.Errorf("%v: exit %d after %s, want %d at once", tc.args, code, time.Since(start), core.ExitInterrupted)
		}
		if stdout.String() != tc.stdout || stderr.Len() != 0 {
			t.Errorf("%v: stdout %q, stderr %q; want stdout %q alone", tc.args, stdout.String(), stderr.String(), tc.stdout)
		}
		if after := listTree(t, work); strings.Join(after, "\n") != strings.Join(before, "\n") {
			t.Errorf("%v wrote to the project: %v, was %v", tc.args, after, before)
		}
	}
}

// interruptAt sends an interrupt when the question is written to it.
type interruptAt struct {
	bytes.Buffer
	interrupts chan struct{}
}

func (w *interruptAt) Write(p []byte) (int, error) {
	if strings.Contains(string(p), "Proceed? [y/N]") {
		w.interrupts <- struct{}{}
	}
	return w.Buffer.Write(p)
}

// interruptAtQuestion runs args at a terminal nobody answers on and interrupts
// the run when it asks to proceed.
func interruptAtQuestion(t *testing.T, work string, args ...string) (int, string) {
	t.Helper()
	silent, typed := io.Pipe()
	defer typed.Close()
	out := &interruptAt{interrupts: make(chan struct{}, 2)}
	env := isolatedEnv(t, work, silent, out, out)
	env.Terminal = func(s spec.Stream) bool { return s == spec.Stdin }
	env.Interrupts = out.interrupts
	return cli.ExecuteApp(cli.Options{Env: env}, args), out.String()
}

func TestAnInterruptAtTheRenderQuestionWritesNothing(t *testing.T) {
	r := gitfixture.New(t)
	r.Commit(time.Unix(1700000000, 0), "one", map[string]string{
		".agentic-toolkit/catalog/stacks/h.yaml": "hooks:\n  - h\n",
		".agentic-toolkit/catalog/hooks/h.yaml":  "name: h\ndescription: A hook\nevent: SessionStart\nhandler:\n  type: command\n  command: 'true'\n",
	})
	work := t.TempDir()
	writeFile(t, filepath.Join(work, ".agentic-toolkit", "manifest.yaml"), "stacks: []\n")
	writeFile(t, filepath.Join(work, ".agentic-toolkit", "lock.yaml"), "version: 2\nsources: []\n")
	before := listTree(t, work)

	code, out := interruptAtQuestion(t, work, "render", "--with", r.URL()+"#h.yaml@main", "--cache", t.TempDir())
	if code != core.ExitInterrupted || !strings.HasSuffix(out, "Proceed? [y/N] ") {
		t.Errorf("exit %d, want %d and nothing after the question:\n%s", code, core.ExitInterrupted, out)
	}
	if after := listTree(t, work); strings.Join(after, "\n") != strings.Join(before, "\n") {
		t.Errorf("the render wrote to the project: %v, was %v", after, before)
	}
}

func TestAnInterruptAtTheLabelsQuestionChangesNothing(t *testing.T) {
	withToken(t)
	fake := useGitHub(t, retiringRepo().handle)
	code, out := interruptAtQuestion(t, t.TempDir(), fullSync...)
	if code != core.ExitInterrupted || !strings.HasSuffix(out, "Proceed? [y/N] ") {
		t.Errorf("exit %d, want %d and nothing after the question:\n%s", code, core.ExitInterrupted, out)
	}
	if got := writes(fake); len(got) != 0 {
		t.Errorf("an interrupted run wrote %v", got)
	}
}
