package provider

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
	"uuid"

	"github.com/pedromvgomes/agentic-toolkit/internal/sessionreg"
)

// collector answers as the Daemon and keeps what is registered with it.
type collector struct {
	port int
	mu   sync.Mutex
	got  []sessionreg.RegistrationBody
}

func (c *collector) registered() []sessionreg.RegistrationBody {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.got
}

// newCollector serves a collector and puts a claude on PATH that is recent
// enough for its runs to be registered.
func newCollector(t *testing.T, register http.HandlerFunc) *collector {
	t.Helper()
	c := &collector{}
	fakeClaude(t, "echo '2.1.217 (Claude Code)'")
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
		c.got = append(c.got, body)
		c.mu.Unlock()
		if register != nil {
			register(w, r)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(srv.Close)
	c.port = srv.Listener.Addr().(*net.TCPAddr).Port
	return c
}

func getenv(vars map[string]string) func(string) string {
	return func(key string) string { return vars[key] }
}

func TestAMonitorRegistersEachRunUnderItsParent(t *testing.T) {
	for _, tc := range []struct {
		name string
		vars map[string]string
		want sessionreg.RegistrationBody
	}{
		{
			name: "defaults",
			vars: map[string]string{"AGTK_SESSION_ID": "parent"},
			want: sessionreg.RegistrationBody{ParentSessionID: "parent", MonitoringEnvironment: "LOCAL"},
		},
		{
			name: "a GitHub Actions job",
			vars: map[string]string{"AGTK_SESSION_ID": "parent", "GITHUB_ACTIONS": "true"},
			want: sessionreg.RegistrationBody{ParentSessionID: "parent", MonitoringEnvironment: "GHA"},
		},
		{
			name: "a Claude Code cloud session",
			vars: map[string]string{"AGTK_SESSION_ID": "parent", "CLAUDE_CODE_REMOTE": "true"},
			want: sessionreg.RegistrationBody{ParentSessionID: "parent", MonitoringEnvironment: "CLAUDE_CLOUD"},
		},
		{
			name: "a parent that is another Claude session is not awaited",
			vars: map[string]string{"AGTK_SESSION_ID": "ci-42", "CLAUDE_CODE_SESSION_ID": "other", "AGTK_PROJECT": "billing", "AGTK_MONITORING_ENVIRONMENT": "AGENTIC_FACTORY", "CLAUDE_CODE_REMOTE": "true"},
			want: sessionreg.RegistrationBody{ParentSessionID: "ci-42", MonitoringEnvironment: "AGENTIC_FACTORY", Project: "billing"},
		},
		{
			name: "a Claude parent is awaited",
			vars: map[string]string{"AGTK_SESSION_ID": "parent", "CLAUDE_CODE_SESSION_ID": "parent"},
			want: sessionreg.RegistrationBody{ParentSessionID: "parent", MonitoringEnvironment: "LOCAL", AwaitParent: true},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := newCollector(t, nil)
			dir := t.TempDir()
			commandStart := time.Now().Add(-time.Hour)
			m := NewMonitor(getenv(tc.vars), dir, c.port, commandStart)
			first, second := m.Session(context.Background(), "claudecode", ""), m.Session(context.Background(), "claudecode", "")
			if first.ID == second.ID {
				t.Errorf("two runs share the id %q", first.ID)
			}
			got := c.registered()
			if len(got) != 2 {
				t.Fatalf("registrations = %+v, want two", got)
			}
			started := got[0].StartedAt
			if !started.Equal(commandStart) || started.Location() != time.UTC {
				t.Errorf("started_at = %v, want the command's start %v in UTC", started, commandStart)
			}
			for i, s := range []Session{first, second} {
				if _, err := uuid.Parse(s.ID); err != nil {
					t.Errorf("id %q is not a UUID: %v", s.ID, err)
				}
				if want := (Session{ID: s.ID, Registered: true, CollectorPort: c.port}); s != want {
					t.Errorf("session = %+v, want %+v", s, want)
				}
				want := tc.want
				want.SessionID, want.Cwd, want.StartedAt = s.ID, dir, started
				if got[i] != want {
					t.Errorf("registered %+v, want %+v", got[i], want)
				}
			}
		})
	}
}

func TestNothingIsRegisteredWithoutAParentSessionOrForCodex(t *testing.T) {
	c := newCollector(t, nil)
	for name, m := range map[string]Monitor{
		"zero":  {},
		"unset": NewMonitor(getenv(map[string]string{"CLAUDE_CODE_SESSION_ID": "x"}), "", c.port, time.Now()),
		"blank": NewMonitor(getenv(map[string]string{"AGTK_SESSION_ID": " \t"}), "", c.port, time.Now()),
	} {
		if m != (Monitor{}) {
			t.Errorf("%s: monitor = %+v, want the zero value", name, m)
		}
		if got := m.Session(context.Background(), "claudecode", ""); got != (Session{}) {
			t.Errorf("%s: session = %+v, want none", name, got)
		}
	}
	m := NewMonitor(getenv(map[string]string{"AGTK_SESSION_ID": "parent"}), "", c.port, time.Now())
	if got := m.Session(context.Background(), "codex", ""); got != (Session{}) {
		t.Errorf("codex: session = %+v, want none", got)
	}
	if got := c.registered(); len(got) != 0 {
		t.Errorf("registered %+v, want nothing", got)
	}
}

func TestAFailedRegistrationStillGivesTheRunItsID(t *testing.T) {
	c := newCollector(t, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusInternalServerError) })
	m := NewMonitor(getenv(map[string]string{"AGTK_SESSION_ID": "parent"}), "", c.port, time.Now())
	got := m.Session(context.Background(), "claudecode", "")
	if got.ID == "" || got.Registered {
		t.Errorf("session = %+v, want an id that is not registered", got)
	}
}

// The bound covers the probe and the post together, so a collector that never
// answers either costs a run no more than it.
func TestASlowCollectorDelaysARunByNoMoreThanTheBound(t *testing.T) {
	old := registrationTimeout
	registrationTimeout = 300 * time.Millisecond
	t.Cleanup(func() { registrationTimeout = old })

	release := make(chan struct{})
	stall := func(http.ResponseWriter, *http.Request) { <-release }
	identity := httptest.NewServer(http.HandlerFunc(stall))
	t.Cleanup(identity.Close)
	post := newCollector(t, stall)
	t.Cleanup(func() { close(release) })

	for name, port := range map[string]int{
		"probe": identity.Listener.Addr().(*net.TCPAddr).Port,
		"post":  post.port,
	} {
		m := NewMonitor(getenv(map[string]string{"AGTK_SESSION_ID": "parent"}), "", port, time.Now())
		start := time.Now()
		got := m.Session(context.Background(), "claudecode", "")
		if took := time.Since(start); took > time.Second {
			t.Errorf("%s: registration took %v", name, took)
		}
		if got.ID == "" || got.Registered {
			t.Errorf("%s: session = %+v, want an id that is not registered", name, got)
		}
	}
}

// fakeClaude puts a claude first on PATH that runs script, and returns what
// its calls were given, a line each.
func fakeClaude(t *testing.T, script string) func() string {
	t.Helper()
	dir := t.TempDir()
	log := filepath.Join(dir, "calls")
	// #nosec G306 -- a script that must be executable, in a test temp dir
	if err := os.WriteFile(filepath.Join(dir, "claude"), []byte("#!/bin/sh\necho \"$*\" >>'"+log+"'\n"+script+"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return func() string {
		raw, err := os.ReadFile(log)
		if err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
		return strings.TrimSpace(string(raw))
	}
}

// Registering turns the logs export on, so a run is registered only when its
// Claude Code is known to export past any proxy and to keep the headers of its
// managed settings off the collector's port.
func TestOnlyAClaudeThatExportsDirectlyIsRegistered(t *testing.T) {
	const direct = "echo '2.1.217 (Claude Code)'"
	for _, tc := range []struct {
		name, script string
		registered   bool
	}{
		{"older", "echo '2.1.216 (Claude Code)'", false},
		{"oldest that exports directly", direct, true},
		{"a later minor version", "echo '2.10.0 (Claude Code)'", true},
		{"not a version", "echo 'Claude Code'", false},
		{"no output", "", false},
		{"a failing command", direct + "; exit 1", false},
		// A version manager's shim answers for the directory it is run in.
		{"older where the run starts", "if [ -e old ]; then echo '2.1.216 (Claude Code)'; else " + direct + "; fi", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := newCollector(t, nil)
			calls := fakeClaude(t, tc.script)
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "old"), nil, 0o600); err != nil {
				t.Fatal(err)
			}
			got := NewMonitor(getenv(map[string]string{"AGTK_SESSION_ID": "parent"}), "", c.port, time.Now()).
				Session(context.Background(), "claudecode", dir)
			if got.ID == "" || got != (Session{ID: got.ID, Registered: tc.registered, CollectorPort: c.port}) {
				t.Errorf("session = %+v, want an id with registered = %v", got, tc.registered)
			}
			if n := len(c.registered()); (n == 1) != tc.registered || n > 1 {
				t.Errorf("%d registrations reached the collector, want registered = %v", n, tc.registered)
			}
			if got := calls(); got != "--version" {
				t.Errorf("claude was called with %q, want --version once", got)
			}
		})
	}
}

// A caller that drops the error still sees no version.
func TestAVersionThatCannotBeReadIsEmpty(t *testing.T) {
	for name, script := range map[string]string{
		"a failing command": "echo '2.1.217 (Claude Code)'; exit 1",
		"not a version":     "echo 'Claude Code'",
	} {
		t.Run(name, func(t *testing.T) {
			fakeClaude(t, script)
			if got, err := ClaudeVersion(context.Background(), ""); got != "" || err == nil {
				t.Errorf("ClaudeVersion = %q, %v; want no version and an error", got, err)
			}
		})
	}
}

// Claude Code sends the generic headers with the logs, so a shell that needs
// them for its own exporters has no registered run.
func TestAShellThatExportsHeadersOfItsOwnHasNoRegisteredRun(t *testing.T) {
	for _, tc := range []struct {
		telemetry, headers string
		registered         bool
	}{
		{"1", "authorization=Bearer t", false},
		{" True ", "authorization=Bearer t", false},
		{"1", "", true},
		{"0", "authorization=Bearer t", true},
		{"", "authorization=Bearer t", true},
	} {
		c := newCollector(t, nil)
		got := NewMonitor(getenv(map[string]string{
			"AGTK_SESSION_ID":              "parent",
			"CLAUDE_CODE_ENABLE_TELEMETRY": tc.telemetry,
			"OTEL_EXPORTER_OTLP_HEADERS":   tc.headers,
		}), "", c.port, time.Now()).Session(context.Background(), "claudecode", "")
		if got.ID == "" || got.Registered != tc.registered || (len(c.registered()) == 1) != tc.registered {
			t.Errorf("telemetry %q, headers %q: session = %+v with %d registrations, want registered = %v",
				tc.telemetry, tc.headers, got, len(c.registered()), tc.registered)
		}
	}
}
