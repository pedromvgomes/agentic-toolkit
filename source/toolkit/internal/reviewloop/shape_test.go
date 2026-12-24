package reviewloop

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
		{"the open step 'violations' is dict", func(l obj) { l["open"].(obj)["violations"] = obj{} }},
		{"violation 0 is a str, not an object", func(l obj) { l["open"].(obj)["violations"] = []any{"x"} }},
		{"violation 0 has no 'head'", func(l obj) {
			l["open"].(obj)["violations"] = []any{obj{"at": "t", "errors": []any{}}}
		}},
		{"violation 0 'errors' is str", func(l obj) {
			l["open"].(obj)["violations"] = []any{obj{"at": "t", "head": "abc", "errors": "x"}}
		}},
		{"the open step 'locks' is list", func(l obj) { l["open"].(obj)["locks"] = []any{} }},
		{"the lock of 'fp' is a str, not an object", func(l obj) { l["open"].(obj)["locks"] = obj{"fp": "RED"} }},
		{"the lock of 'fp' 'severity' is int", func(l obj) { l["open"].(obj)["locks"] = obj{"fp": obj{"severity": 1}} }},
		{"the ledger 'carried_in' is dict", func(l obj) { l["carried_in"] = obj{} }},
		{"carried finding 0 is a str, not an object", func(l obj) { l["carried_in"] = []any{"fp"} }},
		{"carried finding 1 has no 'fingerprint'", func(l obj) { l["carried_in"] = []any{obj{"fingerprint": "fp"}, obj{}} }},
		{"carried finding 0 'redesigned_chain' is int", func(l obj) {
			l["carried_in"] = []any{obj{"fingerprint": "fp", "redesigned_chain": 1}}
		}},
		{"the ledger 'answers' is dict", func(l obj) { l["answers"] = obj{} }},
		{"answer 0 is a str, not an object", func(l obj) { l["answers"] = []any{"stop"} }},
		{"answer 0 'how' is int", func(l obj) {
			l["answers"] = []any{obj{"question": "q", "option": "stop", "by": "o", "url": "u", "at": "t", "passes": 1, "how": 1}}
		}},
		{"the ledger has no 'steps'", func(l obj) { delete(l, "steps") }},
		{"step 0 is a str, not an object", func(l obj) { l["steps"] = []any{"pass"} }},
		{"step 0 has no 'step'", func(l obj) { delete(l["steps"].([]any)[0].(obj), "step") }},
		{"step 0 is a 'fix'", func(l obj) { l["steps"].([]any)[0].(obj)["step"] = "fix" }},
		{"step 0 'head_after' is NoneType", func(l obj) { l["steps"].([]any)[0].(obj)["head_after"] = nil }},
		{"step 0 has no 'unfixed'", func(l obj) { delete(l["steps"].([]any)[0].(obj), "unfixed") }},
		{"step 0 'other_commits' is str", func(l obj) { l["steps"].([]any)[0].(obj)["other_commits"] = "abc" }},
		{"step 0 other commit 0 is a str, not an object", func(l obj) {
			l["steps"].([]any)[0].(obj)["other_commits"] = []any{"abc"}
		}},
		{"step 0 other commit 0 has no 'reason'", func(l obj) {
			l["steps"].([]any)[0].(obj)["other_commits"] = []any{obj{"commit": "abc"}}
		}},
		{"the ledger 'entries' is dict", func(l obj) { l["entries"] = obj{} }},
		{"entry 0 is a int, not an object", func(l obj) { l["entries"] = []any{1} }},
		{"entry 0 'dismissal_check' is bool", func(l obj) { l["entries"].([]any)[0].(obj)["dismissal_check"] = false }},
		{"entry 0 'needs' is str", func(l obj) { l["entries"].([]any)[0].(obj)["needs"] = "x" }},
		{"entry 0 need 0 is a str, not an object", func(l obj) { l["entries"].([]any)[0].(obj)["needs"] = []any{"x"} }},
		{"entry 0 need 0 has no 'line'", func(l obj) {
			l["entries"].([]any)[0].(obj)["needs"] = []any{obj{"condition": "x"}}
		}},
		{"the ledger 'acceptances' is dict", func(l obj) { l["acceptances"] = obj{} }},
		{"acceptance 0 is a str, not an object", func(l obj) { l["acceptances"] = []any{"fp"} }},
		{"acceptance 0 has no 'head'", func(l obj) { l["acceptances"] = []any{obj{"fingerprint": "fp", "time": "t"}} }},
		{"acceptance 0 'fingerprint' is int", func(l obj) {
			l["acceptances"] = []any{obj{"fingerprint": 1, "head": "abc", "time": "t"}}
		}},
		{"acceptance 0 'step' is int", func(l obj) {
			l["acceptances"] = []any{obj{"fingerprint": "fp", "head": "abc", "time": "t", "step": 1, "pass": 1}}
		}},
		{"acceptance 0 'pass' is str", func(l obj) {
			l["acceptances"] = []any{obj{"fingerprint": "fp", "head": "abc", "time": "t", "step": "pass", "pass": "1"}}
		}},
		{"the ledger 'refused_acceptances' is dict", func(l obj) { l["refused_acceptances"] = obj{} }},
		{"refused acceptance 0 is a str, not an object", func(l obj) { l["refused_acceptances"] = []any{"fp"} }},
		{"refused acceptance 0 has no 'head'", func(l obj) {
			l["refused_acceptances"] = []any{obj{"fingerprint": "fp", "time": "t", "pass": 1}}
		}},
		{"refused acceptance 0 has no 'pass'", func(l obj) {
			l["refused_acceptances"] = []any{obj{"fingerprint": "fp", "head": "abc", "time": "t"}}
		}},
		{"refused acceptance 0 'pass' is str", func(l obj) {
			l["refused_acceptances"] = []any{obj{"fingerprint": "fp", "head": "abc", "time": "t", "pass": "1"}}
		}},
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

// A ledger written before any owner accepted a finding has no acceptances and
// still loads: it is not set aside as lost, and one holding acceptances of the
// right shape loads too.
func TestALedgerWithoutAcceptancesStillLoads(t *testing.T) {
	l := validLedger()
	if _, ok := l["acceptances"]; ok {
		t.Fatal("the fixture already holds acceptances")
	}
	if err := checkShape(l); err != nil {
		t.Errorf("a ledger without acceptances was refused: %v", err)
	}
	l["acceptances"] = []any{obj{"fingerprint": "fp", "head": "abc", "time": "2026-01-01T00:00:00Z"},
		obj{"fingerprint": "fp", "head": "abc", "time": "2026-01-01T00:00:00Z", "step": "pass", "pass": 1}}
	if err := checkShape(l); err != nil {
		t.Errorf("a ledger with acceptances was refused: %v", err)
	}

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

// A ledger in which no pass claimed an acceptance the owner had not recorded
// has no refused_acceptances and still loads, and one holding refused claims
// of the right shape loads too.
func TestALedgerWithoutRefusedAcceptancesStillLoads(t *testing.T) {
	l := validLedger()
	if _, ok := l["refused_acceptances"]; ok {
		t.Fatal("the fixture already holds refused_acceptances")
	}
	if err := checkShape(l); err != nil {
		t.Errorf("a ledger without refused_acceptances was refused: %v", err)
	}
	l["refused_acceptances"] = []any{obj{"fingerprint": "fp", "head": "abc", "time": "2026-01-01T00:00:00Z", "pass": 1}}
	if err := checkShape(l); err != nil {
		t.Errorf("a ledger with a refused acceptance was refused: %v", err)
	}
}

// A raise whose first cap is the highest begin accepts is refused for what it
// reaches, not for where it starts; one that starts above that is refused for
// where it starts.
func TestARaiseFromTheCeilingIsRefusedForWhatItReaches(t *testing.T) {
	l := validLedger()
	l["max"] = Cap + 1
	l["raised"] = []any{obj{"from": Cap, "to": Cap + 1, "at": "t"}}
	if err := checkShape(l); err == nil || err.Error() != "raise 0 reaches 11, above 10" {
		t.Errorf("checkShape = %v, want %q", err, "raise 0 reaches 11, above 10")
	}
	l["max"] = Cap + 2
	l["raised"] = []any{obj{"from": Cap + 1, "to": Cap + 2, "at": "t"}}
	if err := checkShape(l); err == nil || err.Error() != "raise 0 starts from 11, outside 1..10" {
		t.Errorf("checkShape = %v, want %q", err, "raise 0 starts from 11, outside 1..10")
	}
}

// A review's fingerprints are a list of strings when it holds them, and the
// ledger is unreadable when they are not.
func TestAReviewsFingerprintsMustBeAListOfStrings(t *testing.T) {
	withReviewed := func(fingerprints any) obj {
		l := validLedger()
		reviewed := obj{"head": "x", "at": "t", "available": true, "already_reviewed": false, "cost_usd": 0, "scope": ""}
		if fingerprints != nil {
			reviewed["fingerprints"] = fingerprints
		}
		l["open"].(obj)["reviewed"] = reviewed
		return l
	}
	for _, ok := range []any{nil, []any{}, []any{"fp-a", "fp-b"}} {
		if err := checkShape(withReviewed(ok)); err != nil {
			t.Errorf("fingerprints %v were refused: %v", ok, err)
		}
	}
	for _, c := range []struct {
		fingerprints any
		want         string
	}{
		{"fp-a", "the open step review 'fingerprints' is str"},
		{[]any{"fp-a", 1}, "the open step review 'fingerprints' holds something that is not a string"},
	} {
		if err := checkShape(withReviewed(c.fingerprints)); err == nil || err.Error() != c.want {
			t.Errorf("fingerprints %v: checkShape = %v, want %q", c.fingerprints, err, c.want)
		}
	}
}
