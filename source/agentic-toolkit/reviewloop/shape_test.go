package reviewloop

import (
	"bytes"
	"encoding/json"
	"strconv"
	"strings"
	"testing"

	"go.pedromvgomes.dev/agentic-toolkit/ledgerdoc"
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

// entries is n well-formed entries.
func entries(n int) []any {
	list := make([]any, n)
	for i := range list {
		list[i] = obj{"fingerprint": "fp", "outcome": "fixed", "dismissal_check": nil}
	}
	return list
}

// landings is a lands_on naming n findings.
func landings(n int) obj {
	lands := obj{}
	for i := range n {
		lands[strconv.Itoa(i)] = obj{"commit": someCommit, "fingerprints": []any{}}
	}
	return lands
}

// rejectedReports is n well-formed rejected reports of an open step.
func rejectedReports(n int) []any {
	reports := make([]any, n)
	for i := range reports {
		reports[i] = obj{"at": "t", "head": someCommit, "errors": []any{}}
	}
	return reports
}

// A ledger that parses with the wrong shape is as unreadable as one that does
// not parse: each way it can be wrong is named, so the lost reason says what.
func TestALedgerOfTheWrongShapeIsNamedUnreadable(t *testing.T) {
	if err := checkShape(validLedger()); err != nil {
		t.Fatalf("a valid ledger was refused: %v", err)
	}
	full := validLedger()
	full["open"].(obj)["violations"] = rejectedReports(MaxViolations)
	if err := checkShape(full); err != nil {
		t.Errorf("a ledger with %d rejected reports was refused: %v", MaxViolations, err)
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
			l["open"].(obj)["violations"] = []any{obj{"at": "t", "head": someCommit, "errors": "x"}}
		}},
		{"the open step 'violations' holds 4, more than 3", func(l obj) {
			l["open"].(obj)["violations"] = rejectedReports(MaxViolations + 1)
		}},
		{"the open step 'locks' is list", func(l obj) { l["open"].(obj)["locks"] = []any{} }},
		{"the lock of 'fp' is a str, not an object", func(l obj) { l["open"].(obj)["locks"] = obj{"fp": "RED"} }},
		{"the lock of 'fp' 'severity' is int", func(l obj) { l["open"].(obj)["locks"] = obj{"fp": obj{"severity": 1}} }},
		{"handed_over has no 'pull_request'", func(l obj) { l["handed_over"] = obj{"fingerprints": []any{"fp"}} }},
		{"handed_over has no 'fingerprints'", func(l obj) { l["handed_over"] = obj{"pull_request": 7} }},
		{"handed_over 'fingerprints' holds something that is not a string", func(l obj) {
			l["handed_over"] = obj{"pull_request": 7, "fingerprints": []any{"fp", 1}}
		}},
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
		{"step 0 landed commit 1 'commit' is 'abc', not a full commit id", func(l obj) {
			l["steps"].([]any)[0].(obj)["commits"] = []any{someCommit, "abc"}
		}},
		{"carried finding 0 'tried' is dict", func(l obj) { l["carried_in"] = []any{obj{"fingerprint": "fp", "tried": obj{}}} }},
		{"carried finding 0 attempt 0 is a str, not an object", func(l obj) {
			l["carried_in"] = []any{obj{"fingerprint": "fp", "tried": []any{"x"}}}
		}},
		{"entry 0 'acceptance' is str", func(l obj) { l["entries"].([]any)[0].(obj)["acceptance"] = "x" }},
		{"step 0 has no 'unfixed'", func(l obj) { delete(l["steps"].([]any)[0].(obj), "unfixed") }},
		{"step 0 'other_commits' is str", func(l obj) { l["steps"].([]any)[0].(obj)["other_commits"] = "abc" }},
		{"step 0 other commit 0 is a str, not an object", func(l obj) {
			l["steps"].([]any)[0].(obj)["other_commits"] = []any{"abc"}
		}},
		{"step 0 other commit 0 has no 'reason'", func(l obj) {
			l["steps"].([]any)[0].(obj)["other_commits"] = []any{obj{"commit": someCommit}}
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
			l["acceptances"] = []any{obj{"fingerprint": 1, "head": someCommit, "time": "t"}}
		}},
		{"acceptance 0 'step' is int", func(l obj) {
			l["acceptances"] = []any{obj{"fingerprint": "fp", "head": someCommit, "time": "t", "step": 1, "pass": 1}}
		}},
		{"acceptance 0 'pass' is str", func(l obj) {
			l["acceptances"] = []any{obj{"fingerprint": "fp", "head": someCommit, "time": "t", "step": "pass", "pass": "1"}}
		}},
		{"the ledger 'refused_acceptances' is dict", func(l obj) { l["refused_acceptances"] = obj{} }},
		{"refused acceptance 0 is a str, not an object", func(l obj) { l["refused_acceptances"] = []any{"fp"} }},
		{"refused acceptance 0 has no 'head'", func(l obj) {
			l["refused_acceptances"] = []any{obj{"fingerprint": "fp", "time": "t", "pass": 1}}
		}},
		{"refused acceptance 0 has no 'pass'", func(l obj) {
			l["refused_acceptances"] = []any{obj{"fingerprint": "fp", "head": someCommit, "time": "t"}}
		}},
		{"refused acceptance 0 'pass' is str", func(l obj) {
			l["refused_acceptances"] = []any{obj{"fingerprint": "fp", "head": someCommit, "time": "t", "pass": "1"}}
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

// Judging a ledger compares its findings pair by pair, so one with more of
// them, or more text, than the bounds allow is unreadable.
func TestALedgerPastItsBoundsIsUnreadable(t *testing.T) {
	withLandings := func(n int) obj {
		l := validLedger()
		l["open"].(obj)["reviewed"] = obj{"head": someCommit, "at": "t", "available": true, "already_reviewed": false,
			"cost_usd": 0, "scope": "", "lands_on": landings(n)}
		return l
	}
	withEntries := func(n int) obj {
		l := validLedger()
		l["entries"] = entries(n)
		return l
	}
	for _, c := range []struct {
		ledger obj
		want   string
	}{
		{withEntries(maxEntries + 1), "the ledger 'entries' holds 1001, more than 1000"},
		{withLandings(maxEntries + 1), "the open step review 'lands_on' holds 1001, more than 1000"},
	} {
		if err := checkShape(c.ledger); err == nil || err.Error() != c.want {
			t.Errorf("checkShape = %v, want %q", err, c.want)
		}
	}
	for _, l := range []obj{withEntries(maxEntries), withLandings(maxEntries)} {
		if err := checkShape(l); err != nil {
			t.Errorf("a ledger at a bound was refused: %v", err)
		}
	}
	data, err := json.Marshal(validLedger())
	if err != nil {
		t.Fatal(err)
	}
	padded := append(data, bytes.Repeat([]byte(" "), maxBytes-len(data))...)
	if _, err := Parse(padded); err != nil {
		t.Errorf("a ledger of %d bytes was refused: %v", len(padded), err)
	}
	want := "the ledger is 16777217 bytes, more than 16777216"
	if _, err := Parse(append(padded, ' ')); err == nil || err.Error() != want {
		t.Errorf("Parse = %v, want %q", err, want)
	}
}

// Git reads a commit that starts with a dash as an option, and an abbreviated
// one names whichever commit it comes to match, so a ledger holds full object
// ids alone, wherever it holds a commit.
func TestEveryCommitALedgerHoldsIsAFullObjectID(t *testing.T) {
	type held struct {
		where string
		put   func(l obj, commit any)
		null  bool
	}
	open := func(l obj) obj { return l["open"].(obj) }
	step := func(l obj) obj { return l["steps"].([]any)[0].(obj) }
	entry := func(l obj) obj { return l["entries"].([]any)[0].(obj) }
	lands := func(commit any) obj { return obj{"commit": commit, "fingerprints": []any{}} }
	reviewed := func(head any, landing obj) obj {
		return obj{"head": head, "at": "t", "available": true, "already_reviewed": false, "cost_usd": 0, "scope": "",
			"lands_on": obj{"fp": landing}}
	}
	tried := func(attempt obj) []any { return []any{obj{"fingerprint": "fp", "tried": []any{attempt}}} }
	for _, c := range []held{
		{"the ledger 'origin_base'", func(l obj, v any) { l["origin_base"] = v }, true},
		{"the open step 'head'", func(l obj, v any) { open(l)["head"] = v }, false},
		{"the open step 'review_base'", func(l obj, v any) { open(l)["review_base"] = v }, true},
		{"violation 0 'head'", func(l obj, v any) {
			open(l)["violations"] = []any{obj{"at": "t", "head": v, "errors": []any{}}}
		}, false},
		{"the open step review 'head'", func(l obj, v any) { open(l)["reviewed"] = reviewed(v, lands(someCommit)) }, false},
		{"the open step review 'fp' 'commit'", func(l obj, v any) { open(l)["reviewed"] = reviewed(someCommit, lands(v)) }, false},
		{"the open step review 'docs_base'", func(l obj, v any) {
			open(l)["reviewed"] = reviewed(someCommit, lands(someCommit))
			open(l)["reviewed"].(obj)["docs_base"] = v
		}, true},
		{"the open step review 'rules_base'", func(l obj, v any) {
			open(l)["reviewed"] = reviewed(someCommit, lands(someCommit))
			open(l)["reviewed"].(obj)["rules_base"] = v
		}, true},
		{"step 0 'head_before'", func(l obj, v any) { step(l)["head_before"] = v }, false},
		{"step 0 'head_after'", func(l obj, v any) { step(l)["head_after"] = v }, false},
		{"step 0 other commit 0 'commit'", func(l obj, v any) {
			step(l)["other_commits"] = []any{obj{"commit": v, "reason": "r"}}
		}, false},
		{"step 0 review 'head'", func(l obj, v any) { step(l)["reviewed"] = reviewed(v, lands(someCommit)) }, false},
		{"entry 0 'commit'", func(l obj, v any) { entry(l)["commit"] = v }, true},
		{"entry 0 'lands_on' 'commit'", func(l obj, v any) { entry(l)["lands_on"] = lands(v) }, false},
		{"entry 0 acceptance 'head'", func(l obj, v any) { entry(l)["acceptance"] = obj{"head": v, "time": "t"} }, false},
		{"acceptance 0 'head'", func(l obj, v any) {
			l["acceptances"] = []any{obj{"fingerprint": "fp", "head": v, "time": "t"}}
		}, false},
		{"refused acceptance 0 'head'", func(l obj, v any) {
			l["refused_acceptances"] = []any{obj{"fingerprint": "fp", "head": v, "time": "t", "pass": 1}}
		}, false},
		{"carried finding 0 attempt 0 'commit'", func(l obj, v any) { l["carried_in"] = tried(obj{"commit": v}) }, true},
		{"carried finding 0 attempt 0 'lands_on' 'commit'", func(l obj, v any) {
			l["carried_in"] = tried(obj{"lands_on": lands(v)})
		}, false},
	} {
		check := func(commit any) string {
			l := validLedger()
			c.put(l, commit)
			if err := checkShape(l); err != nil {
				return err.Error()
			}
			return ""
		}
		for _, full := range []string{someCommit, strings.Repeat("0f", 32)} {
			if got := check(full); got != "" {
				t.Errorf("%s of %s was refused: %s", c.where, full, got)
			}
		}
		for _, bad := range []string{"", "--output=x", "HEAD", someCommit[:12], strings.ToUpper(someCommit),
			someCommit + "ab", someCommit + "\n", "-" + someCommit} {
			if got, want := check(bad), c.where+" is "+ledgerdoc.Repr(bad)+", not a full commit id"; got != want {
				t.Errorf("checkShape = %q, want %q", got, want)
			}
		}
		want := c.where + " is NoneType"
		if c.null {
			want = ""
		}
		if got := check(nil); got != want {
			t.Errorf("%s of null: checkShape = %q, want %q", c.where, got, want)
		}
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
	l["acceptances"] = []any{obj{"fingerprint": "fp", "head": someCommit, "time": "2026-01-01T00:00:00Z"},
		obj{"fingerprint": "fp", "head": someCommit, "time": "2026-01-01T00:00:00Z", "step": "pass", "pass": 1}}
	if err := checkShape(l); err != nil {
		t.Errorf("a ledger with acceptances was refused: %v", err)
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
	l["refused_acceptances"] = []any{obj{"fingerprint": "fp", "head": someCommit, "time": "2026-01-01T00:00:00Z", "pass": 1}}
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
		reviewed := obj{"head": someCommit, "at": "t", "available": true, "already_reviewed": false, "cost_usd": 0, "scope": ""}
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

// Each field the commands read without asking its type is held to one where the ledger
// is read.
func TestALedgerMissingAFieldOfANestedRecordIsUnreadable(t *testing.T) {
	review := func() obj {
		return obj{"head": someCommit, "at": "t", "available": true, "already_reviewed": false, "cost_usd": 0, "scope": ""}
	}
	for want, mutate := range map[string]func(l obj){
		"the ledger 'handed_over' is list":               func(l obj) { l["handed_over"] = []any{} },
		"refused acceptance 0 has no 'time'":             func(l obj) { l["refused_acceptances"] = []any{obj{"fingerprint": "fp"}} },
		"violation 0 has no 'at'":                        func(l obj) { l["open"].(obj)["violations"] = []any{obj{"head": someCommit}} },
		"the open step 'findings' is list":               func(l obj) { l["open"].(obj)["findings"] = []any{} },
		"step 0 'pass' is str":                           func(l obj) { l["steps"].([]any)[0].(obj)["pass"] = "1" },
		"the open step review 'available' is str":        func(l obj) { r := review(); r["available"] = "yes"; l["open"].(obj)["reviewed"] = r },
		"the open step review has no 'already_reviewed'": func(l obj) { r := review(); delete(r, "already_reviewed"); l["open"].(obj)["reviewed"] = r },
	} {
		l := validLedger()
		mutate(l)
		if err := checkShape(l); err == nil || err.Error() != want {
			t.Errorf("checkShape = %v, want %q", err, want)
		}
	}
}
