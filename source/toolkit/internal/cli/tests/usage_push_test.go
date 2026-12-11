package tests

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/pedromvgomes/agentic-toolkit/internal/usage"
	"github.com/pedromvgomes/agentic-toolkit/internal/usagestate"
)

// Exit codes of `agtk usage push`.
const (
	pushMisconfigured = 3
	pushAuth          = 4
	pushRejected      = 5
	pushDelivery      = 6
)

// pushTranscript is a session of two finished assistant messages, msg_1 and
// msg_2, in session sess-1.
const pushTranscript = `{"type":"assistant","sessionId":"sess-1","version":"2.0.0","timestamp":"2026-10-10T06:42:53.777Z","isSidechain":false,"entrypoint":"cli","cwd":"/work/example","gitBranch":"main","message":{"id":"msg_1","model":"claude-opus-5-5","stop_reason":"end_turn","usage":{"input_tokens":10,"output_tokens":100}}}
{"type":"assistant","sessionId":"sess-1","version":"2.0.0","timestamp":"2026-10-10T06:42:54.777Z","isSidechain":false,"entrypoint":"cli","cwd":"/work/example","gitBranch":"main","message":{"id":"msg_2","model":"claude-opus-5-5","stop_reason":"end_turn","usage":{"input_tokens":1,"output_tokens":2}}}
`

// pushTranscriptRel is where pushTranscript is written under the projects
// directory.
const pushTranscriptRel = "-work-example/sess-1.jsonl"

// ingestRow is the part of a posted row the test server reads.
type ingestRow struct {
	SessionID string  `json:"session_id"`
	MessageID string  `json:"message_id"`
	UserEmail *string `json:"user_email"`
	Project   *string `json:"project"`
	Repo      *string `json:"repo"`
	Host      string  `json:"host"`
}

// ingestAnswer answers the call-th request (from 1) carrying rows. A stalling
// answer waits on r's context and returns status 0, which writes nothing.
type ingestAnswer func(call int, rows []ingestRow, r *http.Request) (status int, body string)

// ingestServer is a test endpoint that records every request it is sent.
type ingestServer struct {
	*httptest.Server
	mu    sync.Mutex
	calls int
	rows  []ingestRow
	auth  []string
}

func newIngestServer(t *testing.T, answer ingestAnswer) *ingestServer {
	t.Helper()
	s := &ingestServer{}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/ingest" {
			http.Error(w, "unexpected route", http.StatusNotFound)
			return
		}
		data, _ := io.ReadAll(r.Body)
		var doc struct {
			Rows []ingestRow `json:"rows"`
		}
		_ = json.Unmarshal(data, &doc)
		s.mu.Lock()
		s.calls++
		call := s.calls
		s.rows = append(s.rows, doc.Rows...)
		s.auth = append(s.auth, r.Header.Get("Authorization"))
		s.mu.Unlock()
		status, body := answer(call, doc.Rows, r)
		if status == 0 {
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(s.Close)
	return s
}

// requests reports how many requests the server was sent.
func (s *ingestServer) requests() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.calls
}

// messageIDs lists the message ids of every row the server was sent.
func (s *ingestServer) messageIDs() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	ids := make([]string, len(s.rows))
	for i, r := range s.rows {
		ids[i] = r.MessageID
	}
	return ids
}

// sentRows copies every row the server was sent.
func (s *ingestServer) sentRows() []ingestRow {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]ingestRow(nil), s.rows...)
}

// answerBody is a 2xx body accepting every row but those named in rejected,
// with the token in state and expiring at expiresAt ("null" for none).
func answerBody(rows []ingestRow, rejected map[string]string, state, expiresAt string) string {
	var rej []string
	accepted := 0
	for _, r := range rows {
		if reason, ok := rejected[r.MessageID]; ok {
			rej = append(rej, fmt.Sprintf(`{"session_id":%q,"message_id":%q,"reason":%q}`, r.SessionID, r.MessageID, reason))
			continue
		}
		accepted++
	}
	return fmt.Sprintf(`{"schema_version":1,"accepted":%d,"rejected":[%s],"token":{"state":%q,"expires_at":%s}}`,
		accepted, strings.Join(rej, ","), state, expiresAt)
}

// acceptEvery answers every request accepting all its rows, the token active.
func acceptEvery(_ int, rows []ingestRow, _ *http.Request) (int, string) {
	return http.StatusOK, answerBody(rows, nil, "active", "null")
}

// pushToken is a v1 ingest token naming endpoint, as text, and its secret
// segment.
func pushToken(t *testing.T, endpoint string) (token, secret string) {
	t.Helper()
	token = ingestToken(t, endpoint).String()
	return token, strings.Split(token, ".")[3]
}

// pushMode is how a case runs `agtk usage push`: as a command, staging every
// recent transcript, or as a Claude Code hook given the session's transcript
// in its payload.
type pushMode struct {
	name string
	hook bool
}

var pushModes = []pushMode{{name: "command"}, {name: "hook", hook: true}}

// pushCase is one run of `agtk usage push` against a test endpoint.
type pushCase struct {
	mode pushMode
	// opts are the run's options; the transcript, unless noTranscript, and
	// the hook payload are added to them.
	opts         binaryOptions
	noTranscript bool
}

// runPush runs c, its token naming srv when opts carries none.
func runPush(t *testing.T, c pushCase) binaryRun {
	t.Helper()
	opts := c.opts
	if !c.noTranscript {
		if opts.Transcripts == nil {
			opts.Transcripts = map[string]string{}
		}
		opts.Transcripts[pushTranscriptRel] = pushTranscript
	}
	if !c.mode.hook {
		return runBinaryWith(t, opts, "usage", "push", "--all")
	}
	if opts.Home == "" {
		opts.Home = t.TempDir()
	}
	payload := map[string]string{"session_id": "sess-1", "hook_event_name": "Stop"}
	if !c.noTranscript {
		payload["transcript_path"] = filepath.Join(opts.Home, ".claude", "projects", pushTranscriptRel)
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	opts.Stdin = string(raw)
	return runBinaryWith(t, opts, "usage", "push", "--hook")
}

// wantPushCode checks the run's exit code: want as a command, 0 as a hook,
// which also prints nothing.
func wantPushCode(t *testing.T, mode pushMode, run binaryRun, want int) {
	t.Helper()
	if mode.hook {
		if run.Code != 0 || run.Stdout != "" || run.Stderr != "" {
			t.Fatalf("hook: exit %d, stdout %q, stderr %q; want exit 0 and nothing printed", run.Code, run.Stdout, run.Stderr)
		}
		return
	}
	if run.Code != want {
		t.Fatalf("exit %d, want %d; stdout %q, stderr %q", run.Code, want, run.Stdout, run.Stderr)
	}
}

// stateFile reads a file of the usage state directory, "" when it is absent.
func stateFile(t *testing.T, run binaryRun, name string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(run.StateDir, name))
	if os.IsNotExist(err) {
		return ""
	}
	if err != nil {
		t.Fatalf("read %s: %v", name, err)
	}
	return string(data)
}

// pendingBatches counts the batches left in the Outbox.
func pendingBatches(t *testing.T, run binaryRun) int {
	t.Helper()
	entries, err := os.ReadDir(filepath.Join(run.StateDir, "outbox"))
	if os.IsNotExist(err) {
		return 0
	}
	if err != nil {
		t.Fatalf("read the Outbox: %v", err)
	}
	n := 0
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".json") && !strings.HasPrefix(e.Name(), ".") {
			n++
		}
	}
	return n
}

// wantNoSecret checks that neither the token nor its secret reached the
// run's output or its logs.
func wantNoSecret(t *testing.T, run binaryRun, token, secret string) {
	t.Helper()
	places := map[string]string{
		"stdout":         run.Stdout,
		"stderr":         run.Stderr,
		"hook.log":       stateFile(t, run, "hook.log"),
		"hook.log.1":     stateFile(t, run, "hook.log.1"),
		"rejected.log":   stateFile(t, run, "rejected.log"),
		"rejected.log.1": stateFile(t, run, "rejected.log.1"),
	}
	for name, text := range places {
		if strings.Contains(text, secret) || strings.Contains(text, token) {
			t.Errorf("the token's secret appears in %s: %q", name, text)
		}
	}
}

// forEachPushMode runs body as a parallel subtest per mode.
func forEachPushMode(t *testing.T, body func(t *testing.T, mode pushMode)) {
	t.Helper()
	t.Parallel()
	for _, mode := range pushModes {
		t.Run(mode.name, func(t *testing.T) {
			t.Parallel()
			body(t, mode)
		})
	}
}

func TestUsagePushStampsAFlushOnceItDrainsTheOutbox(t *testing.T) {
	forEachPushMode(t, func(t *testing.T, mode pushMode) {
		srv := newIngestServer(t, acceptEvery)
		token, _ := pushToken(t, srv.URL)

		run := runPush(t, pushCase{mode: mode, opts: binaryOptions{Token: token}})

		wantPushCode(t, mode, run, 0)
		if n := pendingBatches(t, run); n != 0 {
			t.Errorf("%d batches left in the Outbox, want 0", n)
		}
		if flush := stateFile(t, run, "flush.json"); !strings.Contains(flush, "last_flush") {
			t.Errorf("flush.json = %q, want a complete flush stamped", flush)
		}
	})
}

func TestUsagePushStampsNoFlushWhenABatchIsStagedWhileItDelivers(t *testing.T) {
	forEachPushMode(t, func(t *testing.T, mode pushMode) {
		home := t.TempDir()
		stateDir := filepath.Join(home, ".state", "agentic-toolkit", "usage")
		other := filepath.Join(t.TempDir(), "other.jsonl")
		if err := os.WriteFile(other, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		// The endpoint stages a batch of its own before answering, as a push
		// staging under the state lock does while this one sends its snapshot.
		srv := newIngestServer(t, func(call int, rows []ingestRow, r *http.Request) (int, string) {
			if call == 1 {
				store, err := usagestate.Open(stateDir)
				if err != nil {
					t.Errorf("Open: %v", err)
				} else if _, err := store.Stage(other, []usage.Row{{Harness: usage.Harness, SessionID: "sess-2", MessageID: "msg_concurrent", Model: "claude-opus-5-5", InputTokens: 1, OutputTokens: 1}}); err != nil {
					t.Errorf("Stage: %v", err)
				}
			}
			return acceptEvery(call, rows, r)
		})
		token, _ := pushToken(t, srv.URL)

		run := runPush(t, pushCase{mode: mode, opts: binaryOptions{Home: home, Token: token}})

		wantPushCode(t, mode, run, 0)
		if got := strings.Join(srv.messageIDs(), ","); got != "msg_1,msg_2" {
			t.Errorf("rows sent = %q, want the snapshot's msg_1,msg_2 alone", got)
		}
		if n := pendingBatches(t, run); n != 1 {
			t.Errorf("%d batches in the Outbox, want the concurrently staged batch left pending", n)
		}
		if flush := stateFile(t, run, "flush.json"); strings.Contains(flush, "last_flush") {
			t.Errorf("flush.json = %q, want no complete flush stamped while a batch is pending", flush)
		}
	})
}

func TestUsagePushDeliversTheSessionAndEmptiesTheOutbox(t *testing.T) {
	forEachPushMode(t, func(t *testing.T, mode pushMode) {
		srv := newIngestServer(t, acceptEvery)
		token, secret := pushToken(t, srv.URL)

		run := runPush(t, pushCase{mode: mode, opts: binaryOptions{Token: token}})

		wantPushCode(t, mode, run, 0)
		if got := strings.Join(srv.messageIDs(), ","); got != "msg_1,msg_2" {
			t.Errorf("rows sent = %q, want msg_1,msg_2", got)
		}
		for _, h := range srv.auth {
			if h != "Bearer "+token {
				t.Errorf("Authorization = %q, want the token as a bearer", h)
			}
		}
		if n := pendingBatches(t, run); n != 0 {
			t.Errorf("%d batches left in the Outbox, want 0", n)
		}
		if !mode.hook && !strings.Contains(run.Stdout, "2 rows accepted, 0 rejected") {
			t.Errorf("stdout = %q, want the accepted and rejected counts", run.Stdout)
		}
		wantNoSecret(t, run, token, secret)
	})
}

func TestUsagePushAcknowledgesAndLogsRejectedRowsAndExitsFive(t *testing.T) {
	forEachPushMode(t, func(t *testing.T, mode pushMode) {
		srv := newIngestServer(t, func(_ int, rows []ingestRow, _ *http.Request) (int, string) {
			return http.StatusOK, answerBody(rows, map[string]string{"msg_2": "model is not known"}, "active", "null")
		})
		token, secret := pushToken(t, srv.URL)

		run := runPush(t, pushCase{mode: mode, opts: binaryOptions{Token: token}})

		wantPushCode(t, mode, run, pushRejected)
		if n := pendingBatches(t, run); n != 0 {
			t.Errorf("%d batches left in the Outbox, want the batch acknowledged", n)
		}
		logged := stateFile(t, run, "rejected.log")
		if !strings.Contains(logged, `"message_id":"msg_2"`) || !strings.Contains(logged, "model is not known") {
			t.Errorf("rejected.log = %q, want msg_2 with its reason", logged)
		}
		if strings.Contains(logged, "msg_1") {
			t.Errorf("rejected.log names the accepted row: %q", logged)
		}
		wantNoSecret(t, run, token, secret)

		again := runPush(t, pushCase{mode: mode, opts: binaryOptions{Home: run.Home}})
		wantPushCode(t, mode, again, 0)
		if n := srv.requests(); n != 1 {
			t.Errorf("%d requests after a second run, want the rejected row not sent again", n)
		}
		wantNoSecret(t, again, token, secret)
	})
}

func TestUsagePushKeepsTheBatchWhenTheEndpointRefusesTheToken(t *testing.T) {
	forEachPushMode(t, func(t *testing.T, mode pushMode) {
		srv := newIngestServer(t, func(int, []ingestRow, *http.Request) (int, string) {
			return http.StatusUnauthorized, `{"schema_version":1,"accepted":0,"rejected":[],"token":{"state":"revoked","expires_at":null}}`
		})
		token, secret := pushToken(t, srv.URL)

		run := runPush(t, pushCase{mode: mode, opts: binaryOptions{Token: token}})

		wantPushCode(t, mode, run, pushAuth)
		if n := pendingBatches(t, run); n != 1 {
			t.Errorf("%d batches in the Outbox, want the refused batch kept", n)
		}
		if mode.hook && !strings.Contains(stateFile(t, run, "hook.log"), "HTTP 401") {
			t.Errorf("hook.log = %q, want the refusal logged", stateFile(t, run, "hook.log"))
		}
		wantNoSecret(t, run, token, secret)
	})
}

func TestUsagePushExitsSixWhenTheEndpointStallsPastTheRequestTimeout(t *testing.T) {
	forEachPushMode(t, func(t *testing.T, mode pushMode) {
		srv := newIngestServer(t, func(_ int, _ []ingestRow, r *http.Request) (int, string) {
			<-r.Context().Done()
			return 0, ""
		})
		token, secret := pushToken(t, srv.URL)

		start := time.Now()
		run := runPush(t, pushCase{mode: mode, opts: binaryOptions{Token: token, Config: "usage:\n  request_timeout: 200ms\n"}})
		elapsed := time.Since(start)

		wantPushCode(t, mode, run, pushDelivery)
		if elapsed >= 10*time.Second {
			t.Errorf("the run took %s; each request was not bounded by usage.request_timeout", elapsed)
		}
		if srv.requests() < 2 {
			t.Errorf("%d requests, want the stalled request retried", srv.requests())
		}
		if n := pendingBatches(t, run); n != 1 {
			t.Errorf("%d batches in the Outbox, want the undelivered batch kept", n)
		}
		wantNoSecret(t, run, token, secret)
	})
}

func TestUsagePushRetriesAServerErrorAndThenDelivers(t *testing.T) {
	forEachPushMode(t, func(t *testing.T, mode pushMode) {
		srv := newIngestServer(t, func(call int, rows []ingestRow, r *http.Request) (int, string) {
			if call == 1 {
				return http.StatusServiceUnavailable, `{"error":"busy"}`
			}
			return acceptEvery(call, rows, r)
		})
		token, secret := pushToken(t, srv.URL)

		run := runPush(t, pushCase{mode: mode, opts: binaryOptions{Token: token}})

		wantPushCode(t, mode, run, 0)
		if n := srv.requests(); n != 2 {
			t.Errorf("%d requests, want the 503 followed by one retry", n)
		}
		if n := pendingBatches(t, run); n != 0 {
			t.Errorf("%d batches left in the Outbox, want 0", n)
		}
		wantNoSecret(t, run, token, secret)
	})
}

func TestUsagePushKeepsTheBatchWhenASuccessBodyIsNotAResponse(t *testing.T) {
	forEachPushMode(t, func(t *testing.T, mode pushMode) {
		srv := newIngestServer(t, func(int, []ingestRow, *http.Request) (int, string) {
			return http.StatusOK, `{"ok":true}`
		})
		token, secret := pushToken(t, srv.URL)

		run := runPush(t, pushCase{mode: mode, opts: binaryOptions{Token: token}})

		wantPushCode(t, mode, run, pushDelivery)
		if n := pendingBatches(t, run); n != 1 {
			t.Errorf("%d batches in the Outbox, want the unanswered batch kept", n)
		}
		if s := stateFile(t, run, "rejected.log"); s != "" {
			t.Errorf("rejected.log = %q, want nothing rejected on an invalid answer", s)
		}
		wantNoSecret(t, run, token, secret)
	})
}

func TestUsagePushWarnsWhenTheTokenIsExpiring(t *testing.T) {
	forEachPushMode(t, func(t *testing.T, mode pushMode) {
		srv := newIngestServer(t, func(_ int, rows []ingestRow, _ *http.Request) (int, string) {
			return http.StatusOK, answerBody(rows, nil, "expiring", `"2027-01-01T00:00:00Z"`)
		})
		token, secret := pushToken(t, srv.URL)

		run := runPush(t, pushCase{mode: mode, opts: binaryOptions{Token: token}})

		wantPushCode(t, mode, run, 0)
		warned := run.Stderr
		if mode.hook {
			warned = stateFile(t, run, "hook.log")
		}
		if !strings.Contains(warned, "expires at 2027-01-01T00:00:00Z") {
			t.Errorf("want the expiry reported, got %q", warned)
		}
		if n := pendingBatches(t, run); n != 0 {
			t.Errorf("%d batches left in the Outbox, want 0", n)
		}
		wantNoSecret(t, run, token, secret)
	})
}

func TestUsagePushWithNothingToSendMakesNoRequest(t *testing.T) {
	forEachPushMode(t, func(t *testing.T, mode pushMode) {
		srv := newIngestServer(t, acceptEvery)
		token, secret := pushToken(t, srv.URL)

		start := time.Now()
		run := runPush(t, pushCase{mode: mode, opts: binaryOptions{Token: token}, noTranscript: true})
		elapsed := time.Since(start)

		wantPushCode(t, mode, run, 0)
		if n := srv.requests(); n != 0 {
			t.Errorf("%d requests, want none with nothing to send", n)
		}
		if elapsed >= time.Second {
			t.Errorf("the run took %s, want well under a second", elapsed)
		}
		if !mode.hook && !strings.Contains(run.Stdout, "nothing to send") {
			t.Errorf("stdout = %q, want nothing to send", run.Stdout)
		}
		wantNoSecret(t, run, token, secret)
	})
}

func TestUsagePushRefusesATokenFileOthersCanRead(t *testing.T) {
	forEachPushMode(t, func(t *testing.T, mode pushMode) {
		srv := newIngestServer(t, acceptEvery)
		token, secret := pushToken(t, srv.URL)

		run := runPush(t, pushCase{mode: mode, opts: binaryOptions{Token: token, TokenMode: 0o644}})

		wantPushCode(t, mode, run, pushMisconfigured)
		if n := srv.requests(); n != 0 {
			t.Errorf("%d requests, want none under a refused token", n)
		}
		wantNoSecret(t, run, token, secret)
	})
}

func TestUsagePushRefusesATokenThatDoesNotParse(t *testing.T) {
	forEachPushMode(t, func(t *testing.T, mode pushMode) {
		srv := newIngestServer(t, acceptEvery)
		token, secret := pushToken(t, srv.URL)
		// The last segment is the checksum; one that does not match is a
		// mistyped token.
		broken := token[:strings.LastIndex(token, ".")] + ".zzzzzz"

		run := runPush(t, pushCase{mode: mode, opts: binaryOptions{Token: broken}})

		wantPushCode(t, mode, run, pushMisconfigured)
		if n := srv.requests(); n != 0 {
			t.Errorf("%d requests, want none under a token that does not parse", n)
		}
		wantNoSecret(t, run, broken, secret)
	})
}

func TestUsagePushHookFlushesTheOwnRootWhenConfigCannotBeRead(t *testing.T) {
	t.Parallel()
	srv := newIngestServer(t, acceptEvery)
	token, secret := pushToken(t, srv.URL)

	run := runPush(t, pushCase{mode: pushModes[1], opts: binaryOptions{
		Token:  token,
		Config: "usage:\n  not_a_key: [\n",
		Env:    []string{"CLAUDE_CODE_USER_EMAIL=me@example.com"},
	}})

	wantPushCode(t, pushModes[1], run, 0)
	if got := strings.Join(srv.messageIDs(), ","); got != "msg_1,msg_2" {
		t.Errorf("rows sent = %q, want the own root's session", got)
	}
	for _, r := range srv.rows {
		if r.UserEmail == nil || *r.UserEmail != "me@example.com" {
			t.Errorf("row %s user_email = %v, want the account the environment names", r.MessageID, r.UserEmail)
		}
	}
	if n := pendingBatches(t, run); n != 0 {
		t.Errorf("%d batches left in the Outbox, want 0", n)
	}
	if !strings.Contains(stateFile(t, run, "hook.log"), "staging the own root alone") {
		t.Errorf("hook.log = %q, want the unread configuration logged", stateFile(t, run, "hook.log"))
	}
	wantNoSecret(t, run, token, secret)
}

// pushSubagentRel is a subagent transcript of the session pushTranscript
// belongs to.
const pushSubagentRel = "-work-example/sess-1/subagents/agent-a1.jsonl"

// pushSubagentLine is one finished sidechain message in the session, with the
// cwd of a directory other than the main transcript's.
func pushSubagentLine(id string) string {
	return `{"type":"assistant","sessionId":"sess-1","version":"2.0.0","timestamp":"2026-10-10T06:43:00.000Z","isSidechain":true,"entrypoint":"cli","cwd":"/work/elsewhere","gitBranch":"main","message":{"id":"` + id + `","model":"claude-opus-5-5","stop_reason":"end_turn","usage":{"input_tokens":3,"output_tokens":4}}}` + "\n"
}

// scanStamps reads the scan stamps the run left in the state directory, keyed
// by transcript path.
func scanStamps(t *testing.T, run binaryRun) map[string]struct {
	Size    int64 `json:"size"`
	ModTime int64 `json:"mtime_ns"`
} {
	t.Helper()
	var doc struct {
		Files map[string]struct {
			Size    int64 `json:"size"`
			ModTime int64 `json:"mtime_ns"`
		} `json:"files"`
	}
	if err := json.Unmarshal([]byte(stateFile(t, run, "scan.json")), &doc); err != nil {
		t.Fatalf("parse scan.json: %v", err)
	}
	return doc.Files
}

func TestUsagePushStagesSubagentTranscriptsWithTheSessionIdentityAndOwnStamps(t *testing.T) {
	t.Parallel()
	srv := newIngestServer(t, acceptEvery)
	token, _ := pushToken(t, srv.URL)
	home := t.TempDir()
	mainPath := filepath.Join(home, ".claude", "projects", pushTranscriptRel)
	subPath := filepath.Join(home, ".claude", "projects", pushSubagentRel)

	first := runBinaryWith(t, binaryOptions{
		Home:  home,
		Token: token,
		Transcripts: map[string]string{
			pushTranscriptRel: pushTranscript,
			pushSubagentRel:   pushSubagentLine("msg_s1"),
		},
	}, "usage", "push", "--all")
	if first.Code != 0 {
		t.Fatalf("exit %d, stdout %q, stderr %q", first.Code, first.Stdout, first.Stderr)
	}

	ids := srv.messageIDs()
	sorted := append([]string(nil), ids...)
	sort.Strings(sorted)
	if got := strings.Join(sorted, ","); got != "msg_1,msg_2,msg_s1" {
		t.Fatalf("rows sent = %q, want each of msg_1,msg_2,msg_s1 once", got)
	}
	for _, r := range srv.sentRows() {
		if r.Project == nil || *r.Project != "example" || r.Host != "local" {
			t.Errorf("row %s: project %v, host %q; want the main transcript's cwd identity", r.MessageID, r.Project, r.Host)
		}
	}
	stamps := scanStamps(t, first)
	if len(stamps) != 2 {
		t.Fatalf("scan stamps = %v, want one per transcript file", stamps)
	}
	mainStamp, subStamp := stamps[mainPath], stamps[subPath]

	writeFileMode(t, subPath, pushSubagentLine("msg_s1")+pushSubagentLine("msg_s2"), 0o600)
	second := runBinaryWith(t, binaryOptions{Home: home, Token: token}, "usage", "push", "--all")
	if second.Code != 0 {
		t.Fatalf("second run: exit %d, stdout %q, stderr %q", second.Code, second.Stdout, second.Stderr)
	}
	if got := srv.messageIDs()[len(ids):]; strings.Join(got, ",") != "msg_s2" {
		t.Errorf("second run sent %v, want only msg_s2", got)
	}
	for _, r := range srv.sentRows() {
		if r.Project == nil || *r.Project != "example" {
			t.Errorf("row %s: project %v, want the main transcript's cwd identity", r.MessageID, r.Project)
		}
	}
	after := scanStamps(t, second)
	if after[mainPath] != mainStamp {
		t.Errorf("main transcript stamp changed from %v to %v with the file untouched", mainStamp, after[mainPath])
	}
	if after[subPath] == subStamp {
		t.Errorf("subagent transcript stamp %v did not follow the file", subStamp)
	}

	calls := srv.requests()
	third := runBinaryWith(t, binaryOptions{Home: home, Token: token}, "usage", "push", "--all")
	if third.Code != 0 {
		t.Fatalf("third run: exit %d, stderr %q", third.Code, third.Stderr)
	}
	if n := srv.requests(); n != calls {
		t.Errorf("%d requests after nothing changed, want %d", n, calls)
	}
}

func TestUsagePushStampsSubagentRowsWithTheMainTranscriptCwdWhileItsMessageStreams(t *testing.T) {
	t.Parallel()
	srv := newIngestServer(t, acceptEvery)
	token, _ := pushToken(t, srv.URL)
	home := t.TempDir()
	streaming := `{"type":"assistant","sessionId":"sess-1","version":"2.0.0","timestamp":"2026-10-10T06:42:53.777Z","isSidechain":false,"entrypoint":"cli","cwd":"/work/example","gitBranch":"main","message":{"id":"msg_1","model":"claude-opus-5-5","stop_reason":null,"usage":{"input_tokens":10,"output_tokens":100}}}` + "\n"

	run := runBinaryWith(t, binaryOptions{
		Home:  home,
		Token: token,
		Transcripts: map[string]string{
			pushTranscriptRel: streaming,
			pushSubagentRel:   pushSubagentLine("msg_s1"),
		},
	}, "usage", "push", "--all")
	if run.Code != 0 {
		t.Fatalf("exit %d, stdout %q, stderr %q", run.Code, run.Stdout, run.Stderr)
	}
	rows := srv.sentRows()
	if len(rows) != 1 || rows[0].MessageID != "msg_s1" {
		t.Fatalf("rows sent = %+v, want only msg_s1", rows)
	}
	if rows[0].Project == nil || *rows[0].Project != "example" {
		t.Errorf("project = %v, want the main transcript's cwd identity", rows[0].Project)
	}
}

func TestUsagePushStampsTheSessionIdentityParseSessionStampsWhenTheFirstRecordCwdIsNotTheFirstRowCwd(t *testing.T) {
	t.Setenv(usage.ProjectEnv, "")
	t.Setenv(usage.RemoteEnv, "")
	srv := newIngestServer(t, acceptEvery)
	token, _ := pushToken(t, srv.URL)
	home := t.TempDir()
	main := `{"type":"user","sessionId":"sess-1","timestamp":"2026-10-10T06:42:50.000Z","cwd":"/work/first"}` + "\n" + pushTranscript

	run := runBinaryWith(t, binaryOptions{
		Home:        home,
		Token:       token,
		Transcripts: map[string]string{pushTranscriptRel: main},
	}, "usage", "push", "--all")
	if run.Code != 0 {
		t.Fatalf("exit %d, stdout %q, stderr %q", run.Code, run.Stdout, run.Stderr)
	}
	parsed, err := usage.ParseSession(filepath.Join(run.ProjectsDir, pushTranscriptRel), usage.Options{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(parsed.Rows) == 0 || parsed.Rows[0].Cwd != "/work/example" {
		t.Fatalf("parsed rows = %+v, want a first row in /work/example", parsed.Rows)
	}
	want := parsed.Rows[0].Identity
	if want.Project == nil || *want.Project != "first" {
		t.Fatalf("ParseSession project = %v, want the first record's cwd identity", want.Project)
	}
	rows := srv.sentRows()
	if len(rows) != 2 {
		t.Fatalf("rows sent = %+v, want 2", rows)
	}
	for _, r := range rows {
		if r.Project == nil || *r.Project != *want.Project {
			t.Errorf("%s project = %v, want %q as ParseSession stamps it", r.MessageID, r.Project, *want.Project)
		}
		if (r.Repo == nil) != (want.Repo == nil) || (r.Repo != nil && *r.Repo != *want.Repo) {
			t.Errorf("%s repo = %v, want %v as ParseSession stamps it", r.MessageID, r.Repo, want.Repo)
		}
	}
}

func TestUsagePushRecoversFromStateFilesThatCannotBeRead(t *testing.T) {
	forEachPushMode(t, func(t *testing.T, mode pushMode) {
		srv := newIngestServer(t, acceptEvery)
		token, _ := pushToken(t, srv.URL)
		home := t.TempDir()
		stateDir := filepath.Join(home, ".state", "agentic-toolkit", "usage")
		// A directory under a state file's name fails the read with EISDIR.
		for _, name := range []string{"flush.json", "scan.json"} {
			if err := os.MkdirAll(filepath.Join(stateDir, name), 0o700); err != nil {
				t.Fatal(err)
			}
		}

		run := runPush(t, pushCase{mode: mode, opts: binaryOptions{Home: home, Token: token}})

		wantPushCode(t, mode, run, 0)
		if got := strings.Join(srv.messageIDs(), ","); got != "msg_1,msg_2" {
			t.Errorf("rows sent = %q, want msg_1,msg_2", got)
		}
		for _, name := range []string{"flush.json", "scan.json"} {
			if fi, err := os.Stat(filepath.Join(stateDir, name)); err != nil || fi.IsDir() {
				t.Errorf("%s was not replaced by a file: %v", name, err)
			}
		}
	})
}

func TestUsagePushPrunesScanStampsOnlyOnAnAllRun(t *testing.T) {
	t.Parallel()
	srv := newIngestServer(t, acceptEvery)
	token, _ := pushToken(t, srv.URL)
	home := t.TempDir()
	mainPath := filepath.Join(home, ".claude", "projects", pushTranscriptRel)
	subPath := filepath.Join(home, ".claude", "projects", pushSubagentRel)

	first := runBinaryWith(t, binaryOptions{
		Home:  home,
		Token: token,
		Transcripts: map[string]string{
			pushTranscriptRel: pushTranscript,
			pushSubagentRel:   pushSubagentLine("msg_s1"),
		},
	}, "usage", "push", "--all")
	if first.Code != 0 {
		t.Fatalf("exit %d, stderr %q", first.Code, first.Stderr)
	}
	if err := os.Remove(subPath); err != nil {
		t.Fatal(err)
	}

	payload := `{"session_id":"sess-1","hook_event_name":"Stop","transcript_path":"` + mainPath + `"}`
	hook := runBinaryWith(t, binaryOptions{Home: home, Token: token, Stdin: payload}, "usage", "push", "--hook")
	if hook.Code != 0 {
		t.Fatalf("hook: exit %d, stderr %q", hook.Code, hook.Stderr)
	}
	if _, ok := scanStamps(t, hook)[subPath]; !ok {
		t.Errorf("a hook run pruned the stamp of a transcript it was not given")
	}

	all := runBinaryWith(t, binaryOptions{Home: home, Token: token}, "usage", "push", "--all")
	if all.Code != 0 {
		t.Fatalf("--all: exit %d, stderr %q", all.Code, all.Stderr)
	}
	if _, ok := scanStamps(t, all)[subPath]; ok {
		t.Errorf("an --all run kept the stamp of a transcript that no longer exists")
	}
}

// otherRootTranscript writes content under the projects directory of a root
// other than the run's own, at rel, and returns its path.
func otherRootTranscript(t *testing.T, rel, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), ".claude", "projects", rel)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	writeFileMode(t, path, content, 0o600)
	return path
}

// degradedHook runs `agtk usage push --hook` given mainPath, with a
// configuration that cannot be read and the account named by the environment.
func degradedHook(t *testing.T, home, token, mainPath string) binaryRun {
	t.Helper()
	payload := `{"session_id":"sess-1","hook_event_name":"Stop","transcript_path":"` + mainPath + `"}`
	run := runBinaryWith(t, binaryOptions{
		Home:   home,
		Token:  token,
		Config: "usage:\n  not_a_key: [\n",
		Env:    []string{"CLAUDE_CODE_USER_EMAIL=me@example.com"},
		Stdin:  payload,
	}, "usage", "push", "--hook")
	wantPushCode(t, pushModes[1], run, 0)
	return run
}

func TestUsagePushHookDoesNotStageASymlinkUnderTheOwnRootLeadingToAnotherRootWhenConfigCannotBeRead(t *testing.T) {
	t.Parallel()
	srv := newIngestServer(t, acceptEvery)
	token, _ := pushToken(t, srv.URL)
	home := t.TempDir()
	target := otherRootTranscript(t, pushTranscriptRel, pushTranscript)
	link := filepath.Join(home, ".claude", "projects", pushTranscriptRel)
	if err := os.MkdirAll(filepath.Dir(link), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}

	run := degradedHook(t, home, token, link)

	if ids := srv.messageIDs(); len(ids) != 0 {
		t.Errorf("rows sent = %v, want none: the transcript belongs to another root", ids)
	}
	if n := pendingBatches(t, run); n != 0 {
		t.Errorf("%d batches staged, want 0", n)
	}
}

func TestUsagePushHookStagesTheOwnTranscriptButNotASymlinkedSubagentsDirectoryWhenConfigCannotBeRead(t *testing.T) {
	t.Parallel()
	srv := newIngestServer(t, acceptEvery)
	token, _ := pushToken(t, srv.URL)
	home := t.TempDir()
	target := otherRootTranscript(t, pushSubagentRel, pushSubagentLine("msg_s1"))
	projects := filepath.Join(home, ".claude", "projects")
	mainPath := filepath.Join(projects, pushTranscriptRel)
	if err := os.MkdirAll(filepath.Dir(mainPath), 0o700); err != nil {
		t.Fatal(err)
	}
	writeFileMode(t, mainPath, pushTranscript, 0o600)
	subagents := filepath.Dir(filepath.Join(projects, pushSubagentRel))
	if err := os.MkdirAll(filepath.Dir(subagents), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Dir(target), subagents); err != nil {
		t.Fatal(err)
	}

	run := degradedHook(t, home, token, mainPath)

	if got := strings.Join(srv.messageIDs(), ","); got != "msg_1,msg_2" {
		t.Errorf("rows sent = %q, want the own transcript's msg_1,msg_2 alone", got)
	}
	for _, r := range srv.sentRows() {
		if r.UserEmail == nil || *r.UserEmail != "me@example.com" {
			t.Errorf("row %s user_email = %v, want the account the environment names", r.MessageID, r.UserEmail)
		}
	}
	if log := stateFile(t, run, "hook.log"); !strings.Contains(log, "agent-a1.jsonl: skipped") {
		t.Errorf("hook.log = %q, want the subagent transcript outside the own root reported", log)
	}
}

func TestUsagePushSkipsSendingAndStampsNothingWhileAnotherPushDelivers(t *testing.T) {
	forEachPushMode(t, func(t *testing.T, mode pushMode) {
		srv := newIngestServer(t, acceptEvery)
		token, secret := pushToken(t, srv.URL)
		home := t.TempDir()
		store, err := usagestate.Open(filepath.Join(home, ".state", "agentic-toolkit", "usage"))
		if err != nil {
			t.Fatalf("Open: %v", err)
		}
		release, ok, err := store.TryDeliver()
		if err != nil || !ok {
			t.Fatalf("TryDeliver = ok %v, err %v; want the lock", ok, err)
		}
		defer func() { _ = release() }()

		run := runPush(t, pushCase{mode: mode, opts: binaryOptions{Home: home, Token: token}})

		wantPushCode(t, mode, run, 0)
		if n := srv.requests(); n != 0 {
			t.Errorf("%d requests, want none while another push delivers", n)
		}
		if n := pendingBatches(t, run); n != 1 {
			t.Errorf("%d batches in the Outbox, want the staged rows left for the next run", n)
		}
		if flush := stateFile(t, run, "flush.json"); flush != "" {
			t.Errorf("flush.json = %q, want no stamp from a run that sent nothing", flush)
		}
		said := run.Stdout
		if mode.hook {
			said = stateFile(t, run, "hook.log")
		}
		if !strings.Contains(said, "another push is delivering") {
			t.Errorf("output = %q, want the skip reported", said)
		}
		wantNoSecret(t, run, token, secret)
	})
}
