package sessionreg

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

var endpoints = []struct {
	path string
	want string
	send func(context.Context, int) error
}{
	{
		path: "/v1/sessions",
		want: `{"session_id":"s1","parent_session_id":"p1","cwd":"/work/repo","monitoring_environment":"LOCAL","project":"proj","await_parent":true}`,
		send: func(ctx context.Context, port int) error {
			return Register(ctx, port, RegistrationBody{SessionID: "s1", ParentSessionID: "p1", Cwd: "/work/repo", MonitoringEnvironment: "LOCAL", Project: "proj", AwaitParent: true})
		},
	},
	{
		path: "/v1/sessions",
		want: `{"session_id":"s1","parent_session_id":"","cwd":"","monitoring_environment":"LOCAL","project":"","started_at":"2026-12-20T09:00:00.5Z"}`,
		send: func(ctx context.Context, port int) error {
			return Register(ctx, port, RegistrationBody{SessionID: "s1", MonitoringEnvironment: "LOCAL", StartedAt: time.Date(2026, 12, 20, 9, 0, 0, 5e8, time.UTC)})
		},
	},
	{
		path: "/v1/prompts",
		want: `{"session_id":"s1","prompt_id":"q1","tool_use_id":"t1"}`,
		send: func(ctx context.Context, port int) error {
			return ReportPrompt(ctx, port, PromptBody{SessionID: "s1", PromptID: "q1", ToolUseID: "t1"})
		},
	},
}

func portOf(srv *httptest.Server) int {
	return srv.Listener.Addr().(*net.TCPAddr).Port
}

// daemonStub identifies itself as the Daemon and hands every other request to
// posts.
func daemonStub(t *testing.T, posts http.HandlerFunc) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/identity" {
			_, _ = w.Write([]byte(`{"daemon":"` + IdentityName + `"}`))
			return
		}
		posts(w, r)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestPostSendsTheBodyToTheDaemon(t *testing.T) {
	for _, e := range endpoints {
		t.Run(e.path, func(t *testing.T) {
			var got string
			srv := daemonStub(t, func(w http.ResponseWriter, r *http.Request) {
				data, _ := io.ReadAll(r.Body)
				got = r.Method + " " + r.URL.Path + " " + r.Header.Get("Content-Type") + " " + string(data)
				w.WriteHeader(http.StatusNoContent)
			})
			if err := e.send(context.Background(), portOf(srv)); err != nil {
				t.Fatal(err)
			}
			if want := "POST " + e.path + " application/json " + e.want; got != want {
				t.Errorf("request = %q, want %q", got, want)
			}
		})
	}
}

func TestPostReportsNoCollectorWhenNothingListens(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	port := portOf(srv)
	srv.Close()
	for _, e := range endpoints {
		if err := e.send(context.Background(), port); !errors.Is(err, ErrNoCollector) {
			t.Errorf("%s: %v", e.path, err)
		}
	}
}

func TestPostSendsNothingToAForeignListener(t *testing.T) {
	var posts atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			posts.Add(1)
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(srv.Close)
	for _, e := range endpoints {
		if err := e.send(context.Background(), portOf(srv)); !errors.Is(err, ErrNoCollector) {
			t.Errorf("%s: %v", e.path, err)
		}
	}
	if n := posts.Load(); n != 0 {
		t.Errorf("%d POSTs reached a foreign listener", n)
	}
}

func TestPostReportsAListenerThatDoesNotIdentifyItselfInTime(t *testing.T) {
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
	for _, e := range endpoints {
		ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
		start := time.Now()
		if err := e.send(ctx, portOf(srv)); err == nil || errors.Is(err, ErrNoCollector) {
			t.Errorf("%s: %v", e.path, err)
		}
		if took := time.Since(start); took > time.Second {
			t.Errorf("%s: took %v", e.path, took)
		}
		cancel()
	}
	if n := posts.Load(); n != 0 {
		t.Errorf("%d POSTs reached a listener that never identified itself", n)
	}
}

func TestPostReportsWhyTheDaemonDidNotStore(t *testing.T) {
	for name, tc := range map[string]struct {
		status   int
		rejected bool
	}{
		"400": {http.StatusBadRequest, true},
		"500": {http.StatusInternalServerError, false},
		"200": {http.StatusOK, false},
	} {
		for _, e := range endpoints {
			t.Run(name+e.path, func(t *testing.T) {
				srv := daemonStub(t, func(w http.ResponseWriter, _ *http.Request) {
					http.Error(w, "secret-response-text", tc.status)
				})
				err := e.send(context.Background(), portOf(srv))
				if err == nil {
					t.Fatal("no error")
				}
				if errors.Is(err, ErrRejected) != tc.rejected {
					t.Errorf("rejected = %v for %v", !tc.rejected, err)
				}
				if !strings.Contains(err.Error(), name) || strings.Contains(err.Error(), "secret-response-text") {
					t.Errorf("reason = %q", err)
				}
			})
		}
	}
}

func TestPostDoesNotFollowARedirect(t *testing.T) {
	var followed atomic.Bool
	target := daemonStub(t, func(w http.ResponseWriter, _ *http.Request) {
		followed.Store(true)
		w.WriteHeader(http.StatusNoContent)
	})
	srv := daemonStub(t, func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL+r.URL.Path, http.StatusTemporaryRedirect)
	})
	for _, e := range endpoints {
		if err := e.send(context.Background(), portOf(srv)); err == nil {
			t.Errorf("%s: no error", e.path)
		}
	}
	if followed.Load() {
		t.Error("the redirect was followed")
	}
}

// The caller's context and postTimeout each end a wait on their own.
func TestPostGivesUpOnADaemonThatNeverAnswers(t *testing.T) {
	release := make(chan struct{})
	srv := daemonStub(t, func(http.ResponseWriter, *http.Request) { <-release })
	// Runs before the server's Close, which waits for the handler.
	t.Cleanup(func() { close(release) })
	for _, e := range endpoints {
		ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
		start := time.Now()
		if err := e.send(ctx, portOf(srv)); !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("%s: caller's bound: %v", e.path, err)
		}
		if took := time.Since(start); took > 2*time.Second {
			t.Errorf("%s: took %v", e.path, took)
		}
		cancel()
	}
	old := postTimeout
	postTimeout = 50 * time.Millisecond
	t.Cleanup(func() { postTimeout = old })
	for _, e := range endpoints {
		if err := e.send(context.Background(), portOf(srv)); !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("%s: own bound: %v", e.path, err)
		}
	}
}
