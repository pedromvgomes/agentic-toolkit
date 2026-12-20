//go:build unix

package tests

import (
	"fmt"
	"path/filepath"
	"sort"
	"testing"

	"github.com/pedromvgomes/agentic-toolkit/internal/usagerow"
	"github.com/pedromvgomes/agentic-toolkit/internal/usagestate"
)

// testBound is the Outbox bound of a Store from newStore: large enough that
// no test row approaches it.
const testBound = 32 << 20

// row is a minimal usage row with request id.
func row(id string) usagerow.Row {
	return usagerow.Row{
		RequestID:             id,
		Harness:               usagerow.Harness,
		SessionID:             "sess-1",
		Model:                 "claude-opus-5-5",
		InputTokens:           3,
		OutputTokens:          7,
		MonitoringEnvironment: "LOCAL",
	}
}

// rows builds a row per id.
func rows(ids ...string) []usagerow.Row {
	out := make([]usagerow.Row, 0, len(ids))
	for _, id := range ids {
		out = append(out, row(id))
	}
	return out
}

// idRange returns req_<from> .. req_<to-1>.
func idRange(from, to int) []string {
	out := make([]string, 0, to-from)
	for i := from; i < to; i++ {
		out = append(out, fmt.Sprintf("req_%04d", i))
	}
	return out
}

// newStore opens a Store bounded by testBound in a fresh temporary state
// directory and returns it with that directory.
func newStore(t *testing.T) (store *usagestate.Store, stateDir string) {
	t.Helper()
	return newStoreBound(t, testBound)
}

// newStoreBound is newStore with the Outbox bounded by maxBytes.
func newStoreBound(t *testing.T, maxBytes int64) (store *usagestate.Store, stateDir string) {
	t.Helper()
	stateDir = filepath.Join(t.TempDir(), "state")
	store, err := usagestate.Open(stateDir, maxBytes)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	return store, stateDir
}

func mustStage(t *testing.T, s *usagestate.Store, rs []usagerow.Row) usagestate.StageResult {
	t.Helper()
	res, err := s.Stage(rs)
	if err != nil {
		t.Fatalf("Stage: %v", err)
	}
	return res
}

func mustPending(t *testing.T, s *usagestate.Store) []usagestate.Batch {
	t.Helper()
	bs, err := s.Pending()
	if err != nil {
		t.Fatalf("Pending: %v", err)
	}
	return bs
}

func mustStats(t *testing.T, s *usagestate.Store) usagestate.Stats {
	t.Helper()
	st, err := s.Stats()
	if err != nil {
		t.Fatalf("Stats: %v", err)
	}
	return st
}

// pendingIDs lists the request ids of every pending row, sorted, duplicates
// kept.
func pendingIDs(t *testing.T, bs []usagestate.Batch) []string {
	t.Helper()
	var out []string
	for _, b := range bs {
		for _, r := range b.Rows {
			out = append(out, r.RequestID)
		}
	}
	sort.Strings(out)
	return out
}

// assertExactlyOnce fails unless got holds every id in want once and nothing
// else.
func assertExactlyOnce(t *testing.T, what string, got, want []string) {
	t.Helper()
	counts := map[string]int{}
	for _, id := range got {
		counts[id]++
	}
	for _, id := range want {
		switch counts[id] {
		case 1:
		case 0:
			t.Errorf("%s: %s lost", what, id)
		default:
			t.Errorf("%s: %s present %d times", what, id, counts[id])
		}
		delete(counts, id)
	}
	for id, n := range counts {
		t.Errorf("%s: unexpected %s (%d times)", what, id, n)
	}
}
