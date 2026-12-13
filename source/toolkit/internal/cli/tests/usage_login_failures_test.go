package tests

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

func TestUsageLoginTokenStdinWithNameOrPrintIsAUsageError(t *testing.T) {
	t.Parallel()
	for _, flag := range [][]string{{"--name", "laptop"}, {"--print"}} {
		t.Run(flag[0], func(t *testing.T) {
			t.Parallel()
			token := ingestToken(t, "https://ingest.example.com").String()
			args := append([]string{"usage", "login", "--token-stdin"}, flag...)
			run := runBinaryWith(t, binaryOptions{Stdin: token + "\n"}, args...)
			if run.Code != usageErrorExit {
				t.Fatalf("exit %d, want %d; stderr %q", run.Code, usageErrorExit, run.Stderr)
			}
			if !strings.Contains(run.Stderr, "not to --token-stdin") {
				t.Errorf("stderr %q does not say %s applies only to a device-flow login", run.Stderr, flag[0])
			}
			if _, _, ok := tokenFile(t, run); ok {
				t.Error("a usage error left a token file")
			}
		})
	}
}

func TestUsageLoginFailsWhenTheEndpointHasNoLoginRoutesAndStoresNothing(t *testing.T) {
	t.Parallel()
	var requests atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		http.NotFound(w, nil)
	}))
	t.Cleanup(srv.Close)

	run := runBinaryWith(t, binaryOptions{}, "usage", "login", srv.URL, "--print")
	if run.Code != loginFailed {
		t.Fatalf("exit %d, want %d; stderr %q", run.Code, loginFailed, run.Stderr)
	}
	if !strings.Contains(run.Stderr, "the endpoint is wrong") {
		t.Errorf("stderr %q does not say the endpoint is wrong", run.Stderr)
	}
	if n := requests.Load(); n != 1 {
		t.Errorf("the endpoint was sent %d requests, want the start alone", n)
	}
	if run.Stdout != "" {
		t.Errorf("stdout holds %q, want nothing", run.Stdout)
	}
	if _, _, ok := tokenFile(t, run); ok {
		t.Error("a failed login left a token file")
	}
}

func TestUsageLoginShowsThePageThatFillsTheCodeInWhenTheEndpointSendsOne(t *testing.T) {
	t.Parallel()
	var srv *httptest.Server
	srv = httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/login/device":
			body, _ := json.Marshal(map[string]any{
				"device_code":               "device-1",
				"user_code":                 "ABCD-EFGH",
				"verification_uri":          srv.URL + "/verify",
				"verification_uri_complete": srv.URL + "/verify?user_code=ABCD-EFGH",
				"expires_in":                60,
				"interval":                  1,
			})
			_, _ = w.Write(body)
		case "/v1/login/token":
			_, _ = io.WriteString(w, tokenBody(ingestToken(t, srv.URL).String()))
		default:
			http.NotFound(w, r)
		}
	}))
	srv.Start()
	t.Cleanup(srv.Close)

	run := runBinaryWith(t, binaryOptions{}, "usage", "login", srv.URL)
	if run.Code != 0 {
		t.Fatalf("exit %d, want 0; stderr %q", run.Code, run.Stderr)
	}
	want := "or open " + srv.URL + "/verify?user_code=ABCD-EFGH, which fills the code in."
	if !strings.Contains(run.Stderr, want) {
		t.Errorf("stderr %q does not hold %q", run.Stderr, want)
	}
}

func TestUsageLoginWhoseTokenCannotBeStoredFailsAndPrintsNothingOfIt(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	tokenPath := filepath.Join(home, ".state", "agentic-toolkit", "usage", "token")
	var minted atomic.Value
	// The approval arrives after the state directory was checked; a directory
	// put at the token's path by then is one Save's rename cannot replace.
	srv := newLoginServer(t, func(t *testing.T, endpoint string) (int, string) {
		if err := os.MkdirAll(filepath.Join(tokenPath, "occupied"), 0o700); err != nil {
			t.Error(err)
		}
		tok := ingestToken(t, endpoint).String()
		minted.Store(tok)
		return http.StatusOK, tokenBody(tok)
	})

	run := runBinaryWith(t, binaryOptions{Home: home}, "usage", "login", srv.URL, "--print")
	if run.Code != loginFailed {
		t.Fatalf("exit %d, want %d; stderr %q", run.Code, loginFailed, run.Stderr)
	}
	if !strings.Contains(run.Stderr, tokenPath) {
		t.Errorf("stderr %q does not name the token path %s", run.Stderr, tokenPath)
	}
	tok, _ := minted.Load().(string)
	if tok == "" {
		t.Fatal("the server minted no token")
	}
	if run.Stdout != "" || strings.Contains(run.Stderr, secretOf(tok)) {
		t.Errorf("a token that was not stored was shown: stdout %q, stderr %q", run.Stdout, run.Stderr)
	}
	if info, err := os.Lstat(tokenPath); err != nil || !info.IsDir() {
		t.Errorf("the directory at the token path is gone: %v", err)
	}
}

func TestUsageLoginTokenStdinWithNoStdinSaysThereIsNoToken(t *testing.T) {
	var out bytes.Buffer
	code, stderr, stateHome := runLoginInProcess(t, nil, &out, nil, "usage", "login", "--token-stdin")
	if code != loginFailed {
		t.Fatalf("exit %d, want %d; stderr %q", code, loginFailed, stderr)
	}
	if !strings.Contains(stderr, "no token on stdin") {
		t.Errorf("stderr %q does not say there is no token on stdin", stderr)
	}
	if _, err := os.Lstat(filepath.Join(stateHome, "agentic-toolkit", "usage", "token")); !os.IsNotExist(err) {
		t.Errorf("a login with no stdin left a token file (stat: %v)", err)
	}
}

// brokenReader is a stdin whose every read fails.
type brokenReader struct{}

func (brokenReader) Read([]byte) (int, error) { return 0, errors.New("input/output error") }

func TestUsageLoginTokenStdinReportsAStdinThatFailsToRead(t *testing.T) {
	var out bytes.Buffer
	code, stderr, stateHome := runLoginInProcess(t, brokenReader{}, &out, nil, "usage", "login", "--token-stdin")
	if code != loginFailed {
		t.Fatalf("exit %d, want %d; stderr %q", code, loginFailed, stderr)
	}
	if !strings.Contains(stderr, "read the token from stdin") || !strings.Contains(stderr, "input/output error") {
		t.Errorf("stderr %q does not report the failed read", stderr)
	}
	if _, err := os.Lstat(filepath.Join(stateHome, "agentic-toolkit", "usage", "token")); !os.IsNotExist(err) {
		t.Errorf("a failed read left a token file (stat: %v)", err)
	}
}

// preparingReader runs prepare on its first read, then reads from r.
type preparingReader struct {
	prepare func()
	done    bool
	r       io.Reader
}

func (p *preparingReader) Read(b []byte) (int, error) {
	if !p.done {
		p.done = true
		p.prepare()
	}
	return p.r.Read(b)
}

func TestUsageLoginTokenStdinWhoseTokenCannotBeStoredFailsWithoutEchoingIt(t *testing.T) {
	token := ingestToken(t, "https://ingest.example.com").String()
	stateHome := t.TempDir()
	tokenPath := filepath.Join(stateHome, "agentic-toolkit", "usage", "token")
	// Stdin is read after the state directory was checked; a directory put at
	// the token's path by then is one Save's rename cannot replace.
	stdin := &preparingReader{r: strings.NewReader(token + "\n"), prepare: func() {
		if err := os.MkdirAll(filepath.Join(tokenPath, "occupied"), 0o700); err != nil {
			t.Error(err)
		}
	}}
	var out bytes.Buffer
	code, stderr := runLoginInProcessAt(t, stateHome, stdin, &out, nil, "usage", "login", "--token-stdin")
	if code != loginFailed {
		t.Fatalf("exit %d, want %d; stderr %q", code, loginFailed, stderr)
	}
	if !strings.Contains(stderr, tokenPath) {
		t.Errorf("stderr %q does not name the token path %s", stderr, tokenPath)
	}
	if out.Len() != 0 || strings.Contains(stderr, secretOf(token)) {
		t.Errorf("the token was echoed: stdout %q, stderr %q", out.String(), stderr)
	}
	if info, err := os.Lstat(tokenPath); err != nil || !info.IsDir() {
		t.Errorf("the directory at the token path is gone: %v", err)
	}
}

func TestUsageLogoutFailsWhenTheStateDirectoryCannotBeLocated(t *testing.T) {
	t.Parallel()
	run := runBinaryWith(t, binaryOptions{Env: []string{"HOME=", "XDG_STATE_HOME="}}, "usage", "logout")
	if run.Code != 1 {
		t.Fatalf("exit %d, want 1; stderr %q", run.Code, run.Stderr)
	}
	if strings.Contains(run.Stderr, "nothing to remove") {
		t.Errorf("stderr %q reports nothing to remove for a state directory it could not locate", run.Stderr)
	}
}
