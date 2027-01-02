package reviewanswers

import (
	"strings"
	"testing"
)

// The owner of a match the check refused is told that this is what they decide, and
// in the check's words, not in those of the dismissal it refused.
func TestAskSaysAFindingWasTakenForAnAcceptedRisk(t *testing.T) {
	e := map[string]any{"fingerprint": "f2", "pass": 2, "outcome": "unfixed", "same_as": "f1", "dismissal_check": "overturn",
		"reason": "one risk", "check_reason": "could not tell the two apart"}
	q := findingQuestion(e, []map[string]any{e}, map[string]any{"passes": 2})
	if !strings.Contains(q.Why, "a risk you accepted earlier") {
		t.Errorf("the question does not say what is decided: %q", q.Why)
	}
	if want := "no fix landed; the check of its dismissal said: could not tell the two apart"; len(q.Tried) != 1 || q.Tried[0].Outcome != want {
		t.Errorf("the question tells %+v, want %q", q.Tried, want)
	}
}
