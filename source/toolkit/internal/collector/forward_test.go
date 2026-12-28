package collector

import (
	"context"
	"crypto/sha256"
	"encoding/base32"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pedromvgomes/agentic-toolkit/internal/usageingest"
	"github.com/pedromvgomes/agentic-toolkit/internal/usagerow"
	"github.com/pedromvgomes/agentic-toolkit/internal/usagestate"
	"github.com/pedromvgomes/agentic-toolkit/internal/usagetoken"
)

// testToken is a valid ingest token; no request leaves the test's Doer.
const testToken = "agtk_v1.aHR0cHM6Ly9leGFtcGxlLmNvbS9hZ3RrL3VzYWdl.k_Prefix-01.-wTctpcOTD0Yc95R_VpQ17tGszgxE2AmZcNQ7EC1-ZA.fgfoyz"

// answerFunc answers one ingest request carrying the rows ids, with an HTTP
// status and body, or with err for a request that got no response.
type answerFunc func(ctx context.Context, ids []string) (status int, body string, err error)

func answerBody(accepted int, rejected ...string) string {
	rs := make([]string, 0, len(rejected))
	for _, id := range rejected {
		rs = append(rs, fmt.Sprintf(`{"request_id":%q,"reason":"nope"}`, id))
	}
	return fmt.Sprintf(`{"schema_version":1,"accepted":%d,"rejected":[%s],"token":{"state":"active","expires_at":null}}`, accepted, strings.Join(rs, ","))
}

func acceptAll(_ context.Context, ids []string) (int, string, error) {
	return 200, answerBody(len(ids)), nil
}

// rejecting accepts every row but bad, which it rejects.
func rejecting(bad string) answerFunc {
	return func(_ context.Context, ids []string) (int, string, error) {
		var rej []string
		for _, id := range ids {
			if id == bad {
				rej = append(rej, id)
			}
		}
		return 200, answerBody(len(ids)-len(rej), rej...), nil
	}
}

func status(code int) answerFunc {
	return func(context.Context, []string) (int, string, error) { return code, "", nil }
}

// blockUntilCancelled answers nothing until the request's context ends.
func blockUntilCancelled(entered chan<- struct{}) answerFunc {
	var once sync.Once
	return func(ctx context.Context, _ []string) (int, string, error) {
		once.Do(func() { close(entered) })
		<-ctx.Done()
		return 0, "", ctx.Err()
	}
}

// wire is the ingest endpoint as the Sender's Doer: it records every request
// and answers it through answer. Like an http.Client, it sends nothing for a
// request whose context has ended.
type wire struct {
	mu     sync.Mutex
	answer answerFunc
	bodies [][]byte
	ids    [][]string
}

func (w *wire) Do(req *http.Request) (*http.Response, error) {
	if err := req.Context().Err(); err != nil {
		return nil, err
	}
	data, err := io.ReadAll(req.Body)
	if err != nil {
		return nil, err
	}
	var doc struct {
		Rows []struct {
			RequestID string `json:"request_id"`
		} `json:"rows"`
	}
	if err := json.Unmarshal(data, &doc); err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(doc.Rows))
	for _, r := range doc.Rows {
		ids = append(ids, r.RequestID)
	}
	w.mu.Lock()
	w.bodies = append(w.bodies, data)
	w.ids = append(w.ids, ids)
	answer := w.answer
	w.mu.Unlock()
	code, body, err := answer(req.Context(), ids)
	if err != nil {
		return nil, err
	}
	return &http.Response{StatusCode: code, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body)), Request: req}, nil
}

// requests returns the request ids of every request, in order.
func (w *wire) requests() [][]string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return append([][]string(nil), w.ids...)
}

// sent counts how many requests carried each request id.
func (w *wire) sent() map[string]int {
	n := map[string]int{}
	for _, ids := range w.requests() {
		for _, id := range ids {
			n[id]++
		}
	}
	return n
}

func (w *wire) body() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	var b strings.Builder
	for _, x := range w.bodies {
		b.Write(x)
	}
	return b.String()
}

// rows decodes every row of every request.
func (w *wire) rows() []map[string]any {
	w.mu.Lock()
	defer w.mu.Unlock()
	var out []map[string]any
	for _, b := range w.bodies {
		var doc struct {
			Rows []map[string]any `json:"rows"`
		}
		_ = json.Unmarshal(b, &doc)
		out = append(out, doc.Rows...)
	}
	return out
}

func (o rigOpts) tokenText() string {
	if o.token != "" {
		return o.token
	}
	return testToken
}

type rigOpts struct {
	dir      string
	bound    int64
	timeout  time.Duration
	interval time.Duration
	answer   answerFunc
	resolve  ResolveFunc
	token    string
	// noTimeout leaves the Server's RequestTimeout at zero, which is no bound,
	// instead of the rig's one second.
	noTimeout bool
}

// rig is a served Server whose Sender posts to a wire.
type rig struct {
	s     *Server
	base  string
	dir   string
	store *usagestate.Store
	wire  *wire
}

func newRig(t *testing.T, o rigOpts) *rig {
	t.Helper()
	r := newUnservedRig(t, o)
	r.serve(t)
	return r
}

// serve serves r.s on a loopback listener until the test ends and sets
// r.base.
func (r *rig) serve(t *testing.T) {
	t.Helper()
	l, err := Listen(0)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- r.s.Serve(l) }()
	t.Cleanup(func() {
		_ = r.s.Shutdown(context.Background())
		if err := <-done; err != nil {
			t.Errorf("Serve: %v", err)
		}
	})
	r.base = "http://" + l.Addr().String()
}

// newUnservedRig is newRig without Serve: no flush loop runs and base is
// empty.
func newUnservedRig(t *testing.T, o rigOpts) *rig {
	t.Helper()
	if o.dir == "" {
		o.dir = t.TempDir()
	}
	if o.timeout == 0 && !o.noTimeout {
		o.timeout = time.Second
	}
	if o.answer == nil {
		o.answer = acceptAll
	}
	store, err := usagestate.Open(o.dir, o.bound)
	if err != nil {
		t.Fatal(err)
	}
	tok, err := usagetoken.Parse(o.tokenText())
	if err != nil {
		t.Fatal(err)
	}
	w := &wire{answer: o.answer}
	sender, err := usageingest.NewSender(tok, usageingest.Options{
		Doer:  w,
		Sleep: func(ctx context.Context, _ time.Duration) error { return ctx.Err() },
	})
	if err != nil {
		t.Fatal(err)
	}
	s := New(Options{Sender: sender, Store: store, Resolve: o.resolve, Now: func() time.Time { return fixedNow }, AgtkVersion: "9.9.9", RequestTimeout: o.timeout})
	if o.interval > 0 {
		s.interval = o.interval
	}
	return &rig{s: s, dir: o.dir, store: store, wire: w}
}

func (r *rig) register(t *testing.T, ids ...string) {
	t.Helper()
	for _, id := range ids {
		want(t, register(t, r.base, `{"session_id":"`+id+`","monitoring_environment":"LOCAL"}`), 204)
	}
}

func (r *rig) counters(t *testing.T) usagestate.Counters {
	t.Helper()
	st, err := r.store.Stats()
	if err != nil {
		t.Fatal(err)
	}
	return st.Counters
}

func (r *rig) pending(t *testing.T) int {
	t.Helper()
	st, err := r.store.Stats()
	if err != nil {
		t.Fatal(err)
	}
	return st.PendingRows
}

// holdDelivery takes the delivery lock through a second open of the state
// directory, as another flusher would, and returns its release.
func (r *rig) holdDelivery(t *testing.T) func() {
	t.Helper()
	other, err := usagestate.Open(r.dir, 0)
	if err != nil {
		t.Fatal(err)
	}
	// The Server's own flush holds the lock for a moment after Serve.
	var release func() error
	eventually(t, "the delivery lock", func() bool {
		r, ok, err := other.TryDeliver()
		if err != nil {
			t.Fatal(err)
		}
		release = r
		return ok
	})
	var once sync.Once
	t.Cleanup(func() { once.Do(func() { _ = release() }) })
	return func() { once.Do(func() { _ = release() }) }
}

// event is one OTLP log record.
type event struct {
	name, requestID, sessionID string
	extra                      map[string]string
}

func api(requestID, sessionID string) event {
	return event{name: "api_request", requestID: requestID, sessionID: sessionID}
}

func logsJSON(evs ...event) []byte {
	recs := make([]string, 0, len(evs))
	for _, e := range evs {
		attrs := []string{
			`{"key":"event.name","value":{"stringValue":"` + e.name + `"}}`,
			`{"key":"request_id","value":{"stringValue":"` + e.requestID + `"}}`,
			`{"key":"session.id","value":{"stringValue":"` + e.sessionID + `"}}`,
			`{"key":"event.timestamp","value":{"stringValue":"2026-12-20T09:00:00Z"}}`,
			`{"key":"model","value":{"stringValue":"claude-haiku-4-5-20251001"}}`,
			`{"key":"input_tokens","value":{"intValue":"7"}}`,
		}
		for k, v := range e.extra {
			attrs = append(attrs, `{"key":"`+k+`","value":{"stringValue":"`+v+`"}}`)
		}
		recs = append(recs, `{"attributes":[`+strings.Join(attrs, ",")+`]}`)
	}
	return []byte(`{"resourceLogs":[{"scopeLogs":[{"logRecords":[` + strings.Join(recs, ",") + `]}]}]}`)
}

func postLogs(t *testing.T, base string, evs ...event) *http.Response {
	t.Helper()
	return post(t, base+"/v1/logs", "application/json", logsJSON(evs...), nil)
}

// eventually polls cond until it holds or five seconds pass.
func eventually(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func exists(t *testing.T, path string) bool {
	t.Helper()
	_, err := os.Stat(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		t.Fatal(err)
	}
	return err == nil
}

func TestUnregisteredEventsAreCountedAndNeitherHeldNorSent(t *testing.T) {
	for _, bound := range []int64{0, 1 << 20} {
		t.Run(fmt.Sprint("bound ", bound), func(t *testing.T) {
			r := newRig(t, rigOpts{bound: bound, interval: 10 * time.Millisecond})
			release := r.holdDelivery(t)
			r.register(t, "known")
			want(t, postLogs(t, r.base,
				api("r-ghost", "ghost"),
				api("r-known", "known"),
				api("r-ghost2", "ghost"),
				event{name: "user_prompt", sessionID: "known"},
			), 200)
			c := r.counters(t)
			if c != (usagestate.Counters{UnregisteredDrops: 2, IgnoredEvents: 1}) {
				t.Errorf("counters %+v", c)
			}
			if bound > 0 {
				batches, err := r.store.Pending()
				if err != nil || len(batches) != 1 || len(batches[0].Rows) != 1 || batches[0].Rows[0].RequestID != "r-known" {
					t.Fatalf("pending %+v %v", batches, err)
				}
				release()
				eventually(t, "the held row to be sent", func() bool { return r.pending(t) == 0 })
			}
			if got := r.wire.sent(); len(got) != 1 || got["r-known"] != 1 {
				t.Errorf("sent %v, want r-known once", got)
			}
		})
	}
}

func TestARequestWithNothingToCountWritesNoCounters(t *testing.T) {
	r := newRig(t, rigOpts{})
	r.register(t, "known")
	want(t, postLogs(t, r.base, api("r1", "known"), api("r2", "known")), 200)
	if got := r.wire.requests(); len(got) != 1 || strings.Join(got[0], ",") != "r1,r2" {
		t.Errorf("requests %q, want one carrying r1,r2", got)
	}
	if exists(t, filepath.Join(r.dir, "counters.json")) || exists(t, filepath.Join(r.dir, "outbox")) {
		t.Error("a row sent at once wrote counters or an Outbox")
	}
}

func TestUnheldRowsAreAnsweredByIngestBeforeTheReply(t *testing.T) {
	for _, tc := range []struct {
		name   string
		answer answerFunc
		code   int
		want   usagestate.Counters
		logged string
	}{
		{"accepted", acceptAll, 200, usagestate.Counters{}, ""},
		{"partly rejected", rejecting("r2"), 200, usagestate.Counters{RejectedRows: 1}, "r2"},
		{"token refused", status(401), 503, usagestate.Counters{LostRows: 2}, ""},
		{"token forbidden", status(403), 503, usagestate.Counters{LostRows: 2}, ""},
		{"endpoint wrong", status(404), 503, usagestate.Counters{LostRows: 2}, ""},
		{"server failing", status(500), 503, usagestate.Counters{LostRows: 2}, ""},
		{"invalid answer", func(context.Context, []string) (int, string, error) { return 200, "{}", nil }, 503, usagestate.Counters{LostRows: 2}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newRig(t, rigOpts{answer: tc.answer})
			r.register(t, "known")
			want(t, postLogs(t, r.base, api("r1", "known"), api("r2", "known")), tc.code)
			if c := r.counters(t); c != tc.want {
				t.Errorf("counters %+v, want %+v", c, tc.want)
			}
			if got := r.wire.sent(); got["r1"] == 0 || got["r2"] == 0 {
				t.Errorf("sent %v", got)
			}
			if tc.logged != "" {
				wantOneUnbatchedReject(t, r, tc.logged)
			} else if exists(t, filepath.Join(r.dir, "rejected.log")) {
				t.Error("rejected.log exists though ingest rejected no row")
			}
			st, _ := r.store.FlushState()
			if delivered := tc.code == 200; st.LastFlush.Equal(fixedNow) != delivered || st.LastFailure.Equal(fixedNow) == delivered || (st.FailureReason == "") != delivered {
				t.Errorf("flush state %+v, delivered %v", st, delivered)
			}
		})
	}
}

// wantOneUnbatchedReject checks that r's rejected.log is one line naming id and
// the reason answerBody gives, under no batch.
func wantOneUnbatchedReject(t *testing.T, r *rig, id string) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(r.dir, "rejected.log"))
	if err != nil {
		t.Fatal(err)
	}
	var line struct {
		Batch     string `json:"batch"`
		RequestID string `json:"request_id"`
		Reason    string `json:"reason"`
	}
	// Unmarshal refuses a second line.
	if err := json.Unmarshal(raw, &line); err != nil {
		t.Fatalf("rejected.log %q: %v", raw, err)
	}
	if line.Batch != "" || line.RequestID != id || line.Reason != "nope" {
		t.Errorf("rejected.log %q, want %s rejected as nope under no batch", raw, id)
	}
}

func TestARejectionThatCannotBeLoggedChangesNeitherTheReplyNorTheCounters(t *testing.T) {
	r := newRig(t, rigOpts{answer: rejecting("r2")})
	if err := os.Mkdir(filepath.Join(r.dir, "rejected.log"), 0o700); err != nil {
		t.Fatal(err)
	}
	r.register(t, "known")
	want(t, postLogs(t, r.base, api("r1", "known"), api("r2", "known")), 200)
	if c := r.counters(t); c != (usagestate.Counters{RejectedRows: 1}) {
		t.Errorf("counters %+v", c)
	}
}

func TestAnUnheldSendPastTheRequestTimeoutIsLost(t *testing.T) {
	entered := make(chan struct{})
	r := newRig(t, rigOpts{timeout: 100 * time.Millisecond, answer: blockUntilCancelled(entered)})
	r.register(t, "known")
	want(t, postLogs(t, r.base, api("r1", "known")), 503)
	if c := r.counters(t); c != (usagestate.Counters{LostRows: 1}) {
		t.Errorf("counters %+v", c)
	}
	st, _ := r.store.FlushState()
	if !st.LastFailure.Equal(fixedNow) || !strings.Contains(st.FailureReason, context.DeadlineExceeded.Error()) {
		t.Errorf("flush state %+v, want the timeout stamped", st)
	}
}

func TestAnUnheldSendOutlivesTheExporterHangingUp(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	sendCtxErr := make(chan error, 1)
	r := newRig(t, rigOpts{timeout: 5 * time.Second, answer: func(ctx context.Context, ids []string) (int, string, error) {
		close(entered)
		select {
		case <-release:
		case <-ctx.Done():
		}
		sendCtxErr <- ctx.Err()
		return acceptAll(ctx, ids)
	}})
	r.register(t, "known")

	ctx, cancel := context.WithCancel(context.Background())
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, r.base+"/v1/logs", strings.NewReader(string(logsJSON(api("r1", "known")))))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	clientDone := make(chan struct{})
	go func() {
		defer close(clientDone)
		if resp, err := http.DefaultClient.Do(req); err == nil {
			resp.Body.Close()
		}
	}()
	<-entered
	cancel()
	<-clientDone
	// The server sees the connection close a moment after the client does.
	time.Sleep(100 * time.Millisecond)
	close(release)
	if err := <-sendCtxErr; err != nil {
		t.Fatalf("the send was cancelled with the exporter's request: %v", err)
	}
	if err := r.s.Shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}
	if c := r.counters(t); c != (usagestate.Counters{}) {
		t.Errorf("counters %+v, want none", c)
	}
}

func TestARepeatedRequestIDIsSentOnce(t *testing.T) {
	t.Run("bound 0", func(t *testing.T) {
		r := newRig(t, rigOpts{})
		r.register(t, "known")
		want(t, postLogs(t, r.base, api("r1", "known"), api("r1", "known"), api("r2", "known")), 200)
		if got := r.wire.requests(); len(got) != 1 || strings.Join(got[0], ",") != "r1,r2" {
			t.Errorf("requests %q", got)
		}
	})
	t.Run("held", func(t *testing.T) {
		r := newRig(t, rigOpts{bound: 1 << 20, interval: 10 * time.Millisecond})
		release := r.holdDelivery(t)
		r.register(t, "known")
		want(t, postLogs(t, r.base, api("r1", "known"), api("r1", "known")), 200)
		want(t, postLogs(t, r.base, api("r1", "known"), api("r2", "known")), 200)
		release()
		eventually(t, "the Outbox to drain", func() bool { return r.pending(t) == 0 })
		if got := r.wire.sent(); len(got) != 2 || got["r1"] != 1 || got["r2"] != 1 {
			t.Errorf("sent %v, want r1 and r2 once each", got)
		}
	})
}

func TestHeldRowsAreAnsweredBeforeTheyAreSent(t *testing.T) {
	release := make(chan struct{})
	r := newRig(t, rigOpts{bound: 1 << 20, answer: func(ctx context.Context, ids []string) (int, string, error) {
		select {
		case <-release:
		case <-ctx.Done():
			return 0, "", ctx.Err()
		}
		return acceptAll(ctx, ids)
	}})
	r.register(t, "known")
	want(t, postLogs(t, r.base, api("r1", "known")), 200)
	if fs, _ := r.store.FlushState(); !fs.LastFlush.IsZero() {
		t.Fatal("a flush finished before the send was answered")
	}
	close(release)
	eventually(t, "the flush to drain the Outbox", func() bool { return r.pending(t) == 0 })
	if got := r.wire.sent(); got["r1"] != 1 {
		t.Errorf("sent %v", got)
	}
	eventually(t, "the flush to be stamped", func() bool {
		fs, _ := r.store.FlushState()
		return fs.LastFlush.Equal(fixedNow)
	})
	if c := r.counters(t); c != (usagestate.Counters{}) {
		t.Errorf("counters %+v", c)
	}
}

func TestAFlushLogsRejectedRows(t *testing.T) {
	r := newRig(t, rigOpts{bound: 1 << 20, answer: rejecting("bad")})
	r.register(t, "known")
	want(t, postLogs(t, r.base, api("good", "known"), api("bad", "known")), 200)
	eventually(t, "the flush to drain the Outbox", func() bool { return r.pending(t) == 0 })
	raw, err := os.ReadFile(filepath.Join(r.dir, "rejected.log"))
	if err != nil {
		t.Fatal(err)
	}
	log := string(raw)
	if strings.Count(log, "\n") != 1 || !strings.Contains(log, `"request_id":"bad"`) || !strings.Contains(log, "nope") {
		t.Errorf("rejected.log %q", log)
	}
	eventually(t, "the rejection to be counted", func() bool {
		return r.counters(t) == usagestate.Counters{RejectedRows: 1}
	})
}

func TestAFlushTheEndpointRefusesKeepsItsBatchesForTheNextInterval(t *testing.T) {
	for _, code := range []int{401, 404} {
		t.Run(fmt.Sprint(code), func(t *testing.T) {
			var mu sync.Mutex
			calls := 0
			r := newRig(t, rigOpts{bound: 1 << 20, interval: 20 * time.Millisecond, answer: func(ctx context.Context, ids []string) (int, string, error) {
				mu.Lock()
				calls++
				first := calls == 1
				mu.Unlock()
				if first {
					return code, "", nil
				}
				return acceptAll(ctx, ids)
			}})
			r.register(t, "known")
			want(t, postLogs(t, r.base, api("r1", "known")), 200)
			eventually(t, "the retry to drain the Outbox", func() bool { return r.pending(t) == 0 })
			if got := r.wire.requests(); len(got) != 2 || strings.Join(got[0], ",") != "r1" || strings.Join(got[1], ",") != "r1" {
				t.Errorf("requests %q, want r1 refused then sent again", got)
			}
			fs, _ := r.store.FlushState()
			if !fs.LastFailure.Equal(fixedNow) || !strings.Contains(fs.FailureReason, fmt.Sprint(code)) || strings.Contains(fs.FailureReason, "-wTctpc") {
				t.Errorf("failure stamp %+v", fs)
			}
			eventually(t, "the flush to be stamped", func() bool {
				fs, _ := r.store.FlushState()
				return fs.LastFlush.Equal(fixedNow)
			})
		})
	}
}

func TestAFailedFlushIgnoresTriggersUntilTheInterval(t *testing.T) {
	r := newRig(t, rigOpts{bound: 1 << 20, interval: time.Hour, answer: status(401)})
	r.register(t, "known")
	want(t, postLogs(t, r.base, api("r1", "known")), 200)
	eventually(t, "the failure to be stamped", func() bool {
		fs, _ := r.store.FlushState()
		return !fs.LastFailure.IsZero()
	})
	want(t, postLogs(t, r.base, api("r2", "known")), 200)
	time.Sleep(150 * time.Millisecond)
	if got := r.wire.requests(); len(got) != 1 {
		t.Errorf("requests %q, want only the refused one", got)
	}
	if n := r.pending(t); n != 2 {
		t.Errorf("pending rows %d, want 2", n)
	}
}

func TestAFlushWaitsForTheDeliveryLock(t *testing.T) {
	r := newRig(t, rigOpts{bound: 1 << 20, interval: 10 * time.Millisecond})
	release := r.holdDelivery(t)
	r.register(t, "known")
	want(t, postLogs(t, r.base, api("r1", "known")), 200)
	time.Sleep(100 * time.Millisecond)
	if got := r.wire.requests(); len(got) != 0 {
		t.Fatalf("sent %q while another flusher held the delivery lock", got)
	}
	release()
	eventually(t, "the flush after the lock is released", func() bool { return r.wire.sent()["r1"] == 1 })
}

func TestAFlushSendsOnlyBatchesBoundToItsDestination(t *testing.T) {
	r := newRig(t, rigOpts{bound: 1 << 20, interval: 10 * time.Millisecond})
	release := r.holdDelivery(t)
	foreign, err := usagestate.Open(r.dir, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := foreign.WithDestination("sha256:other").Stage([]usagerow.Row{{RequestID: "other", SessionID: "s", Harness: usagerow.Harness, MonitoringEnvironment: "LOCAL", Timestamp: fixedNow}}); err != nil {
		t.Fatal(err)
	}
	r.register(t, "known")
	want(t, postLogs(t, r.base, api("mine", "known")), 200)
	release()
	eventually(t, "the bound batch to be sent", func() bool { return r.wire.sent()["mine"] == 1 })
	if got := r.wire.sent(); got["other"] != 0 {
		t.Errorf("a batch bound to another destination was sent: %v", got)
	}
	// The server has a batch before the Sender takes it off the Outbox.
	eventually(t, "only the foreign row to be left pending", func() bool { return r.pending(t) == 1 })
	eventually(t, "the flush to be stamped while the foreign batch is pending", func() bool {
		fs, _ := r.store.FlushState()
		return fs.LastFlush.Equal(fixedNow)
	})
}

func TestAServerSendsNothingStagedForAnotherTokensDestination(t *testing.T) {
	tokA, err := usagetoken.Parse(testToken)
	if err != nil {
		t.Fatal(err)
	}
	b64 := base64.RawURLEncoding
	body := "agtk_v1." + b64.EncodeToString([]byte("https://example.com/agtk/usage")) + ".k_Other-02." + b64.EncodeToString(make([]byte, 32))
	sum := sha256.Sum256([]byte(body))
	tokB := body + "." + strings.ToLower(base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(sum[:]))[:6]
	dir := t.TempDir()
	staging, err := usagestate.Open(dir, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := staging.WithDestination(tokA.Destination()).Stage([]usagerow.Row{{RequestID: "a1", SessionID: "s", Harness: usagerow.Harness, MonitoringEnvironment: "LOCAL", Timestamp: fixedNow}}); err != nil {
		t.Fatal(err)
	}
	r := newRig(t, rigOpts{dir: dir, bound: 1 << 20, interval: 10 * time.Millisecond, token: tokB})
	r.register(t, "known")
	want(t, postLogs(t, r.base, api("b1", "known")), 200)
	eventually(t, "the batch bound to the Sender's destination to be sent", func() bool { return r.wire.sent()["b1"] == 1 })
	if got := r.wire.sent(); got["a1"] != 0 {
		t.Errorf("a batch staged for another token's destination was sent: %v", got)
	}
	// The server has a batch before the Sender takes it off the Outbox.
	eventually(t, "only the other destination's row to be left pending", func() bool { return r.pending(t) == 1 })
}

func TestAFullOutboxDropsItsOldestRowsAndCountsThem(t *testing.T) {
	probe := newRig(t, rigOpts{bound: 1 << 20})
	probe.holdDelivery(t)
	probe.register(t, "known")
	want(t, postLogs(t, probe.base, api("r1", "known")), 200)
	st, err := probe.store.Stats()
	if err != nil {
		t.Fatal(err)
	}
	one := st.PendingBytes

	r := newRig(t, rigOpts{bound: one + one/2, interval: 10 * time.Millisecond})
	release := r.holdDelivery(t)
	r.register(t, "known")
	want(t, postLogs(t, r.base, api("r1", "known")), 200)
	want(t, postLogs(t, r.base, api("r2", "known")), 200)
	if c := r.counters(t); c != (usagestate.Counters{OverflowDrops: 1}) {
		t.Errorf("counters %+v", c)
	}
	release()
	eventually(t, "the Outbox to drain", func() bool { return r.pending(t) == 0 })
	if got := r.wire.sent(); len(got) != 1 || got["r2"] != 1 {
		t.Errorf("sent %v, want only the newer row", got)
	}
}

func TestARowTooLargeForTheOutboxIsCountedAndNotSent(t *testing.T) {
	r := newRig(t, rigOpts{bound: 16, interval: 10 * time.Millisecond})
	r.register(t, "known")
	want(t, postLogs(t, r.base, api("r1", "known")), 200)
	if c := r.counters(t); c != (usagestate.Counters{OverflowDrops: 1}) {
		t.Errorf("counters %+v", c)
	}
	if raw, err := os.ReadFile(filepath.Join(r.dir, "rejected.log")); err != nil || !strings.Contains(string(raw), `"request_id":"r1"`) {
		t.Errorf("rejected.log %q %v", raw, err)
	}
	if got := r.wire.requests(); len(got) != 0 {
		t.Errorf("sent %q", got)
	}
}

func TestNoDroppedFieldReachesTheWireOrTheOutbox(t *testing.T) {
	extra := map[string]string{
		"prompt":          "SENTINEL-prompt",
		"prompt_text":     "SENTINEL-prompt-text",
		"tool_input":      "SENTINEL-tool-input",
		"tool_parameters": "SENTINEL-tool-parameters",
		"file_contents":   "SENTINEL-file-contents",
		"cwd":             "SENTINEL-cwd",
	}
	ev := api("r1", "known")
	ev.extra = extra
	observed := maps.Clone(extra)
	maps.Copy(observed, map[string]string{"prompt.id": "p1", "tool_use_id": "t1", "skill.name": "review"})
	evs := []event{ev}
	for _, name := range []string{"user_prompt", "skill_activated", "tool_decision", "tool_result"} {
		evs = append(evs, event{name: name, sessionID: "known", extra: observed})
	}
	for _, bound := range []int64{0, 1 << 20} {
		t.Run(fmt.Sprint("bound ", bound), func(t *testing.T) {
			r := newRig(t, rigOpts{bound: bound, interval: 10 * time.Millisecond})
			release := r.holdDelivery(t)
			r.register(t, "known")
			want(t, postLogs(t, r.base, evs...), 200)
			err := filepath.WalkDir(r.dir, func(path string, d fs.DirEntry, err error) error {
				if err != nil || d.IsDir() {
					return err
				}
				raw, err := os.ReadFile(path)
				if err != nil {
					return err
				}
				if strings.Contains(string(raw), "SENTINEL") {
					t.Errorf("%s holds a dropped field: %s", path, raw)
				}
				return nil
			})
			if err != nil {
				t.Fatal(err)
			}
			if bound > 0 && r.pending(t) != 1 {
				t.Fatal("the row was not held")
			}
			release()
			eventually(t, "the row to be sent", func() bool { return r.wire.sent()["r1"] == 1 })
			if body := r.wire.body(); strings.Contains(body, "SENTINEL") {
				t.Errorf("a dropped field reached the wire: %s", body)
			}
		})
	}
}

func TestConcurrentExportsReachIngestExactlyOnce(t *testing.T) {
	const workers, posts = 8, 10
	for _, bound := range []int64{0, 1 << 20} {
		t.Run(fmt.Sprint("bound ", bound), func(t *testing.T) {
			r := newRig(t, rigOpts{bound: bound, interval: 5 * time.Millisecond})
			var wg sync.WaitGroup
			codes := make(chan int, workers*(posts+1))
			for w := range workers {
				wg.Add(1)
				go func() {
					defer wg.Done()
					sess := fmt.Sprintf("s%d", w)
					resp := register(t, r.base, `{"session_id":"`+sess+`","monitoring_environment":"LOCAL"}`)
					codes <- resp.StatusCode
					for p := range posts {
						resp := postLogs(t, r.base,
							api(fmt.Sprintf("%s-%d-a", sess, p), sess),
							api(fmt.Sprintf("%s-%d-b", sess, p), sess),
							api(fmt.Sprintf("%s-%d-ghost", sess, p), "ghost"),
							event{name: "tool_result", sessionID: sess},
						)
						codes <- resp.StatusCode
					}
				}()
			}
			wg.Wait()
			close(codes)
			for c := range codes {
				if c != 200 && c != 204 {
					t.Fatalf("status %d", c)
				}
			}
			if bound > 0 {
				eventually(t, "the Outbox to drain", func() bool { return r.pending(t) == 0 })
			}
			if err := r.s.Shutdown(context.Background()); err != nil {
				t.Fatal(err)
			}
			sent := r.wire.sent()
			if len(sent) != workers*posts*2 {
				t.Errorf("%d distinct rows sent, want %d", len(sent), workers*posts*2)
			}
			for id, n := range sent {
				if n != 1 || strings.HasSuffix(id, "-ghost") {
					t.Errorf("%s sent %d times", id, n)
				}
			}
			wantCounters := usagestate.Counters{UnregisteredDrops: workers * posts, IgnoredEvents: workers * posts}
			if c := r.counters(t); c != wantCounters {
				t.Errorf("counters %+v, want %+v", c, wantCounters)
			}
		})
	}
}

func TestShutdownCancelsAFlushInFlight(t *testing.T) {
	before := runtime.NumGoroutine()
	entered := make(chan struct{})
	r := newRig(t, rigOpts{bound: 1 << 20, answer: blockUntilCancelled(entered)})
	r.register(t, "known")
	want(t, postLogs(t, r.base, api("r1", "known")), 200)
	<-entered

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	began := time.Now()
	if err := r.s.Shutdown(ctx); err != nil {
		t.Fatal(err)
	}
	if took := time.Since(began); took > time.Second {
		t.Errorf("Shutdown took %v with a flush in flight", took)
	}
	if fs, _ := r.store.FlushState(); !fs.LastFailure.IsZero() {
		t.Errorf("a flush Shutdown cancelled was stamped as failed: %+v", fs)
	}
	if n := r.pending(t); n != 1 {
		t.Errorf("pending rows %d, want the batch kept", n)
	}
	http.DefaultClient.CloseIdleConnections()
	eventually(t, "the Server's goroutines to end", func() bool { return runtime.NumGoroutine() <= before })
}

// idleSender is a Sender that is never expected to send.
func idleSender(t *testing.T) *usageingest.Sender {
	t.Helper()
	tok, err := usagetoken.Parse(testToken)
	if err != nil {
		t.Fatal(err)
	}
	sender, err := usageingest.NewSender(tok, usageingest.Options{Doer: &wire{answer: acceptAll}})
	if err != nil {
		t.Fatal(err)
	}
	return sender
}

func TestShutdownWithoutServeReturns(t *testing.T) {
	store, err := usagestate.Open(t.TempDir(), 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	if err := New(Options{Sender: idleSender(t), Store: store}).Shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestAnUnheldSendThatFailsPartwayCountsOnlyTheUnansweredRowsLost(t *testing.T) {
	var calls atomic.Int32
	r := newRig(t, rigOpts{answer: func(_ context.Context, ids []string) (int, string, error) {
		if calls.Add(1) == 1 {
			return 200, answerBody(len(ids)-1, ids[0]), nil
		}
		return 500, "", nil
	}})
	r.register(t, "known")
	evs := make([]event, 0, usageingest.MaxRows+1)
	for i := 0; i <= usageingest.MaxRows; i++ {
		evs = append(evs, api(fmt.Sprintf("r%d", i), "known"))
	}
	want(t, postLogs(t, r.base, evs...), 503)
	if c := r.counters(t); c != (usagestate.Counters{LostRows: 1, RejectedRows: 1}) {
		t.Errorf("counters %+v", c)
	}
	wantOneUnbatchedReject(t, r, "r0")
}

// testRows returns the rows the receiver makes of an api_request event of the
// session "known" for each id.
func testRows(t *testing.T, ids ...string) []usagerow.Row {
	t.Helper()
	evs := make([]event, 0, len(ids))
	for _, id := range ids {
		evs = append(evs, api(id, "known"))
	}
	parsed, _, _, err := parseLogs(logsJSON(evs...))
	if err != nil {
		t.Fatal(err)
	}
	rs := make([]usagerow.Row, 0, len(parsed))
	for _, e := range parsed {
		rs = append(rs, e.row(registration{monitoringEnvironment: "LOCAL"}, "9.9.9"))
	}
	return rs
}

func TestAStagedRowTriggersAFlushAndARowSentAtOnceDoesNot(t *testing.T) {
	for _, tc := range []struct {
		name    string
		bound   int64
		trigger int
	}{
		{"held", 1 << 20, 1},
		{"sent at once", 0, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newUnservedRig(t, rigOpts{bound: tc.bound})
			var delta usagestate.Counters
			if code, _ := r.s.forward(context.Background(), testRows(t, "r1"), &delta); code != http.StatusOK {
				t.Fatalf("forward = %d, want 200", code)
			}
			if got := len(r.s.kick); got != tc.trigger {
				t.Errorf("flush triggers %d, want %d", got, tc.trigger)
			}
		})
	}
}

func TestServeFlushesWhatTheOutboxAlreadyHolds(t *testing.T) {
	r := newUnservedRig(t, rigOpts{bound: 1 << 20})
	if r.s.interval < time.Minute/2 {
		t.Fatalf("interval %v would flush without the start's trigger", r.s.interval)
	}
	if res, err := r.s.store.Stage(testRows(t, "r1")); err != nil || res.Staged != 1 {
		t.Fatalf("Stage = %+v, %v", res, err)
	}
	if n := r.pending(t); n != 1 {
		t.Fatalf("pending %d, want 1", n)
	}
	r.serve(t)
	eventually(t, "the held row to be sent", func() bool { return r.pending(t) == 0 })
	if got := r.wire.sent(); got["r1"] != 1 {
		t.Errorf("sent %v, want r1 once", got)
	}
}

func TestAnUnheldSendIsBoundedOnlyByASetRequestTimeout(t *testing.T) {
	for _, tc := range []struct {
		name    string
		o       rigOpts
		bounded bool
	}{
		{"zero", rigOpts{noTimeout: true}, false},
		{"set", rigOpts{timeout: time.Second}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// The Sender bounds each request by DefaultRequestTimeout, so only a
			// deadline within the RequestTimeout is the Server's.
			var bounded atomic.Bool
			tc.o.answer = func(ctx context.Context, ids []string) (int, string, error) {
				d, ok := ctx.Deadline()
				bounded.Store(ok && time.Until(d) <= time.Second)
				return acceptAll(ctx, ids)
			}
			r := newRig(t, tc.o)
			r.register(t, "known")
			want(t, postLogs(t, r.base, api("r1", "known")), 200)
			if got := bounded.Load(); got != tc.bounded {
				t.Errorf("send bounded by the RequestTimeout: %v, want %v", got, tc.bounded)
			}
			if c := r.counters(t); c != (usagestate.Counters{}) {
				t.Errorf("counters %+v, want none", c)
			}
		})
	}
}

// breakOutbox puts a regular file where dir's Outbox directory goes, so every
// store operation that reads or writes the Outbox fails.
func breakOutbox(t *testing.T, dir string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, "outbox"), []byte("not a directory"), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestRowsTheOutboxCannotTakeAreAnswered503AndNotSent(t *testing.T) {
	r := newUnservedRig(t, rigOpts{bound: 1 << 20})
	breakOutbox(t, r.dir)
	var delta usagestate.Counters
	if code, _ := r.s.forward(context.Background(), testRows(t, "r1"), &delta); code != http.StatusServiceUnavailable {
		t.Errorf("forward = %d, want 503", code)
	}
	if delta != (usagestate.Counters{}) {
		t.Errorf("delta %+v, want none", delta)
	}
	if got := len(r.s.kick); got != 0 {
		t.Errorf("flush triggers %d, want 0", got)
	}
	if got := r.wire.requests(); len(got) != 0 {
		t.Errorf("sent %q", got)
	}
}

func TestAFlushThatCannotReadTheOutboxIsStampedAsFailed(t *testing.T) {
	r := newUnservedRig(t, rigOpts{bound: 1 << 20})
	breakOutbox(t, r.dir)
	if err := r.s.flush(context.Background()); err == nil {
		t.Fatal("flush returned no error")
	}
	fs, err := r.store.FlushState()
	if err != nil {
		t.Fatal(err)
	}
	if !fs.LastFailure.Equal(fixedNow) || fs.FailureReason == "" {
		t.Errorf("flush state %+v, want a failure stamped at %v", fs, fixedNow)
	}
	if got := r.wire.requests(); len(got) != 0 {
		t.Errorf("sent %q", got)
	}
}

func TestAnAcknowledgementTheStoreRefusesKeepsTheBatchAndCountsNothing(t *testing.T) {
	r := newUnservedRig(t, rigOpts{bound: 1 << 20})
	if res, err := r.store.Stage(testRows(t, "r1")); err != nil || res.Staged != 1 {
		t.Fatalf("Stage = %+v, %v", res, err)
	}
	bs, err := r.store.Pending()
	if err != nil || len(bs) != 1 {
		t.Fatalf("Pending = %+v, %v", bs, err)
	}
	breakUsageLock(t, r.dir)
	lock := filepath.Join(r.dir, "usage.lock")
	if err := r.s.ack(bs[0], []usageingest.Rejection{{RequestID: "r1", Reason: "nope"}}); err == nil {
		t.Fatal("ack returned no error")
	}
	if err := os.Remove(lock); err != nil {
		t.Fatal(err)
	}
	if n := r.pending(t); n != 1 {
		t.Errorf("pending rows %d, want the batch kept", n)
	}
	if c := r.counters(t); c != (usagestate.Counters{}) {
		t.Errorf("counters %+v, want none", c)
	}
}
