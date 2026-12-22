package usageingest

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/pedromvgomes/agentic-toolkit/internal/usagerow"
	"github.com/pedromvgomes/agentic-toolkit/internal/usagestate"
	"github.com/pedromvgomes/agentic-toolkit/internal/usagetoken"
)

// Retry and timeout bounds.
const (
	// DefaultRequestTimeout bounds one request, its response included, when
	// Options sets none.
	DefaultRequestTimeout = 10 * time.Second
	// DefaultAttempts is how many times one request is made before the run
	// gives up on it.
	DefaultAttempts = 4
	// baseBackoff is the wait before the second attempt; each later wait
	// doubles it. The wait is jittered to between half of it and all of it.
	baseBackoff = time.Second
)

// IngestPath is the route a batch is posted to, under the token's endpoint.
const IngestPath = "/v1/ingest"

// maxResponseBytes bounds the response body read. A 2xx body larger than this
// is not an answer.
const maxResponseBytes = 1 << 20

// maxReasonBytes bounds a rejection reason as it is returned.
const maxReasonBytes = 256

// redacted replaces the token's text, and its secret on its own, wherever
// either appears in an error or a reason.
const redacted = "[REDACTED]"

// Doer sends one HTTP request. *http.Client satisfies it.
type Doer interface {
	Do(*http.Request) (*http.Response, error)
}

// NewHTTPClient returns the Doer the sender uses when given none. It follows
// no redirect, so the token is never carried to a host other than the
// endpoint it names; a redirect is a status the contract does not name, and
// is retried as a failure. It sends a plain http request to its host directly,
// never through a proxy: a token admits http only for a loopback endpoint, and
// the environment's proxy exemption matches only the exact spelling
// "localhost", so an endpoint such as http://LocalHost:8787 would otherwise
// carry the bearer token in cleartext through HTTP_PROXY. A plain http
// request is sent only over a connection whose remote address is loopback: a
// token admits the name localhost without resolving it, and a resolver that
// maps it elsewhere would otherwise receive the bearer token in cleartext.
func NewHTTPClient() *http.Client {
	return newHTTPClient(newDialer().DialContext)
}

// newDialer is the dialer every connection to the endpoint is opened with.
func newDialer() *net.Dialer {
	return &net.Dialer{Timeout: 30 * time.Second, KeepAlive: 30 * time.Second}
}

// dialFunc opens a connection, as net.Dialer.DialContext does.
type dialFunc func(ctx context.Context, network, addr string) (net.Conn, error)

// newHTTPClient is NewHTTPClient with plain http connections opened by dial.
func newHTTPClient(dial dialFunc) *http.Client {
	t := &http.Transport{}
	if def, ok := http.DefaultTransport.(*http.Transport); ok {
		t = def.Clone()
	}
	t.Proxy = directForPlainHTTP(http.ProxyFromEnvironment)
	plain := t.Clone()
	plain.DialContext = loopbackOnly(dial)
	return &http.Client{
		Transport:     &bySchemeTransport{plain: plain, other: t},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

// bySchemeTransport sends a plain http request through plain and any other
// through other. The two keep separate connection pools, so a connection
// plain refused is never reused by other, nor the reverse.
type bySchemeTransport struct {
	plain, other *http.Transport
}

func (b *bySchemeTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.URL != nil && strings.EqualFold(r.URL.Scheme, "http") {
		return b.plain.RoundTrip(r)
	}
	return b.other.RoundTrip(r)
}

// loopbackOnly returns a dial function that opens a connection with dial and
// closes it, unused, unless its remote address is a loopback IP. The address
// checked is the one connected to, after the name was resolved.
func loopbackOnly(dial dialFunc) dialFunc {
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		conn, err := dial(ctx, network, addr)
		if err != nil {
			return nil, err
		}
		if !loopbackAddr(conn.RemoteAddr()) {
			remote := conn.RemoteAddr()
			_ = conn.Close()
			return nil, fmt.Errorf("refusing a plain http connection to %s: %v is not a loopback address", addr, remote)
		}
		return conn, nil
	}
}

func loopbackAddr(a net.Addr) bool {
	var ip net.IP
	switch a := a.(type) {
	case *net.TCPAddr:
		ip = a.IP
	case nil:
		return false
	default:
		host, _, err := net.SplitHostPort(a.String())
		if err != nil {
			return false
		}
		ip = net.ParseIP(host)
	}
	return ip != nil && ip.IsLoopback()
}

// directForPlainHTTP returns a proxy function that sends an http request
// directly and asks next for the proxy of any other.
func directForPlainHTTP(next func(*http.Request) (*url.URL, error)) func(*http.Request) (*url.URL, error) {
	return func(r *http.Request) (*url.URL, error) {
		if r.URL != nil && strings.EqualFold(r.URL.Scheme, "http") {
			return nil, nil
		}
		return next(r)
	}
}

// Options configures a Sender. The zero Options sends over NewHTTPClient
// with the default timeout and attempts, sleeping for real.
type Options struct {
	// Doer sends the requests. Nil is NewHTTPClient().
	Doer Doer
	// RequestTimeout bounds one request. Zero or negative is
	// DefaultRequestTimeout.
	RequestTimeout time.Duration
	// Sleep waits d, returning early with ctx's error when ctx is done. Nil
	// sleeps for real.
	Sleep func(ctx context.Context, d time.Duration) error
	// Rand returns a number in [0, 1) the backoff is jittered by. Nil draws
	// from crypto/rand, and is 0 (no jitter) when that cannot be read.
	Rand func() float64
	// Now is the time an HTTP-date Retry-After is measured from. Nil is
	// time.Now.
	Now func() time.Time
}

// Sender posts rows to the endpoint a token names.
type Sender struct {
	token    usagetoken.Token
	url      string
	doer     Doer
	timeout  time.Duration
	attempts int
	sleep    func(context.Context, time.Duration) error
	rand     func() float64
	now      func() time.Time
}

// Destination is the destination s's token names, as
// usagetoken.Token.Destination gives it. It is not secret.
func (s *Sender) Destination() string { return s.token.Destination() }

// KeyID is the key id of s's token. It is not secret.
func (s *Sender) KeyID() string { return s.token.KeyID() }

// NewSender returns a Sender for token, which must not be the zero Token.
func NewSender(token usagetoken.Token, opts Options) (*Sender, error) {
	if token.IsZero() {
		return nil, errors.New("usageingest: no ingest token")
	}
	s := &Sender{
		token:    token,
		url:      token.Endpoint() + IngestPath,
		doer:     opts.Doer,
		timeout:  opts.RequestTimeout,
		attempts: DefaultAttempts,
		sleep:    opts.Sleep,
		rand:     opts.Rand,
		now:      opts.Now,
	}
	if s.doer == nil {
		s.doer = NewHTTPClient()
	}
	if s.timeout <= 0 {
		s.timeout = DefaultRequestTimeout
	}
	if s.sleep == nil {
		s.sleep = sleep
	}
	if s.rand == nil {
		s.rand = func() float64 { return randomFloat(rand.Reader) }
	}
	if s.now == nil {
		s.now = time.Now
	}
	return s, nil
}

// Kind says why a send stopped.
type Kind int

const (
	// KindFailed is a transport error, a 5xx, a 429 or a status the contract
	// does not name on the last attempt, or a context that ended. The batch
	// is kept.
	KindFailed Kind = iota + 1
	// KindInvalidAnswer is a 2xx whose body is not a response, or whose
	// counts do not add up to the rows sent, on the last attempt. The batch
	// is kept.
	KindInvalidAnswer
	// KindAuth is a 401 or 403: the token is unknown, revoked or not
	// allowed. The batch is kept.
	KindAuth
	// KindMisconfigured is a 404 or 405: the endpoint is wrong. The batch is
	// kept.
	KindMisconfigured
)

// Error is the error a send stops with. Its text never carries the token.
type Error struct {
	Kind Kind
	// Status is the last HTTP status, 0 when the last attempt got none.
	Status int
	// Token is the revoked state a 401 body reported, nil when it carried
	// none.
	Token *TokenState
	msg   string
}

func (e *Error) Error() string { return e.msg }

// Result is what a send was answered with.
type Result struct {
	// Accepted is how many rows the endpoint stored or had already stored.
	Accepted int
	// Rejected are the rows acknowledged without being stored, each reason
	// truncated and stripped of the token.
	Rejected []Rejection
	// Token is the token state the last answer reported, nil when no request
	// was answered.
	Token *TokenState

	// refusalSplits counts the halvings a 400 or 422 caused in this Send.
	refusalSplits int
}

// maxRefusalSplits caps the halvings a 400 or 422 may cause in one Send.
const maxRefusalSplits = 32

// ReasonInvalid is the reason a row breaking a per-row constraint of the
// schema is rejected under. One such row fails the whole request it is posted
// in, so it is rejected before it is sent.
const ReasonInvalid = "invalid row"

// ReasonTooLarge is the reason a row whose encoding alone does not fit in a
// request of MaxBodyBytes is rejected under. It is rejected before it is sent:
// a body over the bound may be dropped by a gateway, which the sender could
// only retry.
const ReasonTooLarge = "row too large"

// environments are the monitoring_environment values the contract admits.
var environments = map[string]bool{"LOCAL": true, "GHA": true, "CLAUDE_CLOUD": true, "AGENTIC_FACTORY": true}

// validRow reports whether r meets the schema's per-row constraints: a
// non-empty request_id, session_id and harness, a known
// monitoring_environment, and non-negative counts.
func validRow(r usagerow.Row) bool {
	if r.RequestID == "" || r.SessionID == "" || r.Harness == "" || !environments[r.MonitoringEnvironment] {
		return false
	}
	for _, n := range []int64{r.InputTokens, r.OutputTokens, r.CacheReadTokens, r.CacheWriteTokens} {
		if n < 0 {
			return false
		}
	}
	return true
}

// Send posts rows, split into requests within MaxRows and MaxBodyBytes, and
// returns once every request is answered. A row with no timestamp is not sent
// and is rejected with ReasonNoTimestamp, and a row breaking a per-row
// constraint of the schema is rejected with ReasonInvalid, and a row too large
// for a request of its own with ReasonTooLarge; when no row is
// left, nothing is sent. On an error no part of rows may be acknowledged: rows
// already stored are stored again when re-sent, which the endpoint counts once.
// The Result returned with an error counts only the requests ingest answered
// before it, so a caller can tell the rows ingest saw from those it did not.
func (s *Sender) Send(ctx context.Context, rows []usagerow.Row) (Result, error) {
	var res Result
	encoded := make([]encodedRow, 0, len(rows))
	for _, r := range rows {
		if !validRow(r) {
			res.Rejected = append(res.Rejected, Rejection{RequestID: r.RequestID, Reason: ReasonInvalid})
			continue
		}
		if r.Timestamp.IsZero() {
			res.Rejected = append(res.Rejected, Rejection{RequestID: r.RequestID, Reason: ReasonNoTimestamp})
			continue
		}
		raw, err := encodeRow(r)
		if err != nil {
			return Result{}, fmt.Errorf("usageingest: marshal row: %w", err)
		}
		if len(bodyPrefix)+len(raw)+len(bodySuffix) > MaxBodyBytes {
			res.Rejected = append(res.Rejected, Rejection{RequestID: r.RequestID, Reason: ReasonTooLarge})
			continue
		}
		encoded = append(encoded, encodedRow{requestID: r.RequestID, json: raw})
	}
	for _, part := range split(encoded) {
		if err := s.sendPart(ctx, part, &res); err != nil {
			return Result{Token: res.Token, Accepted: res.Accepted, Rejected: res.Rejected}, err
		}
	}
	return res, nil
}

// Probe posts a batch of zero rows, which proves the endpoint is reachable and
// the token accepted and stores nothing, and returns the token's state.
func (s *Sender) Probe(ctx context.Context) (TokenState, error) {
	var res Result
	if err := s.sendPart(ctx, nil, &res); err != nil {
		return TokenState{}, err
	}
	return *res.Token, nil
}

// Flush sends each batch in turn and calls ack with the batch and its
// rejections once every request of it is answered. ack is the only place a
// batch's rejections are handed out, so a batch that is retried later never
// has them recorded twice. Flush stops at the first batch that fails, or the
// first error ack returns, leaving that batch and every later one
// unacknowledged.
func (s *Sender) Flush(ctx context.Context, batches []usagestate.Batch, ack func(usagestate.Batch, []Rejection) error) (FlushResult, error) {
	var fr FlushResult
	for _, b := range batches {
		res, err := s.Send(ctx, b.Rows)
		if res.Token != nil {
			fr.Token = res.Token
		}
		if err != nil {
			return fr, err
		}
		if err := ack(b, res.Rejected); err != nil {
			return fr, err
		}
		fr.Acked++
		fr.Accepted += res.Accepted
		fr.Rejected += len(res.Rejected)
	}
	return fr, nil
}

// FlushResult counts what a Flush acknowledged.
type FlushResult struct {
	// Acked is how many batches were acknowledged.
	Acked int
	// Accepted and Rejected count the rows of the acknowledged batches.
	Accepted int
	Rejected int
	// Token is the token state the last answer reported, nil when no request
	// was answered.
	Token *TokenState
}

// sendPart posts one request's rows until it is answered, adding the answer
// to res. A 413, 400 or 422 halves the rows and sends each half, so one
// refused row among many does not reject the rest; a single row the endpoint
// still refuses is rejected with the status. A Send halves for 400 and 422 at
// most maxRefusalSplits times: an endpoint that refuses everything is not
// bisected down to single rows, and the rows of the request that exhausts the
// budget are rejected with its status.
func (s *Sender) sendPart(ctx context.Context, rows []encodedRow, res *Result) error {
	payload := body(rows)
	for attempt := 1; ; attempt++ {
		var fail *Error
		var wait time.Duration
		var waitSet bool
		status, header, respBody, err := s.post(ctx, payload)
		if status == 0 {
			fail = s.fail(KindFailed, 0, "request failed: %s", err)
		} else {
			switch classify(status) {
			case classAnswer:
				if err != nil {
					fail = s.fail(KindInvalidAnswer, status, "HTTP %d is not a valid answer: %s", status, err)
					break
				}
				resp, perr := ParseResponse(respBody)
				if perr == nil && resp.Accepted+len(resp.Rejected) != len(rows) {
					perr = fmt.Errorf("accepted %d and rejected %d for %d rows sent", resp.Accepted, len(resp.Rejected), len(rows))
				}
				var rejected []Rejection
				if perr == nil {
					rejected, perr = s.matchRejections(rows, resp.Rejected)
				}
				if perr == nil {
					res.Accepted += resp.Accepted
					res.Rejected = append(res.Rejected, rejected...)
					tok := resp.Token
					res.Token = &tok
					return nil
				}
				fail = s.fail(KindInvalidAnswer, status, "HTTP %d is not a valid answer: %s", status, perr)
			case classAuth:
				e := s.fail(KindAuth, status, "the endpoint refused %s (HTTP %d)", s.token.Redacted(), status)
				if status == http.StatusUnauthorized && err == nil {
					if tok, perr := ParseUnauthorized(respBody); perr == nil {
						e.Token = &tok
						e.msg = s.scrub(fmt.Sprintf("usageingest: the endpoint refused %s as %s (HTTP %d)", s.token.Redacted(), tok.State, status))
					}
				}
				return e
			case classMisconfigured:
				return s.fail(KindMisconfigured, status, "%s answered HTTP %d: the endpoint is wrong", s.url, status)
			case classTooLarge, classRefused:
				if err != nil {
					fail = s.fail(KindFailed, status, "HTTP %d: %s", status, err)
					break
				}
				if len(rows) == 0 {
					return s.fail(KindMisconfigured, status, "%s refused a batch of no rows with HTTP %d", s.url, status)
				}
				if len(rows) == 1 {
					s.reject(rows, status, res)
					return nil
				}
				if status != http.StatusRequestEntityTooLarge {
					if res.refusalSplits >= maxRefusalSplits {
						s.reject(rows, status, res)
						return nil
					}
					res.refusalSplits++
				}
				half := len(rows) / 2
				if err := s.sendPart(ctx, rows[:half], res); err != nil {
					return err
				}
				return s.sendPart(ctx, rows[half:], res)
			case classRateLimited:
				fail = s.fail(KindFailed, status, "HTTP %d: rate limited", status)
				wait, waitSet = retryAfter(header.Get("Retry-After"), s.now())
			default:
				fail = s.fail(KindFailed, status, "HTTP %d", status)
			}
		}
		if ctx.Err() != nil || attempt >= s.attempts {
			fail.msg += fmt.Sprintf(" (attempt %d of %d)", attempt, s.attempts)
			return fail
		}
		if !waitSet {
			wait = s.backoff(attempt)
		}
		if err := s.sleep(ctx, wait); err != nil {
			fail.msg += fmt.Sprintf(" (attempt %d of %d)", attempt, s.attempts)
			return fail
		}
	}
}

// matchRejections pairs each rejection of an answer with a distinct row of the
// request it answers, and returns them carrying that row's own request id
// and the reason prepared by reason. A rejection naming a row that was not
// sent, or one already rejected, is an error: without it a rejection could
// stand in for a row the endpoint never stored, and that row would be
// acknowledged and lost. Every request id returned is therefore one of a row
// that was sent, and the endpoint's own text reaches nothing written but the
// reason.
func (s *Sender) matchRejections(rows []encodedRow, rejected []Rejection) ([]Rejection, error) {
	unused := make(map[string]int, len(rows))
	for _, r := range rows {
		unused[r.requestID]++
	}
	out := make([]Rejection, 0, len(rejected))
	for i, r := range rejected {
		if unused[r.RequestID] == 0 {
			return nil, fmt.Errorf("rejection %d names a row not sent in the request, or one already rejected", i)
		}
		unused[r.RequestID]--
		out = append(out, Rejection{RequestID: r.RequestID, Reason: s.reason(r.Reason)})
	}
	return out, nil
}

// reject adds every row of a request the endpoint refused by status to res.
func (s *Sender) reject(rows []encodedRow, status int, res *Result) {
	for _, r := range rows {
		res.Rejected = append(res.Rejected, Rejection{RequestID: r.requestID, Reason: statusReason(status)})
	}
}

// post makes one request under the request timeout and reads its body. A
// body that cannot be read is returned as an error beside the status and
// headers, which the response already carried: an error with status 0 is one
// that got no response at all.
func (s *Sender) post(ctx context.Context, payload []byte) (int, http.Header, []byte, error) {
	ctx, cancel := context.WithTimeout(ctx, s.timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.url, bytes.NewReader(payload))
	if err != nil {
		return 0, nil, nil, err
	}
	req.Header.Set("Authorization", "Bearer "+s.token.String())
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	resp, err := s.doer.Do(req)
	if err != nil {
		return 0, nil, nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes+1))
	if err != nil {
		return resp.StatusCode, resp.Header, nil, fmt.Errorf("read response: %w", err)
	}
	if len(data) > maxResponseBytes {
		data = nil
	}
	return resp.StatusCode, resp.Header, data, nil
}

// backoff is the jittered wait after attempt fails: baseBackoff doubled per
// earlier attempt, scaled to between half of it and all of it.
func (s *Sender) backoff(attempt int) time.Duration {
	d := baseBackoff << (attempt - 1)
	return d/2 + time.Duration(s.rand()*float64(d/2))
}

// randomFloat returns a uniform number in [0, 1) drawn from r, or 0 when r
// cannot supply 8 bytes: a backoff without jitter is still a backoff, and the
// send is not failed for want of randomness.
func randomFloat(r io.Reader) float64 {
	var b [8]byte
	if _, err := io.ReadFull(r, b[:]); err != nil {
		return 0
	}
	return float64(binary.BigEndian.Uint64(b[:])>>11) / (1 << 53)
}

// fail builds an *Error whose text has the token removed.
func (s *Sender) fail(kind Kind, status int, format string, args ...any) *Error {
	return &Error{Kind: kind, Status: status, msg: s.scrub("usageingest: " + fmt.Sprintf(format, args...))}
}

// scrub removes the token's text, and its secret segment on its own, from
// text.
func (s *Sender) scrub(text string) string {
	raw := s.token.String()
	text = strings.ReplaceAll(text, raw, redacted)
	if parts := strings.Split(raw, "."); len(parts) == 5 {
		text = strings.ReplaceAll(text, parts[3], redacted)
	}
	return text
}

// reason prepares a reason the endpoint gave for writing: the token removed,
// then truncated to maxReasonBytes on a rune boundary.
func (s *Sender) reason(text string) string {
	text = s.scrub(text)
	if len(text) <= maxReasonBytes {
		return text
	}
	cut := maxReasonBytes
	for cut > 0 && !utf8.RuneStart(text[cut]) {
		cut--
	}
	return text[:cut]
}

// sleep waits d or until ctx is done.
func sleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
