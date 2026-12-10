package usageingest

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/pedromvgomes/agentic-toolkit/internal/usage"
)

func TestARetryAfterDateEqualToNowLeavesTheWaitToTheBackoff(t *testing.T) {
	now := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	if got, ok := retryAfter(now.Format(http.TimeFormat), now); got != 0 || ok {
		t.Errorf("retryAfter(now) = %v, %v; want 0, false", got, ok)
	}
}

func TestARequestCarriesAcceptJSON(t *testing.T) {
	doer := &fakeDoer{answer: acceptAll}
	s, _ := newTestSender(t, doer, false)
	if _, err := s.Send(context.Background(), testRows(1)); err != nil {
		t.Fatal(err)
	}
	if got := doer.requests[0].header.Get("Accept"); got != "application/json" {
		t.Errorf("Accept %q, want application/json", got)
	}
}

func TestARequestThatCannotBeBuiltReportsNoStatus(t *testing.T) {
	s, _ := newTestSender(t, &fakeDoer{}, true)
	s.url = "http://bad host/v1/ingest"
	_, err := s.Send(context.Background(), testRows(1))
	if e := sendError(t, err, KindFailed); e.Status != 0 {
		t.Errorf("Status %d, want 0 for a request that was never sent", e.Status)
	}
}

func TestARowFillingARequestExactlyIsSentAndOneByteMoreIsTooLarge(t *testing.T) {
	bodyLen := func(branch int) int {
		r := testRow(0)
		r.GitBranch = strings.Repeat("a", branch)
		w, ok := WireRow(r)
		if !ok {
			t.Fatal("test row has no timestamp")
		}
		raw, err := json.Marshal(w)
		if err != nil {
			t.Fatal(err)
		}
		return len(body([]encodedRow{{json: raw}}))
	}
	fit := MaxBodyBytes - (bodyLen(1) - 1)
	if got := bodyLen(fit); got != MaxBodyBytes {
		t.Fatalf("a branch of %d bytes makes a body of %d, want %d", fit, got, MaxBodyBytes)
	}

	doer := &fakeDoer{answer: acceptAll}
	s, _ := newTestSender(t, doer, false)
	row := testRow(0)
	row.GitBranch = strings.Repeat("a", fit)
	res, err := s.Send(context.Background(), []usage.Row{row})
	if err != nil {
		t.Fatal(err)
	}
	if res.Accepted != 1 || len(res.Rejected) != 0 || len(doer.requests) != 1 || len(doer.requests[0].body) != MaxBodyBytes {
		t.Errorf("a body of exactly %d bytes: result %+v, %d requests", MaxBodyBytes, res, len(doer.requests))
	}

	doer = &fakeDoer{answer: acceptAll}
	s, _ = newTestSender(t, doer, false)
	row.GitBranch += "a"
	res, err = s.Send(context.Background(), []usage.Row{row})
	if err != nil {
		t.Fatal(err)
	}
	want := []Rejection{{SessionID: row.SessionID, MessageID: row.MessageID, Reason: ReasonTooLarge}}
	if len(doer.requests) != 0 || !reflect.DeepEqual(res.Rejected, want) {
		t.Errorf("a body of %d bytes: result %+v, %d requests; want it rejected as too large and not sent", MaxBodyBytes+1, res, len(doer.requests))
	}
}

func TestAnAnswerOfExactlyTheBoundIsRead(t *testing.T) {
	answer := accepted(1)
	exact := strings.Repeat(" ", maxResponseBytes-len(answer)) + answer
	doer := &fakeDoer{answer: func(*http.Request, int) reply { return reply{status: http.StatusOK, body: exact} }}
	s, _ := newTestSender(t, doer, true)
	res, err := s.Send(context.Background(), testRows(1))
	if err != nil {
		t.Fatal(err)
	}
	if res.Accepted != 1 {
		t.Errorf("Accepted %d, want 1", res.Accepted)
	}
}

func TestAReasonOfExactlyTheBoundIsKeptWhole(t *testing.T) {
	s, _ := newTestSender(t, &fakeDoer{}, false)
	text := strings.Repeat("a", maxReasonBytes)
	if got := s.reason(text); got != text {
		t.Errorf("reason of %d bytes came back as %d bytes", len(text), len(got))
	}
}

func TestAReasonOfOnlyContinuationBytesIsCutToNothing(t *testing.T) {
	s, _ := newTestSender(t, &fakeDoer{}, false)
	if got := s.reason(strings.Repeat("\x80", maxReasonBytes+44)); got != "" {
		t.Errorf("reason = %q, want it cut to nothing", got)
	}
}

func TestSplitFillsARequestToTheByteAndNoFurther(t *testing.T) {
	envelope := len(bodyPrefix) + len(bodySuffix)
	rows := func(sizes ...int) []encodedRow {
		out := make([]encodedRow, len(sizes))
		for i, n := range sizes {
			out[i] = encodedRow{json: bytes.Repeat([]byte("x"), n)}
		}
		return out
	}
	sizesOf := func(parts [][]encodedRow) []int {
		var out []int
		for _, p := range parts {
			out = append(out, len(p))
		}
		return out
	}
	// Three rows and their two commas fill a body to total bytes.
	three := func(total int) []encodedRow {
		rest := total - envelope - 2
		return rows(rest/3, rest/3+1, rest-rest/3-rest/3-1)
	}
	for _, tc := range []struct {
		name string
		rows []encodedRow
		want []int
	}{
		{"three rows filling a body exactly", three(MaxBodyBytes), []int{3}},
		{"three rows one byte over", three(MaxBodyBytes + 1), []int{2, 1}},
		{"two rows filling a body exactly", rows(300000, MaxBodyBytes-envelope-1-300000), []int{2}},
		{"two rows one byte over", rows(300000, MaxBodyBytes-envelope-300000), []int{1, 1}},
		// The second request starts from the envelope alone: a third and
		// fourth row one byte over it do not fit.
		{"a request begun after a split is counted from its envelope", rows(MaxBodyBytes-100, 500000, MaxBodyBytes-envelope-500000), []int{1, 1, 1}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := sizesOf(split(tc.rows)); !reflect.DeepEqual(got, tc.want) {
				t.Errorf("split sizes %v, want %v", got, tc.want)
			}
		})
	}
}

func TestIntegralRefusesWhatIsNotAnIntegerInRange(t *testing.T) {
	for _, tc := range []struct {
		raw  string
		want int
		ok   bool
	}{
		{"", 0, false},
		{`"5"`, 0, false},
		{"null", 0, false},
		{"abc", 0, false},
		{"1.5", 0, false},
		{"1e30", 0, false},
		{"1e17", 0, false},
		{"2.0", 2, true},
		{"2." + strings.Repeat("0", 62), 2, true},
		{"2." + strings.Repeat("0", 63), 0, false},
		{"-9007199254740992", -9007199254740992, true},
		{"0e100", 0, true},
		{"0e101", 0, false},
		{"9e0", 9, true},
		{"4/2", 0, false},
	} {
		if got, ok := integral([]byte(tc.raw)); got != tc.want || ok != tc.ok {
			t.Errorf("integral(%q) = %d, %v; want %d, %v", tc.raw, got, ok, tc.want, tc.ok)
		}
	}
}

func TestTheDialerGivesUpAfterThirtySecondsAndKeepsAliveEveryThirty(t *testing.T) {
	d := newDialer()
	if d.Timeout != 30*time.Second || d.KeepAlive != 30*time.Second {
		t.Errorf("dialer timeout %s, keep-alive %s; want 30s each", d.Timeout, d.KeepAlive)
	}
}
