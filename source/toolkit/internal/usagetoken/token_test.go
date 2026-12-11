package usagetoken_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/base32"
	"encoding/base64"
	"encoding/json"
	"errors"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/pedromvgomes/agentic-toolkit/internal/usagetoken"
)

// vectorsFile is the contract's token vectors, which live outside the Go
// module so the Worker's tests read the same file.
var vectorsFile = filepath.Join("..", "..", "..", "..", "contracts", "usage-ingest", "v1", "examples", "tokens.json")

type tokenVectors struct {
	Valid []struct {
		Name     string `json:"name"`
		Token    string `json:"token"`
		Endpoint string `json:"endpoint"`
		KeyID    string `json:"key_id"`
	} `json:"valid"`
	Invalid []struct {
		Name   string `json:"name"`
		Token  string `json:"token"`
		Reason string `json:"reason"`
	} `json:"invalid"`
	Comparisons []struct {
		A    string `json:"a"`
		B    string `json:"b"`
		Same bool   `json:"same"`
	} `json:"comparisons"`
}

func readVectors(t *testing.T) tokenVectors {
	t.Helper()
	data, err := os.ReadFile(vectorsFile)
	if err != nil {
		t.Fatal(err)
	}
	var v tokenVectors
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&v); err != nil {
		t.Fatalf("tokens.json: %v", err)
	}
	if len(v.Valid) == 0 || len(v.Invalid) == 0 || len(v.Comparisons) == 0 {
		t.Fatal("tokens.json lacks valid, invalid or comparison vectors")
	}
	return v
}

// mint builds a v1 token for endpoint and keyID with a fixed 32-byte secret
// and a correct checksum, so a test can reach the checks after the checksum.
func mint(endpoint, keyID string) string {
	enc := base64.RawURLEncoding
	body := strings.Join([]string{
		"agtk_v1",
		enc.EncodeToString([]byte(endpoint)),
		keyID,
		enc.EncodeToString(bytes.Repeat([]byte{0xa5}, 32)),
	}, ".")
	sum := sha256.Sum256([]byte(body))
	b32 := base32.StdEncoding.WithPadding(base32.NoPadding)
	return body + "." + strings.ToLower(b32.EncodeToString(sum[:]))[:6]
}

// secretOf returns a token's secret segment.
func secretOf(tok string) string {
	return strings.Split(tok, ".")[3]
}

func reasonOf(t *testing.T, err error) usagetoken.Reason {
	t.Helper()
	var pe *usagetoken.ParseError
	if !errors.As(err, &pe) {
		t.Fatalf("error %v is not a *ParseError", err)
	}
	return pe.Reason
}

func TestEveryValidTokenVectorParsesToItsEndpointAndKeyID(t *testing.T) {
	for _, v := range readVectors(t).Valid {
		t.Run(v.Name, func(t *testing.T) {
			tok, err := usagetoken.Parse(v.Token)
			if err != nil {
				t.Fatalf("Parse: %v", err)
			}
			if tok.Endpoint() != v.Endpoint || tok.KeyID() != v.KeyID {
				t.Errorf("parsed (%q, %q), want (%q, %q)", tok.Endpoint(), tok.KeyID(), v.Endpoint, v.KeyID)
			}
			if tok.String() != v.Token {
				t.Errorf("String = %q, want the token's text %q", tok.String(), v.Token)
			}
			if tok.IsZero() {
				t.Error("a parsed token reports itself as zero")
			}
		})
	}
}

func TestEveryInvalidTokenVectorIsRejectedForItsReason(t *testing.T) {
	for _, v := range readVectors(t).Invalid {
		t.Run(v.Name, func(t *testing.T) {
			tok, err := usagetoken.Parse(v.Token)
			if err == nil {
				t.Fatalf("Parse accepted it as %q", tok.Redacted())
			}
			if got := reasonOf(t, err); string(got) != v.Reason {
				t.Errorf("reason %q, want %q", got, v.Reason)
			}
			if !tok.IsZero() {
				t.Error("Parse returned a non-zero Token beside an error")
			}
		})
	}
}

func TestEndpointComparisonVectors(t *testing.T) {
	for _, v := range readVectors(t).Comparisons {
		if got := usagetoken.SameEndpoint(v.A, v.B); got != v.Same {
			t.Errorf("SameEndpoint(%q, %q) = %v, want %v", v.A, v.B, got, v.Same)
		}
		if got := usagetoken.SameEndpoint(v.B, v.A); got != v.Same {
			t.Errorf("SameEndpoint(%q, %q) = %v, want %v", v.B, v.A, got, v.Same)
		}
	}
}

func TestAParseErrorNeverCarriesTheTokensText(t *testing.T) {
	for _, v := range readVectors(t).Invalid {
		_, err := usagetoken.Parse(v.Token)
		if err == nil {
			t.Fatalf("%s: accepted", v.Name)
		}
		if strings.Contains(err.Error(), secretOf(v.Token)) {
			t.Errorf("%s: error %q echoes the secret", v.Name, err)
		}
	}
}

func TestRedactedNamesTheKeyIDAndHostAndNothingSecret(t *testing.T) {
	cases := []struct {
		endpoint, keyID, host string
	}{
		{"https://usage.example.com/agtk/usage", "k1", "usage.example.com"},
		{"https://Usage.Example.COM:8443", "k2", "usage.example.com"},
		{"http://[::1]:8787", "local", "::1"},
	}
	for _, c := range cases {
		raw := mint(c.endpoint, c.keyID)
		tok, err := usagetoken.Parse(raw)
		if err != nil {
			t.Fatalf("%s: %v", c.endpoint, err)
		}
		got := tok.Redacted()
		if !strings.Contains(got, c.keyID) || !strings.Contains(got, c.host) {
			t.Errorf("Redacted = %q, want key id %q and host %q", got, c.keyID, c.host)
		}
		checksum := raw[strings.LastIndex(raw, ".")+1:]
		for _, leaked := range []string{secretOf(raw), checksum, "/agtk", "8443", "8787"} {
			if strings.Contains(got, leaked) {
				t.Errorf("Redacted = %q, which carries %q", got, leaked)
			}
		}
	}
}

// withSecret replaces raw's secret segment with 32 bytes of fill and fixes its
// checksum.
func withSecret(raw string, fill byte) string {
	parts := strings.Split(raw, ".")
	parts[3] = base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{fill}, 32))
	body := strings.Join(parts[:4], ".")
	sum := sha256.Sum256([]byte(body))
	b32 := base32.StdEncoding.WithPadding(base32.NoPadding)
	return body + "." + strings.ToLower(b32.EncodeToString(sum[:]))[:6]
}

func TestDestinationTellsEndpointsAndKeysApartAndIgnoresTheSecret(t *testing.T) {
	dest := func(raw string) string {
		t.Helper()
		tok, err := usagetoken.Parse(raw)
		if err != nil {
			t.Fatal(err)
		}
		return tok.Destination()
	}
	base := mint("https://usage.example.com/agtk", "k1")
	a := dest(base)
	if a == "" {
		t.Fatal("a token's Destination is empty")
	}
	if got := dest(withSecret(base, 0x5a)); got != a {
		t.Errorf("Destination differs for another secret of the same key: %q, %q", got, a)
	}
	if got := dest(mint("https://USAGE.example.com/agtk", "k1")); got != a {
		t.Errorf("Destination differs for the same endpoint with its host in another case: %q, %q", got, a)
	}
	for _, other := range []string{
		mint("https://usage.example.com/agtk", "k2"),
		mint("https://usage.example.com/other", "k1"),
		mint("https://dev.example.com/agtk", "k1"),
	} {
		if got := dest(other); got == a {
			t.Errorf("Destination of another key or endpoint equals %q", a)
		}
	}
	checksum := base[strings.LastIndex(base, ".")+1:]
	for _, leaked := range []string{secretOf(base), checksum, "usage.example.com", "/agtk", "k1"} {
		if strings.Contains(a, leaked) {
			t.Errorf("Destination = %q, which carries %q", a, leaked)
		}
	}
	if (usagetoken.Token{}).Destination() != "" {
		t.Error("the zero Token has a Destination")
	}
}

func TestTheZeroTokenIsNoToken(t *testing.T) {
	var tok usagetoken.Token
	if !tok.IsZero() || tok.String() != "" || tok.Endpoint() != "" || tok.KeyID() != "" {
		t.Errorf("zero Token = (%q, %q, %q)", tok.String(), tok.Endpoint(), tok.KeyID())
	}
	if tok.Redacted() == "" {
		t.Error("the zero Token redacts to nothing")
	}
}

func TestPlainHTTPIsAcceptedOnlyToLoopback(t *testing.T) {
	cases := []struct {
		endpoint string
		ok       bool
	}{
		{"http://127.0.0.1", true},
		{"http://127.255.0.9:9000", true},
		{"http://LOCALHOST:8787", true},
		{"http://[::1]", true},
		{"http://128.0.0.1", false},
		{"http://10.0.0.1", false},
		{"http://localhost.example.com", false},
		{"http://[::ffff:127.0.0.1]", false},
		{"http://[::2]", false},
		{"https://10.0.0.1", true},
	}
	for _, c := range cases {
		_, err := usagetoken.Parse(mint(c.endpoint, "k"))
		if c.ok && err != nil {
			t.Errorf("%s: refused: %v", c.endpoint, err)
		}
		if !c.ok {
			if err == nil {
				t.Errorf("%s: accepted", c.endpoint)
			} else if got := reasonOf(t, err); got != usagetoken.ReasonEndpoint {
				t.Errorf("%s: reason %q, want %q", c.endpoint, got, usagetoken.ReasonEndpoint)
			}
		}
	}
}

func TestATokenWithSurroundingWhitespaceIsNotParsed(t *testing.T) {
	raw := mint("https://usage.example.com", "k")
	for _, s := range []string{raw + "\n", " " + raw} {
		if _, err := usagetoken.Parse(s); err == nil {
			t.Errorf("Parse(%q) accepted untrimmed text", s)
		}
	}
}

// The ingest token is a credential of its own: neither the GitHub App's
// credential package nor the CLI is reachable from the package that reads it.
func TestThePackageImportsNeitherGithubappNorCli(t *testing.T) {
	const module = "github.com/pedromvgomes/agentic-toolkit/internal/"
	allowed := map[string]bool{module + "usagestate": true}
	paths, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	seen := 0
	for _, path := range paths {
		if strings.HasSuffix(path, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, path, nil, parser.ImportsOnly)
		if err != nil {
			t.Fatal(err)
		}
		seen++
		for _, imp := range f.Imports {
			p, _ := strconv.Unquote(imp.Path.Value)
			if strings.HasPrefix(p, module) && !allowed[p] {
				t.Errorf("%s imports %s; usagetoken imports no package of this module but usagestate", path, p)
			}
		}
	}
	if seen == 0 {
		t.Fatal("no source files found")
	}
}
