package reviewgit

import (
	"errors"
	"os/exec"
	"strings"
	"testing"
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

// Each step of git's progress overwrites the one before it, and only the last
// belongs in the complaint.
func TestAFailedRunLeavesOutOverwrittenProgress(t *testing.T) {
	t.Parallel()
	_, err := Repo{Dir: t.TempDir()}.Run(nil, nil, "-c", `alias.lose=!printf 'at 1%%\rat 2%%\rat 3%%\nfatal: lost\n' >&2; false`, "lose")
	if err == nil || !strings.HasSuffix(err.Error(), ": at 3%\nfatal: lost") {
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
