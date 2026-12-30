// Package rulescontract holds the Go code to the shared cases in
// contracts/agtk-rules, whose README documents their format.
package rulescontract

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"go.vipengele.org/cli/spec"

	"github.com/pedromvgomes/agentic-toolkit/internal/cli"
)

var casesDir = filepath.Join("..", "..", "..", "..", "contracts", "agtk-rules", "v1", "backlog")

type contractCase struct {
	Description string `json:"description"`
	Steps       []step `json:"steps"`
}

type step struct {
	Command   string     `json:"command"`
	Arguments arguments  `json:"arguments"`
	Clock     time.Time  `json:"clock"`
	GitHub    []exchange `json:"github"`
	Expect    answer     `json:"expect"`
}

// arguments are a command's arguments. A pointer is a flag the step either
// passes, empty or not, or leaves out.
type arguments struct {
	Owner      string  `json:"owner,omitempty"`
	Repo       string  `json:"repo,omitempty"`
	Number     int     `json:"number,omitempty"`
	TrustedApp *string `json:"trusted_app,omitempty"`
	SHA256     *string `json:"sha256,omitempty"`
	To         *string `json:"to,omitempty"`
	Retired    bool    `json:"retired,omitempty"`
}

// exchange is one request a step makes and what GitHub answers it with.
type exchange struct {
	Method  string                     `json:"method"`
	Path    string                     `json:"path"`
	Request map[string]json.RawMessage `json:"request,omitempty"`
	Status  int                        `json:"status"`
	Headers map[string]string          `json:"headers,omitempty"`
	// Body is a JSON answer, and Text one given byte for byte.
	Body json.RawMessage `json:"body,omitempty"`
	Text *string         `json:"text,omitempty"`
	// LeadingSpaces is how many spaces the answer starts with.
	LeadingSpaces int `json:"leading_spaces,omitempty"`
}

type answer struct {
	Result json.RawMessage `json:"result,omitempty"`
	Error  string          `json:"error,omitempty"`
}

// served answers a step's requests from its exchanges, in order.
type served struct {
	t    *testing.T
	left []exchange
}

func (s *served) RoundTrip(r *http.Request) (*http.Response, error) {
	if len(s.left) == 0 {
		s.t.Errorf("unlisted request: %s %s", r.Method, r.URL.RequestURI())
		return nil, io.ErrUnexpectedEOF
	}
	next := s.left[0]
	s.left = s.left[1:]
	want, err := url.Parse(next.Path)
	if err != nil {
		s.t.Fatalf("path %q: %v", next.Path, err)
	}
	if r.URL.Host != "api.github.com" || r.Method != next.Method || r.URL.Path != want.Path || !reflect.DeepEqual(r.URL.Query(), want.Query()) {
		s.t.Errorf("request %s %s, want %s %s", r.Method, r.URL, next.Method, next.Path)
	}
	if next.Request != nil {
		var sent map[string]json.RawMessage
		if err := json.NewDecoder(r.Body).Decode(&sent); err != nil {
			s.t.Errorf("%s %s: request body: %v", r.Method, next.Path, err)
		}
		for name, value := range next.Request {
			if !sameJSON(s.t, sent[name], value) {
				s.t.Errorf("%s %s: request %q is %s, want %s", r.Method, next.Path, name, sent[name], value)
			}
		}
	}
	body := []byte(next.Body)
	if next.Text != nil {
		body = []byte(*next.Text)
	}
	body = append(bytes.Repeat([]byte(" "), next.LeadingSpaces), body...)
	header := http.Header{}
	for name, value := range next.Headers {
		header.Set(name, value)
	}
	return &http.Response{StatusCode: next.Status, Header: header, Body: io.NopCloser(bytes.NewReader(body)), Request: r}, nil
}

// commandLine is the agtk command a step stands for.
func commandLine(t *testing.T, s step) []string {
	t.Helper()
	a := s.Arguments
	repo := a.Owner + "/" + a.Repo
	item := repo + "#" + strconv.Itoa(a.Number)
	flag := func(args []string, name string, value *string) []string {
		if value == nil {
			return args
		}
		return append(args, name+"="+*value)
	}
	args := []string{"backlog", s.Command, "--json"}
	switch s.Command {
	case "verify":
		args = flag(flag(append(args, item), "--trusted-app", a.TrustedApp), "--sha256", a.SHA256)
	case "labels":
		if a.Retired {
			args = append(args, "--retired")
		}
	case "list":
		args = append(args, "--repo="+repo)
	case "state":
		args = flag(append(args, item), "--to", a.To)
	default:
		t.Fatalf("%q is not a command of the contract", s.Command)
	}
	return args
}

// run answers one step with the agtk command itself, its requests served from
// the step.
func run(t *testing.T, s step) answer {
	t.Helper()
	github := &served{t: t, left: s.GitHub}
	previous := http.DefaultTransport
	http.DefaultTransport = github
	defer func() { http.DefaultTransport = previous }()

	dir := t.TempDir()
	env := map[string]string{"HOME": dir, "XDG_CONFIG_HOME": dir, "XDG_STATE_HOME": dir}
	var stdout, stderr bytes.Buffer
	code := cli.ExecuteApp(cli.Options{Env: &spec.Env{
		Stdin:   strings.NewReader(""),
		Stdout:  &stdout,
		Stderr:  &stderr,
		WorkDir: dir,
		LookupEnv: func(key string) (string, bool) {
			v, ok := env[key]
			return v, ok
		},
	}}, commandLine(t, s))
	for _, x := range github.left {
		t.Errorf("request never made: %s %s", x.Method, x.Path)
	}

	out := answer{Result: stdout.Bytes()}
	// A verify refusal is its result: the error beside it only words it again.
	if code != 0 && (s.Command != "verify" || stdout.Len() == 0) {
		out.Error = errorMessage(t, stderr.String())
	}
	return out
}

// errorMessage is the error a failed command reported. agtk prints it after
// its other lines, as "agtk: " and one row for each layer of the wrap chain.
func errorMessage(t *testing.T, stderr string) string {
	t.Helper()
	_, message, found := strings.Cut("\n"+stderr, "\nagtk: ")
	if !found {
		t.Fatalf("the command failed and reported no error: %q", stderr)
	}
	return strings.ReplaceAll(strings.TrimSuffix(message, "\n"), "\n  → ", ": ")
}

// sameJSON compares two JSON values as parsed. Absent is equal only to absent.
func sameJSON(t *testing.T, a, b []byte) bool {
	t.Helper()
	parse := func(raw []byte) any {
		var v any
		if len(raw) > 0 {
			if err := json.Unmarshal(raw, &v); err != nil {
				t.Fatalf("%q is not JSON: %v", raw, err)
			}
		}
		return v
	}
	return (len(a) == 0) == (len(b) == 0) && reflect.DeepEqual(parse(a), parse(b))
}

// readCases reads every case in dir, by file name.
func readCases(t *testing.T, dir string) map[string]contractCase {
	t.Helper()
	paths, err := filepath.Glob(filepath.Join(dir, "*.json"))
	if err != nil || len(paths) == 0 {
		t.Fatalf("no cases in %s: %v", dir, err)
	}
	cases := map[string]contractCase{}
	for _, path := range paths {
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var c contractCase
		decoder := json.NewDecoder(bytes.NewReader(raw))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&c); err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		if len(c.Steps) == 0 {
			t.Fatalf("%s has no steps", path)
		}
		cases[filepath.Base(path)] = c
	}
	return cases
}

func TestGoAnswersEveryCase(t *testing.T) {
	t.Setenv("GH_TOKEN", "the-token")
	for name, c := range readCases(t, casesDir) {
		t.Run(name, func(t *testing.T) {
			for i, s := range c.Steps {
				got := run(t, s)
				if got.Error != s.Expect.Error || !sameJSON(t, got.Result, s.Expect.Result) {
					t.Errorf("step %d answered\nresult: %s\nerror: %q\nwant\nresult: %s\nerror: %q",
						i+1, got.Result, got.Error, s.Expect.Result, s.Expect.Error)
				}
			}
		})
	}
}

// TestAnswerGeneratedCases answers the cases another program wrote to the
// directory AGTK_RULES_CASES names, in a file "answers" beside them. A case
// whose requests are not the ones agtk makes gets no answer.
func TestAnswerGeneratedCases(t *testing.T) {
	dir := os.Getenv("AGTK_RULES_CASES")
	if dir == "" {
		t.Skip("AGTK_RULES_CASES names no directory of cases")
	}
	t.Setenv("GH_TOKEN", "the-token")
	answers := map[string]answer{}
	for name, c := range readCases(t, dir) {
		t.Run(name, func(t *testing.T) {
			got := run(t, c.Steps[0])
			if !t.Failed() {
				answers[name] = got
			}
		})
	}
	raw, err := json.Marshal(answers)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "answers"), raw, 0o600); err != nil {
		t.Fatal(err)
	}
}
