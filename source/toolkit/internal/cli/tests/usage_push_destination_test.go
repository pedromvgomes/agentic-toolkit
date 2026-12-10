package tests

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/pedromvgomes/agentic-toolkit/internal/usage"
	"github.com/pedromvgomes/agentic-toolkit/internal/usagestate"
	"github.com/pedromvgomes/agentic-toolkit/internal/usagetoken"
)

// refuseEvery answers every request refusing the token, so a run leaves its
// batch pending.
func refuseEvery(int, []ingestRow, *http.Request) (int, string) {
	return http.StatusUnauthorized, `{"schema_version":1,"accepted":0,"rejected":[],"token":{"state":"active","expires_at":null}}`
}

// destinationOf is the destination a token's batches are bound to.
func destinationOf(t *testing.T, token string) string {
	t.Helper()
	tok, err := usagetoken.Parse(token)
	if err != nil {
		t.Fatal(err)
	}
	return tok.Destination()
}

// outboxFiles reads every batch file in the run's Outbox.
func outboxFiles(t *testing.T, run binaryRun) map[string][]byte {
	t.Helper()
	dir := filepath.Join(run.StateDir, "outbox")
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("read the Outbox: %v", err)
	}
	out := map[string][]byte{}
	for _, e := range entries {
		if !strings.HasSuffix(e.Name(), ".json") || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		out[e.Name()] = raw
	}
	return out
}

// wantBoundTo checks every batch in the run's Outbox is bound to dest.
func wantBoundTo(t *testing.T, run binaryRun, dest string) {
	t.Helper()
	files := outboxFiles(t, run)
	if len(files) == 0 {
		t.Fatal("the Outbox holds no batch")
	}
	for name, raw := range files {
		var doc struct {
			Destination string `json:"destination"`
		}
		if err := json.Unmarshal(raw, &doc); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if doc.Destination != dest {
			t.Errorf("%s is bound to %q, want %q", name, doc.Destination, dest)
		}
	}
}

// stagedUnder leaves pushTranscript's batch pending in a fresh home, staged
// under a token naming a refusing endpoint, and returns the run and that token.
func stagedUnder(t *testing.T) (run binaryRun, token, secret string) {
	t.Helper()
	srv := newIngestServer(t, refuseEvery)
	token, secret = pushToken(t, srv.URL)
	run = runPush(t, pushCase{mode: pushModes[0], opts: binaryOptions{Token: token}})
	wantPushCode(t, pushModes[0], run, pushAuth)
	if n := pendingBatches(t, run); n != 1 {
		t.Fatalf("%d batches pending after the refused run, want 1", n)
	}
	return run, token, secret
}

func TestUsagePushBindsAStagedBatchToTheTokensDestinationAndNeverWritesTheSecret(t *testing.T) {
	t.Parallel()
	run, token, secret := stagedUnder(t)

	wantBoundTo(t, run, destinationOf(t, token))
	for name, raw := range outboxFiles(t, run) {
		if strings.Contains(string(raw), secret) || strings.Contains(string(raw), token) {
			t.Errorf("%s carries the token's secret: %s", name, raw)
		}
	}
}

func TestUsagePushHoldsABatchStagedForAnotherDestinationAndExitsSix(t *testing.T) {
	t.Parallel()
	run, tokenA, _ := stagedUnder(t)
	srvB := newIngestServer(t, acceptEvery)
	tokenB, secretB := pushToken(t, srvB.URL)

	again := runPush(t, pushCase{mode: pushModes[0], opts: binaryOptions{Home: run.Home, Token: tokenB}})

	wantPushCode(t, pushModes[0], again, pushDelivery)
	if n := srvB.requests(); n != 0 {
		t.Errorf("%d requests to the other destination, want none", n)
	}
	if n := pendingBatches(t, again); n != 1 {
		t.Errorf("%d batches pending, want the batch kept", n)
	}
	wantBoundTo(t, again, destinationOf(t, tokenA))
	if !strings.Contains(again.Stderr, "1 pending batches were staged for another ingest endpoint or key id") ||
		!strings.Contains(again.Stderr, "--rebind-pending") {
		t.Errorf("stderr = %q, want the held batch counted and the way to send it named", again.Stderr)
	}
	if flush := stateFile(t, again, "flush.json"); strings.Contains(flush, "last_flush") {
		t.Errorf("flush.json = %q, want no complete flush stamped by a run that held batches back", flush)
	}
	wantNoSecret(t, again, tokenB, secretB)
}

func TestUsagePushSendsABatchStagedForAnotherDestinationWithRebindPending(t *testing.T) {
	t.Parallel()
	run, _, _ := stagedUnder(t)
	srvB := newIngestServer(t, acceptEvery)
	tokenB, secretB := pushToken(t, srvB.URL)

	again := runBinaryWith(t, binaryOptions{Home: run.Home, Token: tokenB}, "usage", "push", "--all", "--rebind-pending")

	if again.Code != 0 {
		t.Fatalf("exit %d, want 0; stderr %q", again.Code, again.Stderr)
	}
	if got := strings.Join(srvB.messageIDs(), ","); got != "msg_1,msg_2" {
		t.Errorf("rows sent = %q, want msg_1,msg_2", got)
	}
	if n := pendingBatches(t, again); n != 0 {
		t.Errorf("%d batches pending, want the rebound batch delivered", n)
	}
	wantNoSecret(t, again, tokenB, secretB)
}

func TestUsagePushSendsABatchBoundToTheSameDestination(t *testing.T) {
	t.Parallel()
	srv := newIngestServer(t, func(call int, rows []ingestRow, r *http.Request) (int, string) {
		if call == 1 {
			return refuseEvery(call, rows, r)
		}
		return acceptEvery(call, rows, r)
	})
	token, _ := pushToken(t, srv.URL)
	run := runPush(t, pushCase{mode: pushModes[0], opts: binaryOptions{Token: token}})
	wantPushCode(t, pushModes[0], run, pushAuth)
	wantBoundTo(t, run, destinationOf(t, token))

	again := runPush(t, pushCase{mode: pushModes[0], opts: binaryOptions{Home: run.Home}})

	wantPushCode(t, pushModes[0], again, 0)
	if got := strings.Join(srv.messageIDs(), ","); got != "msg_1,msg_2,msg_1,msg_2" {
		t.Errorf("rows sent = %q, want the batch sent once per run", got)
	}
	if n := pendingBatches(t, again); n != 0 {
		t.Errorf("%d batches pending, want none", n)
	}
}

// unbind strips the destination field from every batch in the run's Outbox,
// leaving the batch files as they are written with no destination recorded.
func unbind(t *testing.T, run binaryRun) {
	t.Helper()
	for name, raw := range outboxFiles(t, run) {
		var doc map[string]json.RawMessage
		if err := json.Unmarshal(raw, &doc); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		delete(doc, "destination")
		out, err := json.Marshal(doc)
		if err != nil {
			t.Fatal(err)
		}
		writeFileMode(t, filepath.Join(run.StateDir, "outbox", name), string(out)+"\n", 0o600)
	}
	wantBoundTo(t, run, "")
}

func TestUsagePushBindsAnUnboundBatchToTheDestinationItIsOfferedTo(t *testing.T) {
	t.Parallel()
	run, _, _ := stagedUnder(t)
	unbind(t, run)
	srvB := newIngestServer(t, refuseEvery)
	tokenB, _ := pushToken(t, srvB.URL)

	again := runPush(t, pushCase{mode: pushModes[0], opts: binaryOptions{Home: run.Home, Token: tokenB}})

	wantPushCode(t, pushModes[0], again, pushAuth)
	if got := strings.Join(srvB.messageIDs(), ","); got != "msg_1,msg_2" {
		t.Errorf("rows offered = %q, want the unbound batch's msg_1,msg_2", got)
	}
	wantBoundTo(t, again, destinationOf(t, tokenB))
}

func TestUsagePushDeliversAnUnboundBatch(t *testing.T) {
	t.Parallel()
	run, _, _ := stagedUnder(t)
	unbind(t, run)
	srvB := newIngestServer(t, acceptEvery)
	tokenB, _ := pushToken(t, srvB.URL)

	again := runPush(t, pushCase{mode: pushModes[0], opts: binaryOptions{Home: run.Home, Token: tokenB}})

	wantPushCode(t, pushModes[0], again, 0)
	if got := strings.Join(srvB.messageIDs(), ","); got != "msg_1,msg_2" {
		t.Errorf("rows sent = %q, want msg_1,msg_2", got)
	}
	if n := pendingBatches(t, again); n != 0 {
		t.Errorf("%d batches pending, want the unbound batch delivered", n)
	}
}

// stageUnbound stages one batch per message id into home's usage state, each
// with no destination recorded, in the order given.
func stageUnbound(t *testing.T, home string, messageIDs ...string) {
	t.Helper()
	store, err := usagestate.Open(filepath.Join(home, ".state", "agentic-toolkit", "usage"))
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range messageIDs {
		key := filepath.Join(t.TempDir(), id+".jsonl")
		writeFileMode(t, key, "", 0o600)
		row := usage.Row{
			Harness: usage.Harness, SessionID: "sess-" + id, MessageID: id, Model: "claude-opus-5-5",
			Host: usage.HostLocal, Timestamp: time.Date(2026, 10, 10, 6, 42, 53, 0, time.UTC), InputTokens: 1, OutputTokens: 1,
		}
		if _, err := store.Stage(key, []usage.Row{row}); err != nil {
			t.Fatalf("Stage %s: %v", id, err)
		}
	}
}

// destinationsByMessage maps the message id each Outbox batch carries to the
// destination the batch is bound to.
func destinationsByMessage(t *testing.T, run binaryRun) map[string]string {
	t.Helper()
	out := map[string]string{}
	for name, raw := range outboxFiles(t, run) {
		var doc struct {
			Destination string      `json:"destination"`
			Rows        []ingestRow `json:"rows"`
		}
		if err := json.Unmarshal(raw, &doc); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		for _, r := range doc.Rows {
			out[r.MessageID] = doc.Destination
		}
	}
	return out
}

func TestUsagePushLeavesUnboundTheBatchesAfterOneWhoseDeliveryFails(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	stageUnbound(t, home, "msg_a", "msg_b")
	srv := newIngestServer(t, func(int, []ingestRow, *http.Request) (int, string) {
		return http.StatusNotFound, `{}`
	})
	token, _ := pushToken(t, srv.URL)

	run := runBinaryWith(t, binaryOptions{Home: home, Token: token}, "usage", "push", "--all")

	if run.Code != pushMisconfigured {
		t.Fatalf("exit %d, want %d; stderr %q", run.Code, pushMisconfigured, run.Stderr)
	}
	if got := strings.Join(srv.messageIDs(), ","); got != "msg_a" {
		t.Errorf("rows offered = %q, want the first batch's msg_a alone", got)
	}
	dests := destinationsByMessage(t, run)
	if got, want := dests["msg_a"], destinationOf(t, token); got != want {
		t.Errorf("the offered batch is bound to %q, want %q", got, want)
	}
	if got, ok := dests["msg_b"]; !ok || got != "" {
		t.Errorf("the batch never offered is bound to %q (present %v), want it pending and unbound", got, ok)
	}
}

func TestUsagePushRunsTheRecoveryCommandItPrintsForAHeldBatchAndSendsIt(t *testing.T) {
	t.Parallel()
	run, _, _ := stagedUnder(t)
	srvB := newIngestServer(t, acceptEvery)
	tokenB, secretB := pushToken(t, srvB.URL)
	held := runBinaryWith(t, binaryOptions{Home: run.Home, Token: tokenB}, "usage", "push", "--all")
	if held.Code != pushDelivery {
		t.Fatalf("exit %d, want %d; stderr %q", held.Code, pushDelivery, held.Stderr)
	}
	parts := strings.Split(held.Stderr, "`")
	if len(parts) < 3 || !strings.HasPrefix(parts[1], "agtk ") {
		t.Fatalf("stderr = %q, want a recovery command in backticks", held.Stderr)
	}
	args := strings.Fields(strings.TrimPrefix(parts[1], "agtk "))

	again := runBinaryWith(t, binaryOptions{Home: run.Home}, args...)

	if again.Code != 0 {
		t.Fatalf("%v: exit %d, want 0; stderr %q", args, again.Code, again.Stderr)
	}
	if got := strings.Join(srvB.messageIDs(), ","); got != "msg_1,msg_2" {
		t.Errorf("rows sent = %q, want the held batch's msg_1,msg_2", got)
	}
	if n := pendingBatches(t, again); n != 0 {
		t.Errorf("%d batches pending, want the held batch rebound and delivered", n)
	}
	wantNoSecret(t, again, tokenB, secretB)
}

func TestUsagePushRebindPendingAloneStampsNoFlushSoAMinIntervalHookStillRuns(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	// A batch bound to another destination is left pending by no failed run,
	// so no cooldown stands between the two runs below.
	store, err := usagestate.Open(filepath.Join(home, ".state", "agentic-toolkit", "usage"))
	if err != nil {
		t.Fatal(err)
	}
	held := filepath.Join(t.TempDir(), "held.jsonl")
	writeFileMode(t, held, "", 0o600)
	stamped := time.Date(2026, 10, 10, 6, 42, 53, 0, time.UTC)
	rows := []usage.Row{
		{Harness: usage.Harness, SessionID: "sess-1", MessageID: "msg_1", Model: "claude-opus-5-5", Host: usage.HostLocal, Timestamp: stamped, InputTokens: 1, OutputTokens: 1},
		{Harness: usage.Harness, SessionID: "sess-1", MessageID: "msg_2", Model: "claude-opus-5-5", Host: usage.HostLocal, Timestamp: stamped, InputTokens: 1, OutputTokens: 1},
	}
	if _, err := store.WithDestination("another-destination").Stage(held, rows); err != nil {
		t.Fatal(err)
	}
	srvB := newIngestServer(t, acceptEvery)
	tokenB, _ := pushToken(t, srvB.URL)

	rebound := runBinaryWith(t, binaryOptions{Home: home, Token: tokenB}, "usage", "push", "--rebind-pending")

	if rebound.Code != 0 {
		t.Fatalf("exit %d, want 0; stderr %q", rebound.Code, rebound.Stderr)
	}
	if n := pendingBatches(t, rebound); n != 0 {
		t.Fatalf("%d batches pending, want the rebound batch delivered", n)
	}
	if flush := stateFile(t, rebound, "flush.json"); strings.Contains(flush, "last_flush") {
		t.Errorf("flush.json = %q, want no complete flush stamped by a run that staged nothing", flush)
	}

	const rel = "-work-example/sess-2.jsonl"
	transcript := strings.NewReplacer("sess-1", "sess-2", "msg_", "msg_b").Replace(pushTranscript)
	payload, err := json.Marshal(map[string]string{
		"session_id":      "sess-2",
		"hook_event_name": "Stop",
		"transcript_path": filepath.Join(home, ".claude", "projects", rel),
	})
	if err != nil {
		t.Fatal(err)
	}
	hook := runBinaryWith(t, binaryOptions{Home: home, Transcripts: map[string]string{rel: transcript}, Stdin: string(payload)},
		"usage", "push", "--hook", "--min-interval", "1h")

	if hook.Code != 0 {
		t.Fatalf("hook: exit %d, want 0; stderr %q", hook.Code, hook.Stderr)
	}
	if got := strings.Join(srvB.messageIDs(), ","); got != "msg_1,msg_2,msg_b1,msg_b2" {
		t.Errorf("rows sent = %q, want the hook run after --rebind-pending to send msg_b1,msg_b2 too", got)
	}
}
