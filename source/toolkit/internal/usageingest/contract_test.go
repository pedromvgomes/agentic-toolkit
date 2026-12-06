package usageingest

import (
	"bytes"
	"crypto/sha256"
	"encoding/base32"
	"encoding/base64"
	"encoding/json"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/santhosh-tekuri/jsonschema/v6"
)

// contractDir is the v1 ingest contract, which lives outside the Go module
// so the Worker's tests read the same files.
var contractDir = filepath.Join("..", "..", "..", "..", "contracts", "usage-ingest", "v1")

// schemaBase is the prefix of every v1 schema's $id.
const schemaBase = "https://github.com/pedromvgomes/agentic-toolkit/contracts/usage-ingest/v1/"

// examplePrefixes maps an example's file-name prefix to the schema it is a
// body of, as the contract's README lists them.
var examplePrefixes = map[string]string{
	"batch-":           "batch.schema.json",
	"response-":        "response.schema.json",
	"unauthorized-":    "response.schema.json#/$defs/unauthorized",
	"device-request-":  "login.schema.json#/$defs/device_request",
	"device-response-": "login.schema.json#/$defs/device_response",
	"token-request-":   "login.schema.json#/$defs/token_request",
	"token-response-":  "login.schema.json#/$defs/token_response",
	"token-error-":     "login.schema.json#/$defs/token_error",
}

// compileContract compiles every schema an example names. Compiling checks
// each schema against the 2020-12 metaschema, and format is asserted because
// the contract relies on it.
func compileContract(t *testing.T) map[string]*jsonschema.Schema {
	t.Helper()
	c := jsonschema.NewCompiler()
	c.DefaultDraft(jsonschema.Draft2020)
	c.AssertFormat()
	for _, name := range []string{"batch.schema.json", "response.schema.json", "login.schema.json"} {
		doc := readJSON(t, filepath.Join(contractDir, name))
		id, _ := doc.(map[string]any)["$id"].(string)
		if id != schemaBase+name {
			t.Fatalf("%s: $id is %q, want %q", name, id, schemaBase+name)
		}
		if err := c.AddResource(id, doc); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}
	schemas := map[string]*jsonschema.Schema{}
	for prefix, loc := range examplePrefixes {
		sch, err := c.Compile(schemaBase + loc)
		if err != nil {
			t.Fatalf("compiling %s: %v", loc, err)
		}
		schemas[prefix] = sch
	}
	return schemas
}

func readJSON(t *testing.T, path string) any {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	return doc
}

// schemaFor returns the prefix an example's file name starts with, failing
// the test when it starts with none.
func schemaFor(t *testing.T, name string) string {
	t.Helper()
	for prefix := range examplePrefixes {
		if strings.HasPrefix(name, prefix) {
			return prefix
		}
	}
	t.Fatalf("%s names no schema: its file name starts with none of the README's prefixes", name)
	return ""
}

func examples(t *testing.T, kind string) []string {
	t.Helper()
	paths, err := filepath.Glob(filepath.Join(contractDir, "examples", kind, "*.json"))
	if err != nil {
		t.Fatal(err)
	}
	if len(paths) == 0 {
		t.Fatalf("no examples under examples/%s", kind)
	}
	sort.Strings(paths)
	return paths
}

func TestTheSchemasAcceptEveryValidExample(t *testing.T) {
	schemas := compileContract(t)
	for _, path := range examples(t, "valid") {
		name := filepath.Base(path)
		t.Run(name, func(t *testing.T) {
			if err := schemas[schemaFor(t, name)].Validate(readJSON(t, path)); err != nil {
				t.Errorf("rejected: %v", err)
			}
		})
	}
}

func TestTheSchemasRejectEveryInvalidExample(t *testing.T) {
	schemas := compileContract(t)
	for _, path := range examples(t, "invalid") {
		name := filepath.Base(path)
		t.Run(name, func(t *testing.T) {
			if err := schemas[schemaFor(t, name)].Validate(readJSON(t, path)); err == nil {
				t.Error("accepted")
			}
		})
	}
}

// Every schema is exercised from both sides, so a schema that accepts
// everything, or nothing, fails here.
func TestEverySchemaHasAValidAndAnInvalidExample(t *testing.T) {
	for _, kind := range []string{"valid", "invalid"} {
		seen := map[string]bool{}
		for _, path := range examples(t, kind) {
			seen[schemaFor(t, filepath.Base(path))] = true
		}
		for prefix := range examplePrefixes {
			if !seen[prefix] {
				t.Errorf("no %s example starts with %q", kind, prefix)
			}
		}
	}
}

func TestABatchHoldsAtMost500Rows(t *testing.T) {
	schema := compileContract(t)["batch-"]
	example := readJSON(t, filepath.Join(contractDir, "examples", "valid", "batch-two-rows.json")).(map[string]any)
	row := example["rows"].([]any)[0]
	batch := func(n int) map[string]any {
		rows := make([]any, n)
		for i := range rows {
			rows[i] = row
		}
		return map[string]any{"schema_version": json.Number("1"), "rows": rows}
	}
	if err := schema.Validate(batch(500)); err != nil {
		t.Errorf("500 rows rejected: %v", err)
	}
	if err := schema.Validate(batch(501)); err == nil {
		t.Error("501 rows accepted")
	}
}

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

func readTokenVectors(t *testing.T) tokenVectors {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(contractDir, "examples", "tokens.json"))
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

var (
	b64     = base64.RawURLEncoding.Strict()
	b32     = base32.StdEncoding.WithPadding(base32.NoPadding)
	keyIDRE = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
)

// parseToken applies token.md's checks in its order and returns the decoded
// endpoint and key id, or the reason the first failing check names.
func parseToken(token string) (endpoint, keyID, reason string) {
	parts := strings.Split(token, ".")
	if len(parts) != 5 {
		return "", "", "parts"
	}
	if parts[0] != "agtk_v1" {
		return "", "", "prefix"
	}
	body := token[:strings.LastIndex(token, ".")]
	sum := sha256.Sum256([]byte(body))
	if parts[4] != strings.ToLower(b32.EncodeToString(sum[:]))[:6] {
		return "", "", "checksum"
	}
	ep, ok := canonicalBase64URL(parts[1])
	if !ok {
		return "", "", "endpoint_encoding"
	}
	if !validEndpoint(string(ep)) {
		return "", "", "endpoint"
	}
	if !keyIDRE.MatchString(parts[2]) {
		return "", "", "key_id"
	}
	if secret, ok := canonicalBase64URL(parts[3]); !ok || len(secret) != 32 {
		return "", "", "secret"
	}
	return string(ep), parts[2], ""
}

// canonicalBase64URL decodes s as unpadded base64url and reports whether
// re-encoding reproduces s, which refuses padding and non-zero trailing bits.
func canonicalBase64URL(s string) ([]byte, bool) {
	b, err := b64.DecodeString(s)
	if err != nil || b64.EncodeToString(b) != s {
		return nil, false
	}
	return b, true
}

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

func isLoopback(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// sameEndpoint compares two endpoints after lower-casing scheme and host,
// and normalises nothing else.
func sameEndpoint(a, b string) bool {
	norm := func(s string) string {
		u, err := url.Parse(s)
		if err != nil {
			return s
		}
		u.Scheme = strings.ToLower(u.Scheme)
		u.Host = strings.ToLower(u.Host)
		return u.String()
	}
	return norm(a) == norm(b)
}

func TestEveryValidTokenVectorParsesToItsEndpointAndKeyID(t *testing.T) {
	for _, v := range readTokenVectors(t).Valid {
		t.Run(v.Name, func(t *testing.T) {
			endpoint, keyID, reason := parseToken(v.Token)
			if reason != "" {
				t.Fatalf("rejected for %s", reason)
			}
			if endpoint != v.Endpoint || keyID != v.KeyID {
				t.Errorf("parsed (%q, %q), want (%q, %q)", endpoint, keyID, v.Endpoint, v.KeyID)
			}
		})
	}
}

func TestEveryInvalidTokenVectorIsRejectedForItsReason(t *testing.T) {
	for _, v := range readTokenVectors(t).Invalid {
		t.Run(v.Name, func(t *testing.T) {
			if _, _, reason := parseToken(v.Token); reason != v.Reason {
				t.Errorf("reason %q, want %q", reason, v.Reason)
			}
		})
	}
}

func TestEndpointComparisonVectors(t *testing.T) {
	for _, v := range readTokenVectors(t).Comparisons {
		if got := sameEndpoint(v.A, v.B); got != v.Same {
			t.Errorf("same(%q, %q) = %v, want %v", v.A, v.B, got, v.Same)
		}
	}
}

// A token the login route returns is a token by token.md's rules, not only
// by the schema's pattern.
func TestTheTokenResponseExamplesCarryValidTokens(t *testing.T) {
	paths, err := filepath.Glob(filepath.Join(contractDir, "examples", "valid", "token-response-*.json"))
	if err != nil || len(paths) == 0 {
		t.Fatalf("no valid token-response examples: %v", err)
	}
	for _, path := range paths {
		token, _ := readJSON(t, path).(map[string]any)["token"].(string)
		if _, _, reason := parseToken(token); reason != "" {
			t.Errorf("%s: token rejected for %s", filepath.Base(path), reason)
		}
	}
}
