package triagecheck

import (
	"strings"
	"testing"

	"github.com/pedromvgomes/agentic-toolkit/internal/reviewloop"
)

// heldReal is e with what makes a finding worth fixing: what reaches the
// scenario in normal use, and who loses what by it.
func heldReal(e obj) obj {
	return with(e, obj{"reachable_by": "a.go:3", "loses": "a caller reads another caller's value", "needs": []any{}})
}

// notWorthFixing is a dismissal of fp as not worth fixing whose scenario would
// do harm if anything reached it.
func notWorthFixing(fp, harm string) obj {
	return with(dismissal(fp), obj{"harm": harm, "not_worth_fixing": true,
		"not_worth_because": "every caller in the tree passes a constant"})
}

// A decision that acts on a finding as real says what reaches it and who loses
// by it. One that leaves either out is refused, with nothing counted or
// locked, so the finding can still be weighed again.
func TestADecisionThatHoldsAFindingRealSaysWhatReachesItAndWhoLoses(t *testing.T) {
	const noReach = "fp-1: worth fixing with no reachable_by: the path:line of the caller, the entry point or the documentation that triggers it"
	const noLoss = "fp-1: worth fixing with no loses: who loses what by it"
	unfixed := heldReal(obj{"fingerprint": "fp-1", "decision": "fix", "outcome": "unfixed"})
	for name, e := range map[string]obj{
		"a fix":                   unfixed,
		"a small local fix":       with(unfixed, obj{"decision": "escalate", "escalation": "local-fix"}),
		"a reproduced escalation": with(unfixed, obj{"decision": "escalate", "escalation": "reproduced"}),
		"a deferral":              heldReal(deferral("fp-1", "owner/repo#7")),
	} {
		for _, c := range []struct {
			name string
			set  obj
			errs []string
		}{
			{"with neither", obj{"reachable_by": nil, "loses": nil}, []string{noReach, noLoss}},
			{"with a blank reachable_by", obj{"reachable_by": " "}, []string{noReach}},
			{"with a blank loses", obj{"loses": " "}, []string{noLoss}},
		} {
			t.Run(name+" "+c.name, func(t *testing.T) {
				r := newRepo(t)
				r.withGH(ownerRepo, labelled("open", "agtk:deferred", "agtk:severity-amber"))
				r.mustBegin("pass")
				wantFailure(t, c.name, r.recordPass([]any{finding("fp-1", "AMBER")}, []any{with(e, c.set)}), refusedReport(c.errs...))
				r.wantViolations()
				r.mustRecordPass([]any{finding("fp-1", "AMBER")}, []any{e})
			})
		}
	}
}

// A line nobody can open shows no reach, so the report is refused. The mistake
// is in the citation, so nothing is counted or locked: the finding can be cited
// correctly or, when nothing reaches it after all, dismissed.
func TestAReachableByThatCannotBeOpenedIsRefusedAndCorrectable(t *testing.T) {
	unfixed := heldReal(obj{"fingerprint": "fp-1", "decision": "fix", "outcome": "unfixed"})
	for cite, err := range map[string]string{
		"b.go:1":                "fp-1: reachable_by 'b.go:1' names a file absent at HEAD",
		"a.go:11":               "fp-1: reachable_by 'a.go:11' is outside a.go's 10 lines at HEAD",
		"./a.go:3":              "fp-1: reachable_by './a.go:3' is not a repo-relative path",
		"the CLI's flag parser": `fp-1: reachable_by "the CLI's flag parser" is not path:line or path:start-end`,
	} {
		t.Run(cite, func(t *testing.T) {
			r := newRepo(t)
			r.mustBegin("pass")
			wantFailure(t, cite, r.recordPass([]any{finding("fp-1", "RED")}, []any{with(unfixed, obj{"reachable_by": cite})}), refusedReport(err))
			r.wantViolations()
			r.mustRecordPass([]any{finding("fp-1", "RED")}, []any{notWorthFixing("fp-1", "none")})
		})
	}
}

// A decision whose reach or loss does not hold is not a valid judgement, so
// another finding's violation does not lock it: the finding can still turn out
// to be one nothing reaches.
func TestADecisionWithNoValidReachIsNotLockedByAnotherFindingsViolation(t *testing.T) {
	unfixed := heldReal(obj{"fingerprint": "fp-1", "decision": "fix", "outcome": "unfixed"})
	for name, c := range map[string]struct {
		reach  obj
		locked bool
	}{
		"no reachable_by":    {obj{"reachable_by": nil}, false},
		"a citation at none": {obj{"reachable_by": "b.go:1"}, false},
		"no loses":           {obj{"loses": " "}, false},
		"a valid reach":      {obj{}, true},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRepo(t)
			r.mustBegin("pass")
			findings := []any{finding("fp-1", "RED"), finding("fp-2", "RED")}
			bad := with(notWorthFixing("fp-2", "none"), obj{"evidence": []any{"b.go:1"}})
			if out := r.recordPass(findings, []any{with(unfixed, c.reach), bad}); out.code == 0 {
				t.Fatal("a dismissal citing an absent file was recorded")
			}
			out := r.recordPass(findings, []any{notWorthFixing("fp-1", "none"), notWorthFixing("fp-2", "none")})
			if refused := out.code != 0; refused != c.locked {
				t.Errorf("dismissing fp-1 after the violation: refused = %v, want %v\n%s", refused, c.locked, out.stderr)
			}
		})
	}
}

// A fix can delete the code that reached the scenario, so a line that existed
// where the step began is a citation too.
func TestReachableByMayCiteCodeTheFixRemoved(t *testing.T) {
	r := newRepo(t)
	r.commitFile("caller.go", "one\ntwo\nthree\n")
	r.mustBegin("pass")
	r.git("rm", "-q", "caller.go")
	r.git("commit", "-qm", "remove the caller")
	sha := strings.TrimSpace(r.git("rev-parse", "HEAD"))
	e := with(fixedBy("fp-1", sha), obj{"reachable_by": "caller.go:3", "loses": "a caller reads a wrong value", "fix_files": []any{"caller.go"},
		"needs": []any{obj{"condition": "the caller retries", "line": "caller.go:2"}}})
	r.mustRecordPass([]any{finding("fp-1", "RED")}, []any{e})
}

// Harm nobody can cause is not harm, so a finding is dismissed as not worth
// fixing whatever its scenario would damage, on cited code and a stated
// reason, and it awaits the Dismissal check like any dismissal.
func TestAFindingNotWorthFixingIsDismissedWhateverItsHarm(t *testing.T) {
	for _, harm := range harms {
		r := newRepo(t)
		r.mustBegin("pass")
		security := with(finding("fp-1", "RED"), obj{"category": "security:authz"})
		r.mustRecordPass([]any{security}, []any{notWorthFixing("fp-1", harm)})
		wantFields(t, "the dismissal with harm "+harm, entry(t, r.ledger(), 1, "fp-1"), map[string]any{
			"not_worth_fixing": true, "not_worth_because": "every caller in the tree passes a constant",
			"harm": harm, "outcome": "dismissed", "reachable_by": nil, "loses": nil, "dismissal_check": nil})
		wantFields(t, "the phase", r.status(), map[string]any{"next": "check"})
	}
}

func TestADismissalAsNotWorthFixingIsHeldToTheContract(t *testing.T) {
	const onlyDismisses = "fp-1: not worth fixing is only a reason to dismiss"
	entry := notWorthFixing("fp-1", "security")
	const noReason = "fp-1: dismissed as not worth fixing with no not_worth_because naming what was searched and not found, or why nobody loses anything"
	for _, c := range []struct {
		name, category string
		entry          obj
		want           string
	}{
		{"no reason", "correctness", without(entry, "not_worth_because"), refusedReport(noReason)},
		{"a blank reason", "correctness", with(entry, obj{"not_worth_because": " "}), refusedReport(noReason)},
		{"no evidence", "correctness", without(entry, "evidence"), violating("fp-1: a dismissal cites no code")},
		{"a fix", "correctness", heldReal(with(entry, obj{"decision": "fix", "outcome": "unfixed"})), violating(onlyDismisses)},
		{"a no-repro escalation", "correctness", with(entry, obj{"decision": "escalate", "escalation": "no-repro"}), violating(onlyDismisses)},
		{"a prompt injection dismissed", "security:prompt-injection", entry,
			violating("fp-1: a prompt-injection finding is never dismissed; it is left for a person")},
		{"a prompt injection left", "security:prompt-injection",
			with(entry, obj{"decision": "escalate", "escalation": "person", "outcome": "left"}), violating(onlyDismisses)},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := newRepo(t)
			r.mustBegin("pass")
			wantFailure(t, c.name, r.recordPass([]any{with(finding("fp-1", "RED"), obj{"category": c.category})}, []any{c.entry}), c.want)
		})
	}
}

// The ledger keeps what made a finding worth fixing, and the loop's report
// shows it.
func TestWhatMadeAFindingWorthFixingIsStoredAndReported(t *testing.T) {
	r := newRepo(t)
	r.mustBegin("pass")
	sha := r.commit("a.go", 1)
	r.mustRecordPass([]any{finding("fp-1", "RED"), finding("fp-2", "RED")},
		[]any{heldReal(fixedBy("fp-1", sha)), notWorthFixing("fp-2", "data")})
	wantFields(t, "the fix", entry(t, r.ledger(), 1, "fp-1"), map[string]any{"reachable_by": "a.go:3",
		"loses": "a caller reads another caller's value", "not_worth_fixing": false, "not_worth_because": nil})
	res := r.run(func(o Options) (int, error) { return reviewloop.Report(o, reviewloop.ReportOptions{Phase: "local"}) })
	for _, want := range []string{
		"### Worth fixing\n\n- `fp-1` at `a.go:3` (pass 1), fixed, reachable by: `a.go:3`, loses: a caller reads another caller's value\n",
		"- `fp-2` at `a.go:3` (pass 1), Dismissal check: unchecked. Not worth fixing: every caller in the tree passes a constant. line 3 stops it\n",
	} {
		if !strings.Contains(res.stdout, want) {
			t.Errorf("the report does not hold %q:\n%s", want, res.stdout)
		}
	}
}
