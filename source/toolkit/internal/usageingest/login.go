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
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/pedromvgomes/agentic-toolkit/internal/usagetoken"
)

// The device-flow routes, under the endpoint the user names.
const (
	LoginDevicePath = "/v1/login/device"
	LoginPollPath   = "/v1/login/token"
)

// LoginClientName is the client_name a device flow is started under.
const LoginClientName = "agtk"

// SlowDownIncrease is what a slow_down answer adds to the poll interval.
const SlowDownIncrease = 5 * time.Second

// The largest expires_in and interval a device response may carry, the
// login schema's maximums. A value past either is refused before it is
// converted to a time.Duration, which could otherwise overflow into a negative
// wait that polls without pausing. The interval bound also caps a Retry-After and
// the backoff after a transport error. slow_down is bounded by maxExpiresIn
// instead, so its increase always applies to an interval the device response
// was allowed to carry; no wait outlasts the code's lifetime either way.
const (
	maxExpiresIn = 24 * time.Hour
	maxInterval  = time.Hour
)

// maxDeviceCodeBytes is the longest device_code a device response may carry,
// the login schema's maxLength. Every poll sends the code back, so without a
// bound a Worker could make each poll of a day-long flow carry a body as large
// as the response it came in.
const maxDeviceCodeBytes = 1024

// deviceCodeChars is the login schema's pattern for a device_code: RFC 6749's
// VSCHAR, visible ASCII and space, so the schema's length in characters and
// the client's length in bytes are the same number.
var deviceCodeChars = regexp.MustCompile(`^[ -~]+$`)

// maxLoginResponseBytes bounds a response body the flow reads. A device
// response is at most a maxDeviceCodeBytes code and two URLs, and a token or a
// token_error a few hundred bytes. A pending answer polls again, so without a
// bound this tight a Worker padding every authorization_pending reply would
// make each poll of a day-long flow download as much as maxResponseBytes.
const maxLoginResponseBytes = 64 << 10

// errResponseTooLarge is a response body past maxLoginResponseBytes, which no
// poll repeated is expected to shrink.
var errResponseTooLarge = errors.New("the response is larger than the bound")

// The token_error codes of the contract.
const (
	errAuthorizationPending = "authorization_pending"
	errSlowDown             = "slow_down"
	errAccessDenied         = "access_denied"
	errExpiredToken         = "expired_token"
)

// The ways a device flow ends without a token, for errors.Is.
var (
	// ErrLoginDenied is an access_denied answer: the user refused the login,
	// or the Worker refused the user.
	ErrLoginDenied = errors.New("usageingest: the login was denied")
	// ErrLoginExpired is an expired_token answer, or the device code's
	// expires_in passing with no answer that ends the flow.
	ErrLoginExpired = errors.New("usageingest: the login code expired before it was approved")
	// ErrEndpointMismatch is a minted token naming an endpoint other than
	// the one the flow was started at. Such a token is never returned: it
	// would send rows to a host the user did not choose.
	ErrEndpointMismatch = errors.New("usageingest: the minted token names another endpoint than the one logged in to")
)

// LoginOptions configures a device flow. The zero LoginOptions sends over
// NewHTTPClient with the default timeout, sleeping for real.
type LoginOptions struct {
	// Doer sends the requests. Nil is NewHTTPClient().
	Doer Doer
	// RequestTimeout bounds one request. Zero or negative is
	// DefaultRequestTimeout.
	RequestTimeout time.Duration
	// Sleep waits d, returning early with ctx's error when ctx is done. Nil
	// sleeps for real.
	Sleep func(ctx context.Context, d time.Duration) error
	// Now is the clock the device code's expiry is measured on. Nil is
	// time.Now.
	Now func() time.Time
	// Hostname is the label a flow started with none is given. Nil is
	// os.Hostname.
	Hostname func() (string, error)
}

// Login is a started device flow. The user approves it at VerificationURI by
// entering UserCode; Wait polls until the flow ends.
type Login struct {
	// UserCode is what the user enters at VerificationURI.
	UserCode string
	// VerificationURI is the page the user approves the login on.
	VerificationURI string
	// VerificationURIComplete is VerificationURI with the code filled in, ""
	// when the Worker sent none.
	VerificationURIComplete string
	// ExpiresIn is how long the code may be approved for.
	ExpiresIn time.Duration
	// Interval is the wait before the first poll.
	Interval time.Duration

	endpoint   string
	deviceCode string
	deadline   time.Time
	client     loginClient
}

// loginClient makes the requests of one flow.
type loginClient struct {
	doer    Doer
	timeout time.Duration
	sleep   func(context.Context, time.Duration) error
	now     func() time.Time
}

// StartLogin checks endpoint against the token format's endpoint rules, then
// starts a device flow there under label. An empty label is the machine's
// host name, or LoginClientName when that cannot be read. The start is one
// request: a failure is returned for the caller to start again. A device
// response naming an http verification page is refused unless endpoint is
// itself http, which CheckEndpoint admits only for a loopback host: otherwise
// a remote Worker could present a plain-http service on the user's own machine
// as the login page, and the user following the link would send it a request.
// An https page, a loopback one included, is the Worker's to choose.
func StartLogin(ctx context.Context, endpoint, label string, opts LoginOptions) (*Login, error) {
	if err := CheckEndpoint(endpoint); err != nil {
		return nil, err
	}
	c := loginClient{doer: opts.Doer, timeout: opts.RequestTimeout, sleep: opts.Sleep, now: opts.Now}
	if c.doer == nil {
		c.doer = NewHTTPClient()
	}
	if c.timeout <= 0 {
		c.timeout = DefaultRequestTimeout
	}
	if c.sleep == nil {
		c.sleep = sleep
	}
	if c.now == nil {
		c.now = time.Now
	}
	if label == "" {
		label = defaultLabel(opts.Hostname)
	}
	reqBody, err := json.Marshal(map[string]string{"client_name": LoginClientName, "label": label})
	if err != nil {
		return nil, fmt.Errorf("usageingest: marshal the device request: %w", err)
	}
	status, _, respBody, err := c.post(ctx, endpoint+LoginDevicePath, reqBody, false)
	if status == 0 {
		return nil, fmt.Errorf("usageingest: start the login: %w", err)
	}
	if classify(status) != classAnswer {
		return nil, statusError("start the login", endpoint+LoginDevicePath, status)
	}
	if err != nil {
		return nil, fmt.Errorf("usageingest: start the login: HTTP %d: %w", status, err)
	}
	l, err := parseDeviceResponse(respBody)
	if err != nil {
		return nil, fmt.Errorf("usageingest: start the login: HTTP %d is not a device response: %w", status, err)
	}
	if err := pagesFitEndpoint(l, endpoint); err != nil {
		return nil, fmt.Errorf("usageingest: start the login: %w", err)
	}
	l.endpoint = endpoint
	l.client = c
	l.deadline = c.now().Add(l.ExpiresIn)
	return l, nil
}

// Wait polls the token route until the flow ends, and returns the minted
// token once it parses and names the endpoint the flow was started at. Every
// poll is preceded by the polling interval, which only a slow_down answer
// changes, lengthening it by SlowDownIncrease. A 429's Retry-After, honoured
// past MaxRetryAfter up to maxInterval, and a transport error, which doubles
// the wait just made up to maxInterval, lengthen the next wait only: once it
// is made, polling returns to the interval, so consecutive transport errors
// keep doubling while a rate limit or a failure does not slow every later
// poll. No wait outlasts the code's ExpiresIn, and a code that has expired by
// the end of a wait is not polled. authorization_pending polls again;
// access_denied is ErrLoginDenied; expired_token, or the code's ExpiresIn
// passing, is ErrLoginExpired; a token naming another endpoint is
// ErrEndpointMismatch. A poll still in flight when the code expires is cut
// off and is ErrLoginExpired. A transport error, a body that fails to read,
// a 429 or a 5xx polls again, up to DefaultAttempts in a row. ctx ending
// stops the wait with its error.
func (l *Login) Wait(ctx context.Context) (usagetoken.Token, error) {
	interval := min(l.Interval, maxExpiresIn)
	// nextWait lengthens the next wait alone; zero waits the interval.
	var nextWait time.Duration
	failures := 0
	tokenURL := l.endpoint + LoginPollPath
	reqBody, err := json.Marshal(map[string]string{"device_code": l.deviceCode})
	if err != nil {
		return usagetoken.Token{}, fmt.Errorf("usageingest: marshal the token request: %w", err)
	}
	for {
		remaining := l.deadline.Sub(l.client.now())
		if remaining <= 0 {
			return usagetoken.Token{}, ErrLoginExpired
		}
		wait := max(interval, nextWait)
		nextWait = 0
		if err := l.client.sleep(ctx, min(wait, remaining)); err != nil {
			return usagetoken.Token{}, fmt.Errorf("usageingest: waiting for the login: %w", err)
		}
		if err := ctx.Err(); err != nil {
			return usagetoken.Token{}, fmt.Errorf("usageingest: waiting for the login: %w", err)
		}
		if !l.client.now().Before(l.deadline) {
			return usagetoken.Token{}, ErrLoginExpired
		}
		pollCtx, cancel := context.WithTimeout(ctx, l.deadline.Sub(l.client.now()))
		status, header, respBody, err := l.client.post(pollCtx, tokenURL, reqBody, true)
		expired := pollCtx.Err() != nil && ctx.Err() == nil
		cancel()
		if err != nil && expired {
			return usagetoken.Token{}, ErrLoginExpired
		}
		var transient error
		switch {
		case status == 0:
			if ctxErr := ctx.Err(); ctxErr != nil {
				return usagetoken.Token{}, fmt.Errorf("usageingest: waiting for the login: %w", ctxErr)
			}
			transient = fmt.Errorf("request failed: %w", err)
			nextWait = min(wait*2, maxInterval)
		case classify(status) == classAnswer:
			if err != nil {
				if errors.Is(err, errResponseTooLarge) {
					return usagetoken.Token{}, fmt.Errorf("usageingest: poll the login: HTTP %d: %w", status, err)
				}
				transient = fmt.Errorf("HTTP %d: %w", status, err)
				break
			}
			return l.minted(respBody, status)
		case status == http.StatusBadRequest:
			if err != nil {
				if errors.Is(err, errResponseTooLarge) {
					return usagetoken.Token{}, fmt.Errorf("usageingest: poll the login: HTTP %d: %w", status, err)
				}
				transient = fmt.Errorf("HTTP %d: %w", status, err)
				break
			}
			code, perr := parseTokenError(respBody)
			if perr != nil {
				return usagetoken.Token{}, fmt.Errorf("usageingest: poll the login: HTTP %d is not a token error: %w", status, perr)
			}
			switch code {
			case errAuthorizationPending:
			case errSlowDown:
				interval = min(interval+SlowDownIncrease, maxExpiresIn)
			case errAccessDenied:
				return usagetoken.Token{}, ErrLoginDenied
			case errExpiredToken:
				return usagetoken.Token{}, ErrLoginExpired
			}
			failures = 0
			continue
		case status == http.StatusTooManyRequests:
			transient = fmt.Errorf("HTTP %d: rate limited", status)
			if after, ok := retryAfterWithin(header.Get("Retry-After"), l.client.now(), maxInterval); ok {
				nextWait = after
			}
		case status >= 500 && status <= 599:
			transient = fmt.Errorf("HTTP %d", status)
		default:
			return usagetoken.Token{}, statusError("poll the login", tokenURL, status)
		}
		failures++
		if failures >= DefaultAttempts {
			return usagetoken.Token{}, fmt.Errorf("usageingest: poll the login: %w (attempt %d of %d)", transient, failures, DefaultAttempts)
		}
	}
}

// minted parses a token_response and checks the token against the endpoint
// the flow was started at. Neither error carries the token's text.
func (l *Login) minted(data []byte, status int) (usagetoken.Token, error) {
	var doc struct {
		Token *string `json:"token"`
	}
	if err := json.Unmarshal(data, &doc); err != nil || doc.Token == nil {
		return usagetoken.Token{}, fmt.Errorf("usageingest: poll the login: HTTP %d carries no token", status)
	}
	tok, err := usagetoken.Parse(*doc.Token)
	if err != nil {
		return usagetoken.Token{}, fmt.Errorf("usageingest: the login returned a token that does not parse: %w", err)
	}
	if !usagetoken.SameEndpoint(tok.Endpoint(), l.endpoint) {
		return usagetoken.Token{}, fmt.Errorf("%w: logged in to %q, the token names %q", ErrEndpointMismatch, l.endpoint, tok.Endpoint())
	}
	return tok, nil
}

// pagesFitEndpoint refuses a verification page served over http when endpoint
// is not http. Both pages have passed webURL, so an http page starts with the
// lower-case "http:" and its host is loopback. An https page passes whatever
// its host, loopback included.
func pagesFitEndpoint(l *Login, endpoint string) error {
	u, err := url.Parse(endpoint)
	if err != nil {
		return err
	}
	if strings.EqualFold(u.Scheme, "http") {
		return nil
	}
	for _, p := range [][2]string{{"verification_uri", l.VerificationURI}, {"verification_uri_complete", l.VerificationURIComplete}} {
		if strings.HasPrefix(p[1], "http:") {
			return fmt.Errorf("%s is an http page on this machine, and the endpoint is not http", p[0])
		}
	}
	return nil
}

// statusError names a status the flow cannot continue past: a 404 or 405 is
// an endpoint with no login routes, a 401 or 403 a Worker refusing the
// client, and any other one the contract does not name.
func statusError(doing, at string, status int) error {
	switch classify(status) {
	case classMisconfigured:
		return fmt.Errorf("usageingest: %s: %s answered HTTP %d: the endpoint is wrong", doing, at, status)
	case classAuth:
		return fmt.Errorf("usageingest: %s: %s refused the login (HTTP %d)", doing, at, status)
	}
	return fmt.Errorf("usageingest: %s: %s answered HTTP %d", doing, at, status)
}

// post makes one JSON request under the request timeout, as Sender.post does,
// without an Authorization header: no route of the flow takes a credential.
// The body is read only for a 2xx, or for a 400 when readBadRequest is set:
// the token route answers a pending poll with a 400 token_error, while the
// device route's 400 is a failure reported by its status alone. Any other
// status returns with a nil body, closed unread, so a 429, a 5xx or a device
// route's 400 whose body stalls does not hold the flow until the request
// timeout. A body past maxLoginResponseBytes is errResponseTooLarge; any other
// error beside a non-zero status is a body that failed to read.
func (c loginClient) post(ctx context.Context, to string, payload []byte, readBadRequest bool) (int, http.Header, []byte, error) {
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, to, bytes.NewReader(payload))
	if err != nil {
		return 0, nil, nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	resp, err := c.doer.Do(req)
	if err != nil {
		return 0, nil, nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if classify(resp.StatusCode) != classAnswer && (!readBadRequest || resp.StatusCode != http.StatusBadRequest) {
		return resp.StatusCode, resp.Header, nil, nil
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxLoginResponseBytes+1))
	if err != nil {
		return resp.StatusCode, resp.Header, nil, fmt.Errorf("read response: %w", err)
	}
	if len(data) > maxLoginResponseBytes {
		return resp.StatusCode, resp.Header, nil, errResponseTooLarge
	}
	return resp.StatusCode, resp.Header, data, nil
}

// deviceDoc is a device_response as decoded, every required field a pointer
// or raw value so a missing one is told apart from a zero one.
type deviceDoc struct {
	DeviceCode              *string         `json:"device_code"`
	UserCode                *string         `json:"user_code"`
	VerificationURI         *string         `json:"verification_uri"`
	VerificationURIComplete json.RawMessage `json:"verification_uri_complete"`
	ExpiresIn               json.RawMessage `json:"expires_in"`
	Interval                json.RawMessage `json:"interval"`
}

// parseDeviceResponse checks a device_response against the login schema. A
// device_code past maxDeviceCodeBytes, or holding a byte outside the schema's
// VSCHAR pattern, is refused. The user code and both URIs are shown on the
// user's terminal, so a user code holding a control character is refused, and
// a URI must pass webURL. verification_uri_complete is presented as
// the verification page with the code filled in, so it must share
// verification_uri's scheme and host, port included; otherwise a Worker could
// pair a genuine page with a link to anywhere. The schema cannot relate two
// fields, so this check is the client's alone. An absent
// verification_uri_complete is omitted; null is refused, as the schema types
// it a string. expires_in above maxExpiresIn and interval above maxInterval are
// refused before either is converted to a time.Duration. An interval not
// shorter than expires_in is refused too: the first wait would last until the
// code expires, so the user would be shown a code that is never polled. The
// schema cannot relate the two either.
func parseDeviceResponse(data []byte) (*Login, error) {
	var doc deviceDoc
	if err := json.Unmarshal(data, &doc); err != nil {
		return nil, err
	}
	if doc.DeviceCode == nil || *doc.DeviceCode == "" {
		return nil, errors.New("device_code is missing or empty")
	}
	if len(*doc.DeviceCode) > maxDeviceCodeBytes {
		return nil, fmt.Errorf("device_code is longer than the contract's maximum of %d bytes", maxDeviceCodeBytes)
	}
	if !deviceCodeChars.MatchString(*doc.DeviceCode) {
		return nil, errors.New("device_code holds a character outside visible ASCII and space")
	}
	if doc.UserCode == nil || *doc.UserCode == "" || !printable(*doc.UserCode) {
		return nil, errors.New("user_code is missing, empty or not printable")
	}
	if doc.VerificationURI == nil || !webURL(*doc.VerificationURI) {
		return nil, errors.New("verification_uri is missing or not an https URL, or http to a loopback host")
	}
	complete := ""
	if len(doc.VerificationURIComplete) > 0 {
		if string(doc.VerificationURIComplete) == "null" {
			return nil, errors.New("verification_uri_complete is null; omit it instead")
		}
		if err := json.Unmarshal(doc.VerificationURIComplete, &complete); err != nil {
			return nil, errors.New("verification_uri_complete is not a string")
		}
		if !webURL(complete) {
			return nil, errors.New("verification_uri_complete is not an https URL, or http to a loopback host")
		}
		if !sameOrigin(*doc.VerificationURI, complete) {
			return nil, errors.New("verification_uri_complete does not share verification_uri's scheme and host")
		}
	}
	expires, ok := integral(doc.ExpiresIn)
	if !ok || expires < 1 {
		return nil, errors.New("expires_in is missing or not a positive integer")
	}
	if expires > int(maxExpiresIn/time.Second) {
		return nil, fmt.Errorf("expires_in is above the contract's maximum of %d seconds", int(maxExpiresIn/time.Second))
	}
	interval, ok := integral(doc.Interval)
	if !ok || interval < 1 {
		return nil, errors.New("interval is missing or not a positive integer")
	}
	if interval > int(maxInterval/time.Second) {
		return nil, fmt.Errorf("interval is above the contract's maximum of %d seconds", int(maxInterval/time.Second))
	}
	if interval >= expires {
		return nil, errors.New("interval must be shorter than expires_in, or no poll is made before the code expires")
	}
	return &Login{
		UserCode:                *doc.UserCode,
		VerificationURI:         *doc.VerificationURI,
		VerificationURIComplete: complete,
		ExpiresIn:               time.Duration(expires) * time.Second,
		Interval:                time.Duration(interval) * time.Second,
		deviceCode:              *doc.DeviceCode,
	}, nil
}

// parseTokenError reads the error code of a token_error, which must be one
// the contract names.
func parseTokenError(data []byte) (string, error) {
	var doc struct {
		Error *string `json:"error"`
	}
	if err := json.Unmarshal(data, &doc); err != nil {
		return "", err
	}
	if doc.Error == nil {
		return "", errors.New("error is missing")
	}
	switch *doc.Error {
	case errAuthorizationPending, errSlowDown, errAccessDenied, errExpiredToken:
		return *doc.Error, nil
	}
	return "", errors.New("the error code is not one the contract names")
}

// CheckEndpoint applies the token format's endpoint rules to an endpoint a
// user names: an https URL, or http when the host is loopback, with a host and
// no userinfo, query, fragment or trailing '/'. The endpoint is not echoed in
// the error, since userinfo in it may hold a password. An endpoint holding a
// control or format character is refused, so one that passes is safe to print.
func CheckEndpoint(endpoint string) error {
	if !printable(endpoint) {
		return errors.New("usageingest: the endpoint holds a control or format character")
	}
	if strings.ContainsAny(endpoint, "?#") {
		return errors.New("usageingest: the endpoint has a query or fragment")
	}
	if strings.HasSuffix(endpoint, "/") {
		return errors.New("usageingest: the endpoint ends in '/'")
	}
	u, err := url.Parse(endpoint)
	if err != nil || u.Opaque != "" || u.Hostname() == "" {
		return errors.New("usageingest: the endpoint is not an absolute URL with a host")
	}
	if u.User != nil {
		return errors.New("usageingest: the endpoint carries userinfo")
	}
	switch strings.ToLower(u.Scheme) {
	case "https":
		return nil
	case "http":
		if loopbackHost(u.Hostname()) {
			return nil
		}
		return errors.New("usageingest: the endpoint is http to a host that is not loopback; use https")
	}
	return errors.New("usageingest: the endpoint's scheme is not https")
}

// loopbackHost reports whether host is localhost, an IPv4 address in
// 127.0.0.0/8, or ::1, as the token format admits for http. An IPv4-mapped
// IPv6 address is not.
func loopbackHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	if ip == nil {
		return false
	}
	if strings.Contains(host, ":") {
		return ip.Equal(net.IPv6loopback)
	}
	return ip.IsLoopback()
}

// The login schema's two patterns for a verification page, which webURL
// applies as written, the origin pattern split by scheme: every byte printable
// ASCII and no space, and after the scheme an authority that for https holds
// no userinfo and no '%', and '[' and ']' only around an IPv6 address, and for http is localhost, [::1] or 127.a.b.c with each octet
// at most 255 and no leading zero.
var (
	webURLChars     = regexp.MustCompile(`^[!-~]+$`)
	webURLHTTPSRest = regexp.MustCompile(`^//([^/?#@:%\[\]][^/?#@%\[\]]*|\[[0-9a-fA-F.]*:[0-9a-fA-F:.]*\](:[0-9]*)?)([/?#]|$)`)
	webURLHTTPRest  = regexp.MustCompile(`^//(localhost|127\.(25[0-5]|2[0-4][0-9]|1[0-9]{2}|[1-9]?[0-9])\.(25[0-5]|2[0-4][0-9]|1[0-9]{2}|[1-9]?[0-9])\.(25[0-5]|2[0-4][0-9]|1[0-9]{2}|[1-9]?[0-9])|\[::1\])(:[0-9]+)?([/?#]|$)`)
)

// webURL reports whether s is a verification page the login schema admits:
// https, or http when the host is loopback, as CheckEndpoint requires of the
// endpoint, since a page served over plaintext from a remote host can be
// rewritten on the way to the user. The scheme and a loopback host are matched
// on the raw string, lower-case and spelled one way only, so the client and
// the schema accept the same strings. A URL holding any byte outside printable
// ASCII is refused, which keeps control characters off the terminal and makes
// an internationalised host arrive as punycode, where two spellings of one
// name cannot differ. A '%' in the authority is refused for the same reason:
// url.Parse decodes a percent-escape in a host, so https://b%C3%BCcher.example/
// would pass as printable ASCII and name a non-ASCII host; it also refuses an
// IPv6 zone. A '%' in the path, query or fragment is allowed. Userinfo is
// refused: https://trusted.example@other.example/ reads as the trusted host and
// opens the other one. A bracketed host must be an IPv6 address:
// https://[example.com]/ would otherwise be shown as a page whose host reads as
// a DNS name.
func webURL(s string) bool {
	if !webURLChars.MatchString(s) {
		return false
	}
	scheme, rest, _ := strings.Cut(s, ":")
	switch scheme {
	case "https":
		if !webURLHTTPSRest.MatchString(rest) {
			return false
		}
	case "http":
		if !webURLHTTPRest.MatchString(rest) {
			return false
		}
	default:
		return false
	}
	u, err := url.Parse(s)
	if err != nil || u.Opaque != "" || u.User != nil || u.Hostname() == "" {
		return false
	}
	host := u.Hostname()
	// A host holding ':' is bracketed, and format uri requires an IPv6
	// address there.
	if strings.Contains(host, ":") && net.ParseIP(host) == nil {
		return false
	}
	if strings.HasPrefix(u.Host, "[") && !strings.Contains(host, ":") {
		return false
	}
	if u.Scheme == "http" && host != "localhost" && net.ParseIP(host) == nil {
		return false
	}
	return true
}

// sameOrigin reports whether a and b, both already accepted by webURL, have
// the same scheme and the same host and port, ASCII letters compared
// case-insensitively and nothing else folded. A port written in one and left
// implicit in the other is a different origin.
func sameOrigin(a, b string) bool {
	ua, errA := url.Parse(a)
	ub, errB := url.Parse(b)
	if errA != nil || errB != nil {
		return false
	}
	return asciiLower(ua.Scheme) == asciiLower(ub.Scheme) && asciiLower(ua.Host) == asciiLower(ub.Host)
}

// asciiLower lower-cases the ASCII letters of s and leaves every other byte
// as it is.
func asciiLower(s string) string {
	b := []byte(s)
	for i, c := range b {
		if 'A' <= c && c <= 'Z' {
			b[i] = c + ('a' - 'A')
		}
	}
	return string(b)
}

// printable reports whether s is valid UTF-8 holding no control or format
// character, so showing it on a terminal cannot move the cursor, rewrite what
// is already shown or reorder the text around it.
func printable(s string) bool {
	if !utf8.ValidString(s) {
		return false
	}
	for _, r := range s {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return false
		}
	}
	return true
}

// defaultLabel is what hostname returns, os.Hostname when it is nil, or
// LoginClientName when that fails or is blank: the contract requires a label.
func defaultLabel(hostname func() (string, error)) string {
	if hostname == nil {
		hostname = os.Hostname
	}
	if h, err := hostname(); err == nil && strings.TrimSpace(h) != "" {
		return h
	}
	return LoginClientName
}
