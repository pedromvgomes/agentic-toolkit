package provider

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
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

func newCollector(t *testing.T, register http.HandlerFunc) *collector {
	t.Helper()
	c := &collector{}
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
			before := time.Now()
			m := NewMonitor(getenv(tc.vars), dir, c.port)
			after := time.Now()
			// A run launched later than the Monitor was made sends the Monitor's time.
			time.Sleep(time.Millisecond)
			first, second := m.Session(context.Background(), "claudecode"), m.Session(context.Background(), "claudecode")
			if first.ID == second.ID {
				t.Errorf("two runs share the id %q", first.ID)
			}
			got := c.registered()
			if len(got) != 2 {
				t.Fatalf("registrations = %+v, want two", got)
			}
			started := got[0].StartedAt
			if started.Before(before.Round(0)) || started.After(after.Round(0)) {
				t.Errorf("started_at = %v, want the time the Monitor was made, %v to %v", started, before, after)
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
		"unset": NewMonitor(getenv(map[string]string{"CLAUDE_CODE_SESSION_ID": "x"}), "", c.port),
		"blank": NewMonitor(getenv(map[string]string{"AGTK_SESSION_ID": " \t"}), "", c.port),
	} {
		if m != (Monitor{}) {
			t.Errorf("%s: monitor = %+v, want the zero value", name, m)
		}
		if got := m.Session(context.Background(), "claudecode"); got != (Session{}) {
			t.Errorf("%s: session = %+v, want none", name, got)
		}
	}
	m := NewMonitor(getenv(map[string]string{"AGTK_SESSION_ID": "parent"}), "", c.port)
	if got := m.Session(context.Background(), "codex"); got != (Session{}) {
		t.Errorf("codex: session = %+v, want none", got)
	}
	if got := c.registered(); len(got) != 0 {
		t.Errorf("registered %+v, want nothing", got)
	}
}

func TestAFailedRegistrationStillGivesTheRunItsID(t *testing.T) {
	c := newCollector(t, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusInternalServerError) })
	m := NewMonitor(getenv(map[string]string{"AGTK_SESSION_ID": "parent"}), "", c.port)
	got := m.Session(context.Background(), "claudecode")
	if got.ID == "" || got.Registered {
		t.Errorf("session = %+v, want an id that is not registered", got)
	}
}

// The bound covers the probe and the post together, so a collector that never
// answers either costs a run no more than it.
func TestASlowCollectorDelaysARunByNoMoreThanTheBound(t *testing.T) {
	old := registrationTimeout
	registrationTimeout = 50 * time.Millisecond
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
		m := NewMonitor(getenv(map[string]string{"AGTK_SESSION_ID": "parent"}), "", port)
		start := time.Now()
		got := m.Session(context.Background(), "claudecode")
		if took := time.Since(start); took > time.Second {
			t.Errorf("%s: registration took %v", name, took)
		}
		if got.ID == "" || got.Registered {
			t.Errorf("%s: session = %+v, want an id that is not registered", name, got)
		}
	}
}
