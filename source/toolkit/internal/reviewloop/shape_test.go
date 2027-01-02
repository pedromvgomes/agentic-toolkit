package reviewloop

import (
	"strings"
	"testing"
)

// someCommit is a commit id of a ledger no git reads.
var someCommit = strings.Repeat("ab", 20)

// validLedger is a ledger holding an open step, a recorded step and an entry,
// every key of the type the commands read.
func validLedger() obj {
	return obj{"version": 1, "phase": "local", "branch": "feat", "max": 5, "unreliable": nil, "origin_base": someCommit,
		"open": obj{"step": "pass", "pass": 2, "head": someCommit, "review_base": nil, "untracked": []any{"x"}},
		"steps": []any{obj{"step": "pass", "pass": 1, "head_before": someCommit, "head_after": someCommit,
			"commits": []any{}, "unfixed": []any{}}},
		"entries": []any{obj{"fingerprint": "fp", "outcome": "fixed", "dismissal_check": nil, "path": "a.go"}}}
}

// A ledger written before any owner accepted a finding is not set aside as lost,
// and takes an acceptance.
func TestALedgerWithoutAcceptancesStillLoads(t *testing.T) {
	r := newRepo(t)
	r.mustBegin("pass")
	ledger := r.ledger()
	delete(ledger, "acceptances")
	if err := save(r.ledgerFile(), ledger); err != nil {
		t.Fatal(err)
	}
	st := r.status()
	if st["ledger_state"] == "lost" {
		t.Fatalf("a ledger without acceptances was set aside: %v", st["lost_reason"])
	}
	wantFields(t, "the phase", st, map[string]any{"next": "open"})
	r.accept("fp-1")
	if got := len(r.ledger()["acceptances"].([]any)); got != 1 {
		t.Errorf("an acceptance into a ledger without acceptances left %d, want 1", got)
	}
}
