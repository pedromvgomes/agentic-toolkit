package tests

import (
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"sync"
	"testing"

	"go.pedromvgomes.dev/agentic-driver/agentictest"

	"github.com/pedromvgomes/agentic-toolkit/internal/sessionreg"
)

// monitoredSession puts the test inside a session whose collector is on the
// configured port, and returns what is registered with it. The claude on PATH is
// wrapped in one that reports a version recent enough to be registered.
func monitoredSession(t *testing.T) func() []sessionreg.RegistrationBody {
	t.Helper()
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
	t.Setenv("AGTK_SESSION_ID", "parent")
	claude, err := exec.LookPath("claude")
	if err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	script := "#!/bin/sh\nif [ \"$1\" = --version ]; then echo 2.1.217; exit; fi\nexec '" + claude + "' \"$@\"\n"
	// #nosec G306 -- a script that must be executable, in a test temp dir
	if err := os.WriteFile(filepath.Join(bin, "claude"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("AGTK_USAGE_COLLECTOR_PORT", strconv.Itoa(srv.Listener.Addr().(*net.TCPAddr).Port))
	return func() []sessionreg.RegistrationBody {
		mu.Lock()
		defer mu.Unlock()
		return got
	}
}

func wantOneRegistration(t *testing.T, got []sessionreg.RegistrationBody, dir string) {
	t.Helper()
	if len(got) != 1 || got[0].ParentSessionID != "parent" || got[0].Cwd != dir {
		t.Errorf("registrations = %+v, want one under parent in %s", got, dir)
	}
}

func TestMemoryCurateRegistersItsRun(t *testing.T) {
	work := curateProject(t, curateReport(), false)
	registered := monitoredSession(t)

	if stdout, stderr, err := runCLI(t, work, "memory", "curate"); err != nil {
		t.Fatalf("memory curate: %v\n%s%s", err, stdout, stderr)
	}
	wantOneRegistration(t, registered(), work)
}

func TestCodeReviewRunRegistersItsRuns(t *testing.T) {
	dir, base := reviewRepo(t)
	writeIn(t, dir, ".agentic-toolkit/code-review/manifest.yaml", `version: 1
reviewers:
  correctness: {provider: claudecode, model: sonnet, prompt: builtin:correctness}
panels:
  only: {reviewers: [correctness], validate: false}
defaults: {worktree: only, pr: only}
`)
	fake := (&agentictest.Fake{Stdout: `{"type":"result","subtype":"success","is_error":false,"session_id":"s","result":"",` +
		`"structured_output":{"findings":[],"attacks":[]}}`}).Build(t)
	bin := t.TempDir()
	if err := os.Symlink(fake.Path(), filepath.Join(bin, "claude")); err != nil {
		t.Fatalf("link the fake as claude: %v", err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	registered := monitoredSession(t)

	if stdout, stderr, err := runCLI(t, dir, "code-review", "run", "--base", base); err != nil {
		t.Fatalf("code-review run: %v\n%s%s", err, stdout, stderr)
	}
	wantOneRegistration(t, registered(), dir)
}
