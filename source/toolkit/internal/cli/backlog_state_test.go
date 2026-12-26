package cli

import (
	"bytes"
	"errors"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	vcli "go.vipengele.org/cli/core"
	"go.vipengele.org/cli/spec"
)

// specFlag returns the flag of cmd named name, as type F, or nil.
func specFlag[F spec.Flag](cmd *spec.Command, name string) F {
	var zero F
	for _, f := range cmd.Flags {
		if f.Name() == name {
			if typed, ok := f.(F); ok {
				return typed
			}
		}
	}
	return zero
}

// The flags are what a skill passes, so each is declared with its usage text
// and `--to` is required.
func TestTheStateCommandDeclaresItsFlags(t *testing.T) {
	cmd := newBacklogStateSpec(clientSeam{})
	to := specFlag[*spec.FlagOf[string]](cmd, "to")
	if to == nil || to.Usage() == "" || to.Default() != "" {
		t.Errorf("--to = %+v, want a flag with usage text and no default", to)
	}
	json := specFlag[*spec.FlagOf[bool]](cmd, "json")
	if json == nil || json.Usage() == "" || json.Default() {
		t.Errorf("--json = %+v, want a boolean flag with usage text", json)
	}
	doer := stateDoer("")
	_, errOut, err := runBacklogCmd(t, func(s clientSeam) *spec.Command {
		return newBacklogStateSpec(s)
	}, doer, "acme/widgets#7")
	var exit *commandExit
	if !errors.As(err, &exit) || exit.code != 2 || !strings.Contains(errOut, "--to") {
		t.Errorf("without --to: err = %v stderr = %s, want a usage error naming --to", err, errOut)
	}
	if len(doer.asked) != 0 {
		t.Errorf("without --to the command reached the network: %v", doer.asked)
	}
}

func TestTheClosesCommandDeclaresItsJSONFlag(t *testing.T) {
	json := specFlag[*spec.FlagOf[bool]](newBacklogClosesSpec(clientSeam{}), "json")
	if json == nil || json.Usage() == "" || json.Default() {
		t.Errorf("--json = %+v, want a boolean flag with usage text", json)
	}
}

// routedDoer answers each request from a function of its method and path and
// records what was asked.
type routedDoer struct {
	mu     sync.Mutex
	asked  []string
	answer func(method, path string) (int, string)
}

func (d *routedDoer) Do(req *http.Request) (*http.Response, error) {
	d.mu.Lock()
	d.asked = append(d.asked, req.Method+" "+req.URL.Path)
	d.mu.Unlock()
	status, body := d.answer(req.Method, req.URL.Path)
	return &http.Response{StatusCode: status, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body))}, nil
}

// isolatedSpecEnv is an execution environment over the given streams whose
// environment holds nothing but configuration and state directories of the
// test's own, so an App run never reads the developer's own config.yaml.
func isolatedSpecEnv(t *testing.T, workDir string, stdout, stderr io.Writer) *spec.Env {
	t.Helper()
	dir := t.TempDir()
	vars := map[string]string{
		"XDG_CONFIG_HOME": filepath.Join(dir, "config"),
		"XDG_STATE_HOME":  filepath.Join(dir, "state"),
	}
	return &spec.Env{
		Stdin: strings.NewReader(""), Stdout: stdout, Stderr: stderr, WorkDir: workDir,
		LookupEnv: func(key string) (string, bool) {
			v, ok := vars[key]
			return v, ok
		},
	}
}

// commandExit is a command that exited non-zero, with what it wrote to
// standard error.
type commandExit struct {
	code   int
	stderr string
}

func (e *commandExit) Error() string { return e.stderr }

// runSpec runs cmd under a root of its own against stdout and stderr and
// returns a *commandExit when it exits non-zero.
func runSpec(t *testing.T, cmd *spec.Command, stdout, stderr io.Writer, args ...string) error {
	t.Helper()
	var errOut bytes.Buffer
	env := &spec.Env{Stdin: strings.NewReader(""), Stdout: stdout, Stderr: io.MultiWriter(stderr, &errOut), WorkDir: t.TempDir()}
	root := &spec.Command{Name: "agtk", Commands: []*spec.Command{cmd}}
	if code := vcli.ExecuteArgs(env, root, append([]string{cmd.Name}, args...)); code != 0 {
		return &commandExit{code: code, stderr: errOut.String()}
	}
	return nil
}

func runBacklogCmd(t *testing.T, build func(clientSeam) *spec.Command, doer *routedDoer, args ...string) (stdout, stderr string, err error) {
	t.Helper()
	var out, errOut bytes.Buffer
	cmd := build(clientSeam{doer: doer, getenv: environment(map[string]string{"GH_TOKEN": "ghp_test"})})
	err = runSpec(t, cmd, &out, &errOut, args...)
	return out.String(), errOut.String(), err
}

const queuedIssue = `{"number":7,"title":"t","state":"open","labels":[{"name":"agtk:queued"},{"name":"agtk:backlog-item"}]}`

func stateDoer(failRemoveOf string) *routedDoer {
	return &routedDoer{answer: func(method, path string) (int, string) {
		switch {
		case method == http.MethodGet && path == "/repos/acme/widgets/issues/7":
			return 200, queuedIssue
		case method == http.MethodDelete && strings.HasSuffix(path, "/"+failRemoveOf):
			return 403, `{"message":"Forbidden"}`
		case method == http.MethodDelete:
			return 200, `[]`
		default:
			return 200, `[]`
		}
	}}
}

func TestTheStateCommandSwapsQueuedForInProgress(t *testing.T) {
	doer := stateDoer("")
	out, errOut, err := runBacklogCmd(t, func(s clientSeam) *spec.Command {
		return newBacklogStateSpec(s)
	}, doer, "acme/widgets#7", "--to", "agtk:in-progress")
	if err != nil {
		t.Fatalf("err = %v stderr = %s", err, errOut)
	}
	if out != "removed agtk:queued\nadded agtk:in-progress\n" {
		t.Errorf("stdout = %q", out)
	}
	if errOut != "" {
		t.Errorf("stderr = %q, want nothing", errOut)
	}
	want := []string{
		"GET /repos/acme/widgets/issues/7",
		"DELETE /repos/acme/widgets/issues/7/labels/agtk:queued",
		"POST /repos/acme/widgets/issues/7/labels",
	}
	if strings.Join(doer.asked, "|") != strings.Join(want, "|") {
		t.Errorf("requests = %v, want %v", doer.asked, want)
	}
}

func TestTheStateCommandPrintsItsResultAsJSON(t *testing.T) {
	out, _, err := runBacklogCmd(t, func(s clientSeam) *spec.Command {
		return newBacklogStateSpec(s)
	}, stateDoer(""), "acme/widgets#7", "--to", "agtk:needs-human", "--json")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"number": 7`, `"to": "agtk:needs-human"`, `"agtk:queued"`, `"still_queued": false`} {
		if !strings.Contains(out, want) {
			t.Errorf("stdout lacks %s:\n%s", want, out)
		}
	}
}

func TestAFailedRemovalOfQueuedIsNamedLoudlyAndFailsTheCommand(t *testing.T) {
	_, errOut, err := runBacklogCmd(t, func(s clientSeam) *spec.Command {
		return newBacklogStateSpec(s)
	}, stateDoer("agtk:queued"), "acme/widgets#7", "--to", "agtk:failed")
	if err == nil {
		t.Fatal("a refused removal exited zero")
	}
	for _, want := range []string{"could not remove agtk:queued", "STILL CARRIES agtk:queued"} {
		if !strings.Contains(errOut, want) {
			t.Errorf("stderr lacks %q:\n%s", want, errOut)
		}
	}
}

func TestTheStateCommandNamesAnItemLeftWithNoStateLabel(t *testing.T) {
	doer := &routedDoer{answer: func(method, path string) (int, string) {
		switch {
		case method == http.MethodGet:
			return 200, queuedIssue
		case method == http.MethodPost:
			return 422, `{"message":"label does not exist"}`
		}
		return 200, `[]`
	}}
	_, errOut, err := runBacklogCmd(t, func(s clientSeam) *spec.Command {
		return newBacklogStateSpec(s)
	}, doer, "acme/widgets#7", "--to", "agtk:in-progress")
	if err == nil || !strings.Contains(errOut, "reads as ready to queue") {
		t.Errorf("err = %v stderr = %s", err, errOut)
	}
}

func TestTheStateCommandRefusesATargetAndAnItemItCannotUse(t *testing.T) {
	build := func(s clientSeam) *spec.Command {
		return newBacklogStateSpec(s)
	}
	for _, args := range [][]string{
		{"acme/widgets#7", "--to", "agtk:queued"},
		{"acme/widgets#7", "--to", "agtk:feature"},
		{"acme/widgets", "--to", "none"},
	} {
		doer := stateDoer("")
		if _, _, err := runBacklogCmd(t, build, doer, args...); err == nil {
			t.Errorf("%v was accepted", args)
		}
		if len(doer.asked) != 0 {
			t.Errorf("%v reached the network: %v", args, doer.asked)
		}
	}
}

func TestTheStateCommandWithNoTokenWritesNothing(t *testing.T) {
	doer := stateDoer("")
	cmd := newBacklogStateSpec(clientSeam{doer: doer, getenv: environment(nil)})
	if err := runSpec(t, cmd, io.Discard, io.Discard, "acme/widgets#7", "--to", "none"); err == nil || len(doer.asked) != 0 {
		t.Errorf("err = %v, requests = %v", err, doer.asked)
	}
}

func closesDoer() *routedDoer {
	return &routedDoer{answer: func(method, path string) (int, string) {
		switch path {
		case "/repos/acme/widgets/issues/5/parent":
			return 200, `{"number":10,"state":"open"}`
		case "/repos/acme/widgets/issues/10/sub_issues":
			return 200, `[{"number":4,"state":"closed"},{"number":5,"state":"open"}]`
		case "/repos/acme/widgets/issues/10/parent":
			return 200, `{"number":20,"state":"open"}`
		case "/repos/acme/widgets/issues/20/sub_issues":
			return 200, `[{"number":10,"state":"open"}]`
		}
		return 404, `{"message":"Not Found"}`
	}}
}

func TestTheClosesCommandPrintsOneLinePerIssueTheMergeCloses(t *testing.T) {
	out, errOut, err := runBacklogCmd(t, func(s clientSeam) *spec.Command {
		return newBacklogClosesSpec(s)
	}, closesDoer(), "acme/widgets#5")
	if err != nil {
		t.Fatalf("err = %v stderr = %s", err, errOut)
	}
	if out != "Closes #5\nCloses #10\nCloses #20\n" {
		t.Errorf("stdout = %q", out)
	}
}

func TestTheClosesCommandPrintsItsAnswerAsJSON(t *testing.T) {
	out, _, err := runBacklogCmd(t, func(s clientSeam) *spec.Command {
		return newBacklogClosesSpec(s)
	}, closesDoer(), "acme/widgets#5", "--json")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"number": 5`, `"feature": 10`, `"initiative": 20`, `"closes": [`} {
		if !strings.Contains(out, want) {
			t.Errorf("stdout lacks %s:\n%s", want, out)
		}
	}
}

func TestTheClosesCommandNamesWhatItCouldNotRead(t *testing.T) {
	doer := &routedDoer{answer: func(string, string) (int, string) { return 500, `{"message":"boom"}` }}
	_, _, err := runBacklogCmd(t, func(s clientSeam) *spec.Command {
		return newBacklogClosesSpec(s)
	}, doer, "acme/widgets#5")
	if err == nil || !strings.Contains(err.Error(), "acme/widgets#5") {
		t.Errorf("err = %v, want it to name the item", err)
	}
}

func TestTheClosesCommandRefusesAnItemItCannotParse(t *testing.T) {
	doer := closesDoer()
	_, _, err := runBacklogCmd(t, func(s clientSeam) *spec.Command {
		return newBacklogClosesSpec(s)
	}, doer, "widgets#5")
	if err == nil || len(doer.asked) != 0 {
		t.Errorf("err = %v, requests = %v", err, doer.asked)
	}
}

type refusingWriter struct{}

func (refusingWriter) Write([]byte) (int, error) { return 0, io.ErrClosedPipe }

// A result that cannot be written is an error, not a silent success: a caller
// reading the JSON would otherwise take no output for a clean change.
func TestAJSONResultThatCannotBeWrittenFailsTheStateCommand(t *testing.T) {
	cmd := newBacklogStateSpec(clientSeam{doer: stateDoer(""), getenv: environment(map[string]string{"GH_TOKEN": "ghp_test"})})
	if err := runSpec(t, cmd, refusingWriter{}, io.Discard, "acme/widgets#7", "--to", "agtk:in-progress", "--json"); err == nil {
		t.Error("a JSON result written to a closed pipe exited zero")
	}
}

// 0 names no pull request, so a refused value never stands for one.
func TestARefusedStackOnNamesNoPullRequest(t *testing.T) {
	for _, s := range []string{"", "0", "-3", "+3", "abc"} {
		if number, err := parseStackOn(s); err == nil || number != 0 {
			t.Errorf("parseStackOn(%q) = %d, %v", s, number, err)
		}
	}
}
