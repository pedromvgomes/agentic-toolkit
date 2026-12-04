package cli

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/spf13/cobra"
)

// The flags are what a skill passes, so each is declared with its usage text
// and `--to` is required.
func TestTheStateCommandDeclaresItsFlags(t *testing.T) {
	cmd := newBacklogStateCmd(nil, clientSeam{})
	to := cmd.Flags().Lookup("to")
	if to == nil || to.Usage == "" || to.DefValue != "" {
		t.Errorf("--to = %+v, want a flag with usage text and no default", to)
	}
	if to.Annotations["cobra_annotation_bash_completion_one_required_flag"] == nil {
		t.Error("--to is not required")
	}
	json := cmd.Flags().Lookup("json")
	if json == nil || json.Usage == "" || json.DefValue != "false" {
		t.Errorf("--json = %+v, want a boolean flag with usage text", json)
	}
}

func TestTheClosesCommandDeclaresItsJSONFlag(t *testing.T) {
	json := newBacklogClosesCmd(nil, clientSeam{}).Flags().Lookup("json")
	if json == nil || json.Usage == "" || json.DefValue != "false" {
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

func runBacklogCmd(t *testing.T, build func(*Env, clientSeam) *cobra.Command, doer *routedDoer, args ...string) (stdout, stderr string, err error) {
	t.Helper()
	var out, errOut bytes.Buffer
	env := &Env{Stdin: strings.NewReader(""), Stdout: &out, Stderr: &errOut, WorkDir: t.TempDir()}
	cmd := build(env, clientSeam{doer: doer, getenv: environment(map[string]string{"GH_TOKEN": "ghp_test"})})
	cmd.SetArgs(args)
	cmd.SetContext(context.Background())
	err = cmd.Execute()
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
	out, errOut, err := runBacklogCmd(t, func(e *Env, s clientSeam) *cobra.Command {
		return newBacklogStateCmd(e, s)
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
	out, _, err := runBacklogCmd(t, func(e *Env, s clientSeam) *cobra.Command {
		return newBacklogStateCmd(e, s)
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
	_, errOut, err := runBacklogCmd(t, func(e *Env, s clientSeam) *cobra.Command {
		return newBacklogStateCmd(e, s)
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
	_, errOut, err := runBacklogCmd(t, func(e *Env, s clientSeam) *cobra.Command {
		return newBacklogStateCmd(e, s)
	}, doer, "acme/widgets#7", "--to", "agtk:in-progress")
	if err == nil || !strings.Contains(errOut, "has no agtk:in-progress: it waits for a person") {
		t.Errorf("err = %v stderr = %s", err, errOut)
	}
}

func TestTheStateCommandRefusesATargetAndAnItemItCannotUse(t *testing.T) {
	build := func(e *Env, s clientSeam) *cobra.Command {
		return newBacklogStateCmd(e, s)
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
	var out, errOut bytes.Buffer
	env := &Env{Stdin: strings.NewReader(""), Stdout: &out, Stderr: &errOut, WorkDir: t.TempDir()}
	cmd := newBacklogStateCmd(env, clientSeam{doer: doer, getenv: environment(nil)})
	cmd.SetArgs([]string{"acme/widgets#7", "--to", "none"})
	cmd.SetContext(context.Background())
	if err := cmd.Execute(); err == nil || len(doer.asked) != 0 {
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
	out, errOut, err := runBacklogCmd(t, func(e *Env, s clientSeam) *cobra.Command {
		return newBacklogClosesCmd(e, s)
	}, closesDoer(), "acme/widgets#5")
	if err != nil {
		t.Fatalf("err = %v stderr = %s", err, errOut)
	}
	if out != "Closes #5\nCloses #10\nCloses #20\n" {
		t.Errorf("stdout = %q", out)
	}
}

func TestTheClosesCommandPrintsItsAnswerAsJSON(t *testing.T) {
	out, _, err := runBacklogCmd(t, func(e *Env, s clientSeam) *cobra.Command {
		return newBacklogClosesCmd(e, s)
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
	_, _, err := runBacklogCmd(t, func(e *Env, s clientSeam) *cobra.Command {
		return newBacklogClosesCmd(e, s)
	}, doer, "acme/widgets#5")
	if err == nil || !strings.Contains(err.Error(), "acme/widgets#5") {
		t.Errorf("err = %v, want it to name the item", err)
	}
}

func TestTheClosesCommandRefusesAnItemItCannotParse(t *testing.T) {
	doer := closesDoer()
	_, _, err := runBacklogCmd(t, func(e *Env, s clientSeam) *cobra.Command {
		return newBacklogClosesCmd(e, s)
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
	var errOut bytes.Buffer
	env := &Env{Stdin: strings.NewReader(""), Stdout: refusingWriter{}, Stderr: &errOut, WorkDir: t.TempDir()}
	cmd := newBacklogStateCmd(env, clientSeam{doer: stateDoer(""), getenv: environment(map[string]string{"GH_TOKEN": "ghp_test"})})
	cmd.SetArgs([]string{"acme/widgets#7", "--to", "agtk:in-progress", "--json"})
	cmd.SetContext(context.Background())
	if err := cmd.Execute(); err == nil {
		t.Error("a JSON result written to a closed pipe exited zero")
	}
}
