package usageingest

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/pedromvgomes/agentic-toolkit/internal/usage"
	"github.com/pedromvgomes/agentic-toolkit/internal/usagetoken"
)

// prefixToken is tokens.json's vector for an endpoint with a path prefix.
const prefixToken = "agtk_v1.aHR0cHM6Ly9leGFtcGxlLmNvbS9hZ3RrL3VzYWdl.k_Prefix-01.-wTctpcOTD0Yc95R_VpQ17tGszgxE2AmZcNQ7EC1-ZA.fgfoyz"

// prefixSecret is prefixToken's secret segment.
const prefixSecret = "-wTctpcOTD0Yc95R_VpQ17tGszgxE2AmZcNQ7EC1-ZA"

func testToken(t *testing.T) usagetoken.Token {
	t.Helper()
	tok, err := usagetoken.Parse(prefixToken)
	if err != nil {
		t.Fatal(err)
	}
	return tok
}

// mintToken builds a valid token naming endpoint, for a test server whose
// address is known only at run time.
func mintToken(t *testing.T, endpoint string) usagetoken.Token {
	t.Helper()
	secret := make([]byte, 32)
	if _, err := rand.Read(secret); err != nil {
		t.Fatal(err)
	}
	bodyText := "agtk_v1." + b64.EncodeToString([]byte(endpoint)) + ".test." + b64.EncodeToString(secret)
	sum := sha256.Sum256([]byte(bodyText))
	tok, err := usagetoken.Parse(bodyText + "." + strings.ToLower(b32.EncodeToString(sum[:]))[:6])
	if err != nil {
		t.Fatal(err)
	}
	return tok
}

// reply is one scripted answer of a fakeDoer: a response, or err.
type reply struct {
	status int
	header http.Header
	body   string
	err    error
}

// fakeDoer answers each request with the next reply, or with what answer
// computes from the request when it is set. It records every request.
type fakeDoer struct {
	mu       sync.Mutex
	replies  []reply
	answer   func(req *http.Request, rows int) reply
	requests []recorded
}

type recorded struct {
	url    string
	header http.Header
	body   []byte
	rows   int
}

func (f *fakeDoer) Do(req *http.Request) (*http.Response, error) {
	data, err := io.ReadAll(req.Body)
	if err != nil {
		return nil, err
	}
	var doc struct {
		Rows []json.RawMessage `json:"rows"`
	}
	if err := json.Unmarshal(data, &doc); err != nil {
		return nil, fmt.Errorf("the sender posted a body that is not JSON: %w", err)
	}
	f.mu.Lock()
	f.requests = append(f.requests, recorded{url: req.URL.String(), header: req.Header.Clone(), body: data, rows: len(doc.Rows)})
	var r reply
	switch {
	case f.answer != nil:
		r = f.answer(req, len(doc.Rows))
	case len(f.replies) > 0:
		r = f.replies[0]
		f.replies = f.replies[1:]
	default:
		f.mu.Unlock()
		return nil, errors.New("fakeDoer: no reply scripted")
	}
	f.mu.Unlock()
	if r.err != nil {
		return nil, r.err
	}
	h := r.header
	if h == nil {
		h = http.Header{}
	}
	return &http.Response{StatusCode: r.status, Header: h, Body: io.NopCloser(strings.NewReader(r.body)), Request: req}, nil
}

// accepted is a 2xx body accepting n rows with the token active.
func accepted(n int) string {
	return fmt.Sprintf(`{"schema_version":1,"accepted":%d,"rejected":[],"token":{"state":"active","expires_at":null}}`, n)
}

// acceptAll answers every request with a 200 accepting all its rows.
func acceptAll(_ *http.Request, n int) reply { return reply{status: 200, body: accepted(n)} }

// sleeps records the waits a sender asked for, without waiting.
type sleeps struct{ waits []time.Duration }

func (s *sleeps) sleep(ctx context.Context, d time.Duration) error {
	s.waits = append(s.waits, d)
	return ctx.Err()
}

// newTestSender is a sender over doer that records its sleeps and jitters by
// half the range.
func newTestSender(t *testing.T, doer Doer, hook bool) (*Sender, *sleeps) {
	t.Helper()
	sl := &sleeps{}
	s, err := NewSender(testToken(t), Options{Doer: doer, Hook: hook, Sleep: sl.sleep, Rand: func() float64 { return 0.5 }})
	if err != nil {
		t.Fatal(err)
	}
	return s, sl
}

func ptr(s string) *string { return &s }

// testRow is a complete row; n makes its message id unique.
func testRow(n int) usage.Row {
	return usage.Row{
		Harness:            "claude-code",
		HarnessVersion:     "2.1.4",
		SessionID:          "5f0c2a8e-7d1b-4c3a-9e2f-1b6d8a4c0e77",
		MessageID:          fmt.Sprintf("msg_%06d", n),
		Timestamp:          time.Date(2026, 12, 5, 14, 3, 27, 512000000, time.FixedZone("x", 3600)),
		Model:              "claude-opus-4-1-20250805",
		InputTokens:        1204,
		OutputTokens:       812,
		ThinkingTokens:     300,
		CacheReadTokens:    48211,
		CacheWrite5mTokens: 1500,
		IsSidechain:        n%2 == 1,
		Entrypoint:         "cli",
		Cwd:                "/Users/someone/private/project",
		GitBranch:          "feat/usage-push",
		AgtkVersion:        "v0.27.0",
		Identity: usage.Identity{
			Project:     ptr("agentic-toolkit"),
			Repo:        ptr("example-org/agentic-toolkit"),
			AccountUUID: ptr("0b7e8d3a-55c1-4f4e-a0f1-2d9c6e1b8a90"),
			Host:        usage.HostLocal,
		},
	}
}

func testRows(n int) []usage.Row {
	rows := make([]usage.Row, n)
	for i := range rows {
		rows[i] = testRow(i)
	}
	return rows
}

// sendError asserts err is an *Error of kind and returns it.
func sendError(t *testing.T, err error, kind Kind) *Error {
	t.Helper()
	var e *Error
	if !errors.As(err, &e) {
		t.Fatalf("got %v, want an *Error", err)
	}
	if e.Kind != kind {
		t.Fatalf("kind %d, want %d: %v", e.Kind, kind, e)
	}
	return e
}
