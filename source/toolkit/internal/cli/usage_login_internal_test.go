package cli

import (
	"bytes"
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestReadUntilDoneReturnsWhenTheContextEndsOnAnOpenPipe(t *testing.T) {
	pr, pw := io.Pipe()
	defer pw.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()

	finished := make(chan error, 1)
	go func() {
		_, err := readUntilDone(ctx, pr, 1024)
		finished <- err
	}()
	select {
	case err := <-finished:
		if err == nil {
			t.Fatal("readUntilDone returned no error on an expired context")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("readUntilDone blocked on a pipe that never closes")
	}
}

func TestReadUntilDoneReadsAClosedStream(t *testing.T) {
	raw, err := readUntilDone(context.Background(), strings.NewReader("abcdef"), 4)
	if err != nil || string(raw) != "abcd" {
		t.Fatalf("readUntilDone = %q, %v; want %q", raw, err, "abcd")
	}
}

func TestLoginFromStdinRefusesAnEnvironmentWithoutStdin(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	err := loginFromStdin(context.Background(), &Env{})
	if err == nil || !strings.Contains(err.Error(), "no token on stdin") {
		t.Errorf("loginFromStdin = %v; want the missing stdin refused", err)
	}
}

func TestLogoutWarnsExactlyWhenACollectorAnswersOnThePort(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	t.Setenv("AGTK_USAGE_TOKEN", "")
	identity := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"daemon":"agtk-collector","agtk_version":"v0","pid":1}`)
	}))
	t.Cleanup(identity.Close)
	idle := httptest.NewServer(http.NotFoundHandler())
	idlePort := idle.Listener.Addr().(*net.TCPAddr).Port
	idle.Close()

	for port, want := range map[int]bool{identity.Listener.Addr().(*net.TCPAddr).Port: true, idlePort: false} {
		var stderr bytes.Buffer
		if err := logout(context.Background(), &Env{Stderr: &stderr}, port); err != nil {
			t.Fatal(err)
		}
		if got := strings.Contains(stderr.String(), "keeps sending with the token it loaded"); got != want {
			t.Errorf("port %d: stderr %q, warning present = %v, want %v", port, stderr.String(), got, want)
		}
	}
}
