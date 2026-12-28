package reviewrun

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	agentic "go.pedromvgomes.dev/agentic-driver"
	"go.pedromvgomes.dev/agentic-driver/agentictest"

	"github.com/pedromvgomes/agentic-toolkit/internal/provider"
	"github.com/pedromvgomes/agentic-toolkit/internal/review"
	"github.com/pedromvgomes/agentic-toolkit/internal/sessionreg"
)

// monitorCollector answers as the Daemon, keeps what is registered and appends
// a line to log for each registration, when log is named.
type monitorCollector struct {
	port int
	mu   sync.Mutex
	got  []sessionreg.RegistrationBody
}

func newMonitorCollector(t *testing.T, log string) *monitorCollector {
	t.Helper()
	recentClaude(t)
	c := &monitorCollector{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/identity" {
			_, _ = io.WriteString(w, `{"daemon":"`+sessionreg.IdentityName+`"}`)
			return
		}
		var body sessionreg.RegistrationBody
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode the registration: %v", err)
		}
		c.mu.Lock()
		defer c.mu.Unlock()
		c.got = append(c.got, body)
		if log != "" {
			appendLine(t, log, "register "+body.SessionID)
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(srv.Close)
	c.port = srv.Listener.Addr().(*net.TCPAddr).Port
	return c
}

func (c *monitorCollector) registered() []sessionreg.RegistrationBody {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.got
}

// recentClaude puts a claude first on PATH that says it is recent enough to be
// registered.
func recentClaude(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	// #nosec G306 -- a script that must be executable, in a test temp dir
	if err := os.WriteFile(filepath.Join(dir, "claude"), []byte("#!/bin/sh\necho '2.1.217 (Claude Code)'\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

func appendLine(t *testing.T, path, line string) {
	t.Helper()
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		t.Error(err)
		return
	}
	defer func() { _ = f.Close() }()
	_, _ = f.WriteString(line + "\n")
}

func monitorUnder(parent, dir string, port int) provider.Monitor {
	return provider.NewMonitor(func(key string) string {
		if key == "AGTK_SESSION_ID" {
			return parent
		}
		return ""
	}, dir, port, time.Now())
}

const monitoredAnswer = `{"type":"result","subtype":"success","is_error":false,"session_id":"s","result":"",` +
	`"structured_output":{"findings":[],"attacks":[]}}`

// invokeOnce makes one run through the production invoker against a fake CLI
// and returns what the fake saw.
func invokeOnce(t *testing.T, monitor provider.Monitor, providerName string) ([]string, map[string]string, agentic.Result) {
	t.Helper()
	fake := (&agentictest.Fake{Stdout: monitoredAnswer}).Build(t)
	inv := driverInvoker{binary: fake.Path(), monitor: monitor}
	res, err := inv.Invoke(context.Background(), review.Runner{Provider: providerName}, agentic.Request{
		Prompt: "review this", Timeout: time.Minute, WorkDir: t.TempDir(),
	})
	if err != nil && providerName == "claudecode" {
		t.Fatal(err)
	}
	seen := fake.Recorded(t)
	return seen.Args, seen.Env, res
}

func flagValue(args []string, flag string) string {
	if i := slices.Index(args, flag); i >= 0 && i+1 < len(args) {
		return args[i+1]
	}
	return ""
}

func TestARunIsLaunchedInTheSessionItWasRegisteredAs(t *testing.T) {
	t.Setenv("AGTK_SESSION_ID", "parent")
	c := newMonitorCollector(t, "")
	args, env, _ := invokeOnce(t, monitorUnder("parent", t.TempDir(), c.port), "claudecode")

	got := c.registered()
	if len(got) != 1 {
		t.Fatalf("registrations = %+v, want one", got)
	}
	id := got[0].SessionID
	if flagValue(args, "--session-id") != id || env["AGTK_SESSION_ID"] != id {
		t.Errorf("args = %q, AGTK_SESSION_ID = %q; want the registered id %q", args, env["AGTK_SESSION_ID"], id)
	}
	if env["CLAUDE_CODE_ENABLE_TELEMETRY"] != "1" {
		t.Error("a registered run has no telemetry")
	}
	if parent := os.Getenv("AGTK_SESSION_ID"); parent != "parent" {
		t.Errorf("this process's AGTK_SESSION_ID = %q", parent)
	}
}

// A version manager picks a claude by directory, so the one asked for its version
// is the one found where the review runs and not where agtk was started.
func TestTheVersionIsReadInTheDirectoryAReviewRunsIn(t *testing.T) {
	c := newMonitorCollector(t, "")
	bin, asked := t.TempDir(), filepath.Join(t.TempDir(), "asked")
	// #nosec G306 -- a script that must be executable, in a test temp dir
	if err := os.WriteFile(filepath.Join(bin, "claude"), []byte("#!/bin/sh\npwd -P >'"+asked+"'\necho 2.1.217\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	fake := (&agentictest.Fake{Stdout: monitoredAnswer}).Build(t)
	inv := driverInvoker{binary: fake.Path(), monitor: monitorUnder("parent", t.TempDir(), c.port)}
	work, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := inv.Invoke(context.Background(), review.Runner{Provider: "claudecode"}, agentic.Request{
		Prompt: "review this", Timeout: time.Minute, WorkDir: work,
	}); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(asked); err != nil || strings.TrimSpace(string(got)) != work {
		t.Errorf("the version was read in %q (%v), want %q", got, err, work)
	}
}

func TestARunWithNoParentSessionIsLaunchedAsItIs(t *testing.T) {
	c := newMonitorCollector(t, "")
	_, plain, _ := invokeOnce(t, provider.Monitor{}, "claudecode")
	args, env, _ := invokeOnce(t, monitorUnder("", "", c.port), "claudecode")
	if got := c.registered(); len(got) != 0 {
		t.Errorf("registered %+v, want nothing", got)
	}
	for _, name := range []string{"AGTK_SESSION_ID", "CLAUDE_CODE_ENABLE_TELEMETRY", "OTEL_LOGS_EXPORTER"} {
		if env[name] != plain[name] {
			t.Errorf("%s = %q", name, env[name])
		}
	}
	if slices.Contains(args, "--session-id") {
		t.Errorf("args = %q", args)
	}
}

func TestARunWithNoCollectorAnswersTheSameInASessionOfItsOwn(t *testing.T) {
	// Telemetry settings inherited from the machine would read as this run's.
	for _, name := range []string{"CLAUDE_CODE_ENABLE_TELEMETRY", "OTEL_LOGS_EXPORTER"} {
		t.Setenv(name, "")
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	_ = l.Close()

	_, _, want := invokeOnce(t, provider.Monitor{}, "claudecode")
	args, env, got := invokeOnce(t, monitorUnder("parent", "", port), "claudecode")
	if !reflect.DeepEqual(got, want) {
		t.Errorf("result = %+v, want %+v", got, want)
	}
	if id := env["AGTK_SESSION_ID"]; id == "" || id == "parent" || flagValue(args, "--session-id") != id {
		t.Errorf("args = %q, AGTK_SESSION_ID = %q; want an id of the run's own", args, id)
	}
	if env["CLAUDE_CODE_ENABLE_TELEMETRY"] != "" || env["OTEL_LOGS_EXPORTER"] != "" {
		t.Error("an unregistered run has telemetry")
	}
}

func TestACodexRunIsNotRegistered(t *testing.T) {
	c := newMonitorCollector(t, "")
	args, _, _ := invokeOnce(t, monitorUnder("parent", "", c.port), "codex")
	if got := c.registered(); len(got) != 0 {
		t.Errorf("registered %+v, want nothing", got)
	}
	if slices.Contains(args, "--session-id") {
		t.Errorf("args = %q", args)
	}
}

func TestReadingALimitRegistersNothing(t *testing.T) {
	c := newMonitorCollector(t, "")
	inv := driverInvoker{binary: filepath.Join(t.TempDir(), "claude"), monitor: monitorUnder("parent", "", c.port)}
	if _, err := inv.Limit(review.Runner{Provider: "claudecode"}); err != nil {
		t.Fatal(err)
	}
	if got := c.registered(); len(got) != 0 {
		t.Errorf("registered %+v, want nothing", got)
	}
}

const monitoredManifest = `version: 1
reviewers:
  absent:      {provider: codex,      model: gpt-6.2-sol, prompt: "builtin:correctness"}
  security:    {provider: claudecode, model: sonnet, prompt: "builtin:security"}
  correctness: {provider: claudecode, model: sonnet, prompt: "builtin:correctness"}
judge:     {provider: claudecode, model: opus,   prompt: "builtin:judge"}
validator: {provider: claudecode, model: sonnet, prompt: "builtin:validator"}
panels:
  first:
    reviewers: [absent]
    validate:  false
    fallback:  second
    judge:     {provider: codex, model: gpt-6.2-astra, prompt: "builtin:judge"}
    validator: {provider: codex, model: gpt-6.2-sol,   prompt: "builtin:validator"}
  second: {reviewers: [correctness, security], quorum: 2, validate: true}
defaults:
  worktree: first
  pr:       first
`

// A reviewer whose provider is not installed, then the fallback's two quorums
// of two reviewers, its validator and its judge: each run that starts is
// registered before it does, under an id no other has, in the repository rather
// than the directory the run works in.
func TestEveryRunOfAPanelIsRegisteredUnderItsOwnID(t *testing.T) {
	r, base := repoWithManifest(t, monitoredManifest)
	log := filepath.Join(t.TempDir(), "events")
	c := newMonitorCollector(t, log)

	answer := `{"type":"result","subtype":"success","is_error":false,"session_id":"s","result":"","structured_output":` +
		`{"findings":[{"id":"f1","path":"a.go","start_line":3,"end_line":3,"category":"correctness","severity":"AMBER",` +
		`"confidence":"high","issue":"a defect","failure_scenario":"it panics","evidence":"panic"}],"attacks":[],"verdict":"` +
		VerdictUpheld + `"}}`
	// Found on PATH rather than pinned, so that codex is not found at all.
	dir := t.TempDir()
	bin := filepath.Join(dir, "claude")
	script := "#!/bin/sh\nif [ \"$1\" = --version ]; then echo 2.1.217; exit; fi\ncat >/dev/null\necho \"launch $AGTK_SESSION_ID\" >>'" + log + "'\n" +
		"printf '%s' '" + answer + "'\n"
	// #nosec G306 -- a script that must be executable, in a test temp dir
	if err := os.WriteFile(bin, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", strings.Join([]string{dir, "/usr/bin", "/bin"}, string(os.PathListSeparator)))
	if found, err := exec.LookPath("codex"); err == nil {
		t.Skipf("codex is installed at %s, so it cannot be a missing provider", found)
	}

	out, err := Run(context.Background(), Options{
		Dir: r.dir, Base: base, Context: review.ContextWorktree,
		Monitor: monitorUnder("parent", r.dir, c.port),
	})
	if err != nil {
		t.Fatal(err)
	}
	if !out.Available || out.FallbackFrom != "first" {
		t.Fatalf("available = %v, fallback from %q: %s", out.Available, out.FallbackFrom, out.Reason)
	}

	got := c.registered()
	// The report of the missing run is beside the six that started.
	if len(got) != 6 || len(out.Reports) != 7 {
		t.Fatalf("%d registrations for %d runs, want 6 of each: %+v", len(got), len(out.Reports), out.Reports)
	}
	ids := map[string]bool{}
	for _, body := range got {
		ids[body.SessionID] = true
		if body.Cwd != r.dir || body.ParentSessionID != "parent" {
			t.Errorf("registered %+v, want the repository %s under parent", body, r.dir)
		}
	}
	if len(ids) != len(got) {
		t.Errorf("ids are shared between runs: %+v", got)
	}

	raw, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	registered, launched := map[string]bool{}, 0
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		event, id, _ := strings.Cut(line, " ")
		if event == "register" {
			registered[id] = true
			continue
		}
		launched++
		if !registered[id] {
			t.Errorf("run %q started before it was registered", id)
		}
		delete(registered, id)
	}
	if launched != 6 {
		t.Errorf("%d runs started, want 6", launched)
	}
}
