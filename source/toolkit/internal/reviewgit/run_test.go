package reviewgit

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestRunPassesEnvironmentAndInputAndKeepsTheOutputWhole(t *testing.T) {
	t.Parallel()
	r := Repo{Dir: t.TempDir()}
	out, err := r.Run([]string{"GIT_AUTHOR_NAME=Ada", "GIT_AUTHOR_EMAIL=a@b", "GIT_AUTHOR_DATE=1700000000 +0000"}, nil, "var", "GIT_AUTHOR_IDENT")
	if err != nil || string(out) != "Ada <a@b> 1700000000 +0000\n" {
		t.Errorf("git var = %q, %v", out, err)
	}
	out, err = r.Run(nil, []byte("  body\n\n"), "stripspace")
	if err != nil || string(out) != "  body\n" {
		t.Errorf("git stripspace = %q, %v", out, err)
	}
}

func TestAFailedRunIsARefusalCarryingGitsComplaint(t *testing.T) {
	t.Parallel()
	out, err := Repo{Dir: t.TempDir()}.Run(nil, nil, "no-such-command")
	var refusal *Error
	if !errors.As(err, &refusal) || !strings.Contains(err.Error(), "git no-such-command: git: 'no-such-command' is not a git command") {
		t.Errorf("err = %v", err)
	}
	if out != nil {
		t.Errorf("out = %q", out)
	}
}

// ssh ends its messages with a carriage return and a newline, and they say why
// the remote could not be reached.
func TestAFailedRunKeepsWhatSSHSays(t *testing.T) {
	t.Parallel()
	_, err := Repo{Dir: t.TempDir()}.Run(nil, nil, "-c", `alias.lose=!printf 'Host key verification failed.\r\nfatal: lost\n' >&2; false`, "lose")
	if err == nil || !strings.Contains(err.Error(), "Host key verification failed.") || !strings.Contains(err.Error(), "fatal: lost") {
		t.Errorf("err = %q", err)
	}
}

func TestAGitThatCannotStartIsARefusal(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	_, err := Repo{}.Run(nil, nil, "version")
	var refusal *Error
	if !errors.As(err, &refusal) || !strings.Contains(err.Error(), exec.ErrNotFound.Error()) {
		t.Errorf("err = %v", err)
	}
}

// A child of a killed git holds the output pipes open, and an interrupted run
// returns without waiting for it.
func TestACancelledRunDoesNotWaitForGitsChildren(t *testing.T) {
	t.Parallel()
	started := filepath.Join(t.TempDir(), "started")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := Repo{Dir: t.TempDir(), Context: ctx}.Run(nil, nil, "-c", "alias.hold=!sleep 20 & : >'"+started+"'; wait", "hold")
		done <- err
	}()
	for {
		if _, err := os.Stat(started); err == nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	cancel()

	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Errorf("err = %v, want the cancellation", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the run still waits for git's child")
	}
}
