package reviewloop

import (
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"

	"go.pedromvgomes.dev/agentic-toolkit/ledgerdoc"
)

// step is a recorded step of pass that began at before and ended at after, landing
// the commits given.
func step(kind string, pass int64, before, after string, commits ...any) obj {
	return obj{"step": kind, "pass": pass, "head_before": before, "head_after": after, "commits": commits, "unfixed": []any{}}
}

// leaving is s with the findings given left unfixed.
func leaving(s obj, fps ...any) obj {
	s["unfixed"] = fps
	return s
}

func answer(option, finding string, passes int64) obj {
	return obj{"question": "q", "option": option, "finding": finding, "by": "o", "url": "u", "at": "t", "passes": passes}
}

// rendered is v as a ledger stores it, so that two values of different Go types that
// are stored alike compare equal.
func rendered(t *testing.T, v any) string {
	t.Helper()
	out, err := ledgerdoc.Dumps(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(out)
}

// What a phase does next is the first of these that holds: stopped, a review of what
// was landed, the check of a dismissal nobody judged, the ending it reached, what is
// left for a person, an answer to carry out, clean.
func TestWhatAPhaseDoesNextIsReadOffItsLastPass(t *testing.T) {
	one, two := commitAt(0), commitAt(1)
	quiet := []any{step("pass", 1, one, one)}
	landed := []any{step("pass", 1, one, two, two)}
	dismissed := finding(1, "fp", "RED", "dismiss", "dismissed")
	for _, c := range []struct {
		name string
		line []string
		doc  obj
		want obj
	}{
		{"no step recorded", []string{one}, obj{}, obj{"next": "review", "base": nil}},
		{"a pass that found nothing", []string{one}, obj{"steps": quiet}, obj{"next": "clean"}},
		{"a pass that landed a fix", []string{one, two}, obj{"steps": landed}, obj{"next": "review", "base": one, "head": two}},
		{"a fix landed with a dismissal unjudged", []string{one, two}, obj{"steps": landed, "entries": []any{dismissed}},
			obj{"next": "review", "base": one, "head": two}},
		{"a fix landed at the cap", []string{one, two}, obj{"steps": landed, "max": int64(1)}, obj{"next": "capped", "unreviewed": []any{two}}},
		{"a cap reached with a dismissal unjudged", []string{one, two}, obj{"steps": landed, "max": int64(1), "entries": []any{dismissed}},
			obj{"next": "check", "then": "capped", "unreviewed": []any{two}}},
		{"a check that landed a fix", []string{one, two}, obj{"steps": []any{quiet[0], step("check", 1, one, two, two)}},
			obj{"next": "review", "base": one, "head": two}},
		{"a later pass that landed nothing", []string{one, two}, obj{"steps": []any{landed[0], step("pass", 2, two, two)}}, obj{"next": "clean"}},
		{"a commit past a clean head", []string{one, two}, obj{"steps": quiet},
			obj{"next": "review", "base": one, "head": two, "reopened": true, "clean_at": one}},
		{"a commit past a clean head at the cap", []string{one, two}, obj{"steps": quiet, "max": int64(1)},
			obj{"next": "capped", "unreviewed": []any{two}, "clean_at": one}},
		{"a finding left unfixed", []string{one}, obj{"steps": []any{leaving(step("pass", 1, one, one), "b", "a")}},
			obj{"next": "stalled", "standing": []any{"a", "b"}}},
		{"a finding left unfixed beside a fix", []string{one, two}, obj{"steps": []any{leaving(step("pass", 1, one, two, two), "a")}},
			obj{"next": "stalled", "standing": []any{"a"}, "unreviewed": []any{two}}},
		{"an unfixed finding the owner deferred", []string{one}, obj{"steps": []any{leaving(step("pass", 1, one, one), "a")}, "answers": []any{answer(AnswerDefer, "a", 1)}},
			obj{"next": "review", "base": one, "head": one}},
		{"an unfixed finding of a pass after the answer", []string{one}, obj{"steps": []any{quiet[0], leaving(step("pass", 2, one, one), "a")}, "answers": []any{answer(AnswerDefer, "a", 1)}},
			obj{"next": "stalled", "standing": []any{"a"}}},
		{"a dismissal unjudged", []string{one}, obj{"steps": quiet, "entries": []any{dismissed}}, obj{"next": "check"}},
		{"a finding left for a person", []string{one}, obj{"steps": quiet, "entries": []any{finding(1, "fp", "RED", "escalate", "left")}},
			obj{"next": "left", "standing": []any{"fp"}}},
		{"a finding left and cleared", []string{one}, obj{"steps": quiet, "entries": []any{finding(1, "fp", "RED", "escalate", "left")}, "answers": []any{answer(AnswerCleared, "fp", 1)}},
			obj{"next": "clean"}},
		{"a finding asked about", []string{one}, obj{"phase": "pr", "steps": quiet, "entries": []any{finding(1, "fp", "RED", "fix", "asked")}},
			obj{"next": "asked", "standing": []any{"fp"}}},
		{"a finding carried", []string{one}, obj{"phase": "local", "steps": quiet, "entries": []any{finding(1, "fp", "RED", "fix", "carried")}},
			obj{"next": "carried", "standing": []any{"fp"}}},
	} {
		doc := obj{"max": int64(5)}
		for k, v := range c.doc {
			doc[k] = v
		}
		got, err := New(doc, &asked{line: c.line}).State()
		if err != nil {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		if got, want := rendered(t, got), rendered(t, c.want); got != want {
			t.Errorf("%s: the phase is\n%s\nwant\n%s", c.name, got, want)
		}
	}
}

// What a pass landed is listed from the history, and a history that cannot list it
// gives no ending.
func TestAnEndingTheHistoryCannotAccountForIsAnError(t *testing.T) {
	one, two := commitAt(0), commitAt(1)
	for _, fails := range []string{"Head", "CommitsBetween"} {
		doc := obj{"max": int64(1), "steps": []any{step("pass", 1, one, two, two)}}
		l := New(doc, &asked{line: []string{one, two}, fails: fails})
		if out, err := l.State(); !errors.Is(err, errUnreachable) || out != nil {
			t.Errorf("with %s failing the phase is %v, %v", fails, out, err)
		}
		if out, err := l.Status(); !errors.Is(err, errUnreachable) || out != nil {
			t.Errorf("with %s failing the account is %v, %v", fails, out, err)
		}
	}
}

// A stop is final: nothing the ledger holds besides it is read.
func TestAStoppedPhaseStaysStopped(t *testing.T) {
	st, err := New(obj{"answers": []any{answer(AnswerDefer, "a", 1), answer(AnswerStop, "b", 1)}}, nil).State()
	if err != nil || st["next"] != "stopped" || st["answer"].(obj)["finding"] != "b" {
		t.Errorf("the phase is %v, %v; want it stopped by the answer about b", st, err)
	}
}

// An open step says what its next report is held to.
func TestAnOpenStepNamesItsRejectedReportsAndLocks(t *testing.T) {
	one := commitAt(0)
	violations := []any{obj{"head": one, "errors": []any{"wrong"}}}
	locks := obj{"fp": obj{LockFinding: LockSet}}
	l := New(obj{"open": obj{"step": "pass", "pass": int64(1), "head": one, "violations": violations, "locks": locks}}, &asked{line: []string{one}})
	st, err := l.State()
	if err != nil {
		t.Fatal(err)
	}
	want := obj{"next": "open", "step": "pass", "began_at": one, "head_moved": false, "violations": violations, "locks": locks}
	if !reflect.DeepEqual(st, want) {
		t.Errorf("the open step is %v, want %v", st, want)
	}
}

// A step takes MaxViolations rejected reports, and then a person decides. Its mark of
// unreliable counts as one, and is named first.
func TestAStepIsRejectedAtItsLastReport(t *testing.T) {
	one := commitAt(0)
	report := func(said string) any { return obj{"head": one, "errors": []any{said}} }
	for _, c := range []struct {
		name       string
		unreliable any
		reports    []any
		want       []string
	}{
		{"one short", nil, []any{report("a"), report("b")}, nil},
		{"the last", nil, []any{report("a"), report("b"), report("c")}, []string{"a", "b", "c"}},
		{"the mark and two", "marked", []any{report("a"), report("b")}, []string{"marked", "a", "b"}},
	} {
		l := New(obj{"unreliable": c.unreliable, "open": obj{"step": "pass", "pass": int64(1), "head": one, "violations": c.reports}}, &asked{line: []string{one}})
		r, err := l.Rejected()
		if err != nil {
			t.Fatal(err)
		}
		if c.want == nil {
			if r != nil {
				t.Errorf("%s: the step is rejected: %+v", c.name, r)
			}
			continue
		}
		if r == nil || r.Reason != "3 reports of this pass were rejected" || !slices.Equal(r.Errors(), c.want) {
			t.Errorf("%s: the step is rejected as %+v, want the errors %v", c.name, r, c.want)
		}
	}
}

// Only a later fix, an acceptance or an answer settles a finding that was handed on.
func TestAFindingHandedOnStandsUntilItIsSettled(t *testing.T) {
	asks := finding(1, "fp", "RED", "fix", "asked")
	for _, c := range []struct {
		name    string
		then    []any
		answers []any
		want    []string
	}{
		{"nothing since", nil, nil, []string{"fp"}},
		{"a remark under its fingerprint", []any{obj{"pass": int64(2), "fingerprint": "fp", "severity": "GREEN", "outcome": "fixed"}}, nil, []string{"fp"}},
		{"another finding fixed", []any{finding(2, "other", "RED", "fix", "fixed")}, nil, []string{"fp"}},
		{"a later fix", []any{finding(2, "fp", "RED", "fix", "fixed")}, nil, nil},
		{"the owner's acceptance", []any{finding(2, "fp", "RED", "accept", "accepted")}, nil, nil},
		{"the owner's answer", nil, []any{answer(AnswerDirect, "fp", 1)}, nil},
		{"an answer, then asked again", []any{finding(2, "fp", "RED", "fix", "asked")}, []any{answer(AnswerDirect, "fp", 1)}, []string{"fp"}},
	} {
		l := New(obj{"entries": append([]any{asks}, c.then...), "answers": c.answers}, nil)
		if got := l.StandingHandedOn(); !slices.Equal(got, c.want) {
			t.Errorf("%s: %v stands, want %v", c.name, got, c.want)
		}
	}
}

// A chain takes one correction, then one redesign, then no fix. A chain redesigned
// before the pull request has a redesign left to it.
func TestTheNextFixOfAChainFollowsWhatWasTriedInIt(t *testing.T) {
	redesigned := func(outcome string) obj {
		e := fixed(3, "third", "c3", landing("c2", "second"))
		e["outcome"], e["redesign"] = outcome, true
		return e
	}
	first, second := fixed(1, "first", "c1"), fixed(2, "second", "c2", landing("c1", "first"))
	before := finding(1, "carried", "RED", "fix", "unfixed")
	before["redesigned_chain"] = "r1"
	for _, c := range []struct {
		name    string
		entries []any
		lands   Landing
		from    string
		want    NextFix
	}{
		{"on no fix", []any{first}, Landing{}, "", Correction},
		{"on a first fix", []any{first}, Landing{Commit: "c1"}, "", Correction},
		{"on a correction", []any{first, second}, Landing{Commit: "c2"}, "", Redesign},
		{"on a first fix that was corrected", []any{first, second}, Landing{Commit: "c1"}, "", Redesign},
		{"on a redesign", []any{first, second, redesigned("fixed")}, Landing{Commit: "c3"}, "", NoFix},
		{"on a chain whose redesign failed", []any{first, second, redesigned("unfixed")}, Landing{Commit: "c2"}, "", NoFix},
		{"on a fix of another chain", []any{first, second, fixed(1, "alone", "c9")}, Landing{Commit: "c9"}, "", Correction},
		{"carried from a redesign", []any{before}, Landing{}, "r1", Redesign},
	} {
		if got := New(obj{"entries": c.entries}, nil).NextFix(c.lands, c.from); got != c.want {
			t.Errorf("%s: the next fix is %v, want %v", c.name, got, c.want)
		}
	}
}

// Chains joins what the caller adds to the ledger's own findings, oldest pass first.
func TestAFindingAddedToTheChainsJoinsTheFixItLandsOn(t *testing.T) {
	l := New(obj{"entries": []any{fixed(2, "late", "c1")}}, nil)
	got := l.Chains(fixed(1, "early", "c0", landing("c1", "late")))
	if len(got) != 1 || len(got[0]) != 2 || got[0][0]["fingerprint"] != "early" {
		t.Errorf("the chains are %v, want one that begins with early", got)
	}
}

// The account names each chain a finding landed on, the open pass's findings included,
// and what fixes the next one. A lone fix is no chain.
func TestTheAccountNamesEachChainAndItsNextFix(t *testing.T) {
	one := commitAt(0)
	l := New(obj{"phase": "pr", "max": int64(5), "entries": []any{fixed(1, "first", "c1"), fixed(1, "alone", "c9")},
		"open": obj{"step": "pass", "pass": int64(2), "head": one, "reviewed": obj{"lands_on": obj{"new": landing("c1", "first")}}}},
		&asked{line: []string{one}})
	out, err := l.Summary(nil)
	if err != nil {
		t.Fatal(err)
	}
	want := []any{obj{"next_fix": "correction", "findings": []any{
		obj{"pass": int64(1), "fingerprint": "first", "path": "a.go", "line": int64(3), "outcome": "fixed", "commit": "c1"},
		obj{"pass": int64(2), "fingerprint": "new", "lands_on": landing("c1", "first")}}}}
	if got, want := rendered(t, out["chains"]), rendered(t, want); got != want {
		t.Errorf("the chains are\n%s\nwant\n%s", got, want)
	}
}

// A chain that takes no further fix hands its next finding on, under the word its
// phase has for it.
func TestTheAccountSaysWhereAChainWithNoFixLeftHandsItsFinding(t *testing.T) {
	one := commitAt(0)
	failed := fixed(1, "fp", "", landing("c1", "x"))
	failed["outcome"], failed["redesign"] = "unfixed", true
	for phase, want := range map[string]string{"pr": "asked", "local": "carried"} {
		l := New(obj{"phase": phase, "max": int64(5), "entries": []any{failed}, "steps": []any{step("pass", 1, one, one)}}, &asked{line: []string{one}})
		out, err := l.Summary(nil)
		if err != nil {
			t.Fatal(err)
		}
		if got := ledgerdoc.AsList(out["chains"]); len(got) != 1 || got[0].(obj)["next_fix"] != want {
			t.Errorf("the %s phase's chains are %v, want one whose next fix is %s", phase, got, want)
		}
	}
}

// The account carries a field only when the ledger has something to put in it, and the
// caller's own fields win.
func TestTheAccountNamesWhatTheLedgerHolds(t *testing.T) {
	one := commitAt(0)
	deferred := finding(1, "late", "AMBER", "defer", "deferred")
	deferred["issue"], deferred["dismissal_check"] = "#4", "upheld"
	raised := []any{obj{"from": int64(5), "to": int64(6), "at": "t"}}
	reviewed := obj{"head": one}
	full := obj{"phase": "pr", "branch": "feat", "max": int64(6), "origin_base": "base", "rules_base": "rules", "raised": raised,
		"open":    obj{"step": "pass", "pass": int64(2), "head": one, "reviewed": reviewed},
		"steps":   []any{step("pass", 1, one, one)},
		"entries": []any{deferred, finding(1, "fp", "RED", "fix", "asked"), finding(1, "new", "RED", "dismiss", "dismissed")},
		"answers": []any{answer(AnswerDirect, "b", 1), answer(AnswerDefer, "a", 1)}}
	out, err := New(full, &asked{line: []string{one}}).Summary(obj{"phase": "mine"})
	if err != nil {
		t.Fatal(err)
	}
	for key, want := range map[string]any{
		"phase": "mine", "branch": "feat", "passes": int64(1), "dismissals_unchecked": 1, "origin_base": "base", "rules_base": "rules",
		"raised": raised, "reviewed": reviewed, "deferred": []any{obj{"fingerprint": "late", "issue": "#4"}}, "asked": []any{"fp"},
		"answered": []any{answer(AnswerDefer, "a", 1), answer(AnswerDirect, "b", 1)},
	} {
		if !reflect.DeepEqual(out[key], want) {
			t.Errorf("%s is %v, want %v", key, out[key], want)
		}
	}

	bare, err := New(obj{"phase": "pr", "max": int64(5)}, nil).Summary(nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"origin_base", "rules_base", "raised", "reviewed", "deferred", "asked", "chains", "answered", "accepted", "owner_acceptances", "refused_acceptances"} {
		if v, ok := bare[key]; ok {
			t.Errorf("a phase with none has %s %v", key, v)
		}
	}
}

// What a ledger records of its bases, its step and its passes reads back as recorded.
func TestALedgerReadsBackWhatItRecords(t *testing.T) {
	open := obj{"step": "pass", "pass": int64(2), "head": "h", "untracked": []any{"x"}, "reviewed": obj{"fingerprints": []any{"fp"},
		"docs_base": "docs", "rules_base": "rules", "lands_on": obj{"fp": landing("c1", "old")}},
		"locks": obj{"fp": obj{LockSeverity: "RED"}}}
	l := New(obj{"origin_base": "base", "open": open, "steps": []any{step("pass", 1, "a", "b"), step("check", 1, "b", "b")}}, nil)
	if l.OriginBase() != "base" || l.Passes() != 1 {
		t.Errorf("the phase began at %q with %d passes, want base and 1", l.OriginBase(), l.Passes())
	}
	got, ok := l.Open()
	want := OpenStep{Step: "pass", Pass: 2, Head: "h", Untracked: []string{"x"}, Reviewed: []string{"fp"}, ReviewedFingerprints: true,
		LandsOn: map[string]Landing{"fp": {Commit: "c1", Fingerprints: []string{"old"}}}, DocsBase: "docs", RulesBase: "rules"}
	if !ok || !reflect.DeepEqual(got, want) {
		t.Errorf("the open step is %+v, want %+v", got, want)
	}
	for pass, want := range map[int64]string{1: "a", 2: "h", 3: ""} {
		if got := l.PassHead(pass); got != want {
			t.Errorf("pass %d began at %q, want %q", pass, got, want)
		}
	}
	locks := l.Locks()
	locks.Set("fp", LockSeverity, "GREEN")
	locks.Set("other", LockHarm, "loses data")
	if want := (Locks{"fp": {LockSeverity: "RED"}, "other": {LockHarm: "loses data"}}); !reflect.DeepEqual(locks, want) {
		t.Errorf("the locks are %v, want %v", locks, want)
	}
	l.ClearOpen()
	if _, ok := l.Open(); ok || len(l.Locks()) != 0 {
		t.Error("a closed step is open, or still locks its findings")
	}
}

func TestTheFindingsAwaitingTheCheckAreNamedByTheirPlace(t *testing.T) {
	l := New(obj{"entries": []any{finding(1, "a", "RED", "fix", "fixed"), finding(1, "b", "RED", "dismiss", "dismissed"), finding(1, "c", "RED", "defer", "deferred")}}, nil)
	if got := l.AwaitingCheck(); !slices.Equal(got, []int{1, 2}) {
		t.Errorf("the entries %v await the check, want 1 and 2", got)
	}
}

func TestTheConditionsAFindingNeedsReadBack(t *testing.T) {
	got := NeedsOf(obj{"needs": []any{obj{"condition": "a full disk", "line": "a.go:3"}}})
	if want := []Need{{Condition: "a full disk", Line: "a.go:3"}}; !slices.Equal(got, want) {
		t.Errorf("the finding needs %v, want %v", got, want)
	}
	if got := NeedsOf(obj{}); got != nil {
		t.Errorf("a finding that needs nothing lists %v", got)
	}
}

// A ledger that could not be read back is refused before it replaces a good one.
func TestALedgerThatCannotBeReadBackIsNotEncoded(t *testing.T) {
	for name, c := range map[string]struct {
		doc  obj
		want string
	}{
		"what is no ledger":     {obj{"version": 1}, "nothing was saved"},
		"what JSON cannot hold": {obj{"version": func() {}}, ""},
	} {
		if data, err := Encode(c.doc); err == nil || data != nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s was encoded as %q, %v", name, data, err)
		}
	}
}
