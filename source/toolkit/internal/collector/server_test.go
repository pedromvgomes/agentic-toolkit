package collector

import (
	"bytes"
	"compress/gzip"
	"context"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/pedromvgomes/agentic-toolkit/internal/usageidentity"
	"github.com/pedromvgomes/agentic-toolkit/internal/usagerow"
	"github.com/pedromvgomes/agentic-toolkit/internal/usagestate"
)

var fixedNow = time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)

// start serves a new Server over dir on a loopback listener and returns its
// base URL.
func start(t *testing.T, dir string, resolve ResolveFunc) (*Server, string) {
	t.Helper()
	store, err := usagestate.Open(dir, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	s := New(Options{Store: store, Resolve: resolve, Now: func() time.Time { return fixedNow }, AgtkVersion: "9.9.9", RequestTimeout: time.Second})
	l, err := Listen(0)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- s.Serve(l) }()
	t.Cleanup(func() {
		_ = s.Shutdown(context.Background())
		if err := <-done; err != nil {
			t.Errorf("Serve: %v", err)
		}
	})
	return s, "http://" + l.Addr().String()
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

func TestRoutesAndStatuses(t *testing.T) {
	_, base := start(t, t.TempDir(), nil)

	resp, err := http.Get(base + "/v1/identity")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	want(t, resp, 200)
	got, _ := io.ReadAll(resp.Body)
	if string(got) != `{"daemon":"agtk-collector","agtk_version":"9.9.9"}` {
		t.Errorf("identity body %q", got)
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
	if sess, _, _ = s.store.GetSession("a"); sess.MonitoringEnvironment != "CLAUDE_CLOUD" || sess.ParentSessionID != "" {
		t.Errorf("re-registering did not replace: %+v", sess)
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

const logsBody = `{"resourceLogs":[{"scopeLogs":[{"logRecords":[{"attributes":[
{"key":"event.name","value":{"stringValue":"api_request"}},
{"key":"request_id","value":{"stringValue":"r1"}},
{"key":"session.id","value":{"stringValue":"%s"}}]}]}]}]}`

func TestLogsReachDeliverOnlyForRegisteredSessions(t *testing.T) {
	s, base := start(t, t.TempDir(), nil)
	var got []usagerow.Row
	s.deliver = func(_ context.Context, rows []usagerow.Row) { got = append(got, rows...) }
	want(t, register(t, base, `{"session_id":"known","monitoring_environment":"GHA","project":"p"}`), 204)

	want(t, post(t, base+"/v1/logs", "application/json", []byte(strings.Replace(logsBody, "%s", "stranger", 1)), nil), 200)
	if len(got) != 0 {
		t.Fatalf("unregistered session delivered: %+v", got)
	}
	want(t, post(t, base+"/v1/logs", "application/json", []byte(strings.Replace(logsBody, "%s", "known", 1)), nil), 200)
	if len(got) != 1 || got[0].MonitoringEnvironment != "GHA" || *got[0].Project != "p" || got[0].AgtkVersion != "9.9.9" {
		t.Errorf("delivered %+v", got)
	}
}

func TestServeRefusesANonLoopbackListener(t *testing.T) {
	store, err := usagestate.Open(t.TempDir(), 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	l, err := net.Listen("tcp", "0.0.0.0:0")
	if err != nil {
		t.Skipf("no wildcard listener: %v", err)
	}
	defer l.Close()
	if err := New(Options{Store: store}).Serve(l); err == nil || !strings.Contains(err.Error(), "loopback") {
		t.Errorf("Serve = %v, want a loopback refusal", err)
	}
}

func TestShutdownWaitsForARequestInFlight(t *testing.T) {
	s, base := start(t, t.TempDir(), nil)
	entered, release := make(chan struct{}), make(chan struct{})
	s.deliver = func(context.Context, []usagerow.Row) {
		close(entered)
		<-release
	}
	want(t, register(t, base, `{"session_id":"known","monitoring_environment":"LOCAL"}`), 204)
	reqDone := make(chan struct{})
	go func() {
		defer close(reqDone)
		post(t, base+"/v1/logs", "application/json", []byte(strings.Replace(logsBody, "%s", "known", 1)), nil)
	}()
	<-entered
	shut := make(chan error, 1)
	go func() { shut <- s.Shutdown(context.Background()) }()
	select {
	case <-shut:
		t.Fatal("Shutdown returned with a request in flight")
	case <-time.After(150 * time.Millisecond):
	}
	close(release)
	if err := <-shut; err != nil {
		t.Fatal(err)
	}
	<-reqDone
}
