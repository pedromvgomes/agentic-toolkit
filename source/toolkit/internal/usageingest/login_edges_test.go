package usageingest

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestADeviceResponseLargerThanTheBoundFailsTheStart(t *testing.T) {
	doer := &loginDoer{replies: []reply{{status: 200, body: strings.Repeat(" ", maxLoginResponseBytes+1)}}}
	_, err := StartLogin(context.Background(), loginEndpoint, "x", newClock().opts(doer))
	if !errors.Is(err, errResponseTooLarge) {
		t.Fatalf("got %v, want errResponseTooLarge", err)
	}
	if !strings.Contains(err.Error(), "HTTP 200") {
		t.Errorf("the error %q does not name the status", err)
	}
	if len(doer.requests) != 1 {
		t.Errorf("%d requests, want the start alone", len(doer.requests))
	}
}

func TestADeviceResponseThatIsNotJSONIsRefused(t *testing.T) {
	_, err := startWith(t, "not json")
	if err == nil || !strings.Contains(err.Error(), "is not a device response") {
		t.Fatalf("got %v, want the response refused as no device response", err)
	}
}

func TestAVerificationPageTheURLParserRejectsIsRefused(t *testing.T) {
	for _, page := range []string{"https://usage.example.com:port/d", "https://[1:2]/d"} {
		if _, err := startWith(t, deviceWithPages(page, "")); err == nil {
			t.Errorf("verification page %q was accepted", page)
		}
	}
}

func TestAContextEndedByTheEndOfAWaitStopsTheFlowBeforeItPolls(t *testing.T) {
	c := newClock()
	doer := &loginDoer{replies: []reply{{status: 200, body: deviceBody}}}
	l, err := StartLogin(context.Background(), loginEndpoint, "x", c.opts(doer))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	l.client.sleep = func(context.Context, time.Duration) error {
		cancel()
		return nil
	}
	if _, err := l.Wait(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v, want context.Canceled", err)
	}
	if len(doer.requests) != 1 {
		t.Errorf("%d requests, want the start and no poll", len(doer.requests))
	}
}

func TestAContextEndedDuringAPollStopsTheFlowWithItsErrorAndNotAsExpired(t *testing.T) {
	c := newClock()
	ctx, cancel := context.WithCancel(context.Background())
	polls := 0
	doer := doerFunc(func(req *http.Request) (*http.Response, error) {
		polls++
		cancel()
		return nil, req.Context().Err()
	})
	start := &loginDoer{replies: []reply{{status: 200, body: deviceBody}}}
	l, err := StartLogin(context.Background(), loginEndpoint, "x", c.opts(start))
	if err != nil {
		t.Fatal(err)
	}
	l.client.doer = doer
	_, err = l.Wait(ctx)
	if !errors.Is(err, context.Canceled) || errors.Is(err, ErrLoginExpired) {
		t.Fatalf("got %v, want context.Canceled", err)
	}
	if polls != 1 {
		t.Errorf("%d polls, want 1", polls)
	}
}

func TestAnEndpointThatDoesNotParseFitsNoVerificationPage(t *testing.T) {
	l := &Login{VerificationURI: "https://usage.example.com/d"}
	if err := pagesFitEndpoint(l, "https://[::1"); err == nil {
		t.Error("a verification page fit an endpoint that does not parse")
	}
}

func TestARequestToAURLThatDoesNotParseIsNeverSent(t *testing.T) {
	sent := false
	c := loginClient{
		doer: doerFunc(func(*http.Request) (*http.Response, error) {
			sent = true
			return nil, errors.New("unexpected request")
		}),
		timeout: time.Second,
	}
	status, header, body, err := c.post(context.Background(), "https://[::1"+LoginDevicePath, []byte("{}"), false)
	if err == nil || status != 0 || header != nil || body != nil {
		t.Errorf("post = (%d, %v, %q, %v), want status 0 and an error", status, header, body, err)
	}
	if sent {
		t.Error("a request to a URL that does not parse was sent")
	}
}
