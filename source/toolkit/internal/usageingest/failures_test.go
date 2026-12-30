package usageingest

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func TestAResponseMissingAFieldOrCarryingAnUnknownValueIsRefused(t *testing.T) {
	bodies := map[string]string{
		"rejected missing":           `{"schema_version":1,"accepted":1,"token":{"state":"active","expires_at":null}}`,
		"unknown token state":        `{"schema_version":1,"accepted":1,"rejected":[],"token":{"state":"paused","expires_at":null}}`,
		"expires_at a number":        `{"schema_version":1,"accepted":1,"rejected":[],"token":{"state":"active","expires_at":5}}`,
		"accepted a boolean":         `{"schema_version":1,"accepted":true,"rejected":[],"token":{"state":"active","expires_at":null}}`,
		"accepted a fraction":        `{"schema_version":1,"accepted":1.5,"rejected":[],"token":{"state":"active","expires_at":null}}`,
		"accepted with a big expo":   `{"schema_version":1,"accepted":1e101,"rejected":[],"token":{"state":"active","expires_at":null}}`,
		"accepted beyond the range":  `{"schema_version":1,"accepted":1e20,"rejected":[],"token":{"state":"active","expires_at":null}}`,
		"accepted a non-digit whole": `{"schema_version":1,"accepted":[1],"rejected":[],"token":{"state":"active","expires_at":null}}`,
	}
	for name, body := range bodies {
		if _, err := ParseResponse([]byte(body)); err == nil {
			t.Errorf("%s: ParseResponse accepted %s", name, body)
		}
	}
}

func TestAnIntegerWrittenWithAnExponentIsRead(t *testing.T) {
	for raw, want := range map[string]int{"1e2": 100, "1E+2": 100, "2.0": 2, "-3.00e0": -3} {
		if got, ok := integral(json.RawMessage(raw)); !ok || got != want {
			t.Errorf("integral(%s) = %d, %v; want %d", raw, got, ok, want)
		}
	}
}

func TestALiteralWithAnExponentOfNoDigitsIsNotANumber(t *testing.T) {
	for _, raw := range []string{"1e", "1e+", "1ex", "1.e2", ".5"} {
		if numberLiteral(raw) {
			t.Errorf("numberLiteral(%q) = true, want false", raw)
		}
	}
}

func TestAnUnauthorizedBodyOfAnotherVersionOrWithNoTokenIsRefused(t *testing.T) {
	for _, body := range []string{
		`{"schema_version":2,"token":{"state":"revoked","expires_at":null}}`,
		`{"schema_version":1}`,
	} {
		if _, err := ParseUnauthorized([]byte(body)); err == nil {
			t.Errorf("ParseUnauthorized accepted %s", body)
		}
	}
}

func TestAStatusWithNoTextIsNamedByItsNumber(t *testing.T) {
	if got := statusReason(599); got != "HTTP 599" {
		t.Errorf("statusReason(599) = %q, want %q", got, "HTTP 599")
	}
}

func TestAProbeThatIsRefusedReportsTheEndpointMisconfigured(t *testing.T) {
	doer := &fakeDoer{replies: []reply{{status: http.StatusBadRequest, body: `{}`}}}
	s, _ := newTestSender(t, doer)
	_, err := s.Probe(context.Background())
	_ = sendError(t, err, KindMisconfigured)
}

func TestAFailureWhileBisectingARefusedRequestStopsTheSend(t *testing.T) {
	doer := &fakeDoer{replies: []reply{
		{status: http.StatusUnprocessableEntity, body: `{}`},
		{status: http.StatusUnauthorized},
	}}
	s, _ := newTestSender(t, doer)
	_, err := s.Send(context.Background(), testRows(2))
	_ = sendError(t, err, KindAuth)
	if len(doer.requests) != 2 {
		t.Errorf("%d requests, want the refused one and its first half", len(doer.requests))
	}
}

func TestAWaitThatFailsBetweenAttemptsStopsTheRetries(t *testing.T) {
	doer := &fakeDoer{answer: func(*http.Request, int) reply { return reply{status: http.StatusServiceUnavailable} }}
	s, err := NewSender(testToken(t), Options{Doer: doer, Sleep: func(context.Context, time.Duration) error { return errors.New("interrupted") }})
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.Send(context.Background(), testRows(1))
	if e := sendError(t, err, KindFailed); !strings.Contains(e.Error(), "attempt 1 of") {
		t.Errorf("error %q, want the attempt it stopped at", e)
	}
	if len(doer.requests) != 1 {
		t.Errorf("%d requests, want 1", len(doer.requests))
	}
}

func TestARequestThatCannotBeBuiltIsAFailure(t *testing.T) {
	s, _ := newTestSender(t, &fakeDoer{})
	s.url = "http://bad host/v1/ingest"
	_, err := s.Send(context.Background(), testRows(1))
	_ = sendError(t, err, KindFailed)
}

func TestAnAnswerLargerThanTheBoundIsNotAnAnswer(t *testing.T) {
	big := strings.Repeat(" ", maxResponseBytes) + accepted(1)
	doer := &fakeDoer{answer: func(*http.Request, int) reply { return reply{status: http.StatusOK, body: big} }}
	s, _ := newTestSender(t, doer)
	_, err := s.Send(context.Background(), testRows(1))
	_ = sendError(t, err, KindInvalidAnswer)
}

func TestAReasonIsCutOnARuneBoundary(t *testing.T) {
	s, _ := newTestSender(t, &fakeDoer{})
	got := s.reason("a" + strings.Repeat("é", maxReasonBytes))
	if len(got) > maxReasonBytes || !utf8.ValidString(got) {
		t.Errorf("reason = %d bytes, valid UTF-8 %v; want at most %d bytes of valid UTF-8", len(got), utf8.ValidString(got), maxReasonBytes)
	}
}

func TestSleepEndsWithTheContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := sleep(ctx, time.Hour); !errors.Is(err, context.Canceled) {
		t.Errorf("sleep = %v, want context.Canceled", err)
	}
}

// otherAddr is a net.Addr of no type loopbackAddr knows, written as s.
type otherAddr string

func (a otherAddr) Network() string { return "other" }
func (a otherAddr) String() string  { return string(a) }

func TestLoopbackAddrReadsAnAddressOfAnyType(t *testing.T) {
	cases := map[net.Addr]bool{
		nil:                         false,
		otherAddr("127.0.0.1:8787"): true,
		otherAddr("203.0.113.7:80"): false,
		otherAddr("no port"):        false,
	}
	for addr, want := range cases {
		if got := loopbackAddr(addr); got != want {
			t.Errorf("loopbackAddr(%v) = %v, want %v", addr, got, want)
		}
	}
}

func TestAPlainHTTPDialThatFailsReturnsItsError(t *testing.T) {
	refused := errors.New("connection refused")
	dial := loopbackOnly(func(context.Context, string, string) (net.Conn, error) { return nil, refused })
	if _, err := dial(context.Background(), "tcp", "localhost:1"); !errors.Is(err, refused) {
		t.Errorf("dial = %v, want the dial's own error", err)
	}
}

func TestASendErrorReturnsTheCountsOfThePartsAnswered(t *testing.T) {
	doer := &fakeDoer{}
	doer.answer = func(_ *http.Request, n int) reply {
		if len(doer.requests) == 1 {
			return reply{status: 200, body: accepted(n)}
		}
		return reply{status: 500}
	}
	s, _ := newTestSender(t, doer)
	res, err := s.Send(context.Background(), testRows(MaxRows+1))
	if err == nil {
		t.Fatal("Send succeeded")
	}
	if res.Accepted != MaxRows || len(res.Rejected) != 0 || res.Token == nil {
		t.Errorf("result %+v, want %d accepted and a token", res, MaxRows)
	}
}
