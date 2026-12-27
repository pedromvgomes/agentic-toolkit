package tests

import (
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/pedromvgomes/agentic-toolkit/internal/curator"
	"github.com/pedromvgomes/agentic-toolkit/internal/provider"
	"github.com/pedromvgomes/agentic-toolkit/internal/sessionreg"
)

// monitored is a Monitor under a parent session, against a collector whose
// registrations the returned function reads.
func monitored(t *testing.T, dir string) (provider.Monitor, func() []sessionreg.RegistrationBody) {
	t.Helper()
	recentClaude(t)
	var mu sync.Mutex
	var got []sessionreg.RegistrationBody
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/identity" {
			_, _ = io.WriteString(w, `{"daemon":"`+sessionreg.IdentityName+`"}`)
			return
		}
		var body sessionreg.RegistrationBody
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode the registration: %v", err)
		}
		mu.Lock()
		defer mu.Unlock()
		got = append(got, body)
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(srv.Close)
	getenv := func(key string) string {
		if key == "AGTK_SESSION_ID" {
			return "parent"
		}
		return ""
	}
	m := provider.NewMonitor(getenv, dir, srv.Listener.Addr().(*net.TCPAddr).Port, time.Now())
	return m, func() []sessionreg.RegistrationBody {
		mu.Lock()
		defer mu.Unlock()
		return got
	}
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

func TestACurationRunIsLaunchedInTheSessionItWasRegisteredAs(t *testing.T) {
	dir := t.TempDir()
	m, registered := monitored(t, dir)
	fake, _, err := run(t, curatedEnvelope, curator.Options{Monitor: m})
	if err != nil {
		t.Fatal(err)
	}
	got := registered()
	if len(got) != 1 || got[0].Cwd != dir {
		t.Fatalf("registrations = %+v, want one in %s", got, dir)
	}
	seen := fake.Recorded(t)
	at := slices.Index(seen.Args, "--session-id")
	if at < 0 || seen.Args[at+1] != got[0].SessionID || seen.Env["AGTK_SESSION_ID"] != got[0].SessionID {
		t.Errorf("args = %q, AGTK_SESSION_ID = %q; want the registered id %q", seen.Args, seen.Env["AGTK_SESSION_ID"], got[0].SessionID)
	}
}

func TestACheckRegistersNothing(t *testing.T) {
	m, registered := monitored(t, t.TempDir())
	fake, _, err := run(t, curatedEnvelope, curator.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := curator.Check(curator.Options{
		Provider: "claudecode", Binary: fake.Path(), WorkDir: t.TempDir(), Monitor: m,
	}); err != nil {
		t.Fatal(err)
	}
	if got := registered(); len(got) != 0 {
		t.Errorf("registered %+v, want nothing", got)
	}
}
