package triagecheck

import (
	"strings"
	"testing"
)

// validLedger is a ledger holding an open step, a recorded step and an entry,
// every key of the type the commands read.
func validLedger() obj {
	return obj{"version": 1, "phase": "local", "branch": "feat", "max": 5, "unreliable": nil, "origin_base": "abc",
		"open": obj{"step": "pass", "pass": 2, "head": "abc", "review_base": nil, "untracked": []any{"x"}},
		"steps": []any{obj{"step": "pass", "pass": 1, "head_before": "a", "head_after": "b",
			"commits": []any{}, "unfixed": []any{}}},
		"entries": []any{obj{"fingerprint": "fp", "outcome": "fixed", "dismissal_check": nil, "path": "a.go"}}}
}

// A ledger that parses with the wrong shape is as unreadable as one that does
// not parse: each way it can be wrong is named, so the lost reason says what.
func TestALedgerOfTheWrongShapeIsNamedUnreadable(t *testing.T) {
	if err := checkShape(validLedger()); err != nil {
		t.Fatalf("a valid ledger was refused: %v", err)
	}
	for _, c := range []struct {
		want   string
		mutate func(l obj)
	}{
		{"version '1'", func(l obj) { l["version"] = "1" }},
		{"version 2", func(l obj) { l["version"] = 2 }},
		{"the ledger has no 'phase'", func(l obj) { delete(l, "phase") }},
		{"the ledger 'max' is bool", func(l obj) { l["max"] = true }},
		{"the ledger 'origin_base' is int", func(l obj) { l["origin_base"] = 1 }},
		{"the ledger 'open' is list", func(l obj) { l["open"] = []any{} }},
		{"the open step has no 'step'", func(l obj) { delete(l["open"].(obj), "step") }},
		{"the open step is a 'fix'", func(l obj) { l["open"].(obj)["step"] = "fix" }},
		{"the open step 'pass' is str", func(l obj) { l["open"].(obj)["pass"] = "2" }},
		{"the open step has no 'head'", func(l obj) { delete(l["open"].(obj), "head") }},
		{"the open step 'review_base' is int", func(l obj) { l["open"].(obj)["review_base"] = 1 }},
		{"the open step 'untracked' holds something that is not a string", func(l obj) { l["open"].(obj)["untracked"] = []any{1} }},
		{"the open step 'untracked' is str", func(l obj) { l["open"].(obj)["untracked"] = "x" }},
		{"the ledger has no 'steps'", func(l obj) { delete(l, "steps") }},
		{"step 0 is a str, not an object", func(l obj) { l["steps"] = []any{"pass"} }},
		{"step 0 has no 'step'", func(l obj) { delete(l["steps"].([]any)[0].(obj), "step") }},
		{"step 0 is a 'fix'", func(l obj) { l["steps"].([]any)[0].(obj)["step"] = "fix" }},
		{"step 0 'head_after' is NoneType", func(l obj) { l["steps"].([]any)[0].(obj)["head_after"] = nil }},
		{"step 0 has no 'unfixed'", func(l obj) { delete(l["steps"].([]any)[0].(obj), "unfixed") }},
		{"the ledger 'entries' is dict", func(l obj) { l["entries"] = obj{} }},
		{"entry 0 is a int, not an object", func(l obj) { l["entries"] = []any{1} }},
		{"entry 0 'dismissal_check' is bool", func(l obj) { l["entries"].([]any)[0].(obj)["dismissal_check"] = false }},
	} {
		l := validLedger()
		c.mutate(l)
		if err := checkShape(l); err == nil || err.Error() != c.want {
			t.Errorf("checkShape = %v, want %q", err, c.want)
		}
	}
	if err := checkShape([]any{}); err == nil || !strings.Contains(err.Error(), "the ledger is a list, not an object") {
		t.Errorf("checkShape of a list = %v", err)
	}
}
