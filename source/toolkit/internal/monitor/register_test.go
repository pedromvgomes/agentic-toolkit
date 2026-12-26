package monitor

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pedromvgomes/agentic-toolkit/internal/collector"
)

var registration = collector.RegistrationBody{
	SessionID:             "s1",
	ParentSessionID:       "p1",
	Cwd:                   "/work/repo",
	MonitoringEnvironment: "LOCAL",
	Project:               "proj",
}

// daemonStub identifies itself as the Daemon and hands every other request to
// sessions.
func daemonStub(t *testing.T, sessions http.HandlerFunc) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/identity" {
			_, _ = w.Write([]byte(`{"daemon":"` + collector.IdentityName + `"}`))
			return
		}
		sessions(w, r)
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

func TestRegisterReportsNoDaemonWhenNothingListens(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	url := srv.URL
	srv.Close()
	if ok, err := registerAt(context.Background(), url, registration); ok || err != nil {
		t.Errorf("got %v, %v", ok, err)
	}
}

func TestRegisterSendsNothingToAForeignListener(t *testing.T) {
	var posts atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			posts.Add(1)
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(srv.Close)
	if ok, err := registerAt(context.Background(), srv.URL, registration); ok || err != nil {
		t.Errorf("got %v, %v", ok, err)
	}
	if n := posts.Load(); n != 0 {
		t.Errorf("%d POSTs reached a foreign listener", n)
	}
}

func TestRegisterReportsAListenerThatDoesNotIdentifyItselfInTime(t *testing.T) {
	var posts atomic.Int32
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			posts.Add(1)
		}
		<-release
	}))
	t.Cleanup(srv.Close)
	// Runs before the server's Close, which waits for the handler.
	t.Cleanup(func() { close(release) })
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if ok, err := registerAt(ctx, srv.URL, registration); ok || err == nil {
		t.Errorf("got %v, %v", ok, err)
	}
	if n := posts.Load(); n != 0 {
		t.Errorf("%d POSTs reached a listener that never identified itself", n)
	}
}

func TestRegisterPostsTheBodyToTheDaemon(t *testing.T) {
	var got string
	url := daemonStub(t, func(w http.ResponseWriter, r *http.Request) {
		data, _ := io.ReadAll(r.Body)
		got = r.Method + " " + r.URL.Path + " " + r.Header.Get("Content-Type") + " " + string(data)
		w.WriteHeader(http.StatusNoContent)
	})
	if ok, err := registerAt(context.Background(), url, registration); !ok || err != nil {
		t.Fatalf("got %v, %v", ok, err)
	}
	prefix := "POST /v1/sessions application/json "
	want := prefix + `{"session_id":"s1","parent_session_id":"p1","cwd":"/work/repo","monitoring_environment":"LOCAL","project":"proj"}`
	if got != want {
		t.Errorf("request = %q, want %q", got, want)
	}
}

func TestRegisterReportsWhyTheDaemonDidNotStore(t *testing.T) {
	for name, tc := range map[string]struct {
		status   int
		rejected bool
	}{
		"400": {http.StatusBadRequest, true},
		"500": {http.StatusInternalServerError, false},
		"200": {http.StatusOK, false},
	} {
		t.Run(name, func(t *testing.T) {
			url := daemonStub(t, func(w http.ResponseWriter, _ *http.Request) {
				http.Error(w, "secret-response-text", tc.status)
			})
			ok, err := registerAt(context.Background(), url, registration)
			if ok || err == nil {
				t.Fatalf("got %v, %v", ok, err)
			}
			if errors.Is(err, ErrRegistrationRejected) != tc.rejected {
				t.Errorf("rejected = %v for %v", !tc.rejected, err)
			}
			if !strings.Contains(err.Error(), name) || strings.Contains(err.Error(), "secret-response-text") {
				t.Errorf("reason = %q", err)
			}
		})
	}
}

func TestRegisterDoesNotFollowARedirect(t *testing.T) {
	var followed atomic.Bool
	target := daemonStub(t, func(w http.ResponseWriter, _ *http.Request) {
		followed.Store(true)
		w.WriteHeader(http.StatusNoContent)
	})
	url := daemonStub(t, func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target+"/v1/sessions", http.StatusTemporaryRedirect)
	})
	if ok, err := registerAt(context.Background(), url, registration); ok || err == nil {
		t.Errorf("got %v, %v", ok, err)
	}
	if followed.Load() {
		t.Error("the redirect was followed")
	}
}

func TestRegisterGivesUpOnADaemonThatNeverAnswers(t *testing.T) {
	old := registerTimeout
	registerTimeout = 50 * time.Millisecond
	t.Cleanup(func() { registerTimeout = old })
	release := make(chan struct{})
	url := daemonStub(t, func(http.ResponseWriter, *http.Request) { <-release })
	// Runs before the server's Close, which waits for the handler.
	t.Cleanup(func() { close(release) })
	ok, err := registerAt(context.Background(), url, registration)
	if ok || !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("got %v, %v", ok, err)
	}
}
