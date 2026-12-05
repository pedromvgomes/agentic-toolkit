package tests

import (
	"bytes"
	"errors"
	"io"
	"net/http"
	"regexp"
	"strings"
	"testing"

	"go.vipengele.org/cli/spec"

	"github.com/pedromvgomes/agentic-toolkit/internal/backlog"
	"github.com/pedromvgomes/agentic-toolkit/internal/cli"
	"github.com/pedromvgomes/agentic-toolkit/internal/cloudinit"
	"github.com/pedromvgomes/agentic-toolkit/internal/prwait"
)

// contractScenario is one command line of backlog, pr wait, guard or cloud
// run against both fronts.
type contractScenario struct {
	name string
	// setup prepares the environment and GitHub one front runs against. It
	// runs once per front, so a fake that records writes starts fresh.
	setup    func(t *testing.T)
	args     []string
	stdin    string
	wantCode int
}

// footerPayload is a hook payload whose commit carries an authoring footer.
const footerPayload = `{"tool_name":"Bash","tool_input":{"command":"git commit -m \"subject\n\nCo-Authored-By: Someone <s@example.com>\""},"cwd":"/tmp"}`

// cleanPayload is a hook payload whose commit carries none.
const cleanPayload = `{"tool_name":"Bash","tool_input":{"command":"git commit -m subject"},"cwd":"/tmp"}`

func onGitHub(handle func(r *http.Request) (int, string)) func(t *testing.T) {
	return func(t *testing.T) {
		t.Helper()
		withToken(t)
		useGitHub(t, handle)
	}
}

func onPR(edit func(pr *prGitHub)) func(t *testing.T) {
	return func(t *testing.T) {
		t.Helper()
		withToken(t)
		pr := cleanPR()
		if edit != nil {
			edit(pr)
		}
		useGitHub(t, pr.handle)
	}
}

func failingCheck(pr *prGitHub) {
	pr.runs = `[{"name":"build","status":"completed","conclusion":"failure","html_url":"https://github.com/o/r/runs/2"}]`
}

func noGitHub(t *testing.T) {
	t.Helper()
	isolatedConfig(t)
	useGitHub(t, func(*http.Request) (int, string) { return 404, `{"message":"Not Found"}` })
}

func emptyLabels(t *testing.T) {
	t.Helper()
	withToken(t)
	useGitHub(t, (&labelsOnGitHub{repo: "o/r"}).handle)
}

func cloudWith(key string) func(t *testing.T) {
	return func(t *testing.T) {
		t.Helper()
		clearCloudInitEnv(t)
		isolateGitConfig(t)
		t.Setenv(cloudinit.EnvSigningKey, key)
	}
}

// queuedItem answers the reads and label writes of agtk backlog state on
// o/r#7, which carries agtk:queued. refuseWrites makes every label write fail.
func queuedItem(refuseWrites bool) func(r *http.Request) (int, string) {
	return func(r *http.Request) (int, string) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/repos/o/r/issues/7":
			return 200, restIssue(7, "a title", "open", "", backlog.LabelQueued)
		case refuseWrites && strings.HasPrefix(r.URL.Path, "/repos/o/r/issues/7/labels"):
			return 403, `{"message":"Resource not accessible by personal access token"}`
		case r.Method == http.MethodPost && r.URL.Path == "/repos/o/r/issues/7/labels",
			r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, "/repos/o/r/issues/7/labels/"):
			return 200, "[]"
		}
		return 404, `{"message":"Not Found"}`
	}
}

// lastItemOfFeature answers the reads of agtk backlog closes on o/r#7, the
// one open sub-issue of Feature #9, which has no parent.
func lastItemOfFeature(r *http.Request) (int, string) {
	switch r.URL.Path {
	case "/repos/o/r/issues/7/parent":
		return 200, restIssue(9, "the feature", "open", "")
	case "/repos/o/r/issues/9/sub_issues":
		if r.URL.Query().Get("page") != "1" {
			return 200, "[]"
		}
		return 200, "[" + restIssue(7, "a title", "open", "") + "," + restIssue(6, "done", "closed", "completed") + "]"
	case "/repos/o/r/issues/9":
		return 200, restIssue(9, "the feature", "open", "")
	}
	return 404, `{"message":"Not Found"}`
}

func contractScenarios() []contractScenario {
	return []contractScenario{
		{"backlog labels", noGitHub, []string{"backlog", "labels"}, "", 0},
		{"backlog labels json", noGitHub, []string{"backlog", "labels", "--json"}, "", 0},
		{"backlog labels retired", noGitHub, []string{"backlog", "labels", "--retired"}, "", 0},
		{"backlog labels retired json", noGitHub, []string{"backlog", "labels", "--retired", "--json"}, "", 0},
		{"backlog labels sync", emptyLabels, []string{"backlog", "labels", "sync", "--repo", "o/r"}, "", 0},
		{"backlog labels sync full off a terminal", emptyLabels, []string{"backlog", "labels", "sync", "--repo", "o/r", "--full"}, "y\n", 1},
		{"backlog labels sync without a token", noGitHub, []string{"backlog", "labels", "sync", "--repo", "o/r"}, "", 1},
		{"backlog list", onGitHub(backlogOnGitHub), []string{"backlog", "list", "--repo", "o/r"}, "", 0},
		{"backlog list json", onGitHub(backlogOnGitHub), []string{"backlog", "list", "--repo", "o/r", "--json"}, "", 0},
		{"backlog list a malformed repository", onGitHub(backlogOnGitHub), []string{"backlog", "list", "--repo", "o"}, "", 1},
		{"backlog verify", onGitHub(trustedItem), []string{"backlog", "verify", "o/r#7"}, "", 0},
		{"backlog verify json", onGitHub(trustedItem), []string{"backlog", "verify", "o/r#7", "--json"}, "", 0},
		{"backlog verify refused", noGitHub, []string{"backlog", "verify", "o/r#7"}, "", 1},
		{"backlog verify refused json", onGitHub(func(*http.Request) (int, string) { return 404, `{"message":"Not Found"}` }),
			[]string{"backlog", "verify", "o/r#7", "--json"}, "", 1},
		{"backlog verify a malformed item", onGitHub(trustedItem), []string{"backlog", "verify", "o/r"}, "", 1},
		{"backlog state", onGitHub(queuedItem(false)), []string{"backlog", "state", "o/r#7", "--to", "agtk:in-progress"}, "", 0},
		{"backlog state json", onGitHub(queuedItem(false)), []string{"backlog", "state", "o/r#7", "--to", "none", "--json"}, "", 0},
		{"backlog state with its writes refused", onGitHub(queuedItem(true)),
			[]string{"backlog", "state", "o/r#7", "--to", "agtk:in-review"}, "", 1},
		{"backlog state to an unknown state", onGitHub(queuedItem(false)), []string{"backlog", "state", "o/r#7", "--to", "agtk:queued"}, "", 1},
		{"backlog state a malformed item", onGitHub(queuedItem(false)), []string{"backlog", "state", "o/r", "--to", "none"}, "", 1},
		{"backlog state without a token", noGitHub, []string{"backlog", "state", "o/r#7", "--to", "none"}, "", 1},
		{"backlog closes", onGitHub(lastItemOfFeature), []string{"backlog", "closes", "o/r#7"}, "", 0},
		{"backlog closes json", onGitHub(lastItemOfFeature), []string{"backlog", "closes", "o/r#7", "--json"}, "", 0},
		{"backlog closes a malformed item", onGitHub(lastItemOfFeature), []string{"backlog", "closes", "o/r#x"}, "", 1},
		{"backlog closes without a token", noGitHub, []string{"backlog", "closes", "o/r#7"}, "", 1},
		{"pr wait clean", onPR(nil), []string{"pr", "wait", "o/r#7"}, "", prwait.ExitClean},
		{"pr wait clean json", onPR(nil), []string{"pr", "wait", "o/r#7", "--json"}, "", prwait.ExitClean},
		{"pr wait action needed", onPR(failingCheck), []string{"pr", "wait", "o/r#7"}, "", prwait.ExitActionNeeded},
		{"pr wait action needed json", onPR(failingCheck), []string{"pr", "wait", "o/r#7", "--json"}, "", prwait.ExitActionNeeded},
		{"pr wait cap reached", onPR(func(pr *prGitHub) { pr.runs = `[{"name":"slow","status":"queued"}]` }),
			[]string{"pr", "wait", "o/r#7", "--poll", "1ms", "--cap", "5ms", "--json"}, "", prwait.ExitCapReached},
		{"pr wait closed", onPR(func(pr *prGitHub) { pr.state = "closed" }), []string{"pr", "wait", "o/r#7"}, "", prwait.ExitClosed},
		{"pr wait without a token", noGitHub, []string{"pr", "wait", "o/r#7", "--json"}, "", prwait.ExitCouldNotRead},
		{"pr wait a malformed pull request", onPR(nil), []string{"pr", "wait", "o/r"}, "", 1},
		{"pr wait a zero poll", onPR(nil), []string{"pr", "wait", "o/r#7", "--poll", "0s"}, "", 1},
		{"pr wait an empty lydite app", onPR(nil), []string{"pr", "wait", "o/r#7", "--lydite-app", " "}, "", 1},
		{"guard footers denies", noGitHub, []string{"guard", "footers"}, footerPayload, cli.GuardFootersExitCode},
		{"guard footers allows", noGitHub, []string{"guard", "footers"}, cleanPayload, 0},
		{"cloud init with nothing set", cloudWith(""), []string{"cloud", "init"}, "", 0},
		{"cloud init with a malformed key", cloudWith("not*base64"), []string{"cloud", "init"}, "", 1},
	}
}

// waitTiming is the poll count and elapsed time of a pr wait's verdict, text
// or JSON: a wait that ends on its cap polls as many times as the clock allows.
var waitTiming = regexp.MustCompile(`"elapsed_seconds": [0-9]+|"polls": [0-9]+|polls: [0-9]+, elapsed: [0-9hms.]+`)

// runContractFront runs sc against one front, the cobra front through
// ExecuteArgs and the spec front through the App.
func runContractFront(t *testing.T, sc contractScenario, viaSpec bool) frontRun {
	t.Helper()
	sc.setup(t)
	work := t.TempDir()
	var stdout, stderr bytes.Buffer
	var code int
	if viaSpec {
		env := &spec.Env{Stdin: strings.NewReader(sc.stdin), Stdout: &stdout, Stderr: &stderr, WorkDir: work}
		code = cli.ExecuteApp(cli.Options{Env: env}, sc.args)
	} else {
		env := &cli.Env{Stdin: strings.NewReader(sc.stdin), Stdout: &stdout, Stderr: &stderr, WorkDir: work}
		recordUpdateCheck(env)
		code = cli.ExecuteArgs(env, sc.args)
	}
	out := waitTiming.ReplaceAllString(stdout.String(), "<timing>")
	return frontRun{code: code, stdout: out}
}

func TestEveryContractCommandRunsTheSameUnderTheAppAsUnderCobra(t *testing.T) {
	for _, sc := range contractScenarios() {
		t.Run(sc.name, func(t *testing.T) {
			viaCobra := runContractFront(t, sc, false)
			viaSpec := runContractFront(t, sc, true)
			if viaCobra.code != sc.wantCode {
				t.Errorf("cobra front exited %d, want %d\n%s", viaCobra.code, sc.wantCode, viaCobra.stdout)
			}
			if viaSpec.code != viaCobra.code {
				t.Errorf("spec front exited %d, cobra front %d", viaSpec.code, viaCobra.code)
			}
			if viaSpec.stdout != viaCobra.stdout {
				t.Errorf("stdout differs\nspec:  %q\ncobra: %q", viaSpec.stdout, viaCobra.stdout)
			}
		})
	}
}

// runApp runs args through the App with stdin, and returns what it wrote.
func runApp(t *testing.T, stdin io.Reader, args ...string) (code int, stdout, stderr string) {
	t.Helper()
	var out, errOut bytes.Buffer
	env := &spec.Env{Stdin: stdin, Stdout: &out, Stderr: &errOut, WorkDir: t.TempDir()}
	code = cli.ExecuteApp(cli.Options{Env: env}, args)
	return code, out.String(), errOut.String()
}

// A usage error exits 2 on every command and writes nothing to stdout, so a
// caller reading stdout never takes the refusal for output, and none of
// these commands reaches GitHub for it.
func TestAUsageErrorExitsTwoAndWritesNothingToStdoutUnderTheApp(t *testing.T) {
	withToken(t)
	fake := useGitHub(t, cleanPR().handle)
	clearCloudInitEnv(t)
	isolateGitConfig(t)
	for _, args := range [][]string{
		{"pr", "wait"},
		{"pr", "wait", "o/r#7", "o/r#8"},
		{"pr", "wait", "o/r#7", "--poll", "soon"},
		{"pr", "wait", "o/r#7", "--cap", "1"},
		{"pr", "wait", "o/r#7", "--bogus"},
		{"pr", "bogus"},
		{"backlog", "bogus"},
		{"backlog", "list"},
		{"backlog", "list", "--repo", "o/r", "extra"},
		{"backlog", "verify"},
		{"backlog", "verify", "o/r#7", "--bogus"},
		{"backlog", "labels", "--bogus"},
		{"backlog", "state", "o/r#7"},
		{"backlog", "state", "--to", "none"},
		{"backlog", "closes"},
		{"backlog", "closes", "o/r#7", "--bogus"},
		{"backlog", "labels", "sync", "extra"},
		{"cloud", "bogus"},
		{"cloud", "init", "extra"},
		{"cloud", "init", "--bogus"},
		{"guard", "bogus"},
	} {
		code, stdout, stderr := runApp(t, strings.NewReader(""), args...)
		if code != 2 {
			t.Errorf("agtk %s exited %d, want 2: %s", strings.Join(args, " "), code, stderr)
		}
		if stdout != "" {
			t.Errorf("agtk %s wrote to stdout: %q", strings.Join(args, " "), stdout)
		}
		if stderr == "" {
			t.Errorf("agtk %s failed without saying why", strings.Join(args, " "))
		}
	}
	if len(fake.requests) != 0 {
		t.Errorf("requests made for a usage error: %v", fake.requests)
	}
}

// A failing check is action needed, exit 8, through the App: 2 is a usage
// error, which a caller fixes by changing its arguments rather than the code.
func TestPRWaitReportsActionNeededAsExitEightUnderTheApp(t *testing.T) {
	withToken(t)
	pr := cleanPR()
	failingCheck(pr)
	useGitHub(t, pr.handle)

	code, stdout, stderr := runApp(t, strings.NewReader(""), "pr", "wait", "o/r#7")
	if code != 8 || prwait.ExitActionNeeded != 8 {
		t.Fatalf("exit %d, ExitActionNeeded %d, want 8; stderr:\n%s", code, prwait.ExitActionNeeded, stderr)
	}
	if !strings.Contains(stdout, "o/r#7: action-needed") {
		t.Errorf("stdout does not name the verdict:\n%s", stdout)
	}
}

// failingReader fails every read, as a hook's closed or broken stdin does.
type failingReader struct{}

func (failingReader) Read([]byte) (int, error) { return 0, errors.New("stdin is gone") }

// Claude Code reads exit 2 from a PreToolUse hook as "block this tool call"
// and any other non-zero code as a hook error that lets the call run. So
// `guard footers` exits 2 for a denial, for a command line it does not
// accept and for input it cannot read, and never exits 1. A payload that is
// not JSON names no command to judge and is allowed.
func TestGuardFootersBlocksEveryFailureWithExitTwoUnderTheApp(t *testing.T) {
	isolatedConfig(t)
	for _, c := range []struct {
		name     string
		stdin    io.Reader
		args     []string
		wantCode int
		wantErr  string
	}{
		{"a denial", strings.NewReader(footerPayload), nil, 2, "Co-Authored-By"},
		{"an argument", strings.NewReader(cleanPayload), []string{"extra"}, 2, ""},
		{"an unknown flag", strings.NewReader(cleanPayload), []string{"--bogus"}, 2, ""},
		{"unreadable input", failingReader{}, nil, 2, "stdin is gone"},
		{"input that is not JSON", strings.NewReader("{not json"), nil, 0, ""},
		{"a clean command", strings.NewReader(cleanPayload), nil, 0, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			code, stdout, stderr := runApp(t, c.stdin, append([]string{"guard", "footers"}, c.args...)...)
			if code != c.wantCode {
				t.Errorf("exited %d, want %d: %s", code, c.wantCode, stderr)
			}
			if code == 1 {
				t.Error("exited 1, which Claude Code reads as a hook error and runs the command anyway")
			}
			if stdout != "" {
				t.Errorf("wrote to stdout: %q", stdout)
			}
			if !strings.Contains(stderr, c.wantErr) {
				t.Errorf("stderr does not say %q:\n%s", c.wantErr, stderr)
			}
		})
	}
}

// A denial is reported once, by the guard's own line: the error that carries
// the exit code is not printed after it.
func TestGuardFootersDenialPrintsOneLineUnderTheApp(t *testing.T) {
	isolatedConfig(t)
	_, _, stderr := runApp(t, strings.NewReader(footerPayload), "guard", "footers")
	if lines := strings.Split(strings.TrimRight(stderr, "\n"), "\n"); len(lines) != 1 || !strings.HasPrefix(lines[0], "blocked: ") {
		t.Errorf("stderr is not the one deny line:\n%s", stderr)
	}
}

// A refused item exits 1 and names the refusal on stderr; with --json the
// refusal is on stdout as well.
func TestBacklogVerifyRefusalExitsOneUnderTheApp(t *testing.T) {
	withToken(t)
	useGitHub(t, func(*http.Request) (int, string) { return 404, `{"message":"Not Found"}` })

	code, stdout, stderr := runApp(t, strings.NewReader(""), "backlog", "verify", "o/r#7", "--json")
	if code != 1 {
		t.Fatalf("exit %d, want 1; stderr:\n%s", code, stderr)
	}
	if !strings.Contains(stdout, `"kind": "could-not-determine"`) {
		t.Errorf("stdout does not carry the refusal:\n%s", stdout)
	}
	if !strings.Contains(stderr, "could not determine whether it is trusted") {
		t.Errorf("stderr does not name the refusal:\n%s", stderr)
	}
}

// A failed cloud init exits 1 and prints its failure once, without the
// generic error line after it.
func TestCloudInitFailureExitsOneAndPrintsOneLineUnderTheApp(t *testing.T) {
	clearCloudInitEnv(t)
	isolateGitConfig(t)
	t.Setenv(cloudinit.EnvSigningKey, "not*base64")

	code, _, stderr := runApp(t, strings.NewReader(""), "cloud", "init")
	if code != 1 {
		t.Fatalf("exit %d, want 1; stderr:\n%s", code, stderr)
	}
	if lines := strings.Split(strings.TrimRight(stderr, "\n"), "\n"); len(lines) != 1 || !strings.Contains(lines[0], "is not valid base64") {
		t.Errorf("stderr is not the one failure line:\n%s", stderr)
	}
}
