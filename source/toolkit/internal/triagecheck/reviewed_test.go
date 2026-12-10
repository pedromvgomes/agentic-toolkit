package triagecheck

import (
	"testing"

	"github.com/pedromvgomes/agentic-toolkit/internal/reviewloop"
)

// A pass `loop run` reviewed holds its review, and records as any pass does:
// the recorded step keeps the review beside what the triage established.
func TestRecordTakesAPassThatHoldsItsReview(t *testing.T) {
	r := newRepo(t)
	var p reviewloop.Pass
	if res := r.run(func(o Options) (int, error) {
		var code int
		var err error
		p, code, err = reviewloop.OpenReview(o, "local", nil)
		return code, err
	}); res.code != 0 {
		t.Fatalf("the review's pass did not open (exit %d):\n%s", res.code, res.stderr)
	}
	if res := r.run(func(o Options) (int, error) {
		return reviewloop.RecordReview(o, "local", p, reviewloop.Reviewed{Head: p.Head, Available: true, CostUSD: 0.5})
	}); res.code != 0 {
		t.Fatalf("the review was not recorded (exit %d):\n%s", res.code, res.stderr)
	}
	sha := r.commit("a.go", 1)
	r.mustRecordPass([]any{finding("fp-1", "RED")}, []any{fixedBy("fp-1", sha)})
	steps, _ := r.ledger()["steps"].([]any)
	if len(steps) != 1 {
		t.Fatalf("the ledger holds %d steps, want 1", len(steps))
	}
	reviewed, _ := steps[0].(map[string]any)["reviewed"].(map[string]any)
	wantFields(t, "the recorded pass's review", reviewed, map[string]any{"head": p.Head, "available": true, "cost_usd": 0.5})
}

// A pass opened by begin holds no review, and records as it always has.
func TestRecordTakesAPassThatHoldsNoReview(t *testing.T) {
	r := newRepo(t)
	r.mustBegin("pass")
	r.mustRecordPass([]any{}, []any{})
	steps, _ := r.ledger()["steps"].([]any)
	if len(steps) != 1 {
		t.Fatalf("the ledger holds %d steps, want 1", len(steps))
	}
	if _, ok := steps[0].(map[string]any)["reviewed"]; ok {
		t.Errorf("a pass that ran no review through loop run records one: %v", steps[0])
	}
}
