package triagecheck

import (
	"fmt"
	"testing"

	"github.com/pedromvgomes/agentic-toolkit/internal/reviewloop"
)

// unlikely is n unlikely conditions a scenario depends on.
func unlikely(n int) []any {
	out := []any{}
	for i := 1; i <= n; i++ {
		out = append(out, obj{"condition": fmt.Sprintf("condition %d", i), "line": fmt.Sprintf("a.go:%d", i)})
	}
	return out
}

// onItsNeeds is a dismissal of fp that rests on n unlikely conditions.
func onItsNeeds(fp, harm string, n int) obj {
	return with(dismissal(fp), obj{"harm": harm, "not_worth_fixing": true, "needs": unlikely(n)})
}

func unfixedWith(harm string, n int) obj {
	return needing(heldReal(obj{"fingerprint": "fp-1", "decision": "fix", "outcome": "unfixed", "harm": harm}), n)
}

// needing is e with n unlikely conditions.
func needing(e obj, n int) obj { return with(e, obj{"needs": unlikely(n)}) }

const tooUnlikely = "fp-1: held worth fixing, and its scenario needs 2 unlikely conditions with harm 'none'; " +
	"with two or more, only harm security or data is fixed: dismiss it with not_worth_fixing and the same needs"

// A finding held worth fixing says which unlikely conditions it depends on. One
// that does not say, or cites a line nobody can open, is refused with nothing
// counted or locked.
func TestAFindingHeldWorthFixingListsItsUnlikelyConditions(t *testing.T) {
	const shape = "fp-1: needs is not a list of the unlikely conditions its scenario depends on, each {condition, line}, empty for normal use"
	unfixed := unfixedWith("none", 0)
	for name, e := range map[string]obj{
		"a fix":                   unfixed,
		"a small local fix":       with(unfixed, obj{"decision": "escalate", "escalation": "local-fix"}),
		"a reproduced escalation": with(unfixed, obj{"decision": "escalate", "escalation": "reproduced"}),
		"a deferral":              deferral("fp-1", "owner/repo#7"),
	} {
		for _, c := range []struct {
			name  string
			needs any
			err   string
		}{
			{"none given", nil, shape},
			{"text", "a retry", shape},
			{"an item that is text", []any{"a retry"}, shape},
			{"a blank condition", []any{obj{"condition": " ", "line": "a.go:1"}}, shape},
			{"no line", []any{obj{"condition": "a retry"}}, "fp-1: needs line None is not path:line or path:start-end"},
			{"an absent file", []any{obj{"condition": "a retry", "line": "b.go:1"}}, "fp-1: needs line 'b.go:1' names a file absent at HEAD"},
		} {
			t.Run(name+" "+c.name, func(t *testing.T) {
				r := newRepo(t)
				r.withGH(ownerRepo, labelled("open", "agtk:deferred", "agtk:severity-amber"))
				r.mustBegin("pass")
				findings := []any{finding("fp-1", "AMBER")}
				wantFailure(t, c.name, r.recordPass(findings, []any{with(e, obj{"needs": c.needs})}), refusedReport(c.err))
				r.wantViolations()
				r.mustRecordPass(findings, []any{e})
			})
		}
	}
}

// One unlikely condition does not close a bug, and neither do several when the
// scenario leaks, corrupts or bypasses access.
func TestOnlyAMinorBugWithSeveralUnlikelyConditionsIsRefusedAFix(t *testing.T) {
	for _, harm := range harms {
		for n := range 4 {
			t.Run(fmt.Sprint(harm, " ", n), func(t *testing.T) {
				r := newRepo(t)
				r.mustBegin("pass")
				res := r.recordPass([]any{finding("fp-1", "RED")}, []any{unfixedWith(harm, n)})
				if refused, want := res.code != 0, n >= 2 && (harm == "none" || harm == "silent"); refused != want {
					t.Errorf("refused = %v, want %v\n%s", refused, want, res.stderr)
				}
			})
		}
	}
	for name, e := range map[string]obj{
		"a fix":                   unfixedWith("none", 2),
		"a small local fix":       with(unfixedWith("none", 2), obj{"decision": "escalate", "escalation": "local-fix"}),
		"a reproduced escalation": with(unfixedWith("none", 2), obj{"decision": "escalate", "escalation": "reproduced"}),
		"a deferral":              needing(deferral("fp-1", "owner/repo#7"), 2),
	} {
		t.Run(name, func(t *testing.T) {
			r := newRepo(t)
			r.withGH(ownerRepo, labelled("open", "agtk:deferred", "agtk:severity-amber"))
			r.mustBegin("pass")
			r.wantRejected(name, r.recordPass([]any{finding("fp-1", "AMBER")}, []any{e}), tooUnlikely)
		})
	}
}

// A refused fix ends as a dismissal on the conditions it was refused for, and
// as nothing else: its conditions, its harm and that something reaches it stay
// as first given.
func TestAFixRefusedForItsConditionsEndsAsADismissalOnThem(t *testing.T) {
	findings := []any{finding("fp-1", "RED")}
	const first = "'condition 1 (a.go:1); condition 2 (a.go:2)'"
	for _, c := range []struct {
		name  string
		entry obj
		errs  []string
	}{
		{"a condition left out", unfixedWith("none", 1),
			[]string{"fp-1: needs is 'condition 1 (a.go:1)', and a rejected report gave " + first + "; it stays as first given"}},
		{"harm raised", unfixedWith("data", 2),
			[]string{"fp-1: harm is 'data', and a rejected report gave 'none'; it stays as first given"}},
		{"dismissed as unreachable", notWorthFixing("fp-1", "none"),
			[]string{"fp-1: dismissed on another ground than its needs, and a rejected report held that something reaches it"}},
		{"dismissed plainly", dismissal("fp-1"),
			[]string{"fp-1: dismissed on another ground than its needs, and a rejected report held that something reaches it"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := newRepo(t)
			r.mustBegin("pass")
			r.wantRejected("the fix", r.recordPass(findings, []any{unfixedWith("none", 2)}), tooUnlikely)
			r.wantRejected(c.name, r.recordPass(findings, []any{c.entry}), c.errs...)
			r.mustRecordPass(findings, []any{onItsNeeds("fp-1", "none", 2)})
			wantFields(t, "the phase", r.status(), map[string]any{"next": "check"})
		})
	}
}

// Conditions are locked by any rejected report that gave them, so a finding
// whose citation is corrected does not gain the ones that would close it.
func TestARejectedReportHoldsTheConditionsItGave(t *testing.T) {
	findings := []any{finding("fp-1", "RED"), finding("fp-2", "RED")}
	r := newRepo(t)
	r.mustBegin("pass")
	r.wantRejected("a dismissal with no evidence", r.recordPass(findings, []any{
		with(unfixedWith("none", 0), obj{"reachable_by": "b.go:1"}), without(dismissal("fp-2"), "evidence")}),
		"fp-1: reachable_by 'b.go:1' names a file absent at HEAD", "fp-2: a dismissal cites no code")
	r.wantRejected("conditions added", r.recordPass(findings, []any{onItsNeeds("fp-1", "none", 2), dismissal("fp-2")}),
		"fp-1: needs is 'condition 1 (a.go:1); condition 2 (a.go:2)', and a rejected report gave ''; it stays as first given")
	r.mustRecordPass(findings, []any{notWorthFixing("fp-1", "none"), dismissal("fp-2")})
}

// A dismissal rests on its conditions only when they would have refused the
// fix, and they are its reason.
func TestADismissalMayRestOnItsUnlikelyConditions(t *testing.T) {
	findings := []any{finding("fp-1", "RED")}
	for _, harm := range []string{"none", "silent"} {
		r := newRepo(t)
		r.mustBegin("pass")
		r.mustRecordPass(findings, []any{onItsNeeds("fp-1", harm, 2)})
		wantFields(t, "the dismissal", entry(t, r.ledger(), 1, "fp-1"), map[string]any{"outcome": "dismissed", "not_worth_fixing": true,
			"dismissal_check": nil, "needs": []any{map[string]any{"condition": "condition 1", "line": "a.go:1"},
				map[string]any{"condition": "condition 2", "line": "a.go:2"}}})
		wantFields(t, "the phase", r.status(), map[string]any{"next": "check"})
	}
	const badHarm = "fp-1: dismissed on its unlikely conditions with harm %s; only harm none or silent may be"
	for _, c := range []struct {
		name string
		e    obj
		want string
	}{
		{"one condition", onItsNeeds("fp-1", "none", 1), violating("fp-1: dismissed on 1 unlikely condition; it takes two or more")},
		{"harm security", onItsNeeds("fp-1", "security", 2), violating(fmt.Sprintf(badHarm, "'security'"))},
		{"harm data", onItsNeeds("fp-1", "data", 2), violating(fmt.Sprintf(badHarm, "'data'"))},
		{"no harm given", without(onItsNeeds("fp-1", "none", 2), "harm"), violating(fmt.Sprintf(badHarm, "None"))},
		{"no evidence", without(onItsNeeds("fp-1", "none", 2), "evidence"), violating("fp-1: a dismissal cites no code")},
		{"a line at none", with(onItsNeeds("fp-1", "none", 2), obj{"needs": []any{obj{"condition": "x", "line": "a.go:1"}, obj{"condition": "y", "line": "a.go:11"}}}),
			refusedReport("fp-1: needs line 'a.go:11' is outside a.go's 10 lines at HEAD")},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := newRepo(t)
			r.mustBegin("pass")
			wantFailure(t, c.name, r.recordPass(findings, []any{c.e}), c.want)
		})
	}
	t.Run("a prompt injection", func(t *testing.T) {
		r := newRepo(t)
		r.mustBegin("pass")
		injected := with(finding("fp-1", "RED"), obj{"category": "security:prompt-injection"})
		r.wantRejected("a prompt injection", r.recordPass([]any{injected}, []any{onItsNeeds("fp-1", "none", 2)}),
			"fp-1: a prompt-injection finding is never dismissed; it is left for a person")
	})
}

// The owner decided about the finding, so how unlikely it is decides nothing.
func TestAFindingItsOwnerAnsweredAboutIsFixedHoweverUnlikely(t *testing.T) {
	red := []any{finding("fp-1", "RED")}
	r, _ := openRed(t)
	r.answered(reviewloop.AnswerDefer)
	for n := range 2 {
		r.mustBegin("pass")
		r.mustRecordPass(red, []any{needing(deferral("fp-1", "owner/repo#7"), 2)})
		r.commit("other.go", n)
	}
	r, _ = openRed(t)
	r.answered(reviewloop.AnswerDirect)
	r.mustBegin("pass")
	r.mustRecordPass(red, []any{needing(fixedBy("fp-1", r.commit("a.go", 2)), 2)})
}
