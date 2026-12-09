package tests

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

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
	if !strings.Contains(again.Stderr, "1 pending batches were staged for another ingest endpoint or key") ||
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
