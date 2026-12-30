package tests

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"go.vipengele.org/cli/spec"

	"github.com/pedromvgomes/agentic-toolkit/internal/cli"
	"github.com/pedromvgomes/agentic-toolkit/internal/usagetoken"
)

// loginFailed is the exit code of a login that ran and ended without a token.
const loginFailed = 1

// loginAnswer answers a poll of /v1/login/token at endpoint, the fake's own
// URL, so a minted token can name the endpoint it is minted at.
type loginAnswer func(t *testing.T, endpoint string) (status int, body string)

// loginServer is a fake ingest endpoint serving the device-flow routes. Its
// device response asks for the shortest poll interval the contract admits, so
// a login ends about a second after it starts.
type loginServer struct {
	*httptest.Server
	mu     sync.Mutex
	labels []string
}

func newLoginServer(t *testing.T, answer loginAnswer) *loginServer {
	t.Helper()
	s := &loginServer{}
	// The handler reads s.URL, so the server is assigned before it starts
	// serving.
	s.Server = httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "unexpected method", http.StatusMethodNotAllowed)
			return
		}
		data, _ := io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		// An endpoint with a path is served the same routes beneath it.
		route := r.URL.Path
		if i := strings.Index(route, "/v1/"); i >= 0 {
			route = route[i:]
		}
		switch route {
		case "/v1/login/device":
			var req struct {
				Label string `json:"label"`
			}
			_ = json.Unmarshal(data, &req)
			s.mu.Lock()
			s.labels = append(s.labels, req.Label)
			s.mu.Unlock()
			body, _ := json.Marshal(map[string]any{
				"device_code":      "device-1",
				"user_code":        "ABCD-EFGH",
				"verification_uri": s.URL + "/verify",
				"expires_in":       60,
				"interval":         1,
			})
			_, _ = w.Write(body)
		case "/v1/login/token":
			status, body := answer(t, s.URL)
			w.WriteHeader(status)
			_, _ = io.WriteString(w, body)
		default:
			http.Error(w, "unexpected route", http.StatusNotFound)
		}
	}))
	s.Start()
	t.Cleanup(s.Close)
	return s
}

// label is the label the last device request carried.
func (s *loginServer) label() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.labels) == 0 {
		return ""
	}
	return s.labels[len(s.labels)-1]
}

// tokenBody is a token_response carrying token.
func tokenBody(token string) string {
	body, _ := json.Marshal(map[string]string{"token": token})
	return string(body)
}

// mintingAnswer answers every poll with a fresh valid token naming the
// endpoint polled; minted reports the last token it answered with.
func mintingAnswer() (answer loginAnswer, minted func() string) {
	var mu sync.Mutex
	var last string
	answer = func(t *testing.T, endpoint string) (int, string) {
		tok := ingestToken(t, endpoint).String()
		mu.Lock()
		last = tok
		mu.Unlock()
		return http.StatusOK, tokenBody(tok)
	}
	minted = func() string {
		mu.Lock()
		defer mu.Unlock()
		return last
	}
	return answer, minted
}

// tamper returns token with the last character of its checksum changed, so
// it keeps the shape of a token and fails only the checksum check.
func tamper(token string) string {
	last := token[len(token)-1]
	repl := byte('a')
	if last == 'a' {
		repl = 'b'
	}
	return token[:len(token)-1] + string(repl)
}

// secretOf is the secret segment of token.
func secretOf(token string) string {
	return strings.Split(token, ".")[3]
}

// tokenFile reads the run's token file; ok is false when there is none.
func tokenFile(t *testing.T, run binaryRun) (content string, mode os.FileMode, ok bool) {
	t.Helper()
	path := filepath.Join(run.StateDir, "token")
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return "", 0, false
	}
	if err != nil {
		t.Fatalf("stat the token file: %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read the token file: %v", err)
	}
	return string(data), info.Mode(), true
}

func TestUsageLoginPrintsNothingOnARedirectedStdoutWithoutPrint(t *testing.T) {
	t.Parallel()
	answer, lastMinted := mintingAnswer()
	srv := newLoginServer(t, answer)
	run := runBinaryWith(t, binaryOptions{}, "usage", "login", srv.URL, "--name", "laptop")
	if run.Code != 0 {
		t.Fatalf("exit %d, want 0; stderr %q", run.Code, run.Stderr)
	}
	if lastMinted() == "" {
		t.Fatal("the server minted no token")
	}
	if run.Stdout != "" {
		t.Errorf("stdout holds %q, want nothing when stdout is not a terminal and --print is not given", run.Stdout)
	}
	if got := srv.label(); got != "laptop" {
		t.Errorf("the device request was labelled %q, want the --name given", got)
	}
	for _, want := range []string{
		"To log in to " + srv.URL + ", open\n\n  " + srv.URL + "/verify\n\nand enter the code\n\n  ABCD-EFGH\n",
		"Waiting for the login to be approved; the code expires in ",
		"Logged in to " + srv.URL + " with key id k1. The token is stored in " + filepath.Join(run.StateDir, "token") + ".\n",
		"It is not printed; --print prints it.",
	} {
		if !strings.Contains(run.Stderr, want) {
			t.Errorf("stderr %q does not hold %q", run.Stderr, want)
		}
	}
	// The device response names no verification_uri_complete, so there is no
	// page that fills the code in to offer.
	for _, unwanted := range []string{"or open ", "printed on stdout this once", "warning:"} {
		if strings.Contains(run.Stderr, unwanted) {
			t.Errorf("stderr %q holds %q", run.Stderr, unwanted)
		}
	}
}

func TestUsageLoginWithPrintPrintsExactlyTheTokenOnce(t *testing.T) {
	t.Parallel()
	answer, lastMinted := mintingAnswer()
	srv := newLoginServer(t, answer)
	run := runBinaryWith(t, binaryOptions{}, "usage", "login", srv.URL, "--print")
	if run.Code != 0 {
		t.Fatalf("exit %d, want 0; stderr %q", run.Code, run.Stderr)
	}
	minted := lastMinted()
	if run.Stdout != minted+"\n" {
		t.Errorf("stdout is %q, want exactly the minted token on one line", run.Stdout)
	}
	if n := strings.Count(run.Stdout, secretOf(minted)); n != 1 {
		t.Errorf("the token's secret appears %d times on stdout, want once", n)
	}
	if strings.Contains(run.Stderr, secretOf(minted)) {
		t.Errorf("the token's secret appears on stderr: %q", run.Stderr)
	}
	if !strings.Contains(run.Stderr, "It is a secret, printed on stdout this once") {
		t.Errorf("stderr %q does not say the token is printed this once", run.Stderr)
	}
	if strings.Contains(run.Stderr, "It is not printed") {
		t.Errorf("stderr %q says the printed token is not printed", run.Stderr)
	}
}

func TestUsageLoginStoresTheTokenInAFileOfMode0600(t *testing.T) {
	t.Parallel()
	answer, lastMinted := mintingAnswer()
	srv := newLoginServer(t, answer)
	run := runBinaryWith(t, binaryOptions{}, "usage", "login", srv.URL)
	if run.Code != 0 {
		t.Fatalf("exit %d, want 0; stderr %q", run.Code, run.Stderr)
	}
	minted := lastMinted()
	content, mode, ok := tokenFile(t, run)
	if !ok {
		t.Fatal("no token file after a login that succeeded")
	}
	if mode.Perm() != 0o600 || !mode.IsRegular() {
		t.Errorf("the token file is %s, want a regular file of mode 0600", mode)
	}
	if strings.TrimSpace(content) != minted {
		t.Errorf("the token file holds %q, want the minted token", content)
	}
}

func TestUsageLoginTokenStdinStoresTheTokenAndPrintsNothingOnStdout(t *testing.T) {
	t.Parallel()
	token := ingestToken(t, "https://ingest.example.com").String()
	run := runBinaryWith(t, binaryOptions{Stdin: token + "\n"}, "usage", "login", "--token-stdin")
	if run.Code != 0 {
		t.Fatalf("exit %d, want 0; stderr %q", run.Code, run.Stderr)
	}
	if run.Stdout != "" {
		t.Errorf("stdout holds %q, want nothing", run.Stdout)
	}
	if strings.Contains(run.Stderr, secretOf(token)) {
		t.Errorf("the token's secret appears on stderr: %q", run.Stderr)
	}
	content, mode, ok := tokenFile(t, run)
	if !ok {
		t.Fatal("no token file after --token-stdin")
	}
	if mode.Perm() != 0o600 {
		t.Errorf("the token file is %s, want mode 0600", mode)
	}
	if strings.TrimSpace(content) != token {
		t.Errorf("the token file holds %q, want the token given on stdin", content)
	}
}

// refusedLogin is one way a login ends without a token. run performs it under
// opts; reason is what stderr says about it.
type refusedLogin struct {
	name   string
	reason string
	run    func(t *testing.T, opts binaryOptions) binaryRun
}

func refusedLogins() []refusedLogin {
	viaServer := func(answer loginAnswer) func(*testing.T, binaryOptions) binaryRun {
		return func(t *testing.T, opts binaryOptions) binaryRun {
			srv := newLoginServer(t, answer)
			return runBinaryWith(t, opts, "usage", "login", srv.URL, "--print")
		}
	}
	return []refusedLogin{
		{name: "tampered checksum on stdin", reason: "checksum", run: func(t *testing.T, opts binaryOptions) binaryRun {
			opts.Stdin = tamper(ingestToken(t, "https://ingest.example.com").String())
			return runBinaryWith(t, opts, "usage", "login", "--token-stdin")
		}},
		{name: "tampered checksum minted", reason: "checksum", run: viaServer(func(t *testing.T, endpoint string) (int, string) {
			return http.StatusOK, tokenBody(tamper(ingestToken(t, endpoint).String()))
		})},
		{name: "token naming another endpoint", reason: "another endpoint", run: viaServer(func(t *testing.T, _ string) (int, string) {
			return http.StatusOK, tokenBody(ingestToken(t, "https://other.example.com").String())
		})},
		{name: "access denied", reason: "denied", run: viaServer(func(*testing.T, string) (int, string) {
			return http.StatusBadRequest, `{"error":"access_denied"}`
		})},
	}
}

func TestUsageLoginRefusesABadTokenOrADenialAndStoresNothing(t *testing.T) {
	t.Parallel()
	for _, c := range refusedLogins() {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			run := c.run(t, binaryOptions{})
			if run.Code != loginFailed {
				t.Fatalf("exit %d, want %d; stderr %q", run.Code, loginFailed, run.Stderr)
			}
			if !strings.Contains(run.Stderr, c.reason) {
				t.Errorf("stderr %q does not say %q", run.Stderr, c.reason)
			}
			if run.Stdout != "" {
				t.Errorf("stdout holds %q, want nothing from a refused login", run.Stdout)
			}
			if _, _, ok := tokenFile(t, run); ok {
				t.Error("a refused login left a token file")
			}
		})
	}
}

func TestUsageLoginRefusesABadTokenOrADenialAndKeepsTheStoredToken(t *testing.T) {
	t.Parallel()
	for _, c := range refusedLogins() {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			stored := ingestToken(t, "https://stored.example.com").String()
			run := c.run(t, binaryOptions{Token: stored})
			if run.Code != loginFailed {
				t.Fatalf("exit %d, want %d; stderr %q", run.Code, loginFailed, run.Stderr)
			}
			content, mode, ok := tokenFile(t, run)
			if !ok {
				t.Fatal("a refused login removed the stored token file")
			}
			if content != stored+"\n" || mode.Perm() != 0o600 {
				t.Errorf("the token file holds %q at %s, want the stored token untouched at 0600", content, mode)
			}
		})
	}
}

func TestUsageLogoutRemovesTheTokenFile(t *testing.T) {
	t.Parallel()
	stored := ingestToken(t, "https://ingest.example.com").String()
	run := runBinaryWith(t, binaryOptions{Token: stored}, "usage", "logout")
	if run.Code != 0 {
		t.Fatalf("exit %d, want 0; stderr %q", run.Code, run.Stderr)
	}
	if run.Stdout != "" {
		t.Errorf("stdout holds %q, want nothing", run.Stdout)
	}
	if _, _, ok := tokenFile(t, run); ok {
		t.Error("the token file is still there after logout")
	}
}

func TestUsageLogoutWarnsForACollectorOnTheRecordedPort(t *testing.T) {
	t.Parallel()
	identity := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"daemon":"agtk-collector","agtk_version":"v0","pid":1}`)
	}))
	t.Cleanup(identity.Close)
	home := t.TempDir()
	pid := fmt.Sprintf("1 %d\n", identity.Listener.Addr().(*net.TCPAddr).Port)
	writeFileMode(t, filepath.Join(home, ".state", "agentic-toolkit", "usage", "collector.pid"), pid, 0o600)
	run := runBinaryWith(t, binaryOptions{Home: home}, "usage", "logout")
	if run.Code != 0 {
		t.Fatalf("exit %d, want 0; stderr %q", run.Code, run.Stderr)
	}
	if !strings.Contains(run.Stderr, "keeps sending with the token it loaded") {
		t.Errorf("stderr holds %q, want the collector warning", run.Stderr)
	}
}

func TestUsageLogoutWithNoTokenFileSaysSoAndSucceeds(t *testing.T) {
	t.Parallel()
	run := runBinaryWith(t, binaryOptions{}, "usage", "logout")
	if run.Code != 0 {
		t.Fatalf("exit %d, want 0; stderr %q", run.Code, run.Stderr)
	}
	if strings.Contains(run.Stderr, "keeps sending") {
		t.Errorf("stderr holds %q, want no collector warning with nothing listening", run.Stderr)
	}
	if !strings.Contains(run.Stderr, "nothing to remove") {
		t.Errorf("stderr holds %q, want it to say there was nothing to remove", run.Stderr)
	}
}

func TestUsageLogoutRefusesADirectoryAtTheTokenPath(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	path := filepath.Join(home, ".state", "agentic-toolkit", "usage", "token")
	if err := os.MkdirAll(path, 0o700); err != nil {
		t.Fatal(err)
	}
	run := runBinaryWith(t, binaryOptions{Home: home}, "usage", "logout")
	if run.Code != 1 {
		t.Fatalf("exit %d, want 1; stderr %q", run.Code, run.Stderr)
	}
	if info, err := os.Lstat(path); err != nil || !info.IsDir() {
		t.Errorf("the directory at the token path is gone: %v", err)
	}
}

func TestUsageLoginKeepsTheSecretOutOfStderrAndTheUsageAndConfigReports(t *testing.T) {
	t.Parallel()
	answer, lastMinted := mintingAnswer()
	srv := newLoginServer(t, answer)
	login := runBinaryWith(t, binaryOptions{}, "usage", "login", srv.URL)
	if login.Code != 0 {
		t.Fatalf("login: exit %d, want 0; stderr %q", login.Code, login.Stderr)
	}
	minted := lastMinted()
	if minted == "" {
		t.Fatal("the server minted no token")
	}
	places := map[string]string{
		"login stdout": login.Stdout,
		"login stderr": login.Stderr,
	}
	for _, args := range [][]string{
		{"config", "show"},
	} {
		run := runBinaryWith(t, binaryOptions{Home: login.Home}, args...)
		name := strings.Join(args, " ")
		if run.Code != 0 {
			t.Errorf("%s: exit %d, want 0; stderr %q", name, run.Code, run.Stderr)
		}
		places[name+" stdout"] = run.Stdout
		places[name+" stderr"] = run.Stderr
	}
	secret := secretOf(minted)
	for name, text := range places {
		if strings.Contains(text, secret) {
			t.Errorf("the token's secret appears in %s: %q", name, text)
		}
	}
}

func TestUsageLoginWithAnEndpointAndTokenStdinIsAUsageError(t *testing.T) {
	t.Parallel()
	token := ingestToken(t, "https://ingest.example.com").String()
	run := runBinaryWith(t, binaryOptions{Stdin: token}, "usage", "login", "https://ingest.example.com", "--token-stdin")
	if run.Code != usageErrorExit {
		t.Fatalf("exit %d, want %d; stderr %q", run.Code, usageErrorExit, run.Stderr)
	}
	if _, _, ok := tokenFile(t, run); ok {
		t.Error("a usage error left a token file")
	}
}

func TestUsageLoginWithNeitherAnEndpointNorTokenStdinIsAUsageError(t *testing.T) {
	t.Parallel()
	run := runBinaryWith(t, binaryOptions{}, "usage", "login")
	if run.Code != usageErrorExit {
		t.Fatalf("exit %d, want %d; stderr %q", run.Code, usageErrorExit, run.Stderr)
	}
	if _, _, ok := tokenFile(t, run); ok {
		t.Error("a usage error left a token file")
	}
}

// unusableStateDirs are state directories Save refuses. Each prepares one
// under home's usage state directory, stateDir, and returns the directory a
// write that went through it would land in.
func unusableStateDirs() map[string]func(t *testing.T, stateDir string) (landing string) {
	return map[string]func(*testing.T, string) string{
		"symlinked": func(t *testing.T, stateDir string) string {
			target := t.TempDir()
			if err := os.MkdirAll(filepath.Dir(stateDir), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(target, stateDir); err != nil {
				t.Fatal(err)
			}
			return target
		},
		"writable by others": func(t *testing.T, stateDir string) string {
			if err := os.MkdirAll(stateDir, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(stateDir, 0o777); err != nil {
				t.Fatal(err)
			}
			return stateDir
		},
		"a directory at the token path": func(t *testing.T, stateDir string) string {
			token := filepath.Join(stateDir, "token")
			if err := os.MkdirAll(token, 0o700); err != nil {
				t.Fatal(err)
			}
			return token
		},
	}
}

func TestUsageLoginRefusesAnUnusableStateDirectoryBeforeAskingTheEndpoint(t *testing.T) {
	t.Parallel()
	for name, prepare := range unusableStateDirs() {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var requests atomic.Int64
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				requests.Add(1)
				http.Error(w, "no request is expected", http.StatusTeapot)
			}))
			t.Cleanup(srv.Close)
			home := t.TempDir()
			stateDir := filepath.Join(home, ".state", "agentic-toolkit", "usage")
			landing := prepare(t, stateDir)

			run := runBinaryWith(t, binaryOptions{Home: home}, "usage", "login", srv.URL, "--print")
			if run.Code != loginFailed {
				t.Fatalf("exit %d, want %d; stderr %q", run.Code, loginFailed, run.Stderr)
			}
			if n := requests.Load(); n != 0 {
				t.Errorf("the endpoint was sent %d requests, want none", n)
			}
			if !strings.Contains(run.Stderr, stateDir) {
				t.Errorf("stderr %q does not name the state directory %s", run.Stderr, stateDir)
			}
			if run.Stdout != "" {
				t.Errorf("stdout holds %q, want nothing", run.Stdout)
			}
			if entries, err := os.ReadDir(landing); err != nil || len(entries) != 0 {
				t.Errorf("%s holds %v, %v; want nothing written", landing, entries, err)
			}
		})
	}
}

func TestUsageLoginTokenStdinRefusesAnUnusableStateDirectory(t *testing.T) {
	t.Parallel()
	for name, prepare := range unusableStateDirs() {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			token := ingestToken(t, "https://ingest.example.com").String()
			home := t.TempDir()
			stateDir := filepath.Join(home, ".state", "agentic-toolkit", "usage")
			landing := prepare(t, stateDir)

			run := runBinaryWith(t, binaryOptions{Home: home, Stdin: token + "\n"}, "usage", "login", "--token-stdin")
			if run.Code != loginFailed {
				t.Fatalf("exit %d, want %d; stderr %q", run.Code, loginFailed, run.Stderr)
			}
			if !strings.Contains(run.Stderr, stateDir) {
				t.Errorf("stderr %q does not name the state directory %s", run.Stderr, stateDir)
			}
			if strings.Contains(run.Stderr, secretOf(token)) || strings.Contains(run.Stdout, secretOf(token)) {
				t.Errorf("the token's secret appears in the output: stdout %q, stderr %q", run.Stdout, run.Stderr)
			}
			if entries, err := os.ReadDir(landing); err != nil || len(entries) != 0 {
				t.Errorf("%s holds %v, %v; want nothing written", landing, entries, err)
			}
		})
	}
}

// unwritableStateRoot is a state root that is a regular file, under which the
// usage state directory cannot be created whatever the account running agtk.
func unwritableStateRoot(t *testing.T) string {
	t.Helper()
	root := filepath.Join(t.TempDir(), "state")
	if err := os.WriteFile(root, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	return root
}

func TestUsageLoginRefusesAStateRootThatCannotBeWrittenBeforeAskingTheEndpoint(t *testing.T) {
	t.Parallel()
	var requests atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		http.Error(w, "no request is expected", http.StatusTeapot)
	}))
	t.Cleanup(srv.Close)
	stateRoot := unwritableStateRoot(t)

	run := runBinaryWith(t, binaryOptions{Env: []string{"XDG_STATE_HOME=" + stateRoot}}, "usage", "login", srv.URL, "--print")
	if run.Code != loginFailed {
		t.Fatalf("exit %d, want %d; stderr %q", run.Code, loginFailed, run.Stderr)
	}
	if n := requests.Load(); n != 0 {
		t.Errorf("the endpoint was sent %d requests, want none", n)
	}
	if !strings.Contains(run.Stderr, stateRoot) {
		t.Errorf("stderr %q does not name the state root %s", run.Stderr, stateRoot)
	}
	if run.Stdout != "" {
		t.Errorf("stdout holds %q, want nothing", run.Stdout)
	}
}

func TestUsageLoginTokenStdinRefusesAStateRootThatCannotBeWritten(t *testing.T) {
	t.Parallel()
	token := ingestToken(t, "https://ingest.example.com").String()
	stateRoot := unwritableStateRoot(t)

	run := runBinaryWith(t, binaryOptions{Env: []string{"XDG_STATE_HOME=" + stateRoot}, Stdin: token + "\n"}, "usage", "login", "--token-stdin")
	if run.Code != loginFailed {
		t.Fatalf("exit %d, want %d; stderr %q", run.Code, loginFailed, run.Stderr)
	}
	if !strings.Contains(run.Stderr, stateRoot) {
		t.Errorf("stderr %q does not name the state root %s", run.Stderr, stateRoot)
	}
	if strings.Contains(run.Stderr, secretOf(token)) || strings.Contains(run.Stdout, secretOf(token)) {
		t.Errorf("the token's secret appears in the output: stdout %q, stderr %q", run.Stdout, run.Stderr)
	}
}

// runLoginInProcess runs agtk in this process with stdin, stdout and terminal
// as given and the usage state directory, which the token store finds through
// the process environment, moved to a fresh stateHome. It cannot run in
// parallel.
func runLoginInProcess(t *testing.T, stdin io.Reader, stdout io.Writer, terminal func(spec.Stream) bool, args ...string) (code int, stderr, stateHome string) {
	t.Helper()
	stateHome = t.TempDir()
	code, stderr = runLoginInProcessAt(t, stateHome, stdin, stdout, terminal, args...)
	return code, stderr, stateHome
}

// runLoginInProcessAt is runLoginInProcess with the usage state directory
// moved to stateHome, which the caller may have prepared.
func runLoginInProcessAt(t *testing.T, stateHome string, stdin io.Reader, stdout io.Writer, terminal func(spec.Stream) bool, args ...string) (code int, stderr string) {
	t.Helper()
	t.Setenv("XDG_STATE_HOME", stateHome)
	t.Setenv(usagetoken.EnvVar, "")
	var errBuf bytes.Buffer
	env := isolatedEnv(t, t.TempDir(), stdin, stdout, &errBuf)
	env.Terminal = terminal
	code = cli.ExecuteApp(cli.Options{Env: env}, args)
	return code, errBuf.String()
}

// recordingReader is a stdin that holds nothing and records whether it was
// read.
type recordingReader struct {
	read atomic.Bool
}

func (r *recordingReader) Read([]byte) (int, error) {
	r.read.Store(true)
	return 0, io.EOF
}

func TestUsageLoginTokenStdinRefusesAnUnusableStateDirectoryBeforeReadingStdin(t *testing.T) {
	stateHome := t.TempDir()
	stateDir := filepath.Join(stateHome, "agentic-toolkit", "usage")
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(stateDir, 0o770); err != nil {
		t.Fatal(err)
	}
	stdin := &recordingReader{}
	var out bytes.Buffer
	code, stderr := runLoginInProcessAt(t, stateHome, stdin, &out, nil, "usage", "login", "--token-stdin")
	if code != loginFailed {
		t.Fatalf("exit %d, want %d; stderr %q", code, loginFailed, stderr)
	}
	if !strings.Contains(stderr, stateDir) {
		t.Errorf("stderr %q does not name the state directory %s", stderr, stateDir)
	}
	if stdin.read.Load() {
		t.Error("stdin was read before the state directory was refused")
	}
}

func TestUsageLoginWithPrintFailsWhenStdoutCannotTakeTheTokenAndKeepsItOutOfTheError(t *testing.T) {
	answer, lastMinted := mintingAnswer()
	srv := newLoginServer(t, answer)
	code, stderr, stateHome := runLoginInProcess(t, strings.NewReader(""), failingWriter{}, nil, "usage", "login", srv.URL, "--print")
	if code != loginFailed {
		t.Fatalf("exit %d, want %d; stderr %q", code, loginFailed, stderr)
	}
	minted := lastMinted()
	if minted == "" {
		t.Fatal("the server minted no token")
	}
	if strings.Contains(stderr, secretOf(minted)) {
		t.Errorf("the token's secret appears on stderr or in the error: %q", stderr)
	}
	path := filepath.Join(stateHome, "agentic-toolkit", "usage", "token")
	if !strings.Contains(stderr, "could not be printed on stdout") || !strings.Contains(stderr, path) {
		t.Errorf("stderr %q does not say the token stored in %s could not be printed", stderr, path)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read the token file: %v", err)
	}
	if strings.TrimSpace(string(data)) != minted {
		t.Errorf("the token file holds %q, want the minted token", data)
	}
}

// rightToLeftOverride is U+202E, a format character that reorders the text
// after it on a terminal.
const rightToLeftOverride = "\u202e"

func TestUsageLoginPrintsTheEndpointGivenAndNotTheTokensSpellingOfIt(t *testing.T) {
	t.Parallel()
	// The token spells the path with a literal format character, the endpoint
	// given spells it percent-encoded; SameEndpoint compares escaped forms, so
	// the two name the same endpoint and the login succeeds.
	srv := newLoginServer(t, func(t *testing.T, endpoint string) (int, string) {
		return http.StatusOK, tokenBody(ingestToken(t, endpoint+"/"+rightToLeftOverride).String())
	})
	given := srv.URL + "/%E2%80%AE"
	run := runBinaryWith(t, binaryOptions{}, "usage", "login", given)
	if run.Code != 0 {
		t.Fatalf("exit %d, want 0; stderr %q", run.Code, run.Stderr)
	}
	if strings.Contains(run.Stderr, rightToLeftOverride) || strings.Contains(run.Stdout, rightToLeftOverride) {
		t.Errorf("the output holds the token's format character: stdout %q, stderr %q", run.Stdout, run.Stderr)
	}
	if !strings.Contains(run.Stderr, "Logged in to "+given+" ") {
		t.Errorf("stderr %q does not name the endpoint given", run.Stderr)
	}
}

func TestUsageLoginWithPrintToAClosedPipeExitsOneAndSaysTheTokenIsStored(t *testing.T) {
	t.Parallel()
	answer, lastMinted := mintingAnswer()
	srv := newLoginServer(t, answer)
	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("locate the test binary: %v", err)
	}
	home := t.TempDir()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	// With the read end closed before the child starts, the child's first
	// write to stdout, the token, meets a pipe nobody reads.
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(exe, "usage", "login", srv.URL, "--print")
	cmd.Dir = t.TempDir()
	cmd.Env = []string{
		"PATH=" + os.Getenv("PATH"),
		"HOME=" + home,
		"XDG_CONFIG_HOME=" + home + "/.config",
		"XDG_STATE_HOME=" + home + "/.state",
		"XDG_CACHE_HOME=" + home + "/.cache",
		"GOCOVERDIR=" + coverDir(t),
		actAsAgtk + "=1",
	}
	var stderr bytes.Buffer
	cmd.Stdout = w
	cmd.Stderr = &stderr
	err = cmd.Start()
	_ = w.Close()
	if err != nil {
		t.Fatalf("start agtk: %v", err)
	}
	err = cmd.Wait()
	code := 0
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		code = exit.ExitCode()
	} else if err != nil {
		t.Fatalf("run agtk: %v", err)
	}
	if code != loginFailed {
		t.Fatalf("exit %d (state %v), want %d; stderr %q", code, cmd.ProcessState, loginFailed, stderr.String())
	}
	path := filepath.Join(home, ".state", "agentic-toolkit", "usage", "token")
	if !strings.Contains(stderr.String(), "is stored in "+path+" but could not be printed on stdout") {
		t.Errorf("stderr %q does not say the token stored in %s could not be printed", stderr.String(), path)
	}
	minted := lastMinted()
	if strings.Contains(stderr.String(), secretOf(minted)) {
		t.Errorf("the token's secret appears on stderr: %q", stderr.String())
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read the token file: %v", err)
	}
	if strings.TrimSpace(string(data)) != minted {
		t.Errorf("the token file holds %q, want the minted token", data)
	}
}

func TestUsageLoginTokenStdinRefusesATerminalAndStoresNothing(t *testing.T) {
	token := ingestToken(t, "https://ingest.example.com").String()
	var out bytes.Buffer
	stdinIsTerminal := func(s spec.Stream) bool { return s == spec.Stdin }
	code, stderr, stateHome := runLoginInProcess(t, strings.NewReader(token+"\n"), &out, stdinIsTerminal, "usage", "login", "--token-stdin")
	if code != loginFailed {
		t.Fatalf("exit %d, want %d; stderr %q", code, loginFailed, stderr)
	}
	if !strings.Contains(stderr, "pipe or redirect") {
		t.Errorf("stderr %q does not say to pipe or redirect the token", stderr)
	}
	if strings.Contains(stderr, secretOf(token)) || out.Len() != 0 {
		t.Errorf("the refusal printed something of the token: stdout %q, stderr %q", out.String(), stderr)
	}
	if _, err := os.Lstat(filepath.Join(stateHome, "agentic-toolkit", "usage", "token")); !os.IsNotExist(err) {
		t.Errorf("a refused --token-stdin left a token file (stat: %v)", err)
	}
}

// envWinsWarning is the line login and logout print when the environment
// supplies the token a push sends.
const envWinsWarning = "warning: " + usagetoken.EnvVar + " is set and wins over the token file"

func TestUsageLoginAndLogoutWarnExactlyWhenTheEnvironmentSuppliesTheToken(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		run  func(t *testing.T, opts binaryOptions) binaryRun
	}{
		{name: "device-flow login", run: func(t *testing.T, opts binaryOptions) binaryRun {
			answer, _ := mintingAnswer()
			srv := newLoginServer(t, answer)
			return runBinaryWith(t, opts, "usage", "login", srv.URL)
		}},
		{name: "login with --token-stdin", run: func(t *testing.T, opts binaryOptions) binaryRun {
			opts.Stdin = ingestToken(t, "https://ingest.example.com").String() + "\n"
			return runBinaryWith(t, opts, "usage", "login", "--token-stdin")
		}},
		{name: "logout with a token file", run: func(t *testing.T, opts binaryOptions) binaryRun {
			opts.Token = ingestToken(t, "https://stored.example.com").String()
			return runBinaryWith(t, opts, "usage", "logout")
		}},
		{name: "logout with no token file", run: func(t *testing.T, opts binaryOptions) binaryRun {
			return runBinaryWith(t, opts, "usage", "logout")
		}},
	}
	for _, c := range cases {
		for _, envSet := range []bool{true, false} {
			name := c.name + " without the variable"
			if envSet {
				name = c.name + " with the variable"
			}
			t.Run(name, func(t *testing.T) {
				t.Parallel()
				var opts binaryOptions
				if envSet {
					opts.Env = []string{usagetoken.EnvVar + "=" + ingestToken(t, "https://env.example.com").String()}
				}
				run := c.run(t, opts)
				if run.Code != 0 {
					t.Fatalf("exit %d, want 0; stderr %q", run.Code, run.Stderr)
				}
				if got := strings.Contains(run.Stderr, envWinsWarning); got != envSet {
					t.Errorf("stderr %q: warning present %v, want %v", run.Stderr, got, envSet)
				}
			})
		}
	}
}

func TestUsageLoginTokenStdinReadsUpToItsSizeLimit(t *testing.T) {
	t.Parallel()
	// limit is the most --token-stdin reads: input of that size is judged by
	// the token it holds, input larger is refused unread.
	const limit = 64 << 10
	token := ingestToken(t, "https://ingest.example.com").String()
	padded := func(size int) string { return token + strings.Repeat(" ", size-len(token)) }
	cases := []struct {
		name   string
		stdin  string
		reason string
	}{
		{name: "a token padded to the limit", stdin: padded(limit)},
		{name: "a token padded past the limit", stdin: padded(limit + 1), reason: "more than one token"},
		{name: "two tokens", stdin: token + "\n" + token + "\n", reason: "more than one token"},
		{name: "only whitespace", stdin: " \n\t", reason: "no token on stdin"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			run := runBinaryWith(t, binaryOptions{Stdin: c.stdin}, "usage", "login", "--token-stdin")
			content, _, stored := tokenFile(t, run)
			if c.reason == "" {
				if run.Code != 0 {
					t.Fatalf("exit %d, want 0; stderr %q", run.Code, run.Stderr)
				}
				if strings.TrimSpace(content) != token {
					t.Errorf("the token file holds %q, want the token given on stdin", content)
				}
				return
			}
			if run.Code != loginFailed {
				t.Fatalf("exit %d, want %d; stderr %q", run.Code, loginFailed, run.Stderr)
			}
			if !strings.Contains(run.Stderr, c.reason) {
				t.Errorf("stderr %q does not say %q", run.Stderr, c.reason)
			}
			if stored {
				t.Error("refused input left a token file")
			}
		})
	}
}
