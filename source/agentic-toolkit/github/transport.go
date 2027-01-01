// Package github is the access to GitHub that agtk and the Factory's server share: a transport, a
// client that reads and a client that writes labels.
//
// ReadClient and LabelClient are what a caller holding a token uses. Neither hands out the Transport
// inside it, so a token that reaches one cannot post. Transport makes any request, for a caller that
// posts as a GitHub App.
package github

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// DefaultBaseURL is github.com's API. A GitHub Enterprise host is a different
// origin and is not addressed here.
const DefaultBaseURL = "https://api.github.com"

// APIVersion is the REST API GitHub serves when asked. Pinned, because the
// unpinned default is whatever is current, and a review's inline comments are
// the part of this that a schema change would break silently.
const APIVersion = "2022-11-28"

// UserAgent identifies the poster. GitHub refuses a request without one.
const UserAgent = "agtk-code-review"

// maxBody bounds how much of a response is read. An error body is an error
// message; anything past this is not information a person is going to act on,
// and reading an unbounded stream from the network into memory is not a thing
// a CLI should do because the server is usually well behaved.
const maxBody = 1 << 20

// Doer is the seam the network is reached through, satisfied by
// *http.Client. Tests script responses rather than serve them.
type Doer interface {
	Do(req *http.Request) (*http.Response, error)
}

// TokenSource returns the token the next request is made with. It is asked before every request, since
// an installation token expires while a client is in use.
type TokenSource func(ctx context.Context) (string, error)

// StaticToken is the source of a token that does not change, trimmed of the space around it.
func StaticToken(token string) TokenSource {
	token = strings.TrimSpace(token)
	return func(context.Context) (string, error) { return token, nil }
}

// Transport makes authenticated requests about one repository, with whatever its token allows.
//
// It can post. A program that holds a token belonging to a person holds a ReadClient or a LabelClient
// instead: what is posted under any identity but the App's is invisible to the ByViewer reads that
// decide which head was reviewed, which thread is a finding's, and what approval may count.
type Transport struct {
	slug    string
	token   TokenSource
	http    Doer
	baseURL string
}

// Option configures the transport a client is built on.
//
// It is opaque: an Option a caller could write as a function would be handed the Transport inside a
// ReadClient.
type Option struct{ apply func(*Transport) }

// WithHTTP replaces what the requests are sent through.
func WithHTTP(d Doer) Option { return Option{func(t *Transport) { t.http = d }} }

// WithBaseURL points the client at another API origin.
func WithBaseURL(u string) Option {
	return Option{func(t *Transport) { t.baseURL = strings.TrimSuffix(u, "/") }}
}

// directHTTP sends requests when no Doer is given. It uses no proxy: Go's default transport reads one
// from the environment, and this package reads nothing there. It is shared, so that building a client
// per request does not leave a connection pool behind each time.
var directHTTP = &http.Client{
	Timeout:   30 * time.Second,
	Transport: &http.Transport{IdleConnTimeout: 90 * time.Second},
}

// NewTransport builds a transport for the repository slug, "owner/repo".
func NewTransport(slug string, token TokenSource, opts ...Option) *Transport {
	t := &Transport{slug: slug, token: token, http: directHTTP, baseURL: DefaultBaseURL}
	for _, opt := range opts {
		opt.apply(t)
	}
	return t
}

// Error is a refusal GitHub made, carrying enough to say which one.
type Error struct {
	StatusCode int
	Method     string
	Path       string
	Message    string
	// RetryAfter is when the rate limit this request hit resets, and is zero
	// when the refusal was not a rate limit.
	RetryAfter time.Time
}

func (e *Error) Error() string {
	if e.Message == "" {
		return fmt.Sprintf("GitHub answered %d to %s %s", e.StatusCode, e.Method, e.Path)
	}
	return fmt.Sprintf("GitHub answered %d to %s %s: %s", e.StatusCode, e.Method, e.Path, e.Message)
}

// RateLimited reports whether this refusal was a rate limit rather than a
// judgement about the request.
//
// GitHub answers 403 to both an exhausted limit and a permission it will not
// grant, so the status alone does not separate them; the reset header does.
func (e *Error) RateLimited() bool { return !e.RetryAfter.IsZero() }

// Call makes one request with body as JSON, or with none when body is nil, and decodes GitHub's answer
// into out unless out is nil. A refusal is an *Error.
func (t *Transport) Call(ctx context.Context, method, path string, body, out any) error {
	raw, err := t.send(ctx, method, path, jsonAnswer, body)
	if err != nil || out == nil {
		return err
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return fmt.Errorf("read GitHub's answer to %s %s: %w", method, path, err)
	}
	return nil
}

// answer is what a request asks GitHub to answer with: a media type, and how many
// bytes of it are read.
type answer struct {
	media string
	limit int64
}

var jsonAnswer = answer{media: "application/vnd.github+json", limit: maxBody}

// send makes one request and returns the body of GitHub's answer.
func (t *Transport) send(ctx context.Context, method, path string, want answer, body any) ([]byte, error) {
	token, err := t.token(ctx)
	if err != nil {
		return nil, err
	}
	if token == "" {
		return nil, errors.New("no GitHub token to make a request with")
	}
	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return nil, fmt.Errorf("build the %s %s request: %w", method, path, err)
		}
		reader = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, t.baseURL+path, reader)
	if err != nil {
		return nil, fmt.Errorf("build the %s %s request: %w", method, path, err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", want.media)
	req.Header.Set("X-GitHub-Api-Version", APIVersion)
	req.Header.Set("User-Agent", UserAgent)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	res, err := t.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%s %s: %w", method, path, err)
	}
	defer func() { _ = res.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(res.Body, want.limit))
	if err != nil {
		return nil, fmt.Errorf("read GitHub's answer to %s %s: %w", method, path, err)
	}
	if res.StatusCode >= 300 {
		return nil, &Error{
			StatusCode: res.StatusCode,
			Method:     method,
			Path:       path,
			Message:    apiMessage(raw),
			RetryAfter: rateLimitReset(res),
		}
	}
	return raw, nil
}

// apiMessage pulls the human-readable half out of an error body, falling back
// to the body itself when it is not the shape GitHub documents.
func apiMessage(raw []byte) string {
	var payload struct {
		Message string `json:"message"`
		Errors  []struct {
			Resource string `json:"resource"`
			Field    string `json:"field"`
			Code     string `json:"code"`
			Message  string `json:"message"`
		} `json:"errors"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil || payload.Message == "" {
		return strings.TrimSpace(string(raw))
	}
	msg := payload.Message
	// The detail is where a 422 says which comment it refused, and it is the
	// only part of the answer that names a line.
	for _, e := range payload.Errors {
		detail := e.Message
		if detail == "" {
			detail = strings.TrimSpace(e.Resource + " " + e.Field + " " + e.Code)
		}
		if detail != "" {
			msg += "; " + detail
		}
	}
	return msg
}

// rateLimitReset reads when an exhausted limit recovers, and returns the zero
// time for a refusal that was not one.
func rateLimitReset(res *http.Response) time.Time {
	if res.Header.Get("X-RateLimit-Remaining") != "0" {
		// A secondary rate limit reports itself with Retry-After and no
		// remaining count, so it is read second rather than not at all.
		if after := res.Header.Get("Retry-After"); after != "" {
			if secs, err := parseInt(after); err == nil {
				return time.Now().Add(time.Duration(secs) * time.Second)
			}
		}
		return time.Time{}
	}
	reset, err := parseInt(res.Header.Get("X-RateLimit-Reset"))
	if err != nil {
		return time.Time{}
	}
	return time.Unix(reset, 0)
}
