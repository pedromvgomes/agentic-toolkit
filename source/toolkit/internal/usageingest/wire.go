// Package usageingest sends usage rows to the Worker under the v1 ingest
// contract in contracts/usage-ingest/v1 (ADR 0040).
//
// The token names the one endpoint it is sent to (ADR 0042): every request
// goes to that endpoint's /v1/ingest with the token in an Authorization:
// Bearer header, and nowhere else. The token's text is removed from every
// error and every reason this package returns.
package usageingest

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"strconv"
	"strings"
	"time"

	"github.com/pedromvgomes/agentic-toolkit/internal/usage"
)

// SchemaVersion is the contract version every batch is written to and every
// response must carry.
const SchemaVersion = 1

// The bounds of one request. An Outbox batch exceeding either is split into
// several requests.
const (
	MaxRows      = 500
	MaxBodyBytes = 1 << 20
)

// ReasonNoTimestamp is the reason a row with no timestamp is rejected under.
// The schema requires one, so the row is rejected before it is sent.
const ReasonNoTimestamp = "no timestamp"

// Row is one row on the wire. It is usage.Row without the working directory,
// which never leaves the machine, and with an empty branch sent as null.
type Row struct {
	Harness            string  `json:"harness"`
	HarnessVersion     string  `json:"harness_version"`
	SessionID          string  `json:"session_id"`
	MessageID          string  `json:"message_id"`
	Timestamp          string  `json:"timestamp"`
	Model              string  `json:"model"`
	InputTokens        int64   `json:"input_tokens"`
	OutputTokens       int64   `json:"output_tokens"`
	ThinkingTokens     int64   `json:"thinking_tokens"`
	CacheReadTokens    int64   `json:"cache_read_tokens"`
	CacheWrite5mTokens int64   `json:"cache_write_5m_tokens"`
	CacheWrite1hTokens int64   `json:"cache_write_1h_tokens"`
	IsSidechain        bool    `json:"is_sidechain"`
	Entrypoint         string  `json:"entrypoint"`
	GitBranch          *string `json:"git_branch"`
	AgtkVersion        string  `json:"agtk_version"`
	Project            *string `json:"project"`
	Repo               *string `json:"repo"`
	AccountUUID        *string `json:"account_uuid"`
	OrganizationUUID   *string `json:"organization_uuid"`
	UserEmail          *string `json:"user_email"`
	Host               string  `json:"host"`
}

// WireRow converts r to its wire form, reporting false when r has no
// timestamp. The timestamp is RFC 3339 in UTC, ending in Z.
func WireRow(r usage.Row) (Row, bool) {
	if r.Timestamp.IsZero() {
		return Row{}, false
	}
	w := Row{
		Harness:            r.Harness,
		HarnessVersion:     r.HarnessVersion,
		SessionID:          r.SessionID,
		MessageID:          r.MessageID,
		Timestamp:          r.Timestamp.UTC().Format(time.RFC3339Nano),
		Model:              r.Model,
		InputTokens:        r.InputTokens,
		OutputTokens:       r.OutputTokens,
		ThinkingTokens:     r.ThinkingTokens,
		CacheReadTokens:    r.CacheReadTokens,
		CacheWrite5mTokens: r.CacheWrite5mTokens,
		CacheWrite1hTokens: r.CacheWrite1hTokens,
		IsSidechain:        r.IsSidechain,
		Entrypoint:         r.Entrypoint,
		AgtkVersion:        r.AgtkVersion,
		Project:            r.Project,
		Repo:               r.Repo,
		AccountUUID:        r.AccountUUID,
		OrganizationUUID:   r.OrganizationUUID,
		UserEmail:          r.UserEmail,
		Host:               r.Host,
	}
	if r.GitBranch != "" {
		branch := r.GitBranch
		w.GitBranch = &branch
	}
	return w, true
}

// Envelope bytes around the rows of a batch body. A body is
// bodyPrefix, the rows joined by ',', then bodySuffix.
var (
	bodyPrefix = []byte(fmt.Sprintf(`{"schema_version":%d,"rows":[`, SchemaVersion))
	bodySuffix = []byte(`]}`)
)

// encodedRow is one row marshalled once, with the reference a rejection of it
// names.
type encodedRow struct {
	ref  usage.MessageRef
	json []byte
}

// body returns the batch body holding rows.
func body(rows []encodedRow) []byte {
	var b bytes.Buffer
	b.Write(bodyPrefix)
	for i, r := range rows {
		if i > 0 {
			b.WriteByte(',')
		}
		b.Write(r.json)
	}
	b.Write(bodySuffix)
	return b.Bytes()
}

// bodySize is len(body(rows)) without building it.
func bodySize(rows []encodedRow) int {
	n := len(bodyPrefix) + len(bodySuffix)
	for i, r := range rows {
		if i > 0 {
			n++
		}
		n += len(r.json)
	}
	return n
}

// split divides rows into requests of at most MaxRows rows and MaxBodyBytes
// of body, keeping their order. Every row handed to split fits a request of
// its own, so no part exceeds MaxBodyBytes.
func split(rows []encodedRow) [][]encodedRow {
	var parts [][]encodedRow
	var cur []encodedRow
	size := len(bodyPrefix) + len(bodySuffix)
	for _, r := range rows {
		add := len(r.json)
		if len(cur) > 0 {
			add++
		}
		if len(cur) > 0 && (len(cur) == MaxRows || size+add > MaxBodyBytes) {
			parts = append(parts, cur)
			cur, size, add = nil, len(bodyPrefix)+len(bodySuffix), len(r.json)
		}
		cur = append(cur, r)
		size += add
	}
	if len(cur) > 0 {
		parts = append(parts, cur)
	}
	return parts
}

// Token states a response reports.
const (
	TokenActive   = "active"
	TokenExpiring = "expiring"
	TokenRevoked  = "revoked"
)

// TokenState is the state of the token a request was made with, as the
// endpoint reports it.
type TokenState struct {
	// State is TokenActive, TokenExpiring or TokenRevoked.
	State string
	// ExpiresAt is when the token expires, nil when it has no expiry.
	ExpiresAt *time.Time
}

// Rejection is a row that is acknowledged without being stored: the endpoint
// refused it, or it was never sendable. Re-sending it cannot succeed.
type Rejection struct {
	SessionID string
	MessageID string
	Reason    string
}

// Response is the body of a 2xx answer to POST /v1/ingest.
type Response struct {
	Accepted int
	Rejected []Rejection
	Token    TokenState
}

// responseDoc is a response as decoded, with every required field a pointer
// or raw value so a missing one is told apart from a zero one.
type responseDoc struct {
	SchemaVersion json.RawMessage `json:"schema_version"`
	Accepted      json.RawMessage `json:"accepted"`
	Rejected      *[]rejectionDoc `json:"rejected"`
	Token         *tokenDoc       `json:"token"`
}

type rejectionDoc struct {
	SessionID *string `json:"session_id"`
	MessageID *string `json:"message_id"`
	Reason    *string `json:"reason"`
}

type tokenDoc struct {
	State     *string         `json:"state"`
	ExpiresAt json.RawMessage `json:"expires_at"`
}

// ParseResponse decodes a 2xx body and checks it against the response
// schema: every required field present, schema_version 1, a non-negative
// accepted, and a token that is active or expiring with an RFC 3339 expiry or
// null. A body failing any check is not an answer.
func ParseResponse(data []byte) (Response, error) {
	var doc responseDoc
	if err := json.Unmarshal(data, &doc); err != nil {
		return Response{}, fmt.Errorf("not a response: %w", err)
	}
	if err := checkVersion(doc.SchemaVersion); err != nil {
		return Response{}, err
	}
	accepted, ok := integral(doc.Accepted)
	if !ok || accepted < 0 {
		return Response{}, errors.New("not a response: accepted is missing, not an integer or negative")
	}
	if doc.Rejected == nil {
		return Response{}, errors.New("not a response: rejected is missing")
	}
	rejected, err := rejections(*doc.Rejected)
	if err != nil {
		return Response{}, err
	}
	tok, err := tokenState(doc.Token)
	if err != nil {
		return Response{}, err
	}
	if tok.State == TokenRevoked {
		return Response{}, errors.New("not a response: a 2xx reports the token revoked")
	}
	return Response{Accepted: accepted, Rejected: rejected, Token: tok}, nil
}

// ParseUnauthorized decodes the body a 401 may carry: schema_version 1 and a
// revoked token. accepted and rejected are not read. A body in any other
// shape is an error, and the 401 is handled the same without it.
func ParseUnauthorized(data []byte) (TokenState, error) {
	var doc responseDoc
	if err := json.Unmarshal(data, &doc); err != nil {
		return TokenState{}, fmt.Errorf("not an unauthorized body: %w", err)
	}
	if err := checkVersion(doc.SchemaVersion); err != nil {
		return TokenState{}, err
	}
	tok, err := tokenState(doc.Token)
	if err != nil {
		return TokenState{}, err
	}
	if tok.State != TokenRevoked {
		return TokenState{}, fmt.Errorf("not an unauthorized body: token state %q, want %q", tok.State, TokenRevoked)
	}
	return tok, nil
}

// integral reads n as an int. JSON Schema's integer admits 1.0 and 1e2, so a
// number is accepted when it is exactly integral and within ±2^53, however it
// is written. A literal that is not a plain integer is read as an exact
// rational, never through a float, which would round 0.99999999999999999 to
// 1; one longer than maxNumberLiteral bytes or with an exponent beyond
// ±maxNumberExponent is refused before it is read, since no such literal of
// bounded length is an integer in range and reading it costs time in the
// exponent's size.
func integral(raw json.RawMessage) (int, bool) {
	if len(raw) == 0 || raw[0] == '"' || string(raw) == "null" {
		return 0, false
	}
	n := json.Number(raw)
	if i, err := n.Int64(); err == nil {
		return int(i), withinExactRange(i)
	}
	if len(raw) > maxNumberLiteral || !numberLiteral(string(raw)) {
		return 0, false
	}
	r, ok := new(big.Rat).SetString(string(raw))
	if !ok || !r.IsInt() {
		return 0, false
	}
	i := r.Num()
	if !i.IsInt64() || !withinExactRange(i.Int64()) {
		return 0, false
	}
	return int(i.Int64()), true
}

// withinExactRange reports whether i lies within ±2^53, the integers every
// JSON implementation represents exactly.
func withinExactRange(i int64) bool {
	return i >= -(1<<53) && i <= 1<<53
}

// The bounds on a number literal integral reads exactly. A literal within
// maxNumberLiteral bytes has fewer digits than that, so an exponent beyond
// ±maxNumberExponent puts it outside ±2^53 or leaves it fractional.
const (
	maxNumberLiteral  = 64
	maxNumberExponent = 100
)

// numberLiteral reports whether s is a JSON number whose exponent, if it has
// one, lies within ±maxNumberExponent.
func numberLiteral(s string) bool {
	mant, exp, hasExp := strings.Cut(strings.ToLower(s), "e")
	mant = strings.TrimPrefix(mant, "-")
	whole, frac, _ := strings.Cut(mant, ".")
	if !digits(whole) || (strings.Contains(mant, ".") && !digits(frac)) {
		return false
	}
	if !hasExp {
		return true
	}
	if exp != "" && (exp[0] == '+' || exp[0] == '-') {
		exp = exp[1:]
	}
	if !digits(exp) {
		return false
	}
	e, err := strconv.Atoi(exp)
	return err == nil && e <= maxNumberExponent
}

func digits(s string) bool {
	if s == "" {
		return false
	}
	for _, c := range s {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

func checkVersion(v json.RawMessage) error {
	if i, ok := integral(v); !ok || i != SchemaVersion {
		return fmt.Errorf("not a response: schema_version is missing or not %d", SchemaVersion)
	}
	return nil
}

func rejections(docs []rejectionDoc) ([]Rejection, error) {
	out := make([]Rejection, 0, len(docs))
	for i, d := range docs {
		if d.SessionID == nil || d.MessageID == nil || d.Reason == nil {
			return nil, fmt.Errorf("not a response: rejected[%d] lacks session_id, message_id or reason", i)
		}
		out = append(out, Rejection{SessionID: *d.SessionID, MessageID: *d.MessageID, Reason: *d.Reason})
	}
	return out, nil
}

func tokenState(d *tokenDoc) (TokenState, error) {
	if d == nil || d.State == nil {
		return TokenState{}, errors.New("not a response: token or its state is missing")
	}
	switch *d.State {
	case TokenActive, TokenExpiring, TokenRevoked:
	default:
		return TokenState{}, fmt.Errorf("not a response: unknown token state %q", *d.State)
	}
	tok := TokenState{State: *d.State}
	if len(d.ExpiresAt) == 0 {
		return TokenState{}, errors.New("not a response: token.expires_at is missing")
	}
	if string(d.ExpiresAt) == "null" {
		return tok, nil
	}
	var s string
	if err := json.Unmarshal(d.ExpiresAt, &s); err != nil {
		return TokenState{}, errors.New("not a response: token.expires_at is not a string or null")
	}
	at, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return TokenState{}, errors.New("not a response: token.expires_at is not RFC 3339")
	}
	tok.ExpiresAt = &at
	return tok, nil
}
