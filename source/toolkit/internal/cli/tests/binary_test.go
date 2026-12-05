package tests

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/pedromvgomes/agentic-toolkit/internal/cli"
)

// actAsAgtk, set in a child's environment, makes this test binary run the agtk
// entry point instead of the tests, so a contract test observes what a caller
// of the real binary sees — exit code, stdout, stderr — without building agtk
// first.
const actAsAgtk = "AGTK_CLI_TESTS_ACT_AS_AGTK"

func TestMain(m *testing.M) {
	if os.Getenv(actAsAgtk) == "1" {
		os.Exit(cli.Execute())
	}
	os.Exit(m.Run())
}

// usageErrorExit is the exit code a malformed command line ends with: a flag
// or argument-count error, such as an unknown flag or an unknown subcommand.
// 1 is a command that ran and failed, such as on a malformed pull request
// reference.
const usageErrorExit = 2

// binaryResult is what one run of the agtk binary left behind.
type binaryResult struct {
	Stdout string
	Stderr string
	Code   int
}

// runBinary runs agtk in a fresh empty directory.
func runBinary(t *testing.T, args ...string) binaryResult {
	t.Helper()
	return runBinaryIn(t, t.TempDir(), "", args...)
}

// runBinaryIn runs agtk with dir as its working directory and stdin as its
// standard input.
//
// The environment is built from nothing but PATH, so a developer's own HOME,
// XDG directories, GH_TOKEN or AGTK_* variables can never change a result.
// HOME and the XDG directories point into a temporary directory of their own.
func runBinaryIn(t *testing.T, dir, stdin string, args ...string) binaryResult {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("locate the test binary: %v", err)
	}
	home := t.TempDir()
	cmd := exec.Command(exe, args...)
	cmd.Dir = dir
	cmd.Env = []string{
		"PATH=" + os.Getenv("PATH"),
		"HOME=" + home,
		"XDG_CONFIG_HOME=" + home + "/.config",
		"XDG_STATE_HOME=" + home + "/.state",
		"XDG_CACHE_HOME=" + home + "/.cache",
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_TERMINAL_PROMPT=0",
		actAsAgtk + "=1",
	}
	var out, errBuf bytes.Buffer
	cmd.Stdin = strings.NewReader(stdin)
	cmd.Stdout = &out
	cmd.Stderr = &errBuf
	res := binaryResult{}
	if err := cmd.Run(); err != nil {
		var exit *exec.ExitError
		if !errors.As(err, &exit) {
			t.Fatalf("run agtk %s: %v", strings.Join(args, " "), err)
		}
		res.Code = exit.ExitCode()
	}
	res.Stdout = out.String()
	res.Stderr = errBuf.String()
	return res
}
