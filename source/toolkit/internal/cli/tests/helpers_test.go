package tests

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"go.vipengele.org/cli/spec"

	"github.com/pedromvgomes/agentic-toolkit/internal/cli"
)

// setupGitEnv isolates git from the host's gitconfig so tests are
// hermetic against the developer's hooks, signing config, and aliases.
func setupGitEnv(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_TERMINAL_PROMPT", "0")
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
}

// fixtureRepoFromDir creates a bare git repo at <tmp>/repo.git seeded
// from the contents of srcDir, and returns its file:// URL plus the
// HEAD commit SHA. The bare path ends in `.git` so direct-ref URLs
// (URL + "/skills/foo") exercise the sourcestore URL splitter.
func fixtureRepoFromDir(t *testing.T, srcDir string) (url, sha string) {
	t.Helper()
	setupGitEnv(t)
	base := t.TempDir()
	work := filepath.Join(base, "work")
	bare := filepath.Join(base, "repo.git")

	if err := copyTree(srcDir, work); err != nil {
		t.Fatalf("copy testdata: %v", err)
	}
	runGitOK(t, work, "init", "--quiet", "-b", "main")
	runGitOK(t, work,
		"-c", "user.email=t@t",
		"-c", "user.name=t",
		"add", ".",
	)
	runGitOK(t, work,
		"-c", "user.email=t@t",
		"-c", "user.name=t",
		"-c", "commit.gpgsign=false",
		"commit", "--quiet", "-m", "initial",
	)
	runGitOK(t, work, "clone", "--bare", "--quiet", ".", bare)
	out := runGitOut(t, work, "rev-parse", "HEAD")
	return "file://" + bare, strings.TrimSpace(out)
}

// runCLI runs args under the App against workDir with nothing on standard
// input. See runCLIWithStdin.
func runCLI(t *testing.T, workDir string, args ...string) (stdout, stderr string, err error) {
	t.Helper()
	return runCLIWithStdin(t, workDir, "", args...)
}

// runCLIWithStdin runs args under the App against workDir and stdin and
// captures stdout and stderr, so tests assert on observable behaviour without
// touching os.*. A non-zero exit is returned as an *appExit. The error the App
// prints last, as `agtk: ` and a row per layer of its chain, is the exit's
// message, joined back into the one line the command returned, and is not part
// of stderr, which holds what the command itself wrote.
func runCLIWithStdin(t *testing.T, workDir, stdin string, args ...string) (stdout, stderr string, err error) {
	t.Helper()
	var outBuf bytes.Buffer
	var errLog writeLog
	env := isolatedEnv(t, workDir, strings.NewReader(stdin), &outBuf, &errLog)
	code := cli.ExecuteApp(cli.Options{Env: env}, args)
	stderr = errLog.buf.String()
	if code == 0 {
		return outBuf.String(), stderr, nil
	}
	exit := &appExit{code: code}
	if last := stderr[errLog.last:]; strings.HasPrefix(last, "agtk: ") {
		exit.msg = joinRenderedError(last)
		stderr = stderr[:errLog.last]
	}
	return outBuf.String(), stderr, exit
}

// writeLog records what is written to it and where its last write began.
type writeLog struct {
	buf  bytes.Buffer
	last int
}

func (w *writeLog) Write(p []byte) (int, error) {
	w.last = w.buf.Len()
	return w.buf.Write(p)
}

// joinRenderedError undoes the App's rendering of an error: a layer of a
// wrap chain, a row marked "→", rejoins the row above it with ": ", and an
// error of a join or a detail row starts a line of its own.
func joinRenderedError(rendered string) string {
	lines := strings.Split(strings.TrimSuffix(rendered, "\n"), "\n")
	var b strings.Builder
	b.WriteString(strings.TrimPrefix(lines[0], "agtk: "))
	for _, line := range lines[1:] {
		row := strings.TrimLeft(line, " ")
		if layer, ok := strings.CutPrefix(row, "→ "); ok {
			b.WriteString(": " + layer)
			continue
		}
		b.WriteString("\n" + strings.TrimPrefix(row, "• "))
	}
	return b.String()
}

// appExit is a run of the App that exited non-zero. msg is the error the App
// printed for it, empty when the command reported its own failure.
type appExit struct {
	code int
	msg  string
}

func (e *appExit) Error() string {
	if e.msg == "" {
		return fmt.Sprintf("exit status %d", e.code)
	}
	return e.msg
}

// exitCodeOf returns the exit code of the run that returned err: 0 for nil.
func exitCodeOf(t *testing.T, err error) int {
	t.Helper()
	if err == nil {
		return 0
	}
	var exit *appExit
	if !errors.As(err, &exit) {
		t.Fatalf("%v is not an exit of the App", err)
	}
	return exit.code
}

// isolatedEnv is an execution environment for the App: the given streams and
// working directory, and the process environment as isolatedLookupEnv
// narrows it.
func isolatedEnv(t *testing.T, workDir string, stdin io.Reader, stdout, stderr io.Writer) *spec.Env {
	t.Helper()
	return &spec.Env{
		Stdin:     stdin,
		Stdout:    stdout,
		Stderr:    stderr,
		WorkDir:   workDir,
		LookupEnv: isolatedLookupEnv(t),
	}
}

// ownDirsOnly is an environment that holds nothing but agtk's configuration
// and state directories, both of the test's own.
func ownDirsOnly(t *testing.T) func(string) (string, bool) {
	t.Helper()
	dir := t.TempDir()
	vars := map[string]string{
		"XDG_CONFIG_HOME": filepath.Join(dir, "config"),
		"XDG_STATE_HOME":  filepath.Join(dir, "state"),
	}
	return func(key string) (string, bool) {
		v, ok := vars[key]
		return v, ok
	}
}

// isolatedLookupEnv is the process environment with agtk's configuration and
// state directories moved to directories of the test's own. The App resolves
// them from AGTK_HOME, then XDG_CONFIG_HOME and XDG_STATE_HOME and, with those
// unset, from the home directory of the user running the test, so a run
// without this would read the developer's own config.yaml. It also leaves
// SHELL unset, so no shell-completion cleanup touches the real home directory.
func isolatedLookupEnv(t *testing.T) func(string) (string, bool) {
	t.Helper()
	dir := t.TempDir()
	isolated := map[string]string{
		"AGTK_HOME":       "",
		"SHELL":           "",
		"XDG_CONFIG_HOME": filepath.Join(dir, "config"),
		"XDG_STATE_HOME":  filepath.Join(dir, "state"),
	}
	return func(key string) (string, bool) {
		if v, ok := isolated[key]; ok {
			return v, v != ""
		}
		return os.LookupEnv(key)
	}
}

func copyTree(src, dst string) error {
	return filepath.Walk(src, func(p string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, p)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		if info.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		in, err := os.Open(p)
		if err != nil {
			return err
		}
		defer in.Close()
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		out, err := os.Create(target)
		if err != nil {
			return err
		}
		defer out.Close()
		_, err = io.Copy(out, in)
		return err
	})
}

func runGitOK(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	if dir != "" {
		cmd.Dir = dir
	}
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s: %v: %s", strings.Join(args, " "), err, string(out))
	}
}

func runGitOut(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	if dir != "" {
		cmd.Dir = dir
	}
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("git %s: %v", strings.Join(args, " "), err)
	}
	return string(out)
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

// writeEntryManifest writes a minimal entry manifest at
// <workDir>/.agentic-toolkit/manifest.yaml composing the test fixture's
// `.agentic-toolkit/catalog/stacks/default.yaml`. sourceURL is the bare-repo URL returned by
// fixtureRepoFromDir; ref is typically "main".
func writeEntryManifest(t *testing.T, workDir, sourceURL, ref string) {
	t.Helper()
	body := "stacks:\n  - " + sourceURL + "/.agentic-toolkit/catalog/stacks/default.yaml@" + ref + "\n"
	writeFile(t, filepath.Join(workDir, ".agentic-toolkit", "manifest.yaml"), body)
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return string(b)
}

// updateGolden rewrites every golden under testdata/golden from the run
// instead of comparing against it.
var updateGolden = flag.Bool("update-golden", false, "rewrite the goldens under testdata/golden from this run")

// goldenRun is what one run of the App left behind, with whatever differs
// between two runs of the same scenario replaced by placeholders.
type goldenRun struct {
	code   int
	stdout string
	// tree lists the files the run left, nil when the scenario does not
	// compare them.
	tree []string
}

// text is the golden form of r.
func (r goldenRun) text() string {
	var b strings.Builder
	fmt.Fprintf(&b, "exit: %d\n--- stdout\n%s", r.code, r.stdout)
	if r.tree != nil {
		b.WriteString("--- files\n")
		for _, f := range r.tree {
			b.WriteString(f + "\n")
		}
	}
	return b.String()
}

// goldenName turns a scenario name into a file name.
var goldenName = strings.NewReplacer(" ", "-", "/", "-")

// checkGolden compares r with testdata/golden/<suite>/<scenario>.txt, or
// writes it there under -update-golden.
func checkGolden(t *testing.T, suite, scenario string, r goldenRun) {
	t.Helper()
	path := filepath.Join("testdata", "golden", suite, goldenName.Replace(scenario)+".txt")
	got := r.text()
	if *updateGolden {
		writeFile(t, path, got)
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read the golden: %v (go test -run %s -update-golden writes it)", err, t.Name())
	}
	if got != string(want) {
		t.Errorf("the run differs from %s\ngot:\n%s\nwant:\n%s", path, got, want)
	}
}
