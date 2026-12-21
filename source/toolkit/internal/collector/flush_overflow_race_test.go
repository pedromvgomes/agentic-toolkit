package collector

import (
	"context"
	"sync"
	"testing"
	"time"
)

// A row Stage displaces to keep the Outbox within its bound is counted as an
// overflow drop. A flush already sending the displaced batch from its snapshot
// delivers that row all the same, and once ingest has answered it the row is
// no longer counted as let go.
func TestARowIngestAnsweredIsNotLeftCountedAsAnOverflowDrop(t *testing.T) {
	probe := newRig(t, rigOpts{bound: 1 << 20})
	probe.holdDelivery(t)
	probe.register(t, "known")
	want(t, postLogs(t, probe.base, api("r1", "known")), 200)
	st, err := probe.store.Stats()
	if err != nil {
		t.Fatal(err)
	}
	one := st.PendingBytes

	entered := make(chan struct{})
	gate := make(chan struct{})
	var once sync.Once
	blockFirst := func(ctx context.Context, ids []string) (int, string, error) {
		first := false
		once.Do(func() { first = true; close(entered) })
		if first {
			select {
			case <-gate:
			case <-ctx.Done():
				return 0, "", ctx.Err()
			}
		}
		return 200, answerBody(len(ids)), nil
	}

	r := newRig(t, rigOpts{bound: one + one/2, interval: 10 * time.Millisecond, answer: blockFirst})
	r.register(t, "known")
	want(t, postLogs(t, r.base, api("r1", "known")), 200)
	<-entered

	want(t, postLogs(t, r.base, api("r2", "known")), 200)
	dropped := r.counters(t).OverflowDrops
	if dropped != 1 {
		t.Fatalf("overflow drops %d, want r1 displaced by r2", dropped)
	}

	close(gate)
	eventually(t, "the Outbox to drain", func() bool { return r.pending(t) == 0 })

	sent := r.wire.sent()
	if sent["r1"] == 0 {
		t.Fatalf("r1 never reached ingest: sent %v", sent)
	}
	if after := r.counters(t).OverflowDrops; after != 0 {
		t.Errorf("r1 was delivered to ingest and is still counted in OverflowDrops (%d): sent %v", after, sent)
	}
}
