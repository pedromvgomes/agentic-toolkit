package prwait

import (
	"errors"
	"testing"
	"time"
)

// A step's verdict follows from its arguments alone, so one state stepped twice
// answers the same and is left as it was.
func TestStepLeavesTheStateItIsGivenAsItWas(t *testing.T) {
	start := time.Unix(0, 0)
	opts := Options{Cap: time.Minute}
	failed := observation{err: errors.New("boom")}

	s, verdict := step(newWaitState(start), failed, start, opts)
	if verdict != "" || s.failures != 1 {
		t.Fatalf("first failed read: verdict %q after %d failures", verdict, s.failures)
	}
	for range 2 {
		next, verdict := step(s, failed, start.Add(time.Minute), opts)
		if verdict != CapReached || next.failures != 2 || s.failures != 1 {
			t.Fatalf("verdict %q, failures %d then %d", verdict, s.failures, next.failures)
		}
	}
}
