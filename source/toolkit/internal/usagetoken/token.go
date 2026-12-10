// Package usagetoken parses, resolves and stores the ingest token the usage
// Collector sends to the Worker. The format is
// contracts/usage-ingest/v1/token.md (ADR 0042):
//
//	agtk_v1.<endpoint>.<key id>.<secret>.<checksum>
//
// The token names the one endpoint it may be sent to, so a caller takes the
// endpoint from Token.Endpoint and from nowhere else. Every check, the
// checksum included, runs offline.
//
// This is the only package that reads AGTK_USAGE_TOKEN. It imports neither
// githubapp nor cli: the ingest token is a credential of its own, and no
// GitHub credential is reachable from here.
package usagetoken

import (
	"crypto/sha256"
	"encoding/base32"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"net"
	"net/url"
	"regexp"
	"strings"
)

// prefix is the literal first segment of a v1 token.
const prefix = "agtk_v1"

// secretLen is the decoded length of the secret segment: 256 bits.
const secretLen = 32

// checksumLen is how many base32 characters of the SHA-256 the checksum keeps.
const checksumLen = 6

var (
	b64     = base64.RawURLEncoding.Strict()
	b32     = base32.StdEncoding.WithPadding(base32.NoPadding)
	keyIDRE = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
)

// Reason names the check a token failed, with the names token.md and
// examples/tokens.json use.
type Reason string

// The checks of token.md, in the order Parse applies them.
const (
	ReasonParts            Reason = "parts"
	ReasonPrefix           Reason = "prefix"
	ReasonChecksum         Reason = "checksum"
	ReasonEndpointEncoding Reason = "endpoint_encoding"
	ReasonEndpoint         Reason = "endpoint"
	ReasonKeyID            Reason = "key_id"
	ReasonSecret           Reason = "secret"
)

// reasonText says what each check refuses, for the error message.
var reasonText = map[Reason]string{
	ReasonParts:            "it does not have five '.'-separated segments",
	ReasonPrefix:           "it does not start with " + prefix,
	ReasonChecksum:         "its checksum does not match; it may be mistyped or truncated",
	ReasonEndpointEncoding: "its endpoint is not canonical unpadded base64url",
	ReasonEndpoint:         "its endpoint is not an https URL (or http to loopback) with a host and no userinfo, query, fragment or trailing '/'",
	ReasonKeyID:            "its key id is not 1 to 64 characters of A-Z a-z 0-9 _ -",
	ReasonSecret:           "its secret is not 32 bytes of canonical unpadded base64url",
}

// ParseError is the error Parse returns. It never carries the token's text,
// so it is safe to print or log.
type ParseError struct {
	Reason Reason
}

func (e *ParseError) Error() string {
	return "usagetoken: not a v1 ingest token: " + reasonText[e.Reason]
}

// Token is a parsed v1 ingest token. The zero Token is no token; every Token
// Parse returns has passed every check of token.md.
type Token struct {
	raw      string
	endpoint string
	keyID    string
}

// Parse applies token.md's checks in its order and returns the token, or a
// *ParseError naming the first check that failed. s is taken exactly: a token
// contains no whitespace, so a caller reading one from a file or environment
// trims it first.
func Parse(s string) (Token, error) {
	parts := strings.Split(s, ".")
	if len(parts) != 5 {
		return Token{}, &ParseError{Reason: ReasonParts}
	}
	if parts[0] != prefix {
		return Token{}, &ParseError{Reason: ReasonPrefix}
	}
	if parts[4] != checksum(s[:strings.LastIndex(s, ".")]) {
		return Token{}, &ParseError{Reason: ReasonChecksum}
	}
	ep, ok := canonicalBase64URL(parts[1])
	if !ok {
		return Token{}, &ParseError{Reason: ReasonEndpointEncoding}
	}
	if !validEndpoint(string(ep)) {
		return Token{}, &ParseError{Reason: ReasonEndpoint}
	}
	if !keyIDRE.MatchString(parts[2]) {
		return Token{}, &ParseError{Reason: ReasonKeyID}
	}
	if secret, ok := canonicalBase64URL(parts[3]); !ok || len(secret) != secretLen {
		return Token{}, &ParseError{Reason: ReasonSecret}
	}
	return Token{raw: s, endpoint: string(ep), keyID: parts[2]}, nil
}

// String returns the token's full text, secret included. It is what goes in
// the Authorization header and the token file; a log line uses Redacted.
func (t Token) String() string { return t.raw }

// Endpoint returns the decoded endpoint URL exactly as the token carries it:
// the base every route is appended to, with no trailing '/'.
func (t Token) Endpoint() string { return t.endpoint }

// KeyID returns the key id the Worker looks the key up by. It is not secret.
func (t Token) KeyID() string { return t.keyID }

// Destination identifies where t sends rows, for recording beside rows staged
// to be sent there: "sha256:" and the hex SHA-256 of the endpoint, normalised
// as SameEndpoint compares it, and the key id. The secret is not an input, so
// nothing of it can be recovered from the value, and the endpoint's path is
// not written out. Two tokens of one key id at one endpoint share it; a token
// of another key id, or naming another endpoint, does not. The zero Token's is
// "".
func (t Token) Destination() string {
	if t.IsZero() {
		return ""
	}
	sum := sha256.Sum256([]byte(normaliseEndpoint(t.endpoint) + "\x00" + t.keyID))
	return "sha256:" + hex.EncodeToString(sum[:])
}

// IsZero reports whether t is the zero Token, which is no token.
func (t Token) IsZero() bool { return t.raw == "" }

// Redacted names t as an ingest token for a log or status line, by its key id and endpoint
// host only. The secret, the endpoint's path and the checksum are left out.
func (t Token) Redacted() string {
	if t.IsZero() {
		return "no ingest token"
	}
	host := t.endpoint
	if u, err := url.Parse(t.endpoint); err == nil {
		host = strings.ToLower(u.Hostname())
	}
	return fmt.Sprintf("ingest token with key id %s at %s", t.keyID, host)
}

// SameEndpoint reports whether a and b are the same endpoint by token.md:
// equal after lower-casing the scheme and the host, and nothing else
// normalised, so a path differing in case or a default port written out is a
// different endpoint.
func SameEndpoint(a, b string) bool {
	return normaliseEndpoint(a) == normaliseEndpoint(b)
}

func normaliseEndpoint(s string) string {
	u, err := url.Parse(s)
	if err != nil {
		return s
	}
	u.Scheme = strings.ToLower(u.Scheme)
	u.Host = strings.ToLower(u.Host)
	return u.String()
}

// checksum is the first six characters of the lower-case unpadded base32 of
// body's SHA-256.
func checksum(body string) string {
	sum := sha256.Sum256([]byte(body))
	return strings.ToLower(b32.EncodeToString(sum[:]))[:checksumLen]
}

// canonicalBase64URL decodes s as unpadded base64url and reports whether
// re-encoding reproduces s exactly, which refuses padding, the standard
// alphabet and non-zero trailing bits.
func canonicalBase64URL(s string) ([]byte, bool) {
	b, err := b64.DecodeString(s)
	if err != nil || b64.EncodeToString(b) != s {
		return nil, false
	}
	return b, true
}

// validEndpoint applies token.md's endpoint rules. An empty '?' or '#' is
// refused as well as a non-empty one, which url.Parse alone does not report.
func validEndpoint(s string) bool {
	if strings.ContainsAny(s, "?#") || strings.HasSuffix(s, "/") {
		return false
	}
	u, err := url.Parse(s)
	if err != nil || u.Opaque != "" || u.User != nil || u.Hostname() == "" {
		return false
	}
	switch strings.ToLower(u.Scheme) {
	case "https":
		return true
	case "http":
		return isLoopback(u.Hostname())
	}
	return false
}

// isLoopback reports whether host is localhost, an IPv4 address in
// 127.0.0.0/8, or ::1. A name that only starts like one, such as
// 127.0.0.1.example.com, is not, and neither is an IPv4-mapped IPv6 address.
func isLoopback(host string) bool {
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
