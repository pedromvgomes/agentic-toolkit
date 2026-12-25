package cli

import (
	"testing"

	"github.com/pedromvgomes/agentic-toolkit/internal/review"
	"github.com/pedromvgomes/agentic-toolkit/internal/reviewloop"
	"github.com/pedromvgomes/agentic-toolkit/internal/reviewrun"
)

// A finding on the lines an earlier pass's fix wrote reaches the pass with the
// fix it lands on.
func TestLoopRunRecordsTheFixAFindingLandsOn(t *testing.T) {
	work, _, _ := loopRepo(t, "feature/x")
	line := 3
	found := func(evidence string) *cannedEngine {
		return &cannedEngine{review: reviewFor(true, reviewrun.Finding{Path: "b.go", Category: "correctness", Evidence: evidence,
			Severity: review.SeverityRed, StartLine: &line, EndLine: &line})}
	}
	if _, stderr, err := loopRunIn(t, work, loopRunArgs{}, clientSeam{}, found("x := 1").run); err != nil {
		t.Fatalf("the first review failed: %v\n%s", err, stderr)
	}
	fix := localChange(t, work)
	ledger, _, err := reviewloop.Load(work, "local")
	if err != nil {
		t.Fatal(err)
	}
	ledger.AppendPass(reviewloop.Step{HeadAfter: fix, Commits: []string{fix}}, []map[string]any{{"pass": 1, "fingerprint": "fp-1",
		"outcome": "fixed", "commit": fix, "decision": "fix", "dismissal_check": nil}}, "")
	ledger.ClearOpen()
	if err := ledger.Save(); err != nil {
		t.Fatal(err)
	}
	ledger.Release()
	if _, stderr, err := loopRunIn(t, work, loopRunArgs{}, clientSeam{}, found("y := 2").run); err != nil {
		t.Fatalf("the second review failed: %v\n%s", err, stderr)
	}
	lands, _ := openReview(t, work, "local")["lands_on"].(map[string]any)
	if len(lands) != 1 {
		t.Fatalf("the pass holds landings %v, want one on %s", lands, fix)
	}
	for _, l := range lands {
		if l.(map[string]any)["commit"] != fix {
			t.Errorf("the finding lands on %v, want %s", l, fix)
		}
	}
}
