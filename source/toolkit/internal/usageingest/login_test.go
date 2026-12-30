package usageingest

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

const loginEndpoint = "https://usage.example.com/agtk"

// deviceBody is a device_response with a five-second interval.
const deviceBody = `{"device_code":"dev-code-1","user_code":"WDJB-MJHT","verification_uri":"https://usage.example.com/login/device","expires_in":900,"interval":5}`

func tokenError(code string) reply {
	return reply{status: 400, body: fmt.Sprintf(`{"error":%q}`, code)}
}

func tokenReply(tok string) reply {
	return reply{status: 200, body: fmt.Sprintf(`{"token":%q}`, tok)}
}

// loginDoer answers each request with the next reply and records it.
type loginDoer struct {
	replies  []reply
	requests []loginRequest
}

type loginRequest struct {
	url    string
	header http.Header
	body   map[string]string
}

func (d *loginDoer) Do(req *http.Request) (*http.Response, error) {
	data, err := io.ReadAll(req.Body)
	if err != nil {
		return nil, err
	}
	var body map[string]string
	if err := json.Unmarshal(data, &body); err != nil {
		return nil, fmt.Errorf("the login posted a body that is not a JSON object of strings: %w", err)
	}
	d.requests = append(d.requests, loginRequest{url: req.URL.String(), header: req.Header.Clone(), body: body})
	if len(d.replies) == 0 {
		return nil, errors.New("loginDoer: no reply scripted")
	}
	r := d.replies[0]
	d.replies = d.replies[1:]
	if r.err != nil {
		return nil, r.err
	}
	h := r.header
	if h == nil {
		h = http.Header{}
	}
	return &http.Response{StatusCode: r.status, Header: h, Body: io.NopCloser(strings.NewReader(r.body)), Request: req}, nil
}

// clock is a fake time that advances only by the waits it is asked for.
type clock struct {
	now   time.Time
	waits []time.Duration
}

func newClock() *clock { return &clock{now: time.Date(2026, 12, 13, 9, 0, 0, 0, time.UTC)} }

func (c *clock) sleep(ctx context.Context, d time.Duration) error {
	c.waits = append(c.waits, d)
	c.now = c.now.Add(d)
	return ctx.Err()
}

func (c *clock) opts(doer Doer) LoginOptions {
	return LoginOptions{Doer: doer, Sleep: c.sleep, Now: func() time.Time { return c.now }, Hostname: func() (string, error) { return "test-host", nil }}
}

// login starts a flow at endpoint and waits for it, the device route answered
// with deviceBody and the token route with polls.
func login(t *testing.T, endpoint string, polls ...reply) (*clock, *loginDoer, string, error) {
	t.Helper()
	c := newClock()
	doer := &loginDoer{replies: append([]reply{{status: 200, body: deviceBody}}, polls...)}
	l, err := StartLogin(context.Background(), endpoint, "laptop", c.opts(doer))
	if err != nil {
		t.Fatal(err)
	}
	tok, err := l.Wait(context.Background())
	return c, doer, tok.String(), err
}

func TestStartingALoginPostsTheClientAndLabelAndReturnsTheCodeAndPage(t *testing.T) {
	c := newClock()
	doer := &loginDoer{replies: []reply{{status: 200, body: deviceBody}}}
	l, err := StartLogin(context.Background(), loginEndpoint, "work laptop", c.opts(doer))
	if err != nil {
		t.Fatal(err)
	}
	if l.UserCode != "WDJB-MJHT" || l.VerificationURI != "https://usage.example.com/login/device" || l.VerificationURIComplete != "" {
		t.Errorf("login %+v", l)
	}
	if l.Interval != 5*time.Second || l.ExpiresIn != 900*time.Second {
		t.Errorf("interval %v, expires in %v; want 5s, 15m", l.Interval, l.ExpiresIn)
	}
	r := doer.requests[0]
	if r.url != loginEndpoint+LoginDevicePath {
		t.Errorf("started at %q", r.url)
	}
	if want := map[string]string{"client_name": "agtk", "label": "work laptop"}; !reflect.DeepEqual(r.body, want) {
		t.Errorf("device request %v, want %v", r.body, want)
	}
	if r.header.Get("Authorization") != "" {
		t.Errorf("the device request carries an Authorization header")
	}
	if r.header.Get("Content-Type") != "application/json" || r.header.Get("Accept") != "application/json" {
		t.Errorf("headers %v", r.header)
	}
}

func TestALoginStartedWithNoLabelIsLabelledWithTheHostName(t *testing.T) {
	c := newClock()
	doer := &loginDoer{replies: []reply{{status: 200, body: deviceBody}}}
	if _, err := StartLogin(context.Background(), loginEndpoint, "", c.opts(doer)); err != nil {
		t.Fatal(err)
	}
	if got := doer.requests[0].body["label"]; got != "test-host" {
		t.Errorf("label %q, want test-host", got)
	}
}

func TestALoginWithNoReadableHostNameIsLabelledWithTheClientName(t *testing.T) {
	for _, hostname := range []func() (string, error){
		func() (string, error) { return "", errors.New("no host name") },
		func() (string, error) { return "  ", nil },
	} {
		doer := &loginDoer{replies: []reply{{status: 200, body: deviceBody}}}
		opts := newClock().opts(doer)
		opts.Hostname = hostname
		if _, err := StartLogin(context.Background(), loginEndpoint, "", opts); err != nil {
			t.Fatal(err)
		}
		if got := doer.requests[0].body["label"]; got != LoginClientName {
			t.Errorf("label %q, want %q", got, LoginClientName)
		}
	}
}

func TestAPendingLoginPollsAtTheIntervalUntilTheTokenArrives(t *testing.T) {
	tok := mintToken(t, loginEndpoint)
	c, doer, got, err := login(t, loginEndpoint, tokenError("authorization_pending"), tokenError("authorization_pending"), tokenReply(tok.String()))
	if err != nil {
		t.Fatal(err)
	}
	if got != tok.String() {
		t.Errorf("returned another token than the one minted")
	}
	if want := []time.Duration{5 * time.Second, 5 * time.Second, 5 * time.Second}; !reflect.DeepEqual(c.waits, want) {
		t.Errorf("waits %v, want %v", c.waits, want)
	}
	for _, r := range doer.requests[1:] {
		if r.url != loginEndpoint+LoginPollPath {
			t.Errorf("polled %q", r.url)
		}
		if want := map[string]string{"device_code": "dev-code-1"}; !reflect.DeepEqual(r.body, want) {
			t.Errorf("token request %v, want %v", r.body, want)
		}
	}
}

func TestSlowDownLengthensEveryLaterWaitByFiveSeconds(t *testing.T) {
	tok := mintToken(t, loginEndpoint)
	c, _, _, err := login(t, loginEndpoint, tokenError("slow_down"), tokenError("authorization_pending"), tokenError("slow_down"), tokenReply(tok.String()))
	if err != nil {
		t.Fatal(err)
	}
	if want := []time.Duration{5 * time.Second, 10 * time.Second, 10 * time.Second, 15 * time.Second}; !reflect.DeepEqual(c.waits, want) {
		t.Errorf("waits %v, want %v", c.waits, want)
	}
}

func TestADeniedLoginEndsWithErrLoginDenied(t *testing.T) {
	_, doer, got, err := login(t, loginEndpoint, tokenError("authorization_pending"), tokenError("access_denied"))
	if !errors.Is(err, ErrLoginDenied) {
		t.Fatalf("got %v, want ErrLoginDenied", err)
	}
	if got != "" || len(doer.requests) != 3 {
		t.Errorf("token %q after %d requests, want none after 3", got, len(doer.requests))
	}
}

func TestAnExpiredLoginEndsWithErrLoginExpired(t *testing.T) {
	_, _, _, err := login(t, loginEndpoint, tokenError("expired_token"))
	if !errors.Is(err, ErrLoginExpired) {
		t.Fatalf("got %v, want ErrLoginExpired", err)
	}
}

func TestALoginStillPendingWhenItsCodeExpiresEndsWithErrLoginExpired(t *testing.T) {
	c := newClock()
	pending := make([]reply, 200)
	for i := range pending {
		pending[i] = tokenError("authorization_pending")
	}
	doer := &loginDoer{replies: append([]reply{{status: 200, body: `{"device_code":"d","user_code":"U","verification_uri":"https://usage.example.com/d","expires_in":12,"interval":5}`}}, pending...)}
	l, err := StartLogin(context.Background(), loginEndpoint, "x", c.opts(doer))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := l.Wait(context.Background()); !errors.Is(err, ErrLoginExpired) {
		t.Fatalf("got %v, want ErrLoginExpired", err)
	}
	if polls := len(doer.requests) - 1; polls != 2 {
		t.Errorf("%d polls for a 12s code at 5s, want 2", polls)
	}
}

// A code whose interval is not shorter than its lifetime expires before the
// first poll, so it is refused before the user is shown it.
func TestADeviceResponseWhoseIntervalIsNotShorterThanItsLifetimeIsRefused(t *testing.T) {
	for _, tc := range [][2]string{{"900", "900"}, {"900", "3600"}, {"1", "1"}} {
		body := deviceWith(tc[0], tc[1])
		doer := &loginDoer{replies: []reply{{status: 200, body: body}}}
		l, err := StartLogin(context.Background(), loginEndpoint, "x", newClock().opts(doer))
		if err == nil {
			t.Errorf("device response %s was accepted with code %q", body, l.UserCode)
		} else if !strings.Contains(err.Error(), "interval must be shorter than expires_in") {
			t.Errorf("device response %s: refused for another reason: %v", body, err)
		}
		if len(doer.requests) != 1 {
			t.Errorf("device response %s: %d requests, want only the start", body, len(doer.requests))
		}
	}
}

func TestSlowDownAndRetryAfterGrowthIsCappedAtTheDeadline(t *testing.T) {
	c := newClock()
	pending := []reply{
		tokenError("slow_down"),
		{status: 429, header: http.Header{"Retry-After": []string{"86400"}}},
		tokenError("authorization_pending"),
	}
	doer := &loginDoer{replies: append([]reply{{status: 200, body: `{"device_code":"d","user_code":"U","verification_uri":"https://usage.example.com/d","expires_in":30,"interval":5}`}}, pending...)}
	l, err := StartLogin(context.Background(), loginEndpoint, "x", c.opts(doer))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := l.Wait(context.Background()); !errors.Is(err, ErrLoginExpired) {
		t.Fatalf("got %v, want ErrLoginExpired", err)
	}
	if want := []time.Duration{5 * time.Second, 10 * time.Second, 15 * time.Second}; !reflect.DeepEqual(c.waits, want) {
		t.Errorf("waits %v, want %v", c.waits, want)
	}
	if polls := len(doer.requests) - 1; polls != 2 {
		t.Errorf("%d polls, want 2: the third wait ends at the deadline", polls)
	}
}

// doerFunc is a Doer answering with a function of the request.
type doerFunc func(*http.Request) (*http.Response, error)

func (f doerFunc) Do(req *http.Request) (*http.Response, error) { return f(req) }

// failingBody is a response body whose every read fails.
type failingBody struct{}

func (failingBody) Read([]byte) (int, error) { return 0, errors.New("connection reset mid-body") }

// deviceWith is a device_response with the given expires_in and interval.
func deviceWith(expiresIn, interval string) string {
	return `{"device_code":"d","user_code":"U","verification_uri":"https://usage.example.com/d","expires_in":` + expiresIn + `,"interval":` + interval + `}`
}

func TestAPollInFlightWhenTheCodeExpiresIsCutOffWithErrLoginExpired(t *testing.T) {
	c := newClock()
	started := false
	// pollCut receives the poll's context error once its context is done, so
	// a Wait that returns without making the poll is told apart from one
	// that cut the poll off.
	pollCut := make(chan error, 1)
	doer := doerFunc(func(req *http.Request) (*http.Response, error) {
		if !started {
			started = true
			return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(deviceWith("6", "5")))}, nil
		}
		<-req.Context().Done()
		pollCut <- req.Context().Err()
		return nil, req.Context().Err()
	})
	opts := c.opts(doer)
	opts.RequestTimeout = time.Hour
	l, err := StartLogin(context.Background(), loginEndpoint, "x", opts)
	if err != nil {
		t.Fatal(err)
	}
	// The wait ends 50ms short of the deadline, so the poll starts with
	// 50ms of the code's lifetime left and a request timeout of an hour.
	l.client.sleep = func(ctx context.Context, d time.Duration) error {
		c.now = l.deadline.Add(-50 * time.Millisecond)
		return ctx.Err()
	}
	done := make(chan error, 1)
	go func() {
		_, err := l.Wait(context.Background())
		done <- err
	}()
	select {
	case err := <-done:
		if !errors.Is(err, ErrLoginExpired) {
			t.Fatalf("got %v, want ErrLoginExpired", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("a poll outlasted the code's expiry")
	}
	select {
	case err := <-pollCut:
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("the poll ended with %v, want context.DeadlineExceeded", err)
		}
	default:
		t.Fatal("the wait ended without making the poll")
	}
}

func TestConsecutiveTransportErrorsLengthenTheWaitBetweenPolls(t *testing.T) {
	tok := mintToken(t, loginEndpoint)
	c, _, _, err := login(t, loginEndpoint,
		reply{err: errors.New("connection refused")},
		reply{err: errors.New("connection refused")},
		reply{err: errors.New("connection refused")},
		tokenReply(tok.String()))
	if err != nil {
		t.Fatal(err)
	}
	if want := []time.Duration{5 * time.Second, 10 * time.Second, 20 * time.Second, 40 * time.Second}; !reflect.DeepEqual(c.waits, want) {
		t.Errorf("waits %v, want %v", c.waits, want)
	}
}

func TestAnAnswerWhoseBodyFailsToReadPollsAgain(t *testing.T) {
	for _, status := range []int{200, 400} {
		c := newClock()
		tok := mintToken(t, loginEndpoint)
		bodies := []io.Reader{
			strings.NewReader(deviceBody),
			failingBody{},
			strings.NewReader(fmt.Sprintf(`{"token":%q}`, tok.String())),
		}
		statuses := []int{200, status, 200}
		polls := 0
		doer := doerFunc(func(*http.Request) (*http.Response, error) {
			i := polls
			polls++
			return &http.Response{StatusCode: statuses[i], Header: http.Header{}, Body: io.NopCloser(bodies[i])}, nil
		})
		l, err := StartLogin(context.Background(), loginEndpoint, "x", c.opts(doer))
		if err != nil {
			t.Fatal(err)
		}
		got, err := l.Wait(context.Background())
		if err != nil {
			t.Fatalf("HTTP %d with a failed read: %v", status, err)
		}
		if got.String() != tok.String() {
			t.Errorf("HTTP %d: returned another token than the one minted", status)
		}
	}
}

func TestAnAnswerLargerThanTheBoundEndsTheWait(t *testing.T) {
	_, doer, _, err := login(t, loginEndpoint, reply{status: 200, body: strings.Repeat(" ", maxLoginResponseBytes+1)})
	if !errors.Is(err, errResponseTooLarge) {
		t.Fatalf("got %v, want errResponseTooLarge", err)
	}
	if len(doer.requests) != 2 {
		t.Errorf("%d requests, want the start and one poll", len(doer.requests))
	}
}

// A pending answer polls again, so a Worker padding every one would make each
// poll of a day-long flow download as much as the bound allows.
func TestAPendingAnswerPaddedPastTheLoginBoundEndsTheWait(t *testing.T) {
	pending := `{"error":"authorization_pending"}`
	_, doer, _, err := login(t, loginEndpoint, reply{status: 400, body: pending + strings.Repeat(" ", maxLoginResponseBytes+1-len(pending))})
	if !errors.Is(err, errResponseTooLarge) {
		t.Fatalf("got %v, want errResponseTooLarge", err)
	}
	if len(doer.requests) != 2 {
		t.Errorf("%d requests, want the start and one poll", len(doer.requests))
	}
	if maxLoginResponseBytes >= maxResponseBytes {
		t.Errorf("the login bound is %d bytes, not below the sender's %d", maxLoginResponseBytes, maxResponseBytes)
	}
}

func TestAPendingAnswerExactlyAtTheLoginBoundIsRead(t *testing.T) {
	tok := mintToken(t, loginEndpoint)
	pending := `{"error":"authorization_pending"}`
	padded := reply{status: 400, body: pending + strings.Repeat(" ", maxLoginResponseBytes-len(pending))}
	_, doer, got, err := login(t, loginEndpoint, padded, tokenReply(tok.String()))
	if err != nil {
		t.Fatalf("a pending answer of exactly %d bytes: %v", maxLoginResponseBytes, err)
	}
	if got != tok.String() {
		t.Errorf("returned another token than the one minted")
	}
	if len(doer.requests) != 3 {
		t.Errorf("%d requests, want the start and two polls", len(doer.requests))
	}
}

func TestARetryAfterAboveTheSendersCapIsHonouredWhileTheCodeLives(t *testing.T) {
	tok := mintToken(t, loginEndpoint)
	c, _, _, err := login(t, loginEndpoint, reply{status: 429, header: http.Header{"Retry-After": []string{"180"}}}, tokenReply(tok.String()))
	if err != nil {
		t.Fatal(err)
	}
	if want := []time.Duration{5 * time.Second, 180 * time.Second}; !reflect.DeepEqual(c.waits, want) {
		t.Errorf("waits %v, want %v", c.waits, want)
	}
}

func TestADeviceResponseAboveTheContractsMaximumsIsRefused(t *testing.T) {
	for _, body := range []string{
		deviceWith("900", "9223372037"),
		deviceWith("9223372037", "5"),
		deviceWith("900", "3601"),
		deviceWith("86401", "5"),
	} {
		doer := &loginDoer{replies: []reply{{status: 200, body: body}}}
		if _, err := StartLogin(context.Background(), loginEndpoint, "x", newClock().opts(doer)); err == nil {
			t.Errorf("device response %s was accepted", body)
		}
	}
}

func TestARetryAfterAndTheTransportBackoffAreCappedAtTheClientsLimit(t *testing.T) {
	for name, tc := range map[string]struct {
		interval string
		poll     reply
		want     []time.Duration
	}{
		"transport error": {"3600", reply{err: errors.New("connection refused")}, []time.Duration{time.Hour, time.Hour}},
		"Retry-After":     {"5", reply{status: 429, header: http.Header{"Retry-After": []string{"9223372037"}}}, []time.Duration{5 * time.Second, time.Hour}},
	} {
		c := newClock()
		tok := mintToken(t, loginEndpoint)
		doer := &loginDoer{replies: []reply{{status: 200, body: deviceWith("86400", tc.interval)}, tc.poll, tokenReply(tok.String())}}
		l, err := StartLogin(context.Background(), loginEndpoint, "x", c.opts(doer))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := l.Wait(context.Background()); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if !reflect.DeepEqual(c.waits, tc.want) {
			t.Errorf("%s: waits %v, want %v", name, c.waits, tc.want)
		}
	}
}

func TestSlowDownAddsFiveSecondsToTheLongestIntervalUpToTheCodesLifetime(t *testing.T) {
	for name, tc := range map[string]struct {
		expiresIn string
		want      []time.Duration
		polls     int
	}{
		"a lifetime past the lengthened interval": {"86400", []time.Duration{time.Hour, time.Hour + 5*time.Second}, 2},
		"a lifetime shorter than it":              {"3602", []time.Duration{time.Hour, 2 * time.Second}, 1},
	} {
		c := newClock()
		tok := mintToken(t, loginEndpoint)
		doer := &loginDoer{replies: []reply{{status: 200, body: deviceWith(tc.expiresIn, "3600")}, tokenError("slow_down"), tokenReply(tok.String())}}
		l, err := StartLogin(context.Background(), loginEndpoint, "x", c.opts(doer))
		if err != nil {
			t.Fatal(err)
		}
		_, err = l.Wait(context.Background())
		if tc.polls == 1 && !errors.Is(err, ErrLoginExpired) {
			t.Errorf("%s: got %v, want ErrLoginExpired", name, err)
		}
		if tc.polls == 2 && err != nil {
			t.Errorf("%s: %v", name, err)
		}
		if !reflect.DeepEqual(c.waits, tc.want) {
			t.Errorf("%s: waits %v, want %v", name, c.waits, tc.want)
		}
		if polls := len(doer.requests) - 1; polls != tc.polls {
			t.Errorf("%s: %d polls, want %d", name, polls, tc.polls)
		}
	}
}

func TestARetryAfterOrATransportBackoffLengthensOnlyTheNextWait(t *testing.T) {
	for name, tc := range map[string]struct {
		failure reply
		want    []time.Duration
	}{
		"Retry-After":     {reply{status: 429, header: http.Header{"Retry-After": []string{"600"}}}, []time.Duration{5 * time.Second, 600 * time.Second, 5 * time.Second}},
		"transport error": {reply{err: errors.New("connection refused")}, []time.Duration{5 * time.Second, 10 * time.Second, 5 * time.Second}},
	} {
		tok := mintToken(t, loginEndpoint)
		c, _, got, err := login(t, loginEndpoint, tc.failure, tokenError("authorization_pending"), tokenReply(tok.String()))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if got != tok.String() {
			t.Errorf("%s: returned another token than the one minted", name)
		}
		if !reflect.DeepEqual(c.waits, tc.want) {
			t.Errorf("%s: waits %v, want %v", name, c.waits, tc.want)
		}
	}
}

// stallingBody is a response body whose reads block until ctx is done.
type stallingBody struct{ ctx context.Context }

func (b stallingBody) Read([]byte) (int, error) {
	<-b.ctx.Done()
	return 0, b.ctx.Err()
}

func TestARateLimitedPollWhoseBodyStallsReturnsBeforeTheRequestTimeout(t *testing.T) {
	c := newClock()
	tok := mintToken(t, loginEndpoint)
	polls := 0
	doer := doerFunc(func(req *http.Request) (*http.Response, error) {
		polls++
		switch polls {
		case 1:
			return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(deviceBody))}, nil
		case 2:
			return &http.Response{StatusCode: 429, Header: http.Header{"Retry-After": []string{"20"}}, Body: io.NopCloser(stallingBody{req.Context()})}, nil
		}
		return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(fmt.Sprintf(`{"token":%q}`, tok.String())))}, nil
	})
	opts := c.opts(doer)
	opts.RequestTimeout = time.Hour
	l, err := StartLogin(context.Background(), loginEndpoint, "x", opts)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := l.Wait(context.Background())
		done <- err
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("a 429's stalled body held the poll")
	}
	if want := []time.Duration{5 * time.Second, 20 * time.Second}; !reflect.DeepEqual(c.waits, want) {
		t.Errorf("waits %v, want %v", c.waits, want)
	}
}

func TestATokenNamingAnotherEndpointIsRefused(t *testing.T) {
	for _, minted := range []string{
		"https://elsewhere.example.com/agtk",
		"https://usage.example.com/AGTK",
		"https://usage.example.com:443/agtk",
		"https://usage.example.com",
	} {
		tok := mintToken(t, minted)
		_, _, got, err := login(t, loginEndpoint, tokenReply(tok.String()))
		if !errors.Is(err, ErrEndpointMismatch) {
			t.Errorf("a token for %s from %s: got %v, want ErrEndpointMismatch", minted, loginEndpoint, err)
		}
		if got != "" {
			t.Errorf("a token for %s was returned", minted)
		}
		if err != nil && strings.Contains(err.Error(), strings.Split(tok.String(), ".")[3]) {
			t.Errorf("the error carries the token's secret: %v", err)
		}
	}
}

func TestATokenNamingTheEndpointInAnotherCaseOfSchemeAndHostIsAccepted(t *testing.T) {
	tok := mintToken(t, "https://usage.example.com/agtk")
	_, _, got, err := login(t, "HTTPS://Usage.Example.COM/agtk", tokenReply(tok.String()))
	if err != nil {
		t.Fatal(err)
	}
	if got != tok.String() {
		t.Errorf("returned another token than the one minted")
	}
}

func TestAMintedTokenThatDoesNotParseIsRefusedWithoutEchoingIt(t *testing.T) {
	tok := mintToken(t, loginEndpoint).String()
	tampered := tok[:len(tok)-1] + "a"
	if tampered == tok {
		tampered = tok[:len(tok)-1] + "b"
	}
	_, _, got, err := login(t, loginEndpoint, tokenReply(tampered))
	if err == nil || got != "" {
		t.Fatalf("a tampered token was accepted")
	}
	if strings.Contains(err.Error(), strings.Split(tok, ".")[3]) {
		t.Errorf("the error carries the token's secret: %v", err)
	}
}

func TestTheCallersContextEndsTheWait(t *testing.T) {
	c := newClock()
	doer := &loginDoer{replies: []reply{{status: 200, body: deviceBody}, tokenError("authorization_pending")}}
	l, err := StartLogin(context.Background(), loginEndpoint, "x", c.opts(doer))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	l.client.sleep = func(ctx context.Context, d time.Duration) error {
		if len(doer.requests) == 2 {
			cancel()
		}
		return ctx.Err()
	}
	if _, err := l.Wait(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v, want context.Canceled", err)
	}
	if len(doer.requests) != 2 {
		t.Errorf("%d requests, want the start and one poll", len(doer.requests))
	}
}

func TestAPollThatFailsTransientlyPollsAgain(t *testing.T) {
	tok := mintToken(t, loginEndpoint)
	_, _, got, err := login(t, loginEndpoint,
		reply{status: 503},
		reply{err: errors.New("connection reset")},
		tokenError("authorization_pending"),
		reply{status: 502},
		tokenReply(tok.String()))
	if err != nil {
		t.Fatal(err)
	}
	if got != tok.String() {
		t.Errorf("returned another token than the one minted")
	}
}

func TestPollsThatFailTransientlyDefaultAttemptsTimesInARowEndTheWait(t *testing.T) {
	polls := make([]reply, DefaultAttempts)
	for i := range polls {
		polls[i] = reply{status: 500}
	}
	_, doer, _, err := login(t, loginEndpoint, polls...)
	if err == nil {
		t.Fatal("the wait did not end")
	}
	if got := len(doer.requests) - 1; got != DefaultAttempts {
		t.Errorf("%d polls, want %d", got, DefaultAttempts)
	}
}

func TestARateLimitedPollWaitsAtLeastRetryAfter(t *testing.T) {
	tok := mintToken(t, loginEndpoint)
	c, _, _, err := login(t, loginEndpoint, reply{status: 429, header: http.Header{"Retry-After": []string{"20"}}}, tokenReply(tok.String()))
	if err != nil {
		t.Fatal(err)
	}
	if want := []time.Duration{5 * time.Second, 20 * time.Second}; !reflect.DeepEqual(c.waits, want) {
		t.Errorf("waits %v, want %v", c.waits, want)
	}
}

func TestAPollAnsweredWithAStatusTheFlowCannotPassEndsTheWait(t *testing.T) {
	for _, status := range []int{401, 403, 404, 405, 422} {
		_, doer, _, err := login(t, loginEndpoint, reply{status: status})
		if err == nil {
			t.Errorf("HTTP %d did not end the wait", status)
		}
		if len(doer.requests) != 2 {
			t.Errorf("HTTP %d: %d requests, want 2", status, len(doer.requests))
		}
	}
}

func TestATokenErrorTheContractDoesNotNameEndsTheWait(t *testing.T) {
	for _, body := range []string{`{"error":"invalid_grant"}`, `{}`, `not json`} {
		_, _, _, err := login(t, loginEndpoint, reply{status: 400, body: body})
		if err == nil || errors.Is(err, ErrLoginDenied) || errors.Is(err, ErrLoginExpired) {
			t.Errorf("token error %s: got %v, want a failure of its own", body, err)
		}
	}
}

func TestA2xxPollWithNoTokenEndsTheWait(t *testing.T) {
	_, _, _, err := login(t, loginEndpoint, reply{status: 200, body: `{}`})
	if err == nil {
		t.Fatal("a 200 with no token was accepted")
	}
}

func TestADeviceResponseBreakingTheSchemaIsRefused(t *testing.T) {
	for _, body := range []string{
		`{"user_code":"U","verification_uri":"https://e.com/d","expires_in":900,"interval":5}`,
		`{"device_code":"d","verification_uri":"https://e.com/d","expires_in":900,"interval":5}`,
		`{"device_code":"d","user_code":"U","expires_in":900,"interval":5}`,
		`{"device_code":"d","user_code":"U","verification_uri":"ftp://e.com/d","expires_in":900,"interval":5}`,
		`{"device_code":"d","user_code":"U","verification_uri":"https://e.com/d","expires_in":0,"interval":5}`,
		`{"device_code":"d","user_code":"U","verification_uri":"https://e.com/d","expires_in":900}`,
		`{"device_code":"d","user_code":"U","verification_uri":"https://e.com/d","expires_in":900,"interval":0.5}`,
		`{"device_code":"d","user_code":"U\u001b[2J","verification_uri":"https://e.com/d","expires_in":900,"interval":5}`,
		`{"device_code":"d","user_code":"U","verification_uri":"https://e.com/d\u202e","expires_in":900,"interval":5}`,
		`{"device_code":"d","user_code":"U","verification_uri":"https://e.com/d","verification_uri_complete":"javascript:x","expires_in":900,"interval":5}`,
	} {
		doer := &loginDoer{replies: []reply{{status: 200, body: body}}}
		if _, err := StartLogin(context.Background(), loginEndpoint, "x", newClock().opts(doer)); err == nil {
			t.Errorf("device response %s was accepted", body)
		}
	}
}

func TestADeviceResponseWithACompletePageReturnsIt(t *testing.T) {
	doer := &loginDoer{replies: []reply{{status: 200, body: `{"device_code":"d","user_code":"U","verification_uri":"https://e.com/d","verification_uri_complete":"https://e.com/d?user_code=U","expires_in":900,"interval":5}`}}}
	l, err := StartLogin(context.Background(), loginEndpoint, "x", newClock().opts(doer))
	if err != nil {
		t.Fatal(err)
	}
	if l.VerificationURIComplete != "https://e.com/d?user_code=U" {
		t.Errorf("complete page %q", l.VerificationURIComplete)
	}
}

// deviceWithPages is a device_response naming page as verification_uri and,
// when complete is not empty, complete as verification_uri_complete.
func deviceWithPages(page, complete string) string {
	body := `{"device_code":"d","user_code":"U","verification_uri":"` + page + `"`
	if complete != "" {
		body += `,"verification_uri_complete":"` + complete + `"`
	}
	return body + `,"expires_in":900,"interval":5}`
}

func startWith(t *testing.T, body string) (*Login, error) {
	t.Helper()
	doer := &loginDoer{replies: []reply{{status: 200, body: body}}}
	return StartLogin(context.Background(), loginEndpoint, "x", newClock().opts(doer))
}

func TestAVerificationPageOverHTTPToAHostThatIsNotLoopbackIsRefused(t *testing.T) {
	for _, body := range []string{
		deviceWithPages("http://usage.example.com/d", ""),
		deviceWithPages("HTTP://usage.example.com/d", ""),
		deviceWithPages("http://localhost.example.com/d", ""),
		deviceWithPages("http://[::ffff:127.0.0.1]/d", ""),
		deviceWithPages("https://usage.example.com/d", "http://usage.example.com/d?user_code=U"),
	} {
		if _, err := startWith(t, body); err == nil {
			t.Errorf("device response %s was accepted", body)
		}
	}
}

func TestAVerificationPageOverHTTPToALoopbackHostIsAcceptedFromAnHTTPEndpoint(t *testing.T) {
	for _, page := range []string{"http://localhost:8787/d", "http://127.0.0.1:8787/d", "http://[::1]:8787/d"} {
		doer := &loginDoer{replies: []reply{{status: 200, body: deviceWithPages(page, page+"?user_code=U")}}}
		l, err := StartLogin(context.Background(), "http://localhost:8787", "x", newClock().opts(doer))
		if err != nil {
			t.Errorf("%s: %v", page, err)
			continue
		}
		if l.VerificationURI != page || l.VerificationURIComplete != page+"?user_code=U" {
			t.Errorf("%s: pages %q and %q", page, l.VerificationURI, l.VerificationURIComplete)
		}
	}
}

// A Worker behind https could otherwise present a service on the user's own
// machine as the login page.
func TestAnHTTPVerificationPageIsRefusedFromAnHTTPSEndpoint(t *testing.T) {
	for _, body := range []string{
		deviceWithPages("http://127.0.0.1:8080/d", ""),
		deviceWithPages("http://localhost:8080/d", "http://localhost:8080/d?user_code=U"),
		deviceWithPages("http://[::1]:8080/d", ""),
	} {
		doer := &loginDoer{replies: []reply{{status: 200, body: body}}}
		if _, err := StartLogin(context.Background(), loginEndpoint, "x", newClock().opts(doer)); err == nil {
			t.Errorf("device response %s was accepted from %s", body, loginEndpoint)
		} else if !strings.Contains(err.Error(), "endpoint is not http") {
			t.Errorf("device response %s: refused for another reason: %v", body, err)
		}
	}
}

func TestAnHTTPSVerificationPageIsAcceptedFromAnHTTPSEndpoint(t *testing.T) {
	page := "https://usage.example.com/d"
	l, err := startWith(t, deviceWithPages(page, page+"?user_code=U"))
	if err != nil {
		t.Fatal(err)
	}
	if l.VerificationURI != page || l.VerificationURIComplete != page+"?user_code=U" {
		t.Errorf("pages %q and %q", l.VerificationURI, l.VerificationURIComplete)
	}
}

func TestACompletePageOnAnotherHostIsRefused(t *testing.T) {
	for _, complete := range []string{
		"https://attacker.example.net/d?user_code=U",
		"https://usage.example.com.attacker.example.net/d",
		"https://usage.example.com:8443/d?user_code=U",
		"https://usage.example.com@attacker.example.net/d",
	} {
		if _, err := startWith(t, deviceWithPages("https://usage.example.com/d", complete)); err == nil {
			t.Errorf("a complete page %s was accepted beside https://usage.example.com/d", complete)
		}
	}
}

func TestACompletePageOnAnotherSchemeIsRefused(t *testing.T) {
	if _, err := startWith(t, deviceWithPages("http://localhost:8787/d", "https://localhost:8787/d?user_code=U")); err == nil {
		t.Error("an https complete page was accepted beside an http verification page")
	}
}

func TestACompletePageOnTheSameOriginWithAnotherPathAndQueryIsAccepted(t *testing.T) {
	complete := "https://usage.example.com/activate/U?src=cli#top"
	l, err := startWith(t, deviceWithPages("https://usage.example.com/login/device", complete))
	if err != nil {
		t.Fatal(err)
	}
	if l.VerificationURIComplete != complete {
		t.Errorf("complete page %q", l.VerificationURIComplete)
	}
}

func TestACompletePageMatchesTheVerificationPagesHostInAnyCase(t *testing.T) {
	complete := "https://Usage.Example.COM/d?user_code=U"
	l, err := startWith(t, deviceWithPages("https://usage.example.com/d", complete))
	if err != nil {
		t.Fatal(err)
	}
	if l.VerificationURIComplete != complete {
		t.Errorf("complete page %q", l.VerificationURIComplete)
	}
}

// The client parses exactly the device responses the contract's schema
// accepts: every valid example parses and every invalid one is refused.
func TestTheDeviceResponseParserAgreesWithTheContractsExamples(t *testing.T) {
	for kind, wantOK := range map[string]bool{"valid": true, "invalid": false} {
		paths, err := filepath.Glob(filepath.Join(contractDir, "examples", kind, "device-response-*.json"))
		if err != nil || len(paths) == 0 {
			t.Fatalf("no %s device-response examples: %v", kind, err)
		}
		for _, path := range paths {
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := parseDeviceResponse(data); (err == nil) != wantOK {
				t.Errorf("%s/%s: parsed %v, want %v (%v)", kind, filepath.Base(path), err == nil, wantOK, err)
			}
		}
	}
}

func TestAVerificationPageSpelledOtherThanTheSchemaStatesIsRefused(t *testing.T) {
	for _, s := range []string{
		"HTTPS://usage.example.com/d",
		"Https://usage.example.com/d",
		"HTTP://localhost:8787/d",
		"http://LOCALHOST:8787/d",
		"http://Localhost/d",
		"http://[0:0:0:0:0:0:0:1]:8787/d",
		"http://[0::1]/d",
		"http://127.999.0.1/d",
		"http://127.0.0.256/d",
		"http://127.0.0.01/d",
		"http://localhost:/d",
		"https://[zz]/d",
	} {
		if webURL(s) {
			t.Errorf("webURL(%q) accepted", s)
		}
	}
	for _, s := range []string{
		"https://usage.example.com/d",
		"https://Usage.Example.COM:8443/d?x=1#y",
		"https://[2001:db8::1]/d",
		"http://localhost",
		"http://127.255.255.255:8787/d",
		"http://[::1]/d",
	} {
		if !webURL(s) {
			t.Errorf("webURL(%q) refused", s)
		}
	}
}

func TestAVerificationPageCarryingUserinfoIsRefused(t *testing.T) {
	for _, s := range []string{
		"https://trusted.example@other.example/d",
		"https://user:pass@usage.example.com/d",
		"https://@usage.example.com/d",
		"http://localhost:8787@usage.example.com/d",
	} {
		if webURL(s) {
			t.Errorf("webURL(%q) accepted", s)
		}
	}
	if _, err := startWith(t, deviceWithPages("https://trusted.example@other.example/d", "")); err == nil {
		t.Error("a verification page carrying userinfo was accepted")
	}
}

// σ and ς fold to the same letter under Unicode case folding but are
// different DNS names, so a non-ASCII host is refused rather than compared.
func TestAVerificationPageWithANonASCIIHostIsRefused(t *testing.T) {
	sigma, finalSigma := "https://σ.example/d", "https://ς.example/d"
	for _, s := range []string{sigma, finalSigma, "https://Kelvin.example/d", "https://usage.example.com/dé"} {
		if webURL(s) {
			t.Errorf("webURL(%q) accepted", s)
		}
	}
	if _, err := startWith(t, deviceWithPages(sigma, finalSigma+"?user_code=U")); err == nil {
		t.Error("a complete page on a host folding to the verification page's was accepted")
	}
	if sameOrigin(sigma, finalSigma) {
		t.Error("sameOrigin folds σ and ς together")
	}
	if !sameOrigin("https://Usage.Example.COM:8443/d", "https://usage.example.com:8443/e") {
		t.Error("sameOrigin does not fold ASCII case")
	}
}

func TestADeviceResponseAtTheContractsMaximumsIsAccepted(t *testing.T) {
	l, err := startWith(t, deviceWith("86400", "3600"))
	if err != nil {
		t.Fatal(err)
	}
	if l.ExpiresIn != 24*time.Hour || l.Interval != time.Hour {
		t.Errorf("expires in %v, interval %v", l.ExpiresIn, l.Interval)
	}
}

func TestAStartAnsweredWithAnythingButA2xxFails(t *testing.T) {
	for _, r := range []reply{{status: 404}, {status: 401}, {status: 500}, {err: errors.New("no route")}} {
		doer := &loginDoer{replies: []reply{r}}
		if _, err := StartLogin(context.Background(), loginEndpoint, "x", newClock().opts(doer)); err == nil {
			t.Errorf("a start answered %+v succeeded", r)
		}
		if len(doer.requests) != 1 {
			t.Errorf("a start answered %+v made %d requests, want 1", r, len(doer.requests))
		}
	}
}

func TestAnEndpointOutsideTheTokenFormatsRulesIsRefusedBeforeAnyRequest(t *testing.T) {
	for _, endpoint := range []string{
		"http://usage.example.com",
		"http://127.0.0.1.example.com",
		"http://[::ffff:127.0.0.1]:8787",
		"ftp://usage.example.com",
		"https://usage.example.com/",
		"https://usage.example.com?",
		"https://usage.example.com#x",
		"https://user:secret@usage.example.com",
		"usage.example.com",
		"https://",
		"https://usage.example.com/a\u202eb",
		"",
	} {
		doer := &loginDoer{}
		if _, err := StartLogin(context.Background(), endpoint, "x", newClock().opts(doer)); err == nil {
			t.Errorf("endpoint %q was accepted", endpoint)
		} else if strings.Contains(err.Error(), "secret") {
			t.Errorf("endpoint %q is echoed with its password: %v", endpoint, err)
		}
		if len(doer.requests) != 0 {
			t.Errorf("endpoint %q was sent a request", endpoint)
		}
	}
}

func TestAnEndpointInsideTheTokenFormatsRulesIsAccepted(t *testing.T) {
	for _, endpoint := range []string{
		"https://usage.example.com",
		"https://usage.example.com:8443/agtk/usage",
		"http://localhost:8787",
		"http://LocalHost:8787",
		"http://127.0.0.2",
		"http://[::1]:8787",
	} {
		if err := CheckEndpoint(endpoint); err != nil {
			t.Errorf("endpoint %q: %v", endpoint, err)
		}
	}
}

func TestABidiOverrideInAMintedTokensEndpointIsEscapedInTheMismatchError(t *testing.T) {
	tok := mintToken(t, "https://elsewhere.example.com/a\u202eb")
	_, _, _, err := login(t, loginEndpoint, tokenReply(tok.String()))
	if !errors.Is(err, ErrEndpointMismatch) {
		t.Fatalf("got %v, want ErrEndpointMismatch", err)
	}
	if strings.ContainsRune(err.Error(), '\u202e') {
		t.Errorf("the error carries a raw bidi override: %q", err)
	}
}

func TestAnUnknownTokenErrorCodeNeverReachesTheError(t *testing.T) {
	const secret = "worker-secret-text"
	_, _, _, err := login(t, loginEndpoint, tokenError(secret))
	if err == nil {
		t.Fatal("an unknown error code ended no wait")
	}
	if strings.Contains(err.Error(), secret) {
		t.Errorf("the error carries the Worker's text: %v", err)
	}
}

func TestACodeThatExpiresDuringAPollIsNotWaitedOnAgain(t *testing.T) {
	c := newClock()
	polls := 0
	doer := doerFunc(func(*http.Request) (*http.Response, error) {
		polls++
		if polls == 1 {
			return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(deviceWith("10", "5")))}, nil
		}
		// The poll takes the rest of the code's lifetime.
		c.now = c.now.Add(5 * time.Second)
		return &http.Response{StatusCode: 400, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(`{"error":"authorization_pending"}`))}, nil
	})
	l, err := StartLogin(context.Background(), loginEndpoint, "x", c.opts(doer))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := l.Wait(context.Background()); !errors.Is(err, ErrLoginExpired) {
		t.Fatalf("got %v, want ErrLoginExpired", err)
	}
	if want := []time.Duration{5 * time.Second}; !reflect.DeepEqual(c.waits, want) {
		t.Errorf("waits %v, want %v: a code with no lifetime left is not waited on", c.waits, want)
	}
	if polls != 2 {
		t.Errorf("%d requests, want the start and one poll", polls)
	}
}

func TestAnAnswerExactlyAtTheBoundIsRead(t *testing.T) {
	tok := mintToken(t, loginEndpoint)
	body := fmt.Sprintf(`{"token":%q}`, tok.String())
	body += strings.Repeat(" ", maxLoginResponseBytes-len(body))
	_, _, got, err := login(t, loginEndpoint, reply{status: 200, body: body})
	if err != nil {
		t.Fatalf("an answer of exactly %d bytes: %v", maxLoginResponseBytes, err)
	}
	if got != tok.String() {
		t.Errorf("returned another token than the one minted")
	}
}

func TestADeviceResponseAtTheContractsMinimumsIsAccepted(t *testing.T) {
	l, err := startWith(t, deviceWith("2", "1"))
	if err != nil {
		t.Fatal(err)
	}
	if l.ExpiresIn != 2*time.Second || l.Interval != time.Second {
		t.Errorf("expires in %v, interval %v; want 2s, 1s", l.ExpiresIn, l.Interval)
	}
}

func TestATokenErrorThatIsRefusedCarriesNoCode(t *testing.T) {
	for _, body := range []string{`not json`, `{}`, `{"error":"invalid_grant"}`} {
		code, err := parseTokenError([]byte(body))
		if err == nil {
			t.Errorf("token error %s was accepted", body)
		}
		if code != "" {
			t.Errorf("token error %s: refused with the code %q beside it", body, code)
		}
	}
	if code, err := parseTokenError([]byte(`{"error":"slow_down"}`)); err != nil || code != errSlowDown {
		t.Errorf("slow_down: got %q, %v", code, err)
	}
}

func TestAPollAnswered599PollsAgain(t *testing.T) {
	tok := mintToken(t, loginEndpoint)
	_, _, got, err := login(t, loginEndpoint, reply{status: 599}, tokenReply(tok.String()))
	if err != nil {
		t.Fatal(err)
	}
	if got != tok.String() {
		t.Errorf("returned another token than the one minted")
	}
}

func TestAZeroRequestTimeoutIsTheDefault(t *testing.T) {
	doer := doerFunc(func(req *http.Request) (*http.Response, error) {
		deadline, ok := req.Context().Deadline()
		if !ok {
			return nil, errors.New("the request carries no deadline")
		}
		if left := time.Until(deadline); left > DefaultRequestTimeout || left < DefaultRequestTimeout-time.Second {
			return nil, fmt.Errorf("the request's deadline is %v away, want about %v", left, DefaultRequestTimeout)
		}
		return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(deviceBody))}, nil
	})
	opts := newClock().opts(doer)
	opts.RequestTimeout = 0
	if _, err := StartLogin(context.Background(), loginEndpoint, "x", opts); err != nil {
		t.Fatalf("a start under a zero request timeout: %v", err)
	}
}

func TestTextThatIsNotValidUTF8IsNotPrintable(t *testing.T) {
	if printable("WDJB\xff") {
		t.Error("printable accepts invalid UTF-8")
	}
}

func TestPagesThatDoNotParseShareNoOrigin(t *testing.T) {
	if sameOrigin("https://usage.example.com/%zz", "https://usage.example.com/%zz") {
		t.Error("sameOrigin matched two pages that do not parse")
	}
}

func TestAsciiLowerFoldsEveryASCIILetterAndNothingElse(t *testing.T) {
	if got := asciiLower("AZaz@[`{Σ"); got != "azaz@[`{Σ" {
		t.Errorf("asciiLower = %q", got)
	}
}

func TestAVerificationPageWithABracketedHostThatIsNotAnIPv6AddressIsRefused(t *testing.T) {
	for _, s := range []string{
		"https://[fe80::1%25en0]/d",
		"https://[example.com]/d",
		"https://[example.com]:8443/d",
		"https://[abc.def]/d",
		"https://[127.0.0.1]/d",
		"https://usage[1]/d",
		"https://usage.example.com]/d",
	} {
		if webURL(s) {
			t.Errorf("webURL(%q) accepted", s)
		}
	}
	if _, err := startWith(t, deviceWithPages("https://[example.com]/d", "")); err == nil {
		t.Error("a verification page on a bracketed DNS name was accepted")
	}
	for _, s := range []string{"https://[2001:db8::1]:8443/d", "https://[::ffff:192.0.2.1]/d"} {
		if !webURL(s) {
			t.Errorf("webURL(%q) refused", s)
		}
	}
}

// deviceWithCode is deviceBody with code as its device_code.
func deviceWithCode(code string) string {
	quoted, _ := json.Marshal(code)
	return `{"device_code":` + string(quoted) + `,"user_code":"U","verification_uri":"https://usage.example.com/d","expires_in":900,"interval":5}`
}

// Every poll sends the device code back, so an unbounded one makes every poll
// of the flow as large as the response it came in.
func TestADeviceCodeIsBoundedAt1024Bytes(t *testing.T) {
	l, err := parseDeviceResponse([]byte(deviceWithCode(strings.Repeat("A", 1024))))
	if err != nil {
		t.Fatalf("a 1024-byte device_code: %v", err)
	}
	if len(l.deviceCode) != 1024 {
		t.Errorf("device_code of %d bytes, want 1024", len(l.deviceCode))
	}
	if _, err := parseDeviceResponse([]byte(deviceWithCode(strings.Repeat("A", 1025)))); err == nil {
		t.Error("a 1025-byte device_code was accepted")
	}
}

// The schema's maxLength counts characters, so a device_code outside ASCII
// could pass it at up to four times the client's byte bound.
func TestADeviceCodeOutsideVisibleASCIIAndSpaceIsRefused(t *testing.T) {
	for _, code := range []string{"dév", "a\tb", "a\u007fb", strings.Repeat("é", 600)} {
		if _, err := parseDeviceResponse([]byte(deviceWithCode(code))); err == nil {
			t.Errorf("device_code %q was accepted", code)
		}
	}
	if _, err := parseDeviceResponse([]byte(deviceWithCode("a b~!"))); err != nil {
		t.Errorf("a device_code of visible ASCII and space: %v", err)
	}
}

func TestAStartAnswered400WhoseBodyStallsReturnsBeforeTheRequestTimeout(t *testing.T) {
	doer := doerFunc(func(req *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 400, Header: http.Header{}, Body: io.NopCloser(stallingBody{req.Context()})}, nil
	})
	opts := newClock().opts(doer)
	opts.RequestTimeout = time.Hour
	done := make(chan error, 1)
	go func() {
		_, err := StartLogin(context.Background(), loginEndpoint, "x", opts)
		done <- err
	}()
	select {
	case err := <-done:
		if err == nil || !strings.Contains(err.Error(), "HTTP 400") {
			t.Errorf("got %v, want a failure naming HTTP 400", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("a start's 400 body was read until the request timeout")
	}
}

func TestANullCompletePageIsRefused(t *testing.T) {
	body := `{"device_code":"d","user_code":"U","verification_uri":"https://e.com/d","verification_uri_complete":null,"expires_in":900,"interval":5}`
	if _, err := parseDeviceResponse([]byte(body)); err == nil || !strings.Contains(err.Error(), "null") {
		t.Errorf("a null verification_uri_complete: got %v, want it refused as null", err)
	}
	body = `{"device_code":"d","user_code":"U","verification_uri":"https://e.com/d","verification_uri_complete":7,"expires_in":900,"interval":5}`
	if _, err := parseDeviceResponse([]byte(body)); err == nil {
		t.Error("a verification_uri_complete that is not a string was accepted")
	}
}

// url.Parse decodes a percent-escape in a host, so a percent-encoded host
// would pass as printable ASCII and still name a non-ASCII host.
func TestAVerificationPageWithAPercentInItsAuthorityIsRefused(t *testing.T) {
	for _, s := range []string{
		"https://b%C3%BCcher.example/d",
		"https://%75sage.example.com/d",
		"https://usage.example.com:%38443/d",
	} {
		if webURL(s) {
			t.Errorf("webURL(%q) accepted", s)
		}
	}
	if s := "https://usage.example.com/a%20b?q=%41#%42"; !webURL(s) {
		t.Errorf("webURL(%q) refused: a percent-escape outside the authority is allowed", s)
	}
	if _, err := startWith(t, deviceWithPages("https://usage.example.com/d", "https://b%C3%BCcher.example/d?user_code=U")); err == nil {
		t.Error("a complete page with a percent-encoded host was accepted")
	}
}
