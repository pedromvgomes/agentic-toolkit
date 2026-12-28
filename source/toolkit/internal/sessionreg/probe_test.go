package sessionreg

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func stub(t *testing.T, status int, body string) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

func TestProbeReportsNoneWhenNothingListens(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	url := srv.URL
	srv.Close()
	if got := ProbeAt(context.Background(), url); got.Kind != None {
		t.Errorf("got %+v", got)
	}
}

func TestProbeReportsTheDaemonWithVersionAndPid(t *testing.T) {
	url := stub(t, 200, `{"daemon":"`+IdentityName+`","agtk_version":"v1.2.3","pid":99}`)
	got := ProbeAt(context.Background(), url)
	if got.Kind != Daemon || got.Version != "v1.2.3" || got.PID != 99 {
		t.Errorf("got %+v", got)
	}
}

func TestProbeReportsTheTokenIdentifiers(t *testing.T) {
	url := stub(t, 200, `{"daemon":"`+IdentityName+`","agtk_version":"v1.2.3","pid":99,"key_id":"k1","destination":"sha256:ab"}`)
	got := ProbeAt(context.Background(), url)
	if got.KeyID != "k1" || got.Destination != "sha256:ab" {
		t.Errorf("got %+v", got)
	}
}

func TestProbeLeavesTheTokenIdentifiersEmptyWhenTheDaemonDoesNotReportThem(t *testing.T) {
	url := stub(t, 200, `{"daemon":"`+IdentityName+`","agtk_version":"v1.2.3","pid":99}`)
	got := ProbeAt(context.Background(), url)
	if got.Kind != Daemon || got.KeyID != "" || got.Destination != "" {
		t.Errorf("got %+v", got)
	}
}

func TestProbeTellsABoundOfZeroFromNoBound(t *testing.T) {
	daemon := `{"daemon":"` + IdentityName + `"`
	got := ProbeAt(context.Background(), stub(t, 200, daemon+`,"outbox_max_bytes":0}`))
	if got.OutboxMaxBytes == nil || *got.OutboxMaxBytes != 0 {
		t.Errorf("bound %v, want 0", got.OutboxMaxBytes)
	}
	if got := ProbeAt(context.Background(), stub(t, 200, daemon+`}`)); got.OutboxMaxBytes != nil {
		t.Errorf("bound %d, want none", *got.OutboxMaxBytes)
	}
}

func TestProbeReportsForeignForAnythingElse(t *testing.T) {
	for name, tc := range map[string]struct {
		status int
		body   string
	}{
		"non-JSON":     {200, "<html>hello</html>"},
		"wrong daemon": {200, `{"daemon":"other","agtk_version":"v1","pid":1}`},
		"non-200":      {500, `{"daemon":"` + IdentityName + `"}`},
	} {
		t.Run(name, func(t *testing.T) {
			if got := ProbeAt(context.Background(), stub(t, tc.status, tc.body)); got.Kind != Foreign || got.TimedOut {
				t.Errorf("got %+v", got)
			}
		})
	}
}

func TestProbeReportsATimeoutForAnIdentityThatStallsMidway(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"daemon":`))
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}))
	t.Cleanup(srv.Close)
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	if got := ProbeAt(ctx, srv.URL); got.Kind != Foreign || !got.TimedOut {
		t.Errorf("got %+v", got)
	}
}

func TestProbeDoesNotFollowARedirect(t *testing.T) {
	target := stub(t, 200, `{"daemon":"`+IdentityName+`","agtk_version":"v1.2.3","pid":99}`)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target+"/v1/identity", http.StatusFound)
	}))
	t.Cleanup(srv.Close)
	if got := ProbeAt(context.Background(), srv.URL); got.Kind != Foreign {
		t.Errorf("got %+v", got)
	}
}

func TestProbeReportsForeignForAListenerThatNeverAnswers(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if got := ProbeAt(ctx, "http://"+l.Addr().String()); got.Kind != Foreign {
		t.Errorf("got %+v", got)
	}
}

// rawListener hands serve a loopback listener and returns its URL.
func rawListener(t *testing.T, serve func(net.Listener)) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		serve(l)
	}()
	t.Cleanup(func() {
		_ = l.Close()
		<-done
	})
	return "http://" + l.Addr().String()
}

func TestProbeReportsForeignForAListenerThatDoesNotSpeakHTTP(t *testing.T) {
	for name, banner := range map[string]string{
		"banner":           "SSH-2.0-OpenSSH_9.6\r\n",
		"accept and close": "",
	} {
		t.Run(name, func(t *testing.T) {
			url := rawListener(t, func(l net.Listener) {
				for {
					conn, err := l.Accept()
					if err != nil {
						return
					}
					_, _ = conn.Write([]byte(banner))
					_ = conn.Close()
				}
			})
			if got := ProbeAt(context.Background(), url); got.Kind != Foreign || got.TimedOut {
				t.Errorf("got %+v", got)
			}
		})
	}
}

func TestProbeReportsNoneForAListenerThatClosesDuringTheProbe(t *testing.T) {
	url := rawListener(t, func(l net.Listener) {
		conn, err := l.Accept()
		if err != nil {
			return
		}
		_ = l.Close()
		_ = conn.Close()
	})
	if got := ProbeAt(context.Background(), url); got.Kind != None {
		t.Errorf("got %+v", got)
	}
}

func TestProbeReportsTheDaemonThatAnswersOnlyTheSecondConnection(t *testing.T) {
	url := rawListener(t, func(l net.Listener) {
		conn, err := l.Accept()
		if err != nil {
			return
		}
		_ = conn.Close()
		_ = http.Serve(l, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`{"daemon":"` + IdentityName + `","agtk_version":"v1.2.3","pid":99}`))
		}))
	})
	if got := ProbeAt(context.Background(), url); got.Kind != Daemon || got.PID != 99 {
		t.Errorf("got %+v", got)
	}
}

func TestProbeReportsForeignForAnUnusableURL(t *testing.T) {
	if got := ProbeAt(context.Background(), "http://[::1"); got.Kind != Foreign {
		t.Errorf("got %+v", got)
	}
}
