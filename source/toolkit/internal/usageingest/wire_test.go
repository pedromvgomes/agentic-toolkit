package usageingest

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/santhosh-tekuri/jsonschema/v6"
)

func TestAWireRowOmitsTheWorkingDirectory(t *testing.T) {
	w, ok := WireRow(testRow(0))
	if !ok {
		t.Fatal("a row with a timestamp was not sendable")
	}
	raw, err := json.Marshal(w)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "cwd") || strings.Contains(string(raw), "/Users/someone") {
		t.Errorf("the wire row carries the working directory: %s", raw)
	}
}

func TestAWireRowsTimestampIsUTCWithZ(t *testing.T) {
	w, _ := WireRow(testRow(0))
	if w.Timestamp != "2026-12-05T13:03:27.512Z" {
		t.Errorf("timestamp %q", w.Timestamp)
	}
	r := testRow(0)
	r.Timestamp = time.Date(2026, 12, 5, 14, 4, 1, 0, time.UTC)
	if w, _ := WireRow(r); w.Timestamp != "2026-12-05T14:04:01Z" {
		t.Errorf("timestamp %q", w.Timestamp)
	}
}

func TestAnEmptyBranchIsSentAsNull(t *testing.T) {
	r := testRow(0)
	r.GitBranch = ""
	w, _ := WireRow(r)
	raw, _ := json.Marshal(w)
	if !strings.Contains(string(raw), `"git_branch":null`) {
		t.Errorf("an empty branch is not null: %s", raw)
	}
}

func TestARowWithNoTimestampIsNotSendable(t *testing.T) {
	r := testRow(0)
	r.Timestamp = time.Time{}
	if _, ok := WireRow(r); ok {
		t.Error("a row with no timestamp is sendable")
	}
}

func encodedRows(t *testing.T, n, size int) []encodedRow {
	t.Helper()
	rows := make([]encodedRow, n)
	for i := range rows {
		rows[i] = encodedRow{json: bytes.Repeat([]byte("x"), size)}
	}
	return rows
}

func TestSplitKeepsEveryRequestWithinBothBounds(t *testing.T) {
	envelope := len(bodyPrefix) + len(bodySuffix)
	for _, tc := range []struct {
		name  string
		rows  []encodedRow
		sizes []int
	}{
		{"none", nil, nil},
		{"exactly 500", encodedRows(t, 500, 10), []int{500}},
		{"501", encodedRows(t, 501, 10), []int{500, 1}},
		// Two rows of this size and their comma fill a body exactly.
		{"exactly 1 MiB", encodedRows(t, 2, (MaxBodyBytes-envelope-1)/2), []int{2}},
		{"a byte over 1 MiB", encodedRows(t, 2, (MaxBodyBytes-envelope-1)/2+1), []int{1, 1}},
		{"a row over 1 MiB alone", encodedRows(t, 2, MaxBodyBytes), []int{1, 1}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			parts := split(tc.rows)
			var sizes []int
			total := 0
			for _, p := range parts {
				sizes = append(sizes, len(p))
				total += len(p)
				if got := len(body(p)); got != bodySize(p) {
					t.Errorf("bodySize %d, body %d", bodySize(p), got)
				}
				if len(p) > 1 && bodySize(p) > MaxBodyBytes {
					t.Errorf("a request of %d rows has %d bytes", len(p), bodySize(p))
				}
			}
			if fmt.Sprint(sizes) != fmt.Sprint(tc.sizes) || total != len(tc.rows) {
				t.Errorf("sizes %v, want %v", sizes, tc.sizes)
			}
		})
	}
}

func TestClassifyFollowsTheContractsTable(t *testing.T) {
	for status, want := range map[int]class{
		200: classAnswer, 201: classAnswer, 202: classAnswer, 299: classAnswer,
		400: classRefused, 422: classRefused,
		401: classAuth, 403: classAuth,
		404: classMisconfigured, 405: classMisconfigured,
		413: classTooLarge,
		429: classRateLimited,
		500: classRetry, 502: classRetry, 503: classRetry, 504: classRetry,
		100: classRetry, 302: classRetry, 409: classRetry,
	} {
		if got := classify(status); got != want {
			t.Errorf("classify(%d) = %d, want %d", status, got, want)
		}
	}
}

func TestRetryAfterReadsSecondsAndDatesCappedAtThirtySeconds(t *testing.T) {
	now := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		value string
		want  time.Duration
		ok    bool
	}{
		{"", 0, false},
		{"7", 7 * time.Second, true},
		{" 7 ", 7 * time.Second, true},
		{"0", 0, true},
		{"30", MaxRetryAfter, true},
		{"3600", MaxRetryAfter, true},
		{"99999999999999999", MaxRetryAfter, true},
		{"-1", 0, false},
		{"soon", 0, false},
		{now.Add(10 * time.Second).Format(http.TimeFormat), 10 * time.Second, true},
		{now.Add(time.Hour).Format(http.TimeFormat), MaxRetryAfter, true},
		{now.Add(-time.Minute).Format(http.TimeFormat), 0, false},
	} {
		got, ok := retryAfter(tc.value, now)
		if got != tc.want || ok != tc.ok {
			t.Errorf("retryAfter(%q) = %v, %v; want %v, %v", tc.value, got, ok, tc.want, tc.ok)
		}
	}
}

func TestAnHTTPDateRetryAfterIsMeasuredFromNow(t *testing.T) {
	now := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	doer := &fakeDoer{replies: []reply{
		{status: 429, header: http.Header{"Retry-After": {now.Add(12 * time.Second).Format(http.TimeFormat)}}},
		{status: 200, body: accepted(1)},
	}}
	sl := &sleeps{}
	s, err := NewSender(testToken(t), Options{Doer: doer, Sleep: sl.sleep, Now: func() time.Time { return now }})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Send(context.Background(), testRows(1)); err != nil {
		t.Fatal(err)
	}
	if len(sl.waits) != 1 || sl.waits[0] != 12*time.Second {
		t.Errorf("waits %v, want [12s]", sl.waits)
	}
}

// The sender's own request bodies are batches by the contract's schema, for
// full rows, rows with every nullable field null, and the empty probe.
func TestTheSendersBodiesValidateAgainstTheBatchSchema(t *testing.T) {
	schema := compileContract(t)["batch-"]
	doer := &fakeDoer{answer: acceptAll}
	s, _ := newTestSender(t, doer, false)
	rows := testRows(3)
	rows[1].GitBranch = ""
	rows[1].Identity.Project, rows[1].Identity.Repo, rows[1].Identity.AccountUUID = nil, nil, nil
	rows[1].Identity.Host = "cloud"
	rows[2].Timestamp = time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	if _, err := s.Send(context.Background(), rows); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Probe(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(doer.requests) != 2 {
		t.Fatalf("%d requests", len(doer.requests))
	}
	for i, r := range doer.requests {
		doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(r.body))
		if err != nil {
			t.Fatal(err)
		}
		if err := schema.Validate(doc); err != nil {
			t.Errorf("request %d does not validate: %v\n%s", i, err, r.body)
		}
	}
}

func fixtures(t *testing.T, kind, prefix string) []string {
	t.Helper()
	paths, err := filepath.Glob(filepath.Join(contractDir, "examples", kind, prefix+"*.json"))
	if err != nil || len(paths) == 0 {
		t.Fatalf("no %s %s examples: %v", kind, prefix, err)
	}
	return paths
}

func TestTheResponseTypeParsesEveryValidResponseAndRefusesEveryInvalidOne(t *testing.T) {
	for _, kind := range []string{"valid", "invalid"} {
		for _, path := range fixtures(t, kind, "response-") {
			t.Run(kind+"/"+filepath.Base(path), func(t *testing.T) {
				data, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				_, err = ParseResponse(data)
				if kind == "valid" && err != nil {
					t.Errorf("refused: %v", err)
				}
				if kind == "invalid" && err == nil {
					t.Error("parsed")
				}
			})
		}
	}
}

func TestTheUnauthorizedBodyParsesEveryValidExampleAndRefusesEveryInvalidOne(t *testing.T) {
	for _, kind := range []string{"valid", "invalid"} {
		for _, path := range fixtures(t, kind, "unauthorized-") {
			t.Run(kind+"/"+filepath.Base(path), func(t *testing.T) {
				data, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				tok, err := ParseUnauthorized(data)
				if kind == "valid" && (err != nil || tok.State != TokenRevoked) {
					t.Errorf("refused: %v", err)
				}
				if kind == "invalid" && err == nil {
					t.Error("parsed")
				}
			})
		}
	}
}

func TestTheSomeRejectedFixtureParsesToItsRejection(t *testing.T) {
	data, err := os.ReadFile(filepath.Join(contractDir, "examples", "valid", "response-some-rejected.json"))
	if err != nil {
		t.Fatal(err)
	}
	resp, err := ParseResponse(data)
	if err != nil {
		t.Fatal(err)
	}
	if resp.Accepted != 1 || len(resp.Rejected) != 1 || resp.Rejected[0].Reason != "model is empty" || resp.Token.ExpiresAt == nil {
		t.Errorf("parsed %+v", resp)
	}
}

func TestResponseNumbersAreIntegersHoweverTheyAreWritten(t *testing.T) {
	body := func(version, accepted string) []byte {
		return []byte(`{"schema_version":` + version + `,"accepted":` + accepted + `,"rejected":[],"token":{"state":"active","expires_at":null}}`)
	}
	for _, c := range []struct {
		version, accepted string
		want              int
		ok                bool
	}{
		{"1", "2", 2, true},
		{"1.0", "2.0", 2, true},
		{"1e0", "2E0", 2, true},
		{"1", "0.5", 0, false},
		{"1", "1e400", 0, false},
		{"1", "0.99999999999999999", 0, false},
		{"1", "1.00000000000000001", 0, false},
		{"1", "2.0e0", 2, true},
		{"1", "20e-1", 2, true},
		{"1", "9007199254740993.0", 0, false},
		{"1", "1e999999999", 0, false},
		{"1", "-1.0", 0, false},
		{"1", `"2"`, 0, false},
		{"1", "null", 0, false},
		{"1.5", "2", 0, false},
		{"2.0", "2", 0, false},
		{`"1"`, "2", 0, false},
	} {
		got, err := ParseResponse(body(c.version, c.accepted))
		if (err == nil) != c.ok || (c.ok && got.Accepted != c.want) {
			t.Errorf("schema_version %s, accepted %s: got %+v, %v, want accepted %d, ok %v", c.version, c.accepted, got, err, c.want, c.ok)
		}
	}
	if _, err := ParseUnauthorized([]byte(`{"schema_version":1.0,"token":{"state":"revoked","expires_at":null}}`)); err != nil {
		t.Errorf("ParseUnauthorized with schema_version 1.0: %v", err)
	}
}

func TestAPlainIntegerBeyondTwoToTheFiftyThirdIsRefused(t *testing.T) {
	body := func(accepted string) []byte {
		return []byte(`{"schema_version":1,"accepted":` + accepted + `,"rejected":[],"token":{"state":"active","expires_at":null}}`)
	}
	for _, c := range []struct {
		accepted string
		want     int
		ok       bool
	}{
		{"1", 1, true},
		{"9007199254740992", 9007199254740992, true},
		{"9007199254740993", 0, false},
		{"9223372036854775807", 0, false},
	} {
		got, err := ParseResponse(body(c.accepted))
		if (err == nil) != c.ok || (c.ok && got.Accepted != c.want) {
			t.Errorf("accepted %s: got %+v, %v, want accepted %d, ok %v", c.accepted, got, err, c.want, c.ok)
		}
	}
}

func TestANumberWithAHugeExponentIsRefusedWithoutReadingIt(t *testing.T) {
	body := []byte(`{"schema_version":1,"accepted":1e999999999,"rejected":[],"token":{"state":"active","expires_at":null}}`)
	start := time.Now()
	if _, err := ParseResponse(body); err == nil {
		t.Error("ParseResponse accepted 1e999999999 as a count")
	}
	if d := time.Since(start); d > time.Second {
		t.Errorf("ParseResponse took %v over a huge exponent, want it refused before reading the number", d)
	}
}

func TestANumberLiteralLongerThanTheBoundIsRefused(t *testing.T) {
	body := []byte(`{"schema_version":1,"accepted":2.` + strings.Repeat("0", 80) + `,"rejected":[],"token":{"state":"active","expires_at":null}}`)
	if _, err := ParseResponse(body); err == nil {
		t.Error("ParseResponse accepted a count written in more bytes than the bound")
	}
}
