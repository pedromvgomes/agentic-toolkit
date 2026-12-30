package collector

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pedromvgomes/agentic-toolkit/internal/usageidentity"
	"github.com/pedromvgomes/agentic-toolkit/internal/usagestate"
	"github.com/pedromvgomes/agentic-toolkit/internal/usagetoken"
)

var fixedNow = time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)

// start serves a new Server over dir on a loopback listener, sending through
// a Doer that accepts every row, and returns its base URL.
func start(t *testing.T, dir string, resolve ResolveFunc) (*Server, string) {
	t.Helper()
	r := newRig(t, rigOpts{dir: dir, bound: 1 << 20, resolve: resolve})
	return r.s, r.base
}

func post(t *testing.T, url, ctype string, body []byte, hdr map[string]string) *http.Response {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	if ctype != "" {
		req.Header.Set("Content-Type", ctype)
	}
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { resp.Body.Close() })
	return resp
}

func register(t *testing.T, base, body string) *http.Response {
	return post(t, base+"/v1/sessions", "application/json", []byte(body), nil)
}

func want(t *testing.T, resp *http.Response, code int) {
	t.Helper()
	if resp.StatusCode != code {
		t.Fatalf("status %d, want %d", resp.StatusCode, code)
	}
}

func gz(t *testing.T, b []byte) []byte {
	var buf bytes.Buffer
	w := gzip.NewWriter(&buf)
	if _, err := w.Write(b); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestIdentityAnswersABoundOfZero(t *testing.T) {
	r := newRig(t, rigOpts{})
	resp, err := http.Get(r.base + "/v1/identity")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	got, _ := io.ReadAll(resp.Body)
	if !strings.Contains(string(got), `"outbox_max_bytes":0`) {
		t.Errorf("identity body %q, want a bound of 0", got)
	}
}

func TestRoutesAndStatuses(t *testing.T) {
	_, base := start(t, t.TempDir(), nil)

	resp, err := http.Get(base + "/v1/identity")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	want(t, resp, 200)
	got, _ := io.ReadAll(resp.Body)
	tok, err := usagetoken.Parse(testToken)
	if err != nil {
		t.Fatal(err)
	}
	wantBody := fmt.Sprintf(`{"daemon":"agtk-collector","agtk_version":"9.9.9","pid":%d,"key_id":%q,"destination":%q,"outbox_max_bytes":%d}`+"\n", os.Getpid(), tok.KeyID(), tok.Destination(), 1<<20)
	if string(got) != wantBody {
		t.Errorf("identity body %q, want %q", got, wantBody)
	}
	if strings.Contains(string(got), tok.String()) || strings.Contains(string(got), strings.Split(testToken, ".")[3]) {
		t.Errorf("identity body carries the token's secret: %q", got)
	}
	if ct := resp.Header.Get("Content-Type"); ct != "application/json" {
		t.Errorf("identity Content-Type %q", ct)
	}

	if r, _ := http.Get(base + "/nope"); r.StatusCode != 404 {
		t.Errorf("unknown path: %d", r.StatusCode)
	}
	r, _ := http.Get(base + "/v1/logs")
	if r.StatusCode != 405 || r.Header.Get("Allow") == "" {
		t.Errorf("wrong method: %d allow=%q", r.StatusCode, r.Header.Get("Allow"))
	}
	want(t, post(t, base+"/v1/logs", "application/json", []byte(`{"resourceLogs":[]}`), nil), 200)
	want(t, post(t, base+"/v1/logs", "application/json; charset=utf-8", []byte(`{}`), nil), 200)
	want(t, post(t, base+"/v1/logs", "text/plain", []byte(`{}`), nil), 415)
	want(t, post(t, base+"/v1/logs", "", []byte(`{}`), nil), 415)
	want(t, post(t, base+"/v1/logs", "application/json", []byte(`{`), nil), 400)
	want(t, post(t, base+"/v1/logs", "application/json", []byte(`not gzip`), map[string]string{"Content-Encoding": "gzip"}), 400)
	want(t, post(t, base+"/v1/logs", "application/json", gz(t, []byte(`{}`)), map[string]string{"Content-Encoding": "gzip"}), 200)
}

func TestBodyOverFourMiBIsRefusedAfterDecoding(t *testing.T) {
	_, base := start(t, t.TempDir(), nil)
	big := []byte(`{"x":"` + strings.Repeat("a", 4<<20) + `"}`)
	want(t, post(t, base+"/v1/logs", "application/json", big, nil), 413)
	zipped := gz(t, big)
	if len(zipped) > 1<<20 {
		t.Fatalf("test body does not compress: %d", len(zipped))
	}
	want(t, post(t, base+"/v1/logs", "application/json", zipped, map[string]string{"Content-Encoding": "gzip"}), 413)
}

func TestRegistrationValidation(t *testing.T) {
	_, base := start(t, t.TempDir(), nil)
	for _, body := range []string{
		`{`,
		`{"monitoring_environment":"LOCAL"}`,
		`{"session_id":"s"}`,
		`{"session_id":"s","monitoring_environment":"MARS"}`,
	} {
		want(t, register(t, base, body), 400)
	}
	for _, env := range environments {
		want(t, register(t, base, `{"session_id":"s","monitoring_environment":"`+env+`"}`), 204)
	}
	want(t, post(t, base+"/v1/sessions", "text/plain", []byte(`{}`), nil), 415)
}

func TestRegistrationStoresNoCwdAndOnlyTheBodysProject(t *testing.T) {
	t.Setenv("AGTK_PROJECT", "daemon-env")
	dir := t.TempDir()
	cwd := "/very/secret/checkout"
	var gotCwd string
	resolve := func(ctx context.Context, c string, lookup usageidentity.LookupEnv) usageidentity.Identity {
		gotCwd = c
		return usageidentity.ResolveIdentity(ctx, c, lookup)
	}
	s, base := start(t, dir, resolve)

	want(t, register(t, base, `{"session_id":"a","cwd":"`+cwd+`","monitoring_environment":"LOCAL","parent_session_id":"p"}`), 204)
	if gotCwd != cwd {
		t.Errorf("resolver saw cwd %q", gotCwd)
	}
	sess, ok, err := s.store.GetSession("a")
	if err != nil || !ok {
		t.Fatalf("session a: %v %v", ok, err)
	}
	if sess.Project != "checkout" || sess.ParentSessionID != "p" || !sess.LastSeen.Equal(fixedNow) {
		t.Errorf("session a = %+v", sess)
	}

	want(t, register(t, base, `{"session_id":"b","cwd":"`+cwd+`","monitoring_environment":"GHA","project":"from-body"}`), 204)
	if sess, _, _ = s.store.GetSession("b"); sess.Project != "from-body" {
		t.Errorf("session b project %q", sess.Project)
	}

	raw, err := os.ReadFile(filepath.Join(dir, "sessions.json"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "secret") || strings.Contains(string(raw), "daemon-env") {
		t.Errorf("sessions.json holds the cwd or the daemon's environment: %s", raw)
	}

	want(t, register(t, base, `{"session_id":"a","monitoring_environment":"CLAUDE_CLOUD"}`), 204)
	if sess, _, _ = s.store.GetSession("a"); sess.MonitoringEnvironment != "CLAUDE_CLOUD" || sess.ParentSessionID != "p" {
		t.Errorf("re-registering did not replace: %+v", sess)
	}
}

func TestARegistrationWhoseClientGaveUpLeavesTheEarlierEntry(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	repo := "o/r"
	resolve := func(context.Context, string, usageidentity.LookupEnv) usageidentity.Identity {
		if repo == "" {
			cancel()
		}
		return usageidentity.Identity{Repo: optional(repo)}
	}
	s, base := start(t, t.TempDir(), resolve)
	body := `{"session_id":"s","monitoring_environment":"LOCAL"}`
	want(t, register(t, base, body), 204)

	repo = ""
	req := httptest.NewRequest(http.MethodPost, "/v1/sessions", strings.NewReader(body)).WithContext(ctx)
	req.Header.Set("Content-Type", "application/json")
	s.handleSessions(httptest.NewRecorder(), req)

	if sess, ok, err := s.store.GetSession("s"); err != nil || !ok || sess.Repo != "o/r" {
		t.Errorf("session s = %+v, %v, %v, want the repo of the first registration", sess, ok, err)
	}
}

func TestARegistrationWhoseLookupTimesOutKeepsTheStoredIdentityOfTheSameDirectory(t *testing.T) {
	// While stalled, a lookup ends only when its context does.
	stalled := false
	resolve := func(ctx context.Context, cwd string, lookup usageidentity.LookupEnv) usageidentity.Identity {
		var id usageidentity.Identity
		if stalled {
			<-ctx.Done()
		} else if cwd == "repo" {
			id.Repo = optional("o/r")
		}
		project, _ := lookup(usageidentity.ProjectEnv)
		if project == "" {
			project = cwd
		}
		id.Project = &project
		return id
	}
	s, base := start(t, t.TempDir(), resolve)
	s.timeout = 50 * time.Millisecond
	other := s.store.WithDestination("sha256:other")
	if err := other.PutSession("moved", usagestate.Session{Project: "theirs", Repo: "their/repo", LastSeen: fixedNow}); err != nil {
		t.Fatal(err)
	}

	for _, c := range []struct {
		id, first, cwd, project string
		answers                 bool
		wantProject, wantRepo   string
	}{
		{id: "kept", first: "repo", cwd: "repo", wantProject: "repo", wantRepo: "o/r"},
		{id: "blank", first: "repo", cwd: "repo", project: " ", wantProject: "repo", wantRepo: "o/r"},
		{id: "named", first: "repo", cwd: "repo", project: "body", wantProject: "body", wantRepo: "o/r"},
		{id: "resumed elsewhere", first: "repo", cwd: "other", wantProject: "other"},
		{id: "no cwd", first: "repo"},
		{id: "moved", cwd: "repo", wantProject: "repo"},
		{id: "new", cwd: "repo", wantProject: "repo"},
		{id: "gone", first: "repo", cwd: "none", answers: true, wantProject: "none"},
	} {
		stalled = false
		body := `{"session_id":"` + c.id + `","monitoring_environment":"LOCAL","cwd":"`
		if c.first != "" {
			want(t, register(t, base, body+c.first+`"}`), 204)
		}
		stalled = !c.answers
		want(t, register(t, base, body+c.cwd+`","project":"`+c.project+`"}`), 204)
		sess, ok, err := s.store.GetSession(c.id)
		if err != nil || !ok || sess.Project != c.wantProject || sess.Repo != c.wantRepo {
			t.Errorf("session %s = %+v, %v, %v, want project %q repo %q", c.id, sess, ok, err, c.wantProject, c.wantRepo)
		}
	}
}

func TestRegistrationsSurviveANewServerOnTheSameDirectory(t *testing.T) {
	dir := t.TempDir()
	_, base := start(t, dir, nil)
	want(t, register(t, base, `{"session_id":"keep","monitoring_environment":"LOCAL","project":"p"}`), 204)
	s2, _ := start(t, dir, nil)
	if sess, ok, _ := s2.store.GetSession("keep"); !ok || sess.Project != "p" {
		t.Errorf("session lost: %+v %v", sess, ok)
	}
}

func TestRegistrationEvictsIdleSessions(t *testing.T) {
	dir := t.TempDir()
	s, base := start(t, dir, nil)
	if err := s.store.PutSession("old", usagestate.Session{MonitoringEnvironment: "LOCAL", LastSeen: fixedNow.Add(-48 * time.Hour)}); err != nil {
		t.Fatal(err)
	}
	want(t, register(t, base, `{"session_id":"new","monitoring_environment":"LOCAL"}`), 204)
	if _, ok, _ := s.store.GetSession("old"); ok {
		t.Error("idle session survived registration")
	}
}

func TestLogsAreSentOnlyForRegisteredSessions(t *testing.T) {
	r := newRig(t, rigOpts{})
	want(t, register(t, r.base, `{"session_id":"known","monitoring_environment":"GHA","project":"p"}`), 204)

	want(t, postLogs(t, r.base, api("r1", "stranger")), 200)
	if got := r.wire.requests(); len(got) != 0 {
		t.Fatalf("unregistered session sent: %q", got)
	}
	want(t, postLogs(t, r.base, api("r1", "known")), 200)
	rows := r.wire.rows()
	if len(rows) != 1 || rows[0]["monitoring_environment"] != "GHA" || rows[0]["project"] != "p" || rows[0]["agtk_version"] != "9.9.9" {
		t.Errorf("sent %+v", rows)
	}
}

func TestLogsOfASessionIdleForADayAreDropped(t *testing.T) {
	r := newRig(t, rigOpts{})
	if err := r.s.store.PutSession("stale", usagestate.Session{MonitoringEnvironment: "LOCAL", LastSeen: fixedNow.Add(-25 * time.Hour)}); err != nil {
		t.Fatal(err)
	}
	want(t, postLogs(t, r.base, api("r1", "stale")), 200)
	if got := r.wire.requests(); len(got) != 0 {
		t.Fatalf("expired session sent: %q", got)
	}
	if c := r.counters(t); c.UnregisteredDrops != 1 {
		t.Errorf("UnregisteredDrops = %d, want 1", c.UnregisteredDrops)
	}
}

func TestLogsOfASessionRegisteredForAnotherDestinationAreDroppedUntilItRegistersAgain(t *testing.T) {
	r := newRig(t, rigOpts{})
	if err := r.store.WithDestination("sha256:other").PutSession("moved", usagestate.Session{MonitoringEnvironment: "LOCAL", Project: "p", LastSeen: fixedNow}); err != nil {
		t.Fatal(err)
	}
	want(t, postLogs(t, r.base, api("r1", "moved")), 200)
	if got := r.wire.requests(); len(got) != 0 {
		t.Fatalf("another destination's session sent: %q", got)
	}
	if c := r.counters(t); c.UnregisteredDrops != 1 {
		t.Errorf("UnregisteredDrops = %d, want 1", c.UnregisteredDrops)
	}
	r.register(t, "moved")
	want(t, postLogs(t, r.base, api("r2", "moved")), 200)
	if got := r.wire.sent(); got["r2"] != 1 {
		t.Errorf("sent %v after registering again, want r2", got)
	}
}

// fakeListener reports addr as its address and fails every Accept with
// acceptErr.
type fakeListener struct {
	addr      net.Addr
	acceptErr error
}

func (l fakeListener) Accept() (net.Conn, error) { return nil, l.acceptErr }
func (fakeListener) Close() error                { return nil }
func (l fakeListener) Addr() net.Addr            { return l.addr }

func TestServeRefusesANonLoopbackListener(t *testing.T) {
	store, err := usagestate.Open(t.TempDir(), 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	for _, addr := range []net.Addr{
		&net.TCPAddr{IP: net.IPv4zero, Port: 43180},
		&net.TCPAddr{IP: net.ParseIP("192.0.2.1"), Port: 43180},
		&net.UnixAddr{Name: "/tmp/collector.sock", Net: "unix"},
	} {
		s := New(Options{Sender: idleSender(t), Store: store})
		l := fakeListener{addr: addr, acceptErr: errors.New("accepted a connection")}
		if err := s.Serve(l); err == nil || !strings.Contains(err.Error(), "loopback") {
			t.Errorf("Serve(%s) = %v, want a loopback refusal", addr, err)
		}
		if s.loopStarted {
			t.Errorf("Serve(%s) started the flush loop", addr)
		}
	}
}

func TestServeReturnsTheErrorThatEndsItsListener(t *testing.T) {
	r := newUnservedRig(t, rigOpts{})
	acceptErr := errors.New("listener gone")
	l := fakeListener{addr: &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 43180}, acceptErr: acceptErr}
	if err := r.s.Serve(l); !errors.Is(err, acceptErr) {
		t.Errorf("Serve = %v, want %v", err, acceptErr)
	}
	if err := r.s.Shutdown(context.Background()); err != nil {
		t.Errorf("Shutdown = %v", err)
	}
}

func TestShutdownReturnsWhenItsContextEndsBeforeAFlushDoes(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	r := newRig(t, rigOpts{bound: 1 << 20, answer: func(ctx context.Context, ids []string) (int, string, error) {
		once.Do(func() { close(entered) })
		<-release
		return acceptAll(ctx, ids)
	}})
	t.Cleanup(func() { close(release) })
	r.register(t, "known")
	want(t, postLogs(t, r.base, api("r1", "known")), 200)
	<-entered

	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if err := r.s.Shutdown(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("Shutdown = %v, want %v", err, context.DeadlineExceeded)
	}
}

func TestShutdownReturnsTheErrorOfSettlingAlone(t *testing.T) {
	// Without Serve the listener part ends cleanly and no flush is waited for.
	r := newUnservedRig(t, rigOpts{})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := r.s.Shutdown(ctx); !errors.Is(err, context.Canceled) {
		t.Errorf("Shutdown = %v, want %v", err, context.Canceled)
	}
}

func TestStatsReportsTheOutboxAndTheCounters(t *testing.T) {
	r := newUnservedRig(t, rigOpts{bound: 1 << 20})
	var delta usagestate.Counters
	if code, _ := r.s.forward(context.Background(), testRows(t, "r1", "r2"), &delta); code != http.StatusOK {
		t.Fatalf("forward = %d, want 200", code)
	}
	r.s.count(usagestate.Counters{IgnoredEvents: 3})
	st, err := r.s.Stats()
	if err != nil {
		t.Fatal(err)
	}
	if st.PendingRows != 2 || st.Counters != (usagestate.Counters{IgnoredEvents: 3}) {
		t.Errorf("Stats = %+v, want 2 pending rows and 3 ignored events", st)
	}
}

// breakUsageLock puts a directory where the state directory's usage lock
// file goes, so every store operation that takes the lock fails.
func breakUsageLock(t *testing.T, dir string) {
	t.Helper()
	path := filepath.Join(dir, "usage.lock")
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Remove(path) })
}

func TestAnUnreadableSessionTableIsAnswered500(t *testing.T) {
	r := newUnservedRig(t, rigOpts{})
	breakUsageLock(t, r.dir)
	for _, tc := range []struct {
		path, body, msg string
	}{
		{"/v1/logs", string(logsJSON(api("r1", "known"))), "session table unreadable"},
		{"/v1/sessions", `{"session_id":"s","monitoring_environment":"LOCAL"}`, "session table unwritable"},
		{"/v1/prompts", `{"session_id":"s","prompt_id":"p","tool_use_id":"t"}`, "session table unreadable"},
	} {
		t.Run(tc.path, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1"+tc.path, strings.NewReader(tc.body))
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()
			r.s.http.Handler.ServeHTTP(rec, req)
			if rec.Code != http.StatusInternalServerError || rec.Body.String() != tc.msg+"\n" {
				t.Errorf("answer = %d %q, want 500 %q", rec.Code, rec.Body.String(), tc.msg+"\n")
			}
		})
	}
	if got := r.wire.requests(); len(got) != 0 {
		t.Errorf("sent %q with the session table unreadable", got)
	}
}

func TestRegistrationStoresTheResolvedProjectAndRepo(t *testing.T) {
	project, repo := "proj", "owner/repo"
	r := newRig(t, rigOpts{resolve: func(context.Context, string, usageidentity.LookupEnv) usageidentity.Identity {
		return usageidentity.Identity{Project: &project, Repo: &repo}
	}})
	r.register(t, "known")
	sess, ok, err := r.store.GetSession("known")
	if err != nil || !ok {
		t.Fatalf("session known: %v %v", ok, err)
	}
	if sess.Project != project || sess.Repo != repo {
		t.Errorf("session = %+v, want project %q and repo %q", sess, project, repo)
	}
	want(t, postLogs(t, r.base, api("r1", "known")), 200)
	if rows := r.wire.rows(); len(rows) != 1 || rows[0]["project"] != project || rows[0]["repo"] != repo {
		t.Errorf("sent %+v", rows)
	}
}

func TestShutdownWaitsForARequestInFlight(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	r := newRig(t, rigOpts{answer: func(ctx context.Context, ids []string) (int, string, error) {
		close(entered)
		<-release
		return acceptAll(ctx, ids)
	}})
	want(t, register(t, r.base, `{"session_id":"known","monitoring_environment":"LOCAL"}`), 204)
	reqDone := make(chan struct{})
	go func() {
		defer close(reqDone)
		post(t, r.base+"/v1/logs", "application/json", logsJSON(api("r1", "known")), nil)
	}()
	<-entered
	shut := make(chan error, 1)
	go func() { shut <- r.s.Shutdown(context.Background()) }()
	select {
	case err := <-shut:
		t.Fatalf("Shutdown returned with a request in flight: %v", err)
	case <-time.After(150 * time.Millisecond):
	}
	close(release)
	if err := <-shut; err != nil {
		t.Fatal(err)
	}
	<-reqDone
}

func TestForeignHostIsRefusedBeforeAnyRoute(t *testing.T) {
	r := newRig(t, rigOpts{})
	_, port, _ := net.SplitHostPort(strings.TrimPrefix(r.base, "http://"))
	do := func(method, path, host string, body []byte) *http.Response {
		t.Helper()
		req, err := http.NewRequest(method, r.base+path, bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Host = host
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { resp.Body.Close() })
		return resp
	}
	foreign := "attacker.example:" + port
	reg := []byte(`{"session_id":"evil","monitoring_environment":"LOCAL"}`)
	want(t, do(http.MethodPost, "/v1/sessions", foreign, reg), 403)
	want(t, do(http.MethodPost, "/v1/logs", foreign, logsJSON(api("r1", "evil"))), 403)
	want(t, do(http.MethodPost, "/v1/prompts", foreign, []byte(`{"session_id":"evil","prompt_id":"p","tool_use_id":"t"}`)), 403)
	want(t, do(http.MethodGet, "/v1/identity", foreign, nil), 403)
	if _, ok, err := r.store.GetSession("evil"); err != nil || ok {
		t.Fatalf("a refused registration was stored: ok=%v err=%v", ok, err)
	}
	if got := r.wire.requests(); len(got) != 0 {
		t.Fatalf("a refused request reached the Sender: %q", got)
	}

	for _, host := range []string{"127.0.0.1:" + port, "localhost:" + port, "LOCALHOST:" + port, "[::1]:" + port, "127.0.0.1"} {
		want(t, do(http.MethodGet, "/v1/identity", host, nil), 200)
	}
}

func TestAStalledRequestBodyIsCutOffAndShutdownCompletes(t *testing.T) {
	for _, route := range []string{"/v1/logs", "/v1/sessions", "/v1/prompts"} {
		t.Run(route, func(t *testing.T) {
			r := newRig(t, rigOpts{timeout: 200 * time.Millisecond})
			conn, err := net.Dial("tcp", strings.TrimPrefix(r.base, "http://"))
			if err != nil {
				t.Fatal(err)
			}
			defer conn.Close()
			host := strings.TrimPrefix(r.base, "http://")
			head := "POST " + route + " HTTP/1.1\r\nHost: " + host + "\r\nContent-Type: application/json\r\nContent-Length: 1000\r\n\r\n{\"partial\":"
			if _, err := conn.Write([]byte(head)); err != nil {
				t.Fatal(err)
			}
			// The server answers or closes once the read deadline passes; a
			// handler held on the stalled body would leave this read waiting.
			if err := conn.SetReadDeadline(time.Now().Add(5 * time.Second)); err != nil {
				t.Fatal(err)
			}
			if _, err := io.ReadAll(conn); err != nil {
				t.Fatalf("the stalled connection was not closed by the server: %v", err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			if err := r.s.Shutdown(ctx); err != nil {
				t.Fatalf("Shutdown did not complete: %v", err)
			}
		})
	}
}

// wantError asserts resp is code and its body is msg alone: a refused body
// ends the request before any handler reads it.
func wantError(t *testing.T, resp *http.Response, code int, msg string) {
	t.Helper()
	want(t, resp, code)
	got, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != msg+"\n" {
		t.Errorf("body %q, want %q", got, msg+"\n")
	}
}

func TestARefusedBodyIsAnsweredWithItsOwnErrorAlone(t *testing.T) {
	_, base := start(t, t.TempDir(), nil)
	big := []byte(`{"x":"` + strings.Repeat("a", 4<<20) + `"}`)
	gzipped := map[string]string{"Content-Encoding": "gzip"}
	for _, path := range []string{"/v1/logs", "/v1/sessions", "/v1/prompts"} {
		t.Run(path, func(t *testing.T) {
			wantError(t, post(t, base+path, "text/plain", []byte(`{}`), nil), 415, "Content-Type must be application/json")
			wantError(t, post(t, base+path, "application/json", []byte(`{}`), map[string]string{"Content-Encoding": "br"}), 415, "unsupported Content-Encoding")
			wantError(t, post(t, base+path, "application/json", []byte(`not gzip`), gzipped), 400, "invalid gzip body")
			wantError(t, post(t, base+path, "application/json", gz(t, big), gzipped), 413, "body too large")
		})
	}
}

// failingBody yields a prefix of a JSON body and then a read error.
type failingBody struct{ sent bool }

func (b *failingBody) Read(p []byte) (int, error) {
	if b.sent {
		return 0, errors.New("connection reset")
	}
	b.sent = true
	return copy(p, `{"resourceLogs":[`), nil
}

func (*failingBody) Close() error { return nil }

func TestABodyWhoseReadFailsIsAnsweredUnreadableAlone(t *testing.T) {
	s, _ := start(t, t.TempDir(), nil)
	for _, path := range []string{"/v1/logs", "/v1/sessions", "/v1/prompts"} {
		t.Run(path, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1"+path, &failingBody{})
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()
			s.http.Handler.ServeHTTP(rec, req)
			if rec.Code != http.StatusBadRequest || rec.Body.String() != "unreadable body\n" {
				t.Errorf("answer = %d %q, want 400 %q", rec.Code, rec.Body.String(), "unreadable body\n")
			}
		})
	}
}

func TestRegistrationBoundsResolveByTheShorterOfResolveAndRequestTimeout(t *testing.T) {
	for _, tc := range []struct {
		name         string
		request, max time.Duration
	}{
		{"long request timeout", 10 * time.Second, resolveTimeout},
		{"short request timeout", time.Second, time.Second},
	} {
		t.Run(tc.name, func(t *testing.T) {
			left := make(chan time.Duration, 1)
			r := newRig(t, rigOpts{timeout: tc.request, resolve: func(ctx context.Context, _ string, _ usageidentity.LookupEnv) usageidentity.Identity {
				deadline, ok := ctx.Deadline()
				if !ok {
					left <- 0
				} else {
					left <- time.Until(deadline)
				}
				return usageidentity.Identity{}
			}})
			want(t, register(t, r.base, `{"session_id":"a","monitoring_environment":"LOCAL"}`), 204)
			if got := <-left; got <= 0 || got > tc.max {
				t.Errorf("resolve has %v left, want a deadline within %v", got, tc.max)
			}
		})
	}
}

func TestRegistrationHandsResolveOnlyTheBodysProjectAndItsRequestTimeout(t *testing.T) {
	t.Setenv(usageidentity.ProjectEnv, "daemon-env")
	t.Setenv("HOME", "/daemon/home")
	type seen struct {
		project, home       string
		projectOK, homeOK   bool
		bounded, ctxExpired bool
	}
	for _, tc := range []struct {
		name string
		o    rigOpts
		body string
		want seen
	}{
		{"with project", rigOpts{timeout: time.Second}, `{"session_id":"a","monitoring_environment":"LOCAL","project":"from-body"}`,
			seen{project: "from-body", projectOK: true, bounded: true}},
		{"without project", rigOpts{timeout: time.Second}, `{"session_id":"a","monitoring_environment":"LOCAL"}`,
			seen{bounded: true}},
		{"no timeout", rigOpts{noTimeout: true}, `{"session_id":"a","monitoring_environment":"LOCAL"}`,
			seen{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			saw := make(chan seen, 1)
			tc.o.resolve = func(ctx context.Context, _ string, lookup usageidentity.LookupEnv) usageidentity.Identity {
				var got seen
				got.project, got.projectOK = lookup(usageidentity.ProjectEnv)
				got.home, got.homeOK = lookup("HOME")
				_, got.bounded = ctx.Deadline()
				got.ctxExpired = ctx.Err() != nil
				saw <- got
				return usageidentity.Identity{}
			}
			r := newRig(t, tc.o)
			want(t, register(t, r.base, tc.body), 204)
			if got := <-saw; got != tc.want {
				t.Errorf("resolve saw %+v, want %+v", got, tc.want)
			}
		})
	}
}

// rec is one record of the session "s" in the prompt at second at after
// 09:00, with further attributes as key, value pairs.
func rec(name, prompt string, at int, kv ...string) event {
	e := event{name: name, sessionID: "s", extra: map[string]string{
		"prompt.id":       prompt,
		"event.timestamp": time.Date(2026, 12, 20, 9, 0, at, 0, time.UTC).Format(time.RFC3339),
	}}
	for i := 0; i < len(kv); i += 2 {
		e.extra[kv[i]] = kv[i+1]
	}
	return e
}

func req(id, prompt string, at int, kv ...string) event {
	e := rec("api_request", prompt, at, kv...)
	e.requestID = id
	return e
}

func typed(prompt string, at int) event { return rec("user_prompt", prompt, at) }

func activated(prompt, skill string, at int) event {
	return rec("skill_activated", prompt, at, "skill.name", skill)
}

func called(prompt, toolUseID string, at int, kv ...string) event {
	return rec("tool_decision", prompt, at, append([]string{"tool_use_id", toolUseID}, kv...)...)
}

func wakeUp(t *testing.T, base, session, prompt, toolUseID string) *http.Response {
	t.Helper()
	body := `{"session_id":"` + session + `","prompt_id":"` + prompt + `","tool_use_id":"` + toolUseID + `"}`
	return post(t, base+"/v1/prompts", "application/json", []byte(body), nil)
}

// reportTyped reports a prompt that is not a wake-up.
func reportTyped(t *testing.T, base, session, prompt string) *http.Response {
	t.Helper()
	body := `{"session_id":"` + session + `","prompt_id":"` + prompt + `"}`
	return post(t, base+"/v1/prompts", "application/json", []byte(body), nil)
}

// step is one thing a session does: an export, the report of a wake-up, or the
// report of a typed prompt.
type step struct {
	export             []event
	wakeUp, wakeUpCall string
	typed              string
}

func export(evs ...event) step { return step{export: evs} }

func TestRowsLeaveWithThePromptAndSkillTheirWorkBelongsTo(t *testing.T) {
	// The skill "review" is active in p1, where call t1 is made at second 3.
	opening := export(typed("p1", 1), activated("p1", "review", 2), called("p1", "t1", 3))
	// In p1, call t1 is made with no skill active.
	plain := export(typed("p1", 1), called("p1", "t1", 3))
	woken := step{wakeUp: "p2", wakeUpCall: "t1"}
	for _, tc := range []struct {
		name  string
		steps []step
		// want maps a request id to its prompt_id and skill, "" for null.
		want map[string][2]string
	}{
		{"a classifier request inside a skill's prompt",
			[]step{opening, export(req("r", "p1", 4, "agent.name", "agent_classifier"))},
			map[string][2]string{"r": {"p1", "review"}}},
		{"the request that activated a skill",
			[]step{export(typed("p1", 1), req("chose", "p1", 2), activated("p1", "review", 3), req("after", "p1", 4))},
			map[string][2]string{"chose": {"p1", ""}, "after": {"p1", "review"}}},
		{"a subagent that outlives its prompt, and a prompt typed while it runs",
			[]step{opening, export(req("a1", "p1", 4, "agent_id", "ag")),
				export(typed("p2", 5), req("a2", "p2", 6, "agent_id", "ag"), req("main", "p2", 7))},
			map[string][2]string{"a1": {"p1", "review"}, "a2": {"p1", "review"}, "main": {"p2", ""}}},
		{"work after a wake-up",
			[]step{opening, woken, export(typed("p2", 10), req("r", "p2", 11), req("sub", "p2", 12, "agent_id", "new"))},
			map[string][2]string{"r": {"p1", "review"}, "sub": {"p1", "review"}}},
		{"a skill activated after a wake-up",
			[]step{opening, woken, export(typed("p2", 10), activated("p2", "nested", 11), req("r", "p2", 12, "skill.name", "nested"))},
			map[string][2]string{"r": {"p1", "nested"}}},
		{"an unlabelled row after a skill activated in a wake-up",
			[]step{opening, woken, export(typed("p2", 10), req("before", "p2", 10), activated("p2", "nested", 11), req("r", "p2", 12))},
			map[string][2]string{"before": {"p1", "review"}, "r": {"p1", "nested"}}},
		{"an unlabelled row after a skill activated in a wake-up of work without one",
			[]step{plain, woken, export(typed("p2", 10), activated("p2", "nested", 11), req("r", "p2", 12))},
			map[string][2]string{"r": {"p1", "nested"}}},
		{"a subagent that activates a skill and outlives its prompt",
			[]step{plain, export(req("a1", "p1", 4, "agent_id", "ag"), rec("skill_activated", "p1", 5, "skill.name", "own", "agent_id", "ag")),
				export(typed("p2", 6), activated("p2", "nested", 7), req("a2", "p2", 8, "agent_id", "ag"), req("main", "p2", 9))},
			map[string][2]string{"a1": {"p1", ""}, "a2": {"p1", "own"}, "main": {"p2", "nested"}}},
		{"background work a subagent started after the main agent's next skill",
			[]step{export(typed("p1", 1), activated("p1", "review", 2), req("a1", "p1", 3, "agent_id", "ag"), activated("p1", "nested", 4), called("p1", "t1", 5, "agent_id", "ag")),
				woken, export(typed("p2", 10), req("a2", "p1", 11, "agent_id", "ag"), req("r", "p2", 12))},
			map[string][2]string{"a1": {"p1", "review"}, "a2": {"p1", "review"}, "r": {"p1", "review"}}},
		{"background work of a subagent that activated a skill",
			[]step{opening, export(rec("skill_activated", "p1", 4, "skill.name", "own", "agent_id", "ag"), called("p1", "t2", 5, "agent_id", "ag")),
				{wakeUp: "p2", wakeUpCall: "t2"}, export(typed("p2", 10), req("r", "p2", 11))},
			map[string][2]string{"r": {"p1", "own"}}},
		{"a subagent started by a subagent that activated a skill",
			[]step{opening, export(rec("skill_activated", "p1", 4, "skill.name", "own", "agent_id", "ag"),
				req("r", "p1", 5, "agent_id", "sub", "parent_agent_id", "ag"))},
			map[string][2]string{"r": {"p1", "own"}}},
		{"background work of a subagent started by a subagent that activated a skill",
			[]step{opening, export(rec("skill_activated", "p1", 4, "skill.name", "own", "agent_id", "ag"),
				called("p1", "t2", 5, "agent_id", "sub", "parent_agent_id", "ag")),
				{wakeUp: "p2", wakeUpCall: "t2"}, export(typed("p2", 10), req("r", "p2", 11))},
			map[string][2]string{"r": {"p1", "own"}}},
		{"background work that finishes while a typed prompt runs",
			[]step{opening, {typed: "p2"}, export(typed("p2", 10), req("before", "p2", 11)), woken, export(req("after", "p2", 12))},
			map[string][2]string{"before": {"p2", ""}, "after": {"p2", ""}}},
		{"background work that finishes while a typed prompt runs, with every event exported after the reports",
			[]step{{typed: "p2"}, woken, opening, export(typed("p2", 10), req("before", "p2", 11), req("after", "p2", 12))},
			map[string][2]string{"before": {"p2", ""}, "after": {"p2", ""}}},
		{"background work that finishes while a wake-up runs",
			[]step{opening, export(rec("skill_activated", "p1", 4, "skill.name", "own", "agent_id", "ag"), called("p1", "t2", 5, "agent_id", "ag")),
				woken, {wakeUp: "p2", wakeUpCall: "t2"}, export(typed("p2", 10), req("r", "p2", 11))},
			map[string][2]string{"r": {"p1", "review"}}},
		{"a typed prompt after a call without an id",
			[]step{opening, export(called("p1", "", 4)), {typed: "p2"}, export(typed("p2", 10), req("r", "p2", 11))},
			map[string][2]string{"r": {"p2", ""}}},
		{"a skill the event names is kept",
			[]step{opening, export(req("r", "p1", 4, "skill.name", "other"))},
			map[string][2]string{"r": {"p1", "other"}}},
		{"an agent first seen by the request listed last in its export",
			[]step{opening, export(req("late", "p2", 9, "agent_id", "ag"), req("early", "p1", 4, "agent_id", "ag"))},
			map[string][2]string{"late": {"p1", "review"}, "early": {"p1", "review"}}},
		{"observations listed after the row of the same export",
			[]step{export(req("r", "p1", 4), activated("p1", "review", 2), typed("p1", 1))},
			map[string][2]string{"r": {"p1", "review"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newRig(t, rigOpts{})
			r.register(t, "s")
			sentAt := map[string]string{}
			for _, st := range tc.steps {
				if st.wakeUp != "" {
					want(t, wakeUp(t, r.base, "s", st.wakeUp, st.wakeUpCall), 204)
					continue
				}
				if st.typed != "" {
					want(t, reportTyped(t, r.base, "s", st.typed), 204)
					continue
				}
				for _, e := range st.export {
					if e.requestID != "" {
						sentAt[e.requestID] = e.extra["event.timestamp"]
					}
				}
				want(t, postLogs(t, r.base, st.export...), 200)
			}
			got := map[string][2]string{}
			for _, row := range r.wire.rows() {
				id, _ := row["request_id"].(string)
				prompt, _ := row["prompt_id"].(string)
				skill, _ := row["skill"].(string)
				got[id] = [2]string{prompt, skill}
				if row["timestamp"] != sentAt[id] {
					t.Errorf("%s timestamp = %v, want %s", id, row["timestamp"], sentAt[id])
				}
			}
			if !maps.Equal(got, tc.want) {
				t.Errorf("rows (prompt, skill) = %v, want %v", got, tc.want)
			}
		})
	}
}

// remembered counts the sessions the Server holds labels for.
func remembered(s *Server) int {
	s.labels.mu.Lock()
	defer s.labels.mu.Unlock()
	return len(s.labels.sessions)
}

func TestObservationsOfAnUnregisteredSessionAreDiscardedUncounted(t *testing.T) {
	r := newRig(t, rigOpts{})
	want(t, postLogs(t, r.base, typed("p1", 1), activated("p1", "review", 2), called("p1", "t1", 3)), 200)
	if c := r.counters(t); c != (usagestate.Counters{}) {
		t.Errorf("counters = %+v, want zero", c)
	}
	if n := remembered(r.s); n != 0 {
		t.Errorf("remembered %d sessions, want none", n)
	}
}

func TestPromptsAnswers(t *testing.T) {
	r := newRig(t, rigOpts{})
	want(t, wakeUp(t, r.base, "stranger", "p", "t"), 204)
	if n := remembered(r.s); n != 0 {
		t.Errorf("an unregistered session's wake-up was recorded: %d sessions", n)
	}
	r.register(t, "s")
	want(t, reportTyped(t, r.base, "s", "q"), 204)
	want(t, wakeUp(t, r.base, "s", "p", "t"), 204)
	if n := remembered(r.s); n != 1 {
		t.Errorf("remembered %d sessions, want 1", n)
	}
	for _, body := range []string{
		`{`,
		`{"prompt_id":"p","tool_use_id":"t"}`,
		`{"session_id":"s","tool_use_id":"t"}`,
		`{"prompt_id":"p"}`,
		`{"session_id":"s"}`,
	} {
		want(t, post(t, r.base+"/v1/prompts", "application/json", []byte(body), nil), 400)
	}
	big := []byte(`{"x":"` + strings.Repeat("a", 64<<10) + `"}`)
	want(t, post(t, r.base+"/v1/prompts", "application/json", big, nil), 413)
}

func TestIdleLabelsAreSwept(t *testing.T) {
	for name, tc := range map[string]struct {
		interval time.Duration
		trigger  func(*testing.T, *rig)
	}{
		"on registration": {time.Hour, func(t *testing.T, r *rig) { r.register(t, "other") }},
		"on a tick":       {5 * time.Millisecond, func(*testing.T, *rig) {}},
	} {
		t.Run(name, func(t *testing.T) {
			r := newUnservedRig(t, rigOpts{interval: tc.interval})
			var idle atomic.Bool
			r.s.now = func() time.Time {
				if idle.Load() {
					return fixedNow.Add(usagestate.SessionIdle)
				}
				return fixedNow
			}
			r.serve(t)
			r.register(t, "s")
			want(t, postLogs(t, r.base, typed("p1", 1)), 200)
			if n := remembered(r.s); n != 1 {
				t.Fatalf("remembered %d sessions, want 1", n)
			}
			idle.Store(true)
			tc.trigger(t, r)
			eventually(t, "the idle labels to be dropped", func() bool { return remembered(r.s) == 0 })
		})
	}
}

func TestAnExportSetsLastEventAndAPromptReportDoesNot(t *testing.T) {
	r := newRig(t, rigOpts{})
	r.register(t, "s")
	lastEvent := func() time.Time {
		t.Helper()
		sess, ok, err := r.s.store.GetSession("s")
		if err != nil || !ok {
			t.Fatalf("GetSession = %v, %v", ok, err)
		}
		return sess.LastEvent
	}
	want(t, reportTyped(t, r.base, "s", "p"), 204)
	if got := lastEvent(); !got.IsZero() {
		t.Errorf("LastEvent after a prompt report = %v, want zero", got)
	}
	want(t, postLogs(t, r.base, api("r1", "s")), 200)
	if got := lastEvent(); !got.Equal(fixedNow) {
		t.Errorf("LastEvent after an export = %v, want %v", got, fixedNow)
	}
}

func TestARegistrationStoresItsSource(t *testing.T) {
	r := newRig(t, rigOpts{})
	stored := func() string {
		t.Helper()
		sess, _, err := r.s.store.GetSession("s")
		if err != nil {
			t.Fatal(err)
		}
		return sess.Source
	}
	body := func(source string) string {
		return `{"session_id":"s","monitoring_environment":"LOCAL","source":"` + source + `"}`
	}
	for _, source := range []string{"CLAUDE", "GHA", "SHELL"} {
		want(t, register(t, r.base, body(source)), 204)
		if got := stored(); got != source {
			t.Errorf("source = %q, want %q", got, source)
		}
	}
	want(t, register(t, r.base, `{"session_id":"s","monitoring_environment":"LOCAL"}`), 204)
	for _, source := range []string{"claude", "OTHER", " "} {
		want(t, register(t, r.base, body(source)), 400)
	}
	if got := stored(); got != "SHELL" {
		t.Errorf("source = %q, want SHELL kept", got)
	}
}
