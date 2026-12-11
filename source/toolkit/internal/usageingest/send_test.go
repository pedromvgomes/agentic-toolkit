package usageingest

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/pedromvgomes/agentic-toolkit/internal/usage"
	"github.com/pedromvgomes/agentic-toolkit/internal/usagestate"
	"github.com/pedromvgomes/agentic-toolkit/internal/usagetoken"
)

func TestASentBatchGoesToTheTokensEndpointWithTheTokenAsBearer(t *testing.T) {
	doer := &fakeDoer{answer: acceptAll}
	s, _ := newTestSender(t, doer, false)
	res, err := s.Send(context.Background(), testRows(2))
	if err != nil {
		t.Fatal(err)
	}
	if res.Accepted != 2 || len(res.Rejected) != 0 {
		t.Errorf("result %+v, want 2 accepted", res)
	}
	if len(doer.requests) != 1 {
		t.Fatalf("%d requests, want 1", len(doer.requests))
	}
	r := doer.requests[0]
	if r.url != "https://example.com/agtk/usage/v1/ingest" {
		t.Errorf("posted to %q", r.url)
	}
	if got := r.header.Get("Authorization"); got != "Bearer "+prefixToken {
		t.Errorf("Authorization %q", got)
	}
	if got := r.header.Get("Content-Type"); got != "application/json" {
		t.Errorf("Content-Type %q", got)
	}
}

func TestTheAnswersTokenStateIsReturned(t *testing.T) {
	doer := &fakeDoer{replies: []reply{{status: 200, body: `{"schema_version":1,"accepted":1,"rejected":[],"token":{"state":"expiring","expires_at":"2026-12-20T09:30:00+01:00"}}`}}}
	s, _ := newTestSender(t, doer, false)
	res, err := s.Send(context.Background(), testRows(1))
	if err != nil {
		t.Fatal(err)
	}
	want := time.Date(2026, 12, 20, 8, 30, 0, 0, time.UTC)
	if res.Token == nil || res.Token.State != TokenExpiring || res.Token.ExpiresAt == nil || !res.Token.ExpiresAt.Equal(want) {
		t.Errorf("token %+v, want expiring at %v", res.Token, want)
	}
}

func TestARowWithNoTimestampIsRejectedAndNotSent(t *testing.T) {
	doer := &fakeDoer{answer: acceptAll}
	s, _ := newTestSender(t, doer, false)
	rows := testRows(2)
	rows[1].Timestamp = time.Time{}
	res, err := s.Send(context.Background(), rows)
	if err != nil {
		t.Fatal(err)
	}
	want := []Rejection{{SessionID: rows[1].SessionID, MessageID: rows[1].MessageID, Reason: ReasonNoTimestamp}}
	if res.Accepted != 1 || !reflect.DeepEqual(res.Rejected, want) {
		t.Errorf("result %+v, want 1 accepted and %+v", res, want)
	}
	if len(doer.requests) != 1 || doer.requests[0].rows != 1 {
		t.Errorf("requests %+v, want one of 1 row", doer.requests)
	}
}

func TestARowBreakingASchemaConstraintIsRejectedAndTheValidRowsAreStillSent(t *testing.T) {
	doer := &fakeDoer{answer: acceptAll}
	s, _ := newTestSender(t, doer, false)
	rows := testRows(5)
	rows[1].SessionID = ""
	rows[2].Host = "elsewhere"
	rows[3].InputTokens = -1
	res, err := s.Send(context.Background(), rows)
	if err != nil {
		t.Fatal(err)
	}
	if res.Accepted != 2 || len(res.Rejected) != 3 {
		t.Fatalf("result %+v, want 2 accepted and 3 rejected", res)
	}
	for _, rj := range res.Rejected {
		if rj.Reason != ReasonInvalid {
			t.Errorf("rejection %+v, want reason %q", rj, ReasonInvalid)
		}
	}
	if len(doer.requests) != 1 || doer.requests[0].rows != 2 {
		t.Errorf("requests %+v, want one of 2 rows", doer.requests)
	}
}

func TestNothingIsSentWhenNoRowIsSendable(t *testing.T) {
	doer := &fakeDoer{}
	s, _ := newTestSender(t, doer, false)
	rows := testRows(1)
	rows[0].Timestamp = time.Time{}
	res, err := s.Send(context.Background(), rows)
	if err != nil {
		t.Fatal(err)
	}
	if len(doer.requests) != 0 || len(res.Rejected) != 1 || res.Token != nil {
		t.Errorf("%d requests and result %+v, want none and one rejection", len(doer.requests), res)
	}
	if _, err := s.Send(context.Background(), nil); err != nil || len(doer.requests) != 0 {
		t.Errorf("no rows made %d requests: %v", len(doer.requests), err)
	}
}

func TestAProbeSendsAnEmptyBatchAndReturnsTheTokenState(t *testing.T) {
	doer := &fakeDoer{replies: []reply{{status: 200, body: accepted(0)}}}
	s, _ := newTestSender(t, doer, false)
	tok, err := s.Probe(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if tok.State != TokenActive {
		t.Errorf("state %q", tok.State)
	}
	if len(doer.requests) != 1 || string(doer.requests[0].body) != `{"schema_version":1,"rows":[]}` {
		t.Errorf("requests %+v, want one empty batch", doer.requests)
	}
}

func TestTheEndpointsRejectionsAreReturnedScrubbedAndTruncated(t *testing.T) {
	long := strings.Repeat("é", maxReasonBytes)
	sid := testRow(0).SessionID
	body := fmt.Sprintf(`{"schema_version":1,"accepted":0,"rejected":[
		{"session_id":%[1]q,"message_id":"msg_000000","reason":"bad token %[2]s here"},
		{"session_id":%[1]q,"message_id":"msg_000001","reason":"secret %[3]s"},
		{"session_id":%[1]q,"message_id":"msg_000002","reason":%[4]q}],
		"token":{"state":"active","expires_at":null}}`, sid, prefixToken, prefixSecret, long)
	doer := &fakeDoer{replies: []reply{{status: 200, body: body}}}
	s, _ := newTestSender(t, doer, false)
	res, err := s.Send(context.Background(), testRows(3))
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Rejected) != 3 {
		t.Fatalf("rejected %+v", res.Rejected)
	}
	if got := res.Rejected[0].Reason; got != "bad token [REDACTED] here" {
		t.Errorf("reason %q", got)
	}
	if got := res.Rejected[1].Reason; got != "secret [REDACTED]" {
		t.Errorf("reason %q", got)
	}
	if got := res.Rejected[2].Reason; len(got) > maxReasonBytes || !strings.HasPrefix(long, got) || got == "" {
		t.Errorf("reason of %d bytes is not a rune-aligned prefix within %d", len(got), maxReasonBytes)
	}
}

func TestA400Or422OnEveryRowRejectsEachRowWithoutRetrying(t *testing.T) {
	for _, status := range []int{400, 422} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			doer := &fakeDoer{replies: []reply{{status: status, body: "nope"}, {status: status}, {status: status}}}
			s, sl := newTestSender(t, doer, false)
			rows := testRows(2)
			res, err := s.Send(context.Background(), rows)
			if err != nil {
				t.Fatal(err)
			}
			reason := fmt.Sprintf("HTTP %d %s", status, http.StatusText(status))
			want := []Rejection{
				{SessionID: rows[0].SessionID, MessageID: rows[0].MessageID, Reason: reason},
				{SessionID: rows[1].SessionID, MessageID: rows[1].MessageID, Reason: reason},
			}
			if !reflect.DeepEqual(res.Rejected, want) || res.Accepted != 0 {
				t.Errorf("result %+v, want %+v", res, want)
			}
			if len(doer.requests) != 3 || len(sl.waits) != 0 {
				t.Errorf("%d requests and waits %v, want the request and its two halves with no wait", len(doer.requests), sl.waits)
			}
		})
	}
}

func TestA400Or422RejectsOnlyTheRowItRefusesByHalvingTheRequest(t *testing.T) {
	for _, status := range []int{400, 422} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			rows := testRows(4)
			bad := rows[2].MessageID
			doer := &fakeDoer{}
			doer.answer = func(req *http.Request, n int) reply {
				last := doer.requests[len(doer.requests)-1]
				if strings.Contains(string(last.body), bad) {
					return reply{status: status, body: "<html>bad gateway page</html>"}
				}
				return reply{status: 200, body: accepted(last.rows)}
			}
			s, _ := newTestSender(t, doer, false)
			res, err := s.Send(context.Background(), rows)
			if err != nil {
				t.Fatal(err)
			}
			reason := fmt.Sprintf("HTTP %d %s", status, http.StatusText(status))
			want := []Rejection{{SessionID: rows[2].SessionID, MessageID: bad, Reason: reason}}
			if res.Accepted != 3 || !reflect.DeepEqual(res.Rejected, want) {
				t.Errorf("result %+v, want 3 accepted and %+v", res, want)
			}
		})
	}
}

func TestAnEndpointAnswering400ToEverythingIsNotBisectedToSingleRows(t *testing.T) {
	doer := &fakeDoer{}
	doer.answer = func(req *http.Request, n int) reply { return reply{status: 400} }
	s, _ := newTestSender(t, doer, false)
	rows := testRows(500)
	res, err := s.Send(context.Background(), rows)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Rejected) != len(rows) || res.Accepted != 0 {
		t.Errorf("%d rejected and %d accepted, want all %d rejected", len(res.Rejected), res.Accepted, len(rows))
	}
	if limit := 2*maxRefusalSplits + 1; len(doer.requests) > limit {
		t.Errorf("%d requests, want at most %d", len(doer.requests), limit)
	}
}

func TestA401Or403StopsWithoutRetryingOrNamingTheToken(t *testing.T) {
	for _, status := range []int{401, 403} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			doer := &fakeDoer{replies: []reply{{status: status, body: "token " + prefixToken + " is bad"}}}
			s, sl := newTestSender(t, doer, false)
			_, err := s.Send(context.Background(), testRows(1))
			e := sendError(t, err, KindAuth)
			if e.Status != status || e.Token != nil {
				t.Errorf("error %+v", e)
			}
			if strings.Contains(err.Error(), prefixSecret) {
				t.Errorf("the error names the token: %v", err)
			}
			if !strings.Contains(err.Error(), "k_Prefix-01") {
				t.Errorf("the error does not name the key: %v", err)
			}
			if len(doer.requests) != 1 || len(sl.waits) != 0 {
				t.Errorf("%d requests and waits %v", len(doer.requests), sl.waits)
			}
		})
	}
}

func TestA401CarryingARevokedTokenReturnsItsState(t *testing.T) {
	doer := &fakeDoer{replies: []reply{{status: 401, body: `{"schema_version":1,"token":{"state":"revoked","expires_at":"2026-11-30T00:00:00Z"}}`}}}
	s, _ := newTestSender(t, doer, false)
	_, err := s.Send(context.Background(), testRows(1))
	e := sendError(t, err, KindAuth)
	if e.Token == nil || e.Token.State != TokenRevoked || e.Token.ExpiresAt == nil {
		t.Errorf("token %+v, want revoked with an expiry", e.Token)
	}
	if !strings.Contains(err.Error(), "revoked") {
		t.Errorf("the error does not say revoked: %v", err)
	}
}

func TestA404Or405StopsAsMisconfigured(t *testing.T) {
	for _, status := range []int{404, 405} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			doer := &fakeDoer{replies: []reply{{status: status}}}
			s, sl := newTestSender(t, doer, false)
			_, err := s.Send(context.Background(), testRows(1))
			if e := sendError(t, err, KindMisconfigured); e.Status != status {
				t.Errorf("status %d", e.Status)
			}
			if len(doer.requests) != 1 || len(sl.waits) != 0 {
				t.Errorf("%d requests and waits %v", len(doer.requests), sl.waits)
			}
		})
	}
}

// unreadableBody is a response body whose read fails after part of it.
type unreadableBody struct{ sent bool }

func (b *unreadableBody) Read(p []byte) (int, error) {
	if !b.sent {
		b.sent = true
		return copy(p, `{"schema_version":1,`), nil
	}
	return 0, errors.New("connection reset mid-body")
}

func (b *unreadableBody) Close() error { return nil }

// unreadableBodyDoer answers every request with status and a body that cannot
// be read.
type unreadableBodyDoer struct {
	status   int
	requests int
}

func (d *unreadableBodyDoer) Do(req *http.Request) (*http.Response, error) {
	d.requests++
	return &http.Response{StatusCode: d.status, Header: http.Header{}, Body: &unreadableBody{}, Request: req}, nil
}

func TestAnAuthOrMisconfiguredStatusStopsAsSuchWhenItsBodyCannotBeRead(t *testing.T) {
	for _, tc := range []struct {
		status int
		kind   Kind
	}{{401, KindAuth}, {403, KindAuth}, {404, KindMisconfigured}, {405, KindMisconfigured}} {
		t.Run(fmt.Sprint(tc.status), func(t *testing.T) {
			doer := &unreadableBodyDoer{status: tc.status}
			s, sl := newTestSender(t, doer, false)
			_, err := s.Send(context.Background(), testRows(1))
			e := sendError(t, err, tc.kind)
			if e.Status != tc.status || e.Token != nil {
				t.Errorf("error %+v", e)
			}
			if doer.requests != 1 || len(sl.waits) != 0 {
				t.Errorf("%d requests and waits %v", doer.requests, sl.waits)
			}
		})
	}
}

func TestARefusalWhoseBodyCannotBeReadIsRetriedNotRejected(t *testing.T) {
	for _, status := range []int{400, 413, 422} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			doer := &unreadableBodyDoer{status: status}
			s, _ := newTestSender(t, doer, false)
			res, err := s.Send(context.Background(), testRows(1))
			if e := sendError(t, err, KindFailed); e.Status != status {
				t.Errorf("status %d, want %d", e.Status, status)
			}
			if doer.requests != DefaultAttempts {
				t.Errorf("%d requests, want %d", doer.requests, DefaultAttempts)
			}
			if len(res.Rejected) != 0 {
				t.Errorf("rejected %+v, want none", res.Rejected)
			}
		})
	}
}

func TestA2xxWhoseBodyCannotBeReadIsAnInvalidAnswer(t *testing.T) {
	doer := &unreadableBodyDoer{status: 200}
	s, _ := newTestSender(t, doer, false)
	_, err := s.Send(context.Background(), testRows(1))
	if e := sendError(t, err, KindInvalidAnswer); e.Status != 200 {
		t.Errorf("status %d, want 200", e.Status)
	}
	if doer.requests != DefaultAttempts {
		t.Errorf("%d requests, want %d", doer.requests, DefaultAttempts)
	}
}

func TestA413HalvesTheRequestDownToOneRowAndRejectsARowStillTooLarge(t *testing.T) {
	rows := testRows(5)
	tooLarge := rows[3].MessageID
	doer := &fakeDoer{answer: func(req *http.Request, n int) reply {
		if n > 1 {
			return reply{status: 413}
		}
		return reply{status: 200, body: accepted(1)}
	}}
	doer.answer = func(base func(*http.Request, int) reply) func(*http.Request, int) reply {
		return func(req *http.Request, n int) reply {
			last := doer.requests[len(doer.requests)-1]
			if n == 1 && strings.Contains(string(last.body), tooLarge) {
				return reply{status: 413}
			}
			return base(req, n)
		}
	}(doer.answer)
	s, sl := newTestSender(t, doer, false)
	res, err := s.Send(context.Background(), rows)
	if err != nil {
		t.Fatal(err)
	}
	want := []Rejection{{SessionID: rows[3].SessionID, MessageID: tooLarge, Reason: "HTTP 413 Request Entity Too Large"}}
	if res.Accepted != 4 || !reflect.DeepEqual(res.Rejected, want) {
		t.Errorf("result %+v, want 4 accepted and %+v", res, want)
	}
	// 5 → 2+3; 2 → 1+1; 3 → 1+2; 2 → 1+1.
	var sizes []int
	for _, r := range doer.requests {
		sizes = append(sizes, r.rows)
	}
	if want := []int{5, 2, 1, 1, 3, 1, 2, 1, 1}; !reflect.DeepEqual(sizes, want) {
		t.Errorf("request sizes %v, want %v", sizes, want)
	}
	if len(sl.waits) != 0 {
		t.Errorf("halving waited %v", sl.waits)
	}
}

func TestA5xxIsRetriedWithJitteredExponentialBackoff(t *testing.T) {
	doer := &fakeDoer{replies: []reply{{status: 500}, {status: 503}, {status: 502}, {status: 200, body: accepted(1)}}}
	s, sl := newTestSender(t, doer, false)
	res, err := s.Send(context.Background(), testRows(1))
	if err != nil {
		t.Fatal(err)
	}
	if res.Accepted != 1 {
		t.Errorf("result %+v", res)
	}
	want := []time.Duration{750 * time.Millisecond, 1500 * time.Millisecond, 3 * time.Second}
	if !reflect.DeepEqual(sl.waits, want) {
		t.Errorf("waits %v, want %v", sl.waits, want)
	}
}

func TestTheBackoffIsJitteredBetweenHalfAndAllOfTheStep(t *testing.T) {
	for _, r := range []float64{0, 0.999999} {
		s, err := NewSender(testToken(t), Options{Rand: func() float64 { return r }})
		if err != nil {
			t.Fatal(err)
		}
		for attempt := 1; attempt <= 3; attempt++ {
			step := baseBackoff << (attempt - 1)
			if got := s.backoff(attempt); got < step/2 || got >= step {
				t.Errorf("rand %v attempt %d: backoff %v outside [%v, %v)", r, attempt, got, step/2, step)
			}
		}
	}
}

func TestTheDefaultJitterIsUniformInZeroToOneAndZeroWhenRandomnessFails(t *testing.T) {
	if got := randomFloat(bytes.NewReader(bytes.Repeat([]byte{0xff}, 8))); got < 0.999 || got >= 1 {
		t.Errorf("all-ones bytes gave %v, want just under 1", got)
	}
	if got := randomFloat(bytes.NewReader(make([]byte, 8))); got != 0 {
		t.Errorf("zero bytes gave %v, want 0", got)
	}
	if got := randomFloat(bytes.NewReader([]byte{1, 2, 3})); got != 0 {
		t.Errorf("a short read gave %v, want 0", got)
	}
	s, err := NewSender(testToken(t), Options{})
	if err != nil {
		t.Fatal(err)
	}
	if got := s.rand(); got < 0 || got >= 1 {
		t.Errorf("default rand = %v, want [0, 1)", got)
	}
}

func TestAFailureIsGivenUpAfterFourAttemptsOrTwoInHookMode(t *testing.T) {
	for _, tc := range []struct {
		hook     bool
		attempts int
	}{{false, DefaultAttempts}, {true, HookAttempts}} {
		t.Run(fmt.Sprintf("hook=%v", tc.hook), func(t *testing.T) {
			doer := &fakeDoer{answer: func(*http.Request, int) reply { return reply{status: 500} }}
			s, sl := newTestSender(t, doer, tc.hook)
			_, err := s.Send(context.Background(), testRows(1))
			if e := sendError(t, err, KindFailed); e.Status != 500 {
				t.Errorf("status %d", e.Status)
			}
			if len(doer.requests) != tc.attempts || len(sl.waits) != tc.attempts-1 {
				t.Errorf("%d requests and %d waits, want %d and %d", len(doer.requests), len(sl.waits), tc.attempts, tc.attempts-1)
			}
		})
	}
}

func TestA429WaitsForRetryAfterCappedAtThirtySeconds(t *testing.T) {
	limited := func(v string) reply { return reply{status: 429, header: http.Header{"Retry-After": {v}}} }
	doer := &fakeDoer{replies: []reply{limited("5"), limited("120"), limited("soon"), {status: 200, body: accepted(1)}}}
	s, sl := newTestSender(t, doer, false)
	if _, err := s.Send(context.Background(), testRows(1)); err != nil {
		t.Fatal(err)
	}
	want := []time.Duration{5 * time.Second, MaxRetryAfter, 3 * time.Second}
	if !reflect.DeepEqual(sl.waits, want) {
		t.Errorf("waits %v, want %v", sl.waits, want)
	}
}

func TestA429OnTheLastAttemptKeepsTheBatch(t *testing.T) {
	doer := &fakeDoer{answer: func(*http.Request, int) reply { return reply{status: 429} }}
	s, _ := newTestSender(t, doer, true)
	_, err := s.Send(context.Background(), testRows(1))
	if e := sendError(t, err, KindFailed); e.Status != 429 {
		t.Errorf("status %d", e.Status)
	}
}

func TestAnInvalidAnswerIsRetriedThenReported(t *testing.T) {
	for name, body := range map[string]string{
		"not json":        "<html>captive portal</html>",
		"not a response":  `{"ok":true}`,
		"counts disagree": accepted(1),
		"revoked in 2xx":  `{"schema_version":1,"accepted":2,"rejected":[],"token":{"state":"revoked","expires_at":null}}`,
	} {
		t.Run(name, func(t *testing.T) {
			doer := &fakeDoer{answer: func(*http.Request, int) reply { return reply{status: 200, body: body} }}
			s, sl := newTestSender(t, doer, false)
			_, err := s.Send(context.Background(), testRows(2))
			if e := sendError(t, err, KindInvalidAnswer); e.Status != 200 {
				t.Errorf("status %d", e.Status)
			}
			if len(doer.requests) != DefaultAttempts || len(sl.waits) != DefaultAttempts-1 {
				t.Errorf("%d requests and %d waits", len(doer.requests), len(sl.waits))
			}
		})
	}
}

// rejecting is a 2xx body accepting accepted rows and rejecting each of refs,
// given as session and message id pairs.
func rejecting(accepted int, refs ...[2]string) string {
	items := make([]string, len(refs))
	for i, r := range refs {
		items[i] = fmt.Sprintf(`{"session_id":%q,"message_id":%q,"reason":"no"}`, r[0], r[1])
	}
	return fmt.Sprintf(`{"schema_version":1,"accepted":%d,"rejected":[%s],"token":{"state":"active","expires_at":null}}`, accepted, strings.Join(items, ","))
}

func TestARejectionThatDoesNotNameADistinctSentRowIsAnInvalidAnswer(t *testing.T) {
	sid := testRow(0).SessionID
	for name, body := range map[string]string{
		"the same row twice": rejecting(0, [2]string{sid, "msg_000000"}, [2]string{sid, "msg_000000"}),
		"an unknown row":     rejecting(1, [2]string{sid, "msg_999999"}),
		"another session":    rejecting(1, [2]string{"other-session", "msg_000000"}),
		"the token as an id": rejecting(1, [2]string{sid, prefixToken}),
	} {
		t.Run(name, func(t *testing.T) {
			doer := &fakeDoer{answer: func(*http.Request, int) reply { return reply{status: 200, body: body} }}
			s, _ := newTestSender(t, doer, false)
			res, err := s.Send(context.Background(), testRows(2))
			e := sendError(t, err, KindInvalidAnswer)
			if strings.Contains(e.Error(), prefixSecret) {
				t.Errorf("the error carries the token: %v", e)
			}
			if len(res.Rejected) != 0 || res.Accepted != 0 {
				t.Errorf("result %+v, want nothing acknowledged", res)
			}
		})
	}
}

func TestFlushKeepsABatchWhoseAnswerRejectsOneRowTwice(t *testing.T) {
	sid := testRow(0).SessionID
	doer := &fakeDoer{answer: func(*http.Request, int) reply {
		return reply{status: 200, body: rejecting(0, [2]string{sid, "msg_000000"}, [2]string{sid, "msg_000000"})}
	}}
	s, _ := newTestSender(t, doer, false)
	acked := 0
	fr, err := s.Flush(context.Background(), []usagestate.Batch{{Rows: testRows(2)}}, func(usagestate.Batch, []Rejection) error {
		acked++
		return nil
	})
	sendError(t, err, KindInvalidAnswer)
	if acked != 0 || fr.Acked != 0 {
		t.Errorf("%d acks, flush result %+v: the batch was acknowledged", acked, fr)
	}
}

func TestARejectionCarriesTheSentRowsIdentifiers(t *testing.T) {
	rows := testRows(3)
	doer := &fakeDoer{replies: []reply{{status: 200, body: rejecting(1, [2]string{rows[2].SessionID, rows[2].MessageID}, [2]string{rows[0].SessionID, rows[0].MessageID})}}}
	s, _ := newTestSender(t, doer, false)
	res, err := s.Send(context.Background(), rows)
	if err != nil {
		t.Fatal(err)
	}
	if res.Accepted != 1 || len(res.Rejected) != 2 {
		t.Fatalf("result %+v", res)
	}
	for i, want := range []usage.Row{rows[2], rows[0]} {
		if got := res.Rejected[i]; got.SessionID != want.SessionID || got.MessageID != want.MessageID {
			t.Errorf("rejection %d names %s/%s, want %s/%s", i, got.SessionID, got.MessageID, want.SessionID, want.MessageID)
		}
	}
}

func TestAnInvalidAnswerThenAValidOneIsAnAnswer(t *testing.T) {
	doer := &fakeDoer{replies: []reply{{status: 200, body: "{}"}, {status: 200, body: accepted(1)}}}
	s, _ := newTestSender(t, doer, false)
	if res, err := s.Send(context.Background(), testRows(1)); err != nil || res.Accepted != 1 {
		t.Errorf("result %+v, error %v", res, err)
	}
}

func TestAnUnnamedStatusIsRetriedAsAFailure(t *testing.T) {
	doer := &fakeDoer{replies: []reply{{status: 302, header: http.Header{"Location": {"https://elsewhere.example"}}}, {status: 409}, {status: 200, body: accepted(1)}}}
	s, sl := newTestSender(t, doer, false)
	if _, err := s.Send(context.Background(), testRows(1)); err != nil {
		t.Fatal(err)
	}
	if len(sl.waits) != 2 {
		t.Errorf("waits %v, want 2", sl.waits)
	}
}

func TestATransportErrorIsRetriedAndReportedWithoutTheToken(t *testing.T) {
	leak := errors.New("dial failed for " + prefixToken + " and " + prefixSecret)
	doer := &fakeDoer{answer: func(*http.Request, int) reply { return reply{err: leak} }}
	s, sl := newTestSender(t, doer, false)
	_, err := s.Send(context.Background(), testRows(1))
	e := sendError(t, err, KindFailed)
	if e.Status != 0 || len(sl.waits) != DefaultAttempts-1 {
		t.Errorf("status %d, waits %v", e.Status, sl.waits)
	}
	if strings.Contains(err.Error(), prefixSecret) || !strings.Contains(err.Error(), "[REDACTED]") {
		t.Errorf("error %q", err)
	}
}

func TestATransportErrorThenSuccessIsAnAnswer(t *testing.T) {
	doer := &fakeDoer{replies: []reply{{err: errors.New("connection reset")}, {status: 200, body: accepted(1)}}}
	s, _ := newTestSender(t, doer, false)
	if res, err := s.Send(context.Background(), testRows(1)); err != nil || res.Accepted != 1 {
		t.Errorf("result %+v, error %v", res, err)
	}
}

func TestACancelledContextStopsTheRetries(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	doer := &fakeDoer{answer: func(*http.Request, int) reply {
		cancel()
		return reply{status: 503}
	}}
	s, sl := newTestSender(t, doer, false)
	_, err := s.Send(ctx, testRows(1))
	sendError(t, err, KindFailed)
	if len(doer.requests) != 1 || len(sl.waits) != 0 {
		t.Errorf("%d requests and waits %v after cancelling", len(doer.requests), sl.waits)
	}
}

// stallingDoer answers only once the request's context ends.
type stallingDoer struct{ calls int }

func (d *stallingDoer) Do(req *http.Request) (*http.Response, error) {
	d.calls++
	<-req.Context().Done()
	return nil, req.Context().Err()
}

func TestEachRequestIsBoundedByTheRequestTimeout(t *testing.T) {
	doer := &stallingDoer{}
	sl := &sleeps{}
	s, err := NewSender(testToken(t), Options{Doer: doer, RequestTimeout: 20 * time.Millisecond, Hook: true, Sleep: sl.sleep})
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	_, err = s.Send(context.Background(), testRows(1))
	sendError(t, err, KindFailed)
	if doer.calls != HookAttempts {
		t.Errorf("%d calls, want %d", doer.calls, HookAttempts)
	}
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Errorf("two stalled requests took %v", elapsed)
	}
}

func TestTheDefaultRequestTimeoutIsTenSeconds(t *testing.T) {
	s, err := NewSender(testToken(t), Options{})
	if err != nil {
		t.Fatal(err)
	}
	if s.timeout != 10*time.Second || s.attempts != 4 {
		t.Errorf("timeout %v attempts %d", s.timeout, s.attempts)
	}
}

func TestASenderNeedsAToken(t *testing.T) {
	if _, err := NewSender(usagetoken.Token{}, Options{}); err == nil {
		t.Error("a zero token was accepted")
	}
}

func TestRowsBeyondTheRequestBoundsAreSplitIntoSeveralRequests(t *testing.T) {
	doer := &fakeDoer{answer: acceptAll}
	s, _ := newTestSender(t, doer, false)
	res, err := s.Send(context.Background(), testRows(1201))
	if err != nil {
		t.Fatal(err)
	}
	if res.Accepted != 1201 {
		t.Errorf("accepted %d", res.Accepted)
	}
	var sizes []int
	for _, r := range doer.requests {
		sizes = append(sizes, r.rows)
		if len(r.body) > MaxBodyBytes {
			t.Errorf("a body of %d bytes", len(r.body))
		}
	}
	if want := []int{500, 500, 201}; !reflect.DeepEqual(sizes, want) {
		t.Errorf("request sizes %v, want %v", sizes, want)
	}
}

func TestFlushAcknowledgesABatchOnlyOnceEveryPartIsAnswered(t *testing.T) {
	rows := testRows(600)
	rows[10].Timestamp = time.Time{}
	batches := []usagestate.Batch{{Number: 1, ID: "a", Rows: rows}, {Number: 2, ID: "b", Rows: testRows(3)}}
	doer := &fakeDoer{replies: []reply{
		{status: 200, body: accepted(500)},
		{status: 500}, {status: 500}, {status: 500}, {status: 500},
	}}
	s, _ := newTestSender(t, doer, false)
	var acked []string
	fr, err := s.Flush(context.Background(), batches, func(b usagestate.Batch, _ []Rejection) error {
		acked = append(acked, b.ID)
		return nil
	})
	sendError(t, err, KindFailed)
	if len(acked) != 0 || fr.Acked != 0 {
		t.Errorf("acknowledged %v with a part unanswered", acked)
	}
	if fr.Token == nil {
		t.Error("the answered part's token state was dropped")
	}
}

func TestFlushHandsEachBatchsRejectionsToAckAndStopsWhenAckFails(t *testing.T) {
	first := testRows(2)
	first[0].Timestamp = time.Time{}
	batches := []usagestate.Batch{{ID: "a", Rows: first}, {ID: "b", Rows: testRows(2)}, {ID: "c", Rows: testRows(1)}}
	doer := &fakeDoer{replies: []reply{{status: 200, body: accepted(1)}, {status: 422}, {status: 422}, {status: 422}}}
	s, _ := newTestSender(t, doer, false)
	got := map[string][]Rejection{}
	stop := errors.New("disk full")
	fr, err := s.Flush(context.Background(), batches, func(b usagestate.Batch, rej []Rejection) error {
		got[b.ID] = rej
		if b.ID == "b" {
			return stop
		}
		return nil
	})
	if !errors.Is(err, stop) {
		t.Fatalf("err %v, want the ack's", err)
	}
	if len(got["a"]) != 1 || got["a"][0].Reason != ReasonNoTimestamp || len(got["b"]) != 2 {
		t.Errorf("rejections %+v", got)
	}
	if fr.Acked != 1 || fr.Accepted != 1 || fr.Rejected != 1 {
		t.Errorf("flush result %+v", fr)
	}
	if _, ok := got["c"]; ok || len(doer.requests) != 4 {
		t.Errorf("flush went on past a failed ack: %d requests", len(doer.requests))
	}
}

func TestTheDefaultClientFollowsNoRedirect(t *testing.T) {
	hits := 0
	elsewhere := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		_, _ = fmt.Fprint(w, accepted(1))
	}))
	defer elsewhere.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, elsewhere.URL+r.URL.Path, http.StatusTemporaryRedirect)
	}))
	defer srv.Close()
	sl := &sleeps{}
	s, err := NewSender(mintToken(t, srv.URL), Options{Hook: true, Sleep: sl.sleep})
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.Send(context.Background(), testRows(1))
	if e := sendError(t, err, KindFailed); e.Status != http.StatusTemporaryRedirect {
		t.Errorf("status %d", e.Status)
	}
	if hits != 0 {
		t.Errorf("the redirect target was reached %d times", hits)
	}
}

func TestTheDefaultClientSendsAPlainHTTPRequestPastAnEnvironmentProxy(t *testing.T) {
	t.Setenv("HTTP_PROXY", "http://proxy.invalid:3128")
	t.Setenv("http_proxy", "http://proxy.invalid:3128")
	by, ok := NewHTTPClient().Transport.(*bySchemeTransport)
	if !ok {
		t.Fatalf("transport %T does not route by scheme", NewHTTPClient().Transport)
	}
	for _, tr := range []*http.Transport{by.plain, by.other} {
		if tr.Proxy == nil {
			t.Fatal("a transport has no proxy function")
		}
		for _, endpoint := range []string{"http://LocalHost:1234/v1/ingest", "http://localhost:1234/v1/ingest", "http://127.0.0.1:1234/v1/ingest", "http://[::1]:1234/v1/ingest"} {
			req, err := http.NewRequest(http.MethodPost, endpoint, nil)
			if err != nil {
				t.Fatal(err)
			}
			proxy, err := tr.Proxy(req)
			if err != nil || proxy != nil {
				t.Errorf("proxy for %s = %v, %v; want a direct request", endpoint, proxy, err)
			}
		}
	}
}

// remoteConn is one end of a pipe that reports remote as its peer's address.
type remoteConn struct {
	net.Conn
	remote net.Addr
}

func (c remoteConn) RemoteAddr() net.Addr { return c.remote }

func TestAPlainHTTPRequestIsRefusedOverAConnectionToANonLoopbackAddress(t *testing.T) {
	client, server := net.Pipe()
	defer server.Close()
	received := make(chan int, 1)
	go func() {
		n, _ := io.Copy(io.Discard, server)
		received <- int(n)
	}()
	dialed := ""
	dial := func(_ context.Context, _, addr string) (net.Conn, error) {
		dialed = addr
		return remoteConn{Conn: client, remote: &net.TCPAddr{IP: net.ParseIP("203.0.113.7"), Port: 8787}}, nil
	}
	req, err := http.NewRequest(http.MethodPost, "http://localhost:8787/v1/ingest", strings.NewReader("{}"))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer secret")

	resp, err := newHTTPClient(dial).Do(req)
	if err == nil {
		_ = resp.Body.Close()
		t.Fatal("a plain http request was sent over a connection to a non-loopback address")
	}
	if dialed != "localhost:8787" {
		t.Errorf("dialed %q, want localhost:8787", dialed)
	}
	select {
	case n := <-received:
		if n != 0 {
			t.Errorf("%d bytes reached the non-loopback peer, want none", n)
		}
	case <-time.After(5 * time.Second):
		t.Error("the refused connection was left open")
	}
}

func TestAnHTTPSRequestIsNotSentThroughTheLoopbackCheck(t *testing.T) {
	plainDials := 0
	dial := func(context.Context, string, string) (net.Conn, error) {
		plainDials++
		return nil, errors.New("plain dial")
	}
	by := newHTTPClient(dial).Transport.(*bySchemeTransport)
	by.other.DialContext = func(context.Context, string, string) (net.Conn, error) {
		return nil, errors.New("other dial")
	}
	by.other.Proxy = nil
	req, err := http.NewRequest(http.MethodPost, "https://example.com/v1/ingest", nil)
	if err != nil {
		t.Fatal(err)
	}
	_, err = by.RoundTrip(req)
	if err == nil || !strings.Contains(err.Error(), "other dial") || plainDials != 0 {
		t.Errorf("https request: %v after %d plain dials, want it dialled by the other transport only", err, plainDials)
	}
}

func TestAPlainHTTPRequestToALoopbackServerIsSent(t *testing.T) {
	var auth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth = r.Header.Get("Authorization")
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()
	req, err := http.NewRequest(http.MethodPost, srv.URL+"/v1/ingest", strings.NewReader("{}"))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer secret")

	resp, err := NewHTTPClient().Do(req)
	if err != nil {
		t.Fatalf("plain http request to %s: %v", srv.URL, err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent || auth != "Bearer secret" {
		t.Errorf("status %d, Authorization %q; want the request delivered", resp.StatusCode, auth)
	}
}

func TestOnlyAPlainHTTPRequestBypassesTheProxyFunction(t *testing.T) {
	envProxy := &url.URL{Scheme: "http", Host: "proxy.invalid:3128"}
	asked := 0
	proxyFor := directForPlainHTTP(func(*http.Request) (*url.URL, error) {
		asked++
		return envProxy, nil
	})

	plain, _ := http.NewRequest(http.MethodPost, "http://LocalHost:1234/v1/ingest", nil)
	if proxy, err := proxyFor(plain); err != nil || proxy != nil || asked != 0 {
		t.Errorf("http request: proxy %v, %v, environment asked %d times; want direct", proxy, err, asked)
	}
	secure, _ := http.NewRequest(http.MethodPost, "https://example.com/v1/ingest", nil)
	if proxy, err := proxyFor(secure); err != nil || proxy != envProxy || asked != 1 {
		t.Errorf("https request: proxy %v, %v, environment asked %d times; want the environment's proxy", proxy, err, asked)
	}
}

func TestASenderTalksToARealServer(t *testing.T) {
	var auth string
	var got struct {
		Rows []map[string]any `json:"rows"`
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth = r.Header.Get("Authorization")
		if r.URL.Path != IngestPath || r.Method != http.MethodPost {
			http.NotFound(w, r)
			return
		}
		_ = json.NewDecoder(r.Body).Decode(&got)
		_, _ = fmt.Fprint(w, accepted(len(got.Rows)))
	}))
	defer srv.Close()
	tok := mintToken(t, srv.URL)
	s, err := NewSender(tok, Options{})
	if err != nil {
		t.Fatal(err)
	}
	res, err := s.Send(context.Background(), []usage.Row{testRow(1)})
	if err != nil || res.Accepted != 1 {
		t.Fatalf("result %+v, error %v", res, err)
	}
	if auth != "Bearer "+tok.String() {
		t.Errorf("Authorization %q", auth)
	}
	if _, ok := got.Rows[0]["cwd"]; ok {
		t.Error("a row was sent with its cwd")
	}
}

func TestARowTooLargeForARequestIsRejectedLocallyAndNoBodyExceedsTheBound(t *testing.T) {
	doer := &fakeDoer{answer: acceptAll}
	s, _ := newTestSender(t, doer, false)
	rows := testRows(3)
	rows[1].GitBranch = strings.Repeat("a", MaxBodyBytes)
	res, err := s.Send(context.Background(), rows)
	if err != nil {
		t.Fatal(err)
	}
	want := []Rejection{{SessionID: rows[1].SessionID, MessageID: rows[1].MessageID, Reason: ReasonTooLarge}}
	if res.Accepted != 2 || !reflect.DeepEqual(res.Rejected, want) {
		t.Errorf("result %+v, want 2 accepted and %+v", res, want)
	}
	sent := 0
	for _, r := range doer.requests {
		sent += r.rows
		if len(r.body) > MaxBodyBytes {
			t.Errorf("request body is %d bytes, over %d", len(r.body), MaxBodyBytes)
		}
	}
	if sent != 2 {
		t.Errorf("%d rows sent, want 2", sent)
	}
}
