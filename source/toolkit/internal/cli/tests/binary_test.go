package tests

import (
	"bytes"
	"errors"
	"flag"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/pedromvgomes/agentic-toolkit/internal/cli"
	"github.com/pedromvgomes/agentic-toolkit/internal/gitenv"
)

// actAsAgtk, set in a child's environment, makes this test binary run the agtk
// entry point instead of the tests, so a contract test observes what a caller
// of the real binary sees — exit code, stdout, stderr — without building agtk
// first.
const actAsAgtk = "AGTK_CLI_TESTS_ACT_AS_AGTK"

// TestMain also runs agtk for the exact command line `monitor run`:
// `monitor start` spawns this binary with it under a restricted environment
// that does not carry actAsAgtk.
//
// The tests themselves run without the ids of a session they were started
// inside, so no command run in this process registers its model runs with a
// collector of the machine's own.
func TestMain(m *testing.M) {
	if os.Getenv(actAsAgtk) == "1" || slices.Equal(os.Args[1:], []string{"monitor", "run"}) {
		os.Exit(cli.Execute())
	}
	for _, name := range []string{"AGTK_SESSION_ID", "CLAUDE_CODE_SESSION_ID"} {
		if err := os.Unsetenv(name); err != nil {
			panic(err)
		}
	}
	gitenv.Unset()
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
	return runAgtk(t, dir, t.TempDir(), stdin, nil, args)
}

// binaryOptions configures one run of runBinaryWith.
type binaryOptions struct {
	// Home is the run's HOME. Empty is a fresh temporary directory; runs
	// given the same Home share their configuration and usage state.
	Home string
	// Stdin is the run's standard input.
	Stdin string
	// Env holds KEY=value entries added to the environment runBinaryIn
	// builds. A key given twice takes the later value.
	Env []string
	// Token, when non-empty, is written to the usage token file at
	// TokenMode, 0600 when TokenMode is zero.
	Token     string
	TokenMode os.FileMode
	// Config, when non-empty, is written to agtk's config.yaml.
	Config string
	// Transcripts are written under the projects directory of the own root,
	// HOME/.claude, keyed by path relative to that directory.
	Transcripts map[string]string
}

// binaryRun is what one run of runBinaryWith left behind, and where.
type binaryRun struct {
	binaryResult
	Home string
	// StateDir is the usage state directory the run read and wrote.
	StateDir string
	// ProjectsDir is the projects directory of the run's own root.
	ProjectsDir string
}

// runBinaryWith runs agtk in a fresh empty directory under the environment
// runBinaryIn builds, with opts.Env added and opts' files written first.
func runBinaryWith(t *testing.T, opts binaryOptions, args ...string) binaryRun {
	t.Helper()
	home := opts.Home
	if home == "" {
		home = t.TempDir()
	}
	run := binaryRun{
		Home:        home,
		StateDir:    filepath.Join(home, ".state", "agentic-toolkit", "usage"),
		ProjectsDir: filepath.Join(home, ".claude", "projects"),
	}
	if opts.Token != "" {
		mode := opts.TokenMode
		if mode == 0 {
			mode = 0o600
		}
		writeFileMode(t, filepath.Join(run.StateDir, "token"), opts.Token+"\n", mode)
	}
	if opts.Config != "" {
		writeFileMode(t, filepath.Join(home, ".config", "agentic-toolkit", "config.yaml"), opts.Config, 0o600)
	}
	for rel, content := range opts.Transcripts {
		writeFileMode(t, filepath.Join(run.ProjectsDir, rel), content, 0o600)
	}
	run.binaryResult = runAgtk(t, t.TempDir(), home, opts.Stdin, opts.Env, args)
	return run
}

// writeFileMode writes content to path at mode, creating its directories
// owner-only. The mode is set after the write, so a file that already exists
// takes it too.
func writeFileMode(t *testing.T, path, content string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(path, []byte(content), mode); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
	if err := os.Chmod(path, mode); err != nil {
		t.Fatalf("chmod %s: %v", path, err)
	}
}

// runAgtk runs agtk with dir as its working directory, home as its HOME and
// the root of its XDG directories, stdin as its standard input and extra
// added to its environment.
func runAgtk(t *testing.T, dir, home, stdin string, extra []string, args []string) binaryResult {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("locate the test binary: %v", err)
	}
	cmd := exec.Command(exe, args...)
	cmd.Dir = dir
	cmd.Env = append([]string{
		"PATH=" + os.Getenv("PATH"),
		"HOME=" + home,
		"XDG_CONFIG_HOME=" + home + "/.config",
		"XDG_STATE_HOME=" + home + "/.state",
		"XDG_CACHE_HOME=" + home + "/.cache",
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_TERMINAL_PROMPT=0",
		// A test binary built with coverage warns on stderr when it has no
		// directory for the data it collects, and tests that expect a silent
		// run would read that warning as output. Under `go test -cover` the
		// child writes into the directory the parent merges its own profile
		// from, so code only a child runs counts as covered.
		"GOCOVERDIR=" + coverDir(t),
		actAsAgtk + "=1",
	}, extra...)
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

// coverDir is the directory a child run of this test binary writes its
// coverage data to: the one `go test -cover` hands this binary as
// -test.gocoverdir, whose every counter file is merged into the profile when
// the tests end, or a temporary directory when the run collects no coverage.
func coverDir(t *testing.T) string {
	t.Helper()
	if f := flag.Lookup("test.gocoverdir"); f != nil && f.Value.String() != "" {
		return f.Value.String()
	}
	return t.TempDir()
}
