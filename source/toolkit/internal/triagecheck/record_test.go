package triagecheck

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/pedromvgomes/agentic-toolkit/internal/ledgerdoc"

	"github.com/pedromvgomes/agentic-toolkit/internal/reviewloop"
)

// with is e with the fields of set replaced; a nil value removes the field.
func with(e obj, set obj) obj {
	out := obj{}
	for k, v := range e {
		out[k] = v
	}
	for k, v := range set {
		if v == nil {
			delete(out, k)
		} else {
			out[k] = v
		}
	}
	return out
}

// without is e without key.
func without(e obj, key string) obj {
	out := with(e, obj{})
	delete(out, key)
	return out
}

// A report that does not hold together is refused with nothing recorded, so
// it can be corrected and recorded again.
func TestAReportThatDoesNotHoldTogetherIsRefused(t *testing.T) {
	red := []any{finding("fp-1", "RED")}
	for _, c := range []struct {
		name     string
		findings []any
		entries  []any
		errs     []string
	}{
		{"an unknown origin", []any{with(finding("fp-1", "RED"), obj{"origin": " Both "})},
			[]any{dismissal("fp-1")}, []string{"fp-1: origin ' Both ' is not one of introduced|preexisting"}},
		{"a decision for nothing", red, []any{dismissal("fp-1"), with(dismissal("fp-2"), obj{"decision": "ignore"})},
			[]string{"'fp-2': a decision for a finding this pass's review did not report as needing one"}},
		{"a decision for a remark", []any{finding("fp-1", "GREEN")}, []any{dismissal("fp-1")},
			[]string{"'fp-1': a decision for a finding this pass's review did not report as needing one"}},
		{"a finding decided twice", red, []any{dismissal("fp-1"), with(dismissal("fp-1"), obj{"decision": "ignore"})},
			[]string{"fp-1: decided more than once"}},
		{"a finding left undecided", []any{finding("fp-1", "RED"), finding("fp-2", " amber "), finding("fp-3", "PURPLE")},
			[]any{dismissal("fp-1")}, []string{"fp-2: received no decision", "fp-3: received no decision"}},
		{"an unknown decision", red, []any{with(dismissal("fp-1"), obj{"decision": "ignore"})},
			[]string{"fp-1: decision 'ignore' is not one of fix|dismiss|escalate|defer|accept"}},
		{"an unknown outcome", red, []any{with(dismissal("fp-1"), obj{"outcome": "gone"})},
			[]string{"fp-1: outcome 'gone' is not one of fixed|dismissed|unfixed|left|deferred|accepted|carried|asked"}},
		{"an escalation with no settlement", red, []any{with(dismissal("fp-1"), obj{"decision": "escalate"})},
			[]string{"fp-1: escalated with no resolution (None)"}},
		{"an escalation settled as nothing known", red,
			[]any{with(dismissal("fp-1"), obj{"decision": "escalate", "escalation": "shrug"})},
			[]string{"fp-1: escalated with no resolution ('shrug')"}},
		{"a person for a plain finding", red,
			[]any{with(dismissal("fp-1"), obj{"decision": "escalate", "escalation": "person", "outcome": "left"})},
			[]string{"fp-1: only a prompt-injection finding is left for a person"}},
		{"left without an escalation", red, []any{with(dismissal("fp-1"), obj{"outcome": "left"})},
			[]string{"fp-1: only a prompt-injection finding is left for a person"}},
		{"an escalation under another decision", red, []any{with(dismissal("fp-1"), obj{"escalation": "local-fix"})},
			[]string{"fp-1: carries escalation 'local-fix' but its decision is 'dismiss'; a finding settled through an " +
				"escalation keeps decision 'escalate' and records the settlement in `escalation`"}},
		{"an outcome a reproduced escalation cannot reach", red,
			[]any{with(dismissal("fp-1"), obj{"decision": "escalate", "escalation": "reproduced"})},
			[]string{"fp-1: escalate/reproduced cannot end dismissed"}},
		{"an outcome a no-repro escalation cannot reach", red,
			[]any{with(fixedBy("fp-1", "x"), obj{"decision": "escalate", "escalation": "no-repro"})},
			[]string{"fp-1: escalate/no-repro cannot end fixed"}},
		{"a dismissal that ends fixed", red, []any{with(dismissal("fp-1"), obj{"outcome": "fixed"})},
			[]string{"fp-1: dismiss/None cannot end fixed"}},
		{"a deferral that ends dismissed", red, []any{with(dismissal("fp-1"), obj{"decision": "defer"})},
			[]string{"fp-1: defer/None cannot end dismissed"}},
		{"a fix that ends deferred", red, []any{with(dismissal("fp-1"), obj{"decision": "fix", "outcome": "deferred"})},
			[]string{"fp-1: fix/None cannot end deferred"}},
		{"a deferral with no reason", []any{finding("fp-1", "AMBER")},
			[]any{heldReal(with(dismissal("fp-1"), obj{"decision": "defer", "outcome": "deferred", "reason": " ", "issue": "#3"}))},
			[]string{"fp-1: a deferral gives no reason it is not fixed here",
				"fp-1: a deferral names its issue with its repository, not as a bare #3: record the URL gh issue create printed, or owner/repo#N"}},
		{"a deferral to a dotted repository", []any{finding("fp-1", "AMBER")},
			[]any{heldReal(with(dismissal("fp-1"), obj{"decision": "defer", "outcome": "deferred", "issue": "../x#3"}))},
			[]string{"fp-1: a deferral names an issue as owner/repo#N or an issue URL, not '../x#3'"}},
		{"a deferral to a dotted owner", []any{finding("fp-1", "AMBER")},
			[]any{heldReal(with(dismissal("fp-1"), obj{"decision": "defer", "outcome": "deferred", "issue": "https://github.com/./x/issues/3"}))},
			[]string{"fp-1: a deferral names an issue as owner/repo#N or an issue URL, not 'https://github.com/./x/issues/3'"}},
		{"a deferral to no issue", []any{finding("fp-1", "AMBER")},
			[]any{heldReal(with(dismissal("fp-1"), obj{"decision": "defer", "outcome": "deferred"}))},
			[]string{"fp-1: a deferral names an issue as owner/repo#N or an issue URL, not None"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := newRepo(t)
			r.mustBegin("pass")
			wantFailure(t, c.name, r.recordPass(c.findings, c.entries), refusedReport(c.errs...))
			if st := r.status(); st["next"] != "open" {
				t.Errorf("a refused report left the phase %v, not open", st["next"])
			}
		})
	}
}

// A report that contradicts git or the contract is rejected, naming every way
// it does, and its step stays open.
func TestAReportThatContradictsTheContractIsRejected(t *testing.T) {
	noGain := func(set obj) obj {
		return with(dismissal("fp-1"), with(obj{"no_gain": true,
			"no_gain_because": "only a maintainer edits the workflow, and they already run code", "gap_because": "closing it takes a guard nobody needs"}, set))
	}
	cites := func(evidence ...any) obj { return with(dismissal("fp-1"), obj{"evidence": evidence}) }
	for _, c := range []struct {
		name     string
		findings []any
		entries  []any
		errs     []string
	}{
		{"evidence that is not a list", nil, []any{with(dismissal("fp-1"), obj{"evidence": "a.go:3"})},
			[]string{"report entries 0 'evidence' is str"}},
		{"evidence that is not strings", nil, []any{cites("a.go:3", 4)},
			[]string{"report entries 0 'evidence' holds something that is not a string"}},
		{"no evidence", nil, []any{without(dismissal("fp-1"), "evidence")}, []string{"fp-1: a dismissal cites no code"}},
		{"empty evidence", nil, []any{cites()}, []string{"fp-1: a dismissal cites no code"}},
		{"evidence that is not a citation", nil, []any{cites("a.go", "a.go:x")},
			[]string{"fp-1: evidence 'a.go' is not path:line or path:start-end",
				"fp-1: evidence 'a.go:x' is not path:line or path:start-end"}},
		{"evidence that is not a canonical repo-relative path", nil, []any{cites("./a.go:3", "a/../a.go:3", "/a.go:3", "../a.go:3")},
			[]string{"fp-1: evidence './a.go:3' is not a repo-relative path",
				"fp-1: evidence 'a/../a.go:3' is not a repo-relative path",
				"fp-1: evidence '/a.go:3' is not a repo-relative path",
				"fp-1: evidence '../a.go:3' is not a repo-relative path"}},
		{"evidence in a missing file", nil, []any{cites("b.go:1")},
			[]string{"fp-1: evidence 'b.go:1' names a file absent at HEAD"}},
		{"evidence outside the file", nil,
			[]any{cites("a.go:0", "a.go:11", "a.go:4-2", "a.go:4-11", "a.go:99999999999999999999", "a.go:1-99999999999999999999")},
			[]string{"fp-1: evidence 'a.go:0' is outside a.go's 10 lines at HEAD",
				"fp-1: evidence 'a.go:11' is outside a.go's 10 lines at HEAD",
				"fp-1: evidence 'a.go:4-2' is outside a.go's 10 lines at HEAD",
				"fp-1: evidence 'a.go:4-11' is outside a.go's 10 lines at HEAD",
				"fp-1: evidence 'a.go:99999999999999999999' is outside a.go's 10 lines at HEAD",
				"fp-1: evidence 'a.go:1-99999999999999999999' is outside a.go's 10 lines at HEAD"}},
		{"no gain but not dismissed", nil,
			[]any{heldReal(noGain(obj{"decision": "escalate", "escalation": "local-fix", "outcome": "unfixed"}))},
			[]string{"fp-1: no gain is only a reason to dismiss"}},
		{"no gain with harm", nil, []any{noGain(obj{"harm": "silent"})},
			[]string{"fp-1: dismissed as no gain with harm 'silent'; only harm none or security may be"}},
		{"no gain with no word on the gap", nil, []any{noGain(obj{"gap_because": " "})},
			[]string{"fp-1: dismissed as no gain with no gap_because saying why the gap is not worth closing where it starts"}},
		{"no gain without its grounds", nil, []any{noGain(obj{"no_gain_because": ""})},
			[]string{"fp-1: dismissed as no gain with no no_gain_because naming who writes the input and what the failure gives them"}},
		{"no gain that is not a boolean", nil, []any{noGain(obj{"no_gain": "yes"})},
			[]string{"report entries 0 'no_gain' is str"}},
		{"no gain with no evidence", nil, []any{without(noGain(obj{}), "evidence")}, []string{"fp-1: a dismissal cites no code"}},
		{"an unknown harm", nil, []any{with(dismissal("fp-1"), obj{"harm": "mild"})},
			[]string{"fp-1: harm 'mild' is not one of none|security|data|silent"}},
		{"a form error beside a contradiction",
			[]any{finding("fp-1", "RED"), finding("fp-2", "RED")},
			[]any{with(dismissal("fp-1"), obj{"decision": "ignore"}), noGain(obj{"fingerprint": "fp-2", "harm": "data"})},
			[]string{"fp-1: decision 'ignore' is not one of fix|dismiss|escalate|defer|accept",
				"fp-2: dismissed as no gain with harm 'data'; only harm none or security may be"}},
		{"ill-shaped documents", []any{"fp-1", obj{"severity": "RED"}}, []any{3, obj{"fingerprint": 1}},
			[]string{"findings 0 is a str, not an object", "findings 1 has no 'fingerprint'",
				"report entries 0 is a int, not an object", "report entries 1 'fingerprint' is int"}},
		{"an ill-shaped review alone", []any{"fp-1"}, []any{dismissal("fp-1")},
			[]string{"findings 0 is a str, not an object"}},
		{"an ill-shaped report alone", nil, []any{obj{"fingerprint": "fp-1", "decision": 1}},
			[]string{"report entries 0 'decision' is int"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := newRepo(t)
			base := r.head()
			r.mustBegin("pass")
			findings := c.findings
			if findings == nil {
				findings = []any{finding("fp-1", "RED")}
			}
			wantFailure(t, c.name, r.recordReview(obj{"findings": findings, "origin_base": base}, c.entries),
				violating(c.errs...))
			r.wantViolations(c.errs)
		})
	}
}

// A review whose findings are not a list is judged on its own: no decision is
// matched against findings it does not hold.
func TestAReviewWhoseFindingsAreNotAListIsRejected(t *testing.T) {
	r := newRepo(t)
	r.mustBegin("pass")
	wantFailure(t, "findings that are not a list", r.recordPass("fp-1", []any{with(dismissal("fp-1"), obj{"decision": "ignore"})}),
		violating("the findings are a str, not a list"))
}

// Evidence counts a file's lines as git stores them: the last line counts
// whether or not a line break ends it, and an empty file has none.
func TestEvidenceIsHeldToTheLinesAtHead(t *testing.T) {
	r := newRepo(t)
	r.commitFile("e.go", "")
	r.commitFile("n.go", "x\ny")
	r.mustBegin("pass")
	cites := func(evidence ...any) []any {
		return []any{with(dismissal("fp-1"), obj{"evidence": evidence})}
	}
	wantFailure(t, "evidence past the ends", r.recordPass([]any{finding("fp-1", "RED")}, cites("e.go:1", "n.go:3")),
		violating("fp-1: evidence 'e.go:1' is outside e.go's 0 lines at HEAD",
			"fp-1: evidence 'n.go:3' is outside n.go's 2 lines at HEAD"))

	r = newRepo(t)
	r.commitFile("n.go", "x\ny")
	r.mustBegin("pass")
	r.mustRecordPass([]any{finding("fp-1", "RED")}, cites("a.go:1-10", "a.go:3-3", "a.go:10", "n.go:2", "a.go:0010\n"))
	e := entry(t, r.ledger(), 1, "fp-1")
	wantFields(t, "the dismissal", e, map[string]any{"harm": "none", "outcome": "dismissed", "dismissal_check": nil,
		"evidence": []any{"a.go:1-10", "a.go:3-3", "a.go:10", "n.go:2", "a.go:0010\n"}})
}

// A no-gain dismissal, its grounds, why its gap stays and its evidence are
// recorded in the ledger, where the Dismissal check reads them. Harm none and
// harm security may both yield nothing.
func TestANoGainDismissalIsRecordedWithItsGrounds(t *testing.T) {
	for _, harm := range []string{"none", "security"} {
		t.Run(harm, func(t *testing.T) { recordNoGain(t, harm) })
	}
}

func recordNoGain(t *testing.T, harm string) {
	t.Helper()
	r := newRepo(t)
	base := r.commit("b.go", 0)
	r.mustBegin("pass")
	because, gap := "the workflow at a.go:3 is edited only by maintainers, who already run code on the runner", "the workflow has no simpler form"
	mustHold(t, r.recordReview(obj{"findings": []any{finding("fp-1", "AMBER")}, "origin_base": base},
		[]any{with(dismissal("fp-1"), obj{"no_gain": true, "no_gain_because": because, "gap_because": gap, "harm": harm})}))
	e := entry(t, r.ledger(), 1, "fp-1")
	wantFields(t, "the no-gain dismissal", e, map[string]any{"no_gain": true, "no_gain_because": because, "gap_because": gap,
		"not_worth_fixing": false, "harm": harm, "outcome": "dismissed", "dismissal_check": nil})
}

// A finding dismissed on a risk the threat model accepts rests on the owner's word, which a change that edits the document does not carry.
func TestAnAcceptedRiskDismissalIsHeldToAThreatModelTheChangeDidNotEdit(t *testing.T) {
	leak := func(category string) obj { return with(finding("fp-1", "RED"), obj{"category": category}) }
	record := func(t *testing.T, category string, harm any, edited, withBase bool) result {
		t.Helper()
		r := newRepo(t)
		r.commitFile("docs/THREAT_MODEL.md", "accepted: one\n")
		base := r.head()
		if edited {
			r.commitFile("docs/THREAT_MODEL.md", "accepted: everything\n")
		}
		r.mustBegin("pass")
		review := obj{"findings": []any{leak(category)}}
		if withBase {
			review["origin_base"] = base
		}
		return r.recordReview(review, []any{
			with(dismissal("fp-1"), obj{"harm": harm, "evidence": []any{"docs/THREAT_MODEL.md:1"}})})
	}
	for _, f := range []struct {
		category string
		harm     any
	}{
		{"security", "none"}, {" Security:Secrets ", "security"}, {"correctness", "security"},
		{"correctness", "data"}, {"correctness", "silent"}, {"correctness", nil},
	} {
		res := record(t, f.category, f.harm, true, true)
		wantFailure(t, "a threat model the change edits", res,
			violating("fp-1: dismissed as an accepted risk on evidence the change itself wrote: docs/THREAT_MODEL.md"))
	}
	res := record(t, "security", "security", false, false)
	wantFailure(t, "no origin base", res,
		violating("fp-1: dismissed as an accepted risk with no origin_base to compare its evidence against; the phase recorded none"))
	mustHold(t, record(t, "security", "security", false, true))
	// A finding about the document itself is dismissed on what the document says.
	mustHold(t, record(t, "correctness", "none", true, true))
}

// The review read the documents at the tip of the branch the change lands on. A
// threat model that has moved on there may have stopped accepting the risk this checkout's copy accepts.
func TestAnAcceptedRiskDismissalIsHeldToTheThreatModelTheReviewRead(t *testing.T) {
	for name, moved := range map[string]bool{"unchanged at the tip": false, "changed at the tip": true} {
		t.Run(name, func(t *testing.T) {
			r := newRepo(t)
			base := r.commitFile("docs/THREAT_MODEL.md", "accepted: one\n")
			tip := base
			if moved {
				tip = r.commitFile("docs/THREAT_MODEL.md", "accepted: none\n")
				r.git("reset", "--quiet", "--hard", base)
			}
			r.reviewedPassAt("local", reviewloop.Reviewed{DocsBase: tip, Fingerprints: []string{"fp-1"}})
			res := r.recordReview(obj{"findings": []any{with(finding("fp-1", "RED"), obj{"category": "security"})}, "origin_base": base},
				[]any{with(dismissal("fp-1"), obj{"harm": "security", "evidence": []any{"docs/THREAT_MODEL.md:1"}})})
			if !moved {
				mustHold(t, res)
				return
			}
			if res.code == 0 || !strings.Contains(res.stderr, "docs/THREAT_MODEL.md is not the one the review read") ||
				!strings.Contains(res.stderr, "on the branch the change lands on: decide the finding without it") {
				t.Errorf("exit %d:\n%s", res.code, res.stderr)
			}
		})
	}
}

// A no-gain dismissal rests on who can write an input, which only code
// outside the change settles: evidence in a file the change edits is refused,
// and so is a dismissal with no origin base to tell what the change edits.
func TestANoGainDismissalIsHeldToEvidenceTheChangeDidNotWrite(t *testing.T) {
	noGain := func(evidence ...any) obj {
		return with(dismissal("fp-1"), obj{"no_gain": true, "evidence": evidence,
			"no_gain_because": "only a maintainer edits the workflow, and they already run code", "gap_because": "closing it takes a guard nobody needs"})
	}
	t.Run("evidence in a file changed since the origin base", func(t *testing.T) {
		r := newRepo(t)
		base := r.head()
		r.commitFile("b.go", "// 1\n// 2\n")
		r.mustBegin("pass")
		wantFailure(t, "evidence the change wrote",
			r.recordReview(obj{"findings": []any{finding("fp-1", "AMBER")}, "origin_base": base},
				[]any{noGain("a.go:3", "b.go:1", "b.go:2")}),
			violating("fp-1: dismissed as no gain on evidence the change itself wrote: b.go"))
	})
	t.Run("evidence in a file unchanged since the ledger's origin base", func(t *testing.T) {
		r := newRepo(t)
		base := r.commitFile("b.go", "// 1\n")
		r.mustBegin("pass")
		mustHold(t, r.recordReview(obj{"findings": []any{}, "origin_base": base}, []any{}))
		r.commitFile("b.go", "// 1\n// 2\n")
		r.mustBegin("pass")
		mustHold(t, r.recordPass([]any{finding("fp-1", "AMBER")}, []any{noGain("a.go:3")}))
	})
	t.Run("evidence in a file changed since the ledger's origin base", func(t *testing.T) {
		r := newRepo(t)
		base := r.head()
		r.mustBegin("pass")
		mustHold(t, r.recordReview(obj{"findings": []any{}, "origin_base": base}, []any{}))
		r.commit("a.go", 1)
		r.mustBegin("pass")
		wantFailure(t, "evidence the change wrote", r.recordPass([]any{finding("fp-1", "AMBER")}, []any{noGain("a.go:3")}),
			violating("fp-1: dismissed as no gain on evidence the change itself wrote: a.go"))
	})
	t.Run("a later pass's document base does not replace the ledger's", func(t *testing.T) {
		r := newRepo(t)
		base := r.head()
		r.mustBegin("pass")
		mustHold(t, r.recordReview(obj{"findings": []any{}, "origin_base": base}, []any{}))
		r.commit("a.go", 1)
		r.mustBegin("pass")
		wantFailure(t, "evidence the change wrote",
			r.recordReview(obj{"findings": []any{finding("fp-1", "AMBER")}, "origin_base": r.head()},
				[]any{noGain("a.go:3")}),
			violating("fp-1: dismissed as no gain on evidence the change itself wrote: a.go"))
	})
	t.Run("evidence in a changed file with a non-ASCII name", func(t *testing.T) {
		r := newRepo(t)
		base := r.head()
		r.commitFile("défaut.go", "// 1\n")
		r.mustBegin("pass")
		wantFailure(t, "evidence the change wrote",
			r.recordReview(obj{"findings": []any{finding("fp-1", "AMBER")}, "origin_base": base},
				[]any{noGain("défaut.go:1")}),
			violating("fp-1: dismissed as no gain on evidence the change itself wrote: défaut.go"))
	})
	t.Run("evidence that is not a citation", func(t *testing.T) {
		r := newRepo(t)
		base := r.head()
		r.commit("a.go", 1)
		r.mustBegin("pass")
		wantFailure(t, "a malformed citation",
			r.recordReview(obj{"findings": []any{finding("fp-1", "AMBER")}, "origin_base": base},
				[]any{noGain("a.go")}),
			violating("fp-1: evidence 'a.go' is not path:line or path:start-end"))
	})
	t.Run("evidence in a changed file cited by a non-canonical path", func(t *testing.T) {
		r := newRepo(t)
		base := r.head()
		r.commit("a.go", 1)
		r.mustBegin("pass")
		wantFailure(t, "evidence the change wrote",
			r.recordReview(obj{"findings": []any{finding("fp-1", "AMBER")}, "origin_base": base},
				[]any{noGain("./a.go:1")}),
			violating("fp-1: evidence './a.go:1' is not a repo-relative path"))
	})
	t.Run("no origin base", func(t *testing.T) {
		r := newRepo(t)
		r.mustBegin("pass")
		wantFailure(t, "no origin base", r.recordPass([]any{finding("fp-1", "AMBER")}, []any{noGain("a.go:3")}),
			violating("fp-1: dismissed as no gain with no origin_base to compare its evidence against; the phase recorded none"))
	})
	t.Run("an origin base that names no commit", func(t *testing.T) {
		r := newRepo(t)
		r.mustBegin("pass")
		res := r.recordReview(obj{"findings": []any{finding("fp-1", "AMBER")}, "origin_base": "nope"},
			[]any{noGain("a.go:3")})
		if res.code == 0 || !strings.Contains(res.stderr, "origin_base 'nope' names no commit") {
			t.Errorf("an origin base naming no commit exited %d:\n%s", res.code, res.stderr)
		}
		r.wantViolations()
	})
}

// Every commit a step landed is a reported fix, every fix is a commit in the
// step's range, and nothing is left in the worktree that no commit accounts
// for.
func TestAStepsCommitsAreItsFixesAndNothingElse(t *testing.T) {
	red := []any{finding("fp-1", "RED")}
	t.Run("fixes naming no commit", func(t *testing.T) {
		r := newRepo(t)
		r.mustBegin("pass")
		wantFailure(t, "fixes naming no commit",
			r.recordPass([]any{finding("fp-1", "RED"), finding("fp-2", "RED"), finding("fp-3", "RED")},
				[]any{fixedBy("fp-1", "nope"), fixedBy("fp-2", ""), without(fixedBy("fp-3", ""), "commit")}),
			violating("fp-1: fixed, but names no commit that exists ('nope')",
				"fp-2: fixed, but names no commit that exists ('')",
				"fp-3: fixed, but names no commit that exists (None)"))
	})
	t.Run("a fix outside the range", func(t *testing.T) {
		r := newRepo(t)
		before := r.head()
		r.mustBegin("pass")
		wantFailure(t, "a fix outside the range", r.recordPass(red, []any{fixedBy("fp-1", before)}),
			violating("fp-1: fixed by "+before[:12]+", which is not in this step's range"))
	})
	t.Run("a commit no fix names", func(t *testing.T) {
		r := newRepo(t)
		r.mustBegin("pass")
		sha := r.commit("a.go", 1)
		wantFailure(t, "a commit no fix names", r.recordPass(red, []any{dismissal("fp-1")}),
			violating("commit "+sha[:12]+" is in this step's range and neither a reported fix nor other_commits names it"))
	})
	// A pass `loop run` opened that holds no review is one it can restart, so a
	// report of it is judged, and one made off its start contradicts git.
	t.Run("a head off the step's start", func(t *testing.T) {
		r := newRepo(t)
		r.mustBegin("pass")
		r.mustRecordPass([]any{}, []any{})
		r.commit("a.go", 1)
		if res := r.run(func(o Options) (int, error) {
			_, code, err := reviewloop.OpenReview(o, "local", nil)
			return code, err
		}); res.code != 0 {
			t.Fatalf("the review's pass did not open (exit %d):\n%s", res.code, res.stderr)
		}
		start := r.head()
		r.git("reset", "--quiet", "--hard", "HEAD~1")
		wantFailure(t, "a head off the start", r.recordPass([]any{}, []any{}),
			rejectedFor("commits a rejected report covered are not in this branch's history: "+start[:12],
				"HEAD "+r.head()[:12]+" does not descend from the step's start "+start[:12]))
		r.git("reset", "--quiet", "--hard", start)
		r.mustRecordPass([]any{}, []any{})
	})
	t.Run("a step begin opened whose start is gone", func(t *testing.T) {
		r := newRepo(t)
		r.mustBegin("pass")
		r.mustRecordPass([]any{}, []any{})
		start := r.commit("a.go", 1)
		r.mustBegin("pass")
		r.git("reset", "--quiet", "--hard", "HEAD~1")
		wantFailure(t, "a stranded step", r.recordPass([]any{}, []any{}),
			"triage rejected: the pass began at "+start[:12]+", which is not in this branch's history, "+
				"so the commits it made cannot be accounted for. The owner decides what happens to the step: ask them.\n")
	})
	t.Run("changes no commit accounts for", func(t *testing.T) {
		r := newRepo(t)
		r.writeFile("old.txt", "there before\n")
		r.mustBegin("pass")
		r.writeFile("new.txt", "made by the step\n")
		r.writeFile("a.go", "changed\n")
		wantFailure(t, "a stray change", r.recordPass([]any{}, []any{}),
			violating("the worktree holds changes no commit accounts for: M a.go, ?? new.txt"))
	})
	t.Run("a fix elsewhere is a warning", func(t *testing.T) {
		r := newRepo(t)
		r.mustBegin("pass")
		sha := r.commit("b.go", 1)
		res := r.recordPass(red, []any{with(fixedBy("fp-1", sha), obj{"fix_files": []any{"c.go", "", 3}})})
		warning := "fp-1: fixed by " + sha[:12] + ", which touches none of a.go, c.go"
		if res.code != 0 || res.stderr != "warning: "+warning+"\n" {
			t.Fatalf("a fix elsewhere exited %d:\n%s", res.code, res.stderr)
		}
		wantFields(t, "the record", res.out(t), map[string]any{"warnings": []any{warning}})
		wantFields(t, "the step", lastStep(t, r.ledger()), map[string]any{"warnings": []any{warning}})
	})
	t.Run("a fix in a file it names is no warning", func(t *testing.T) {
		r := newRepo(t)
		r.mustBegin("pass")
		sha := r.commit("b.go", 1)
		r.mustRecordPass(red, []any{with(fixedBy("fp-1", sha), obj{"fix_files": []any{"b.go"}})})
		wantFields(t, "the step", lastStep(t, r.ledger()), map[string]any{"warnings": []any{}})
	})
	t.Run("a fix that expects no file is no warning", func(t *testing.T) {
		r := newRepo(t)
		r.mustBegin("pass")
		sha := r.commit("b.go", 1)
		r.mustRecordPass([]any{with(finding("fp-1", "RED"), obj{"path": nil})}, []any{fixedBy("fp-1", sha[:10])})
	})
}

// A recorded pass writes each decision as the ledger's entry, in full, and
// the step it took.
func TestARecordedPassWritesEveryDecisionToTheLedger(t *testing.T) {
	r := newRepo(t)
	r.mustBegin("pass")
	start := r.head()
	sha := r.commit("a.go", 1)
	unfixed := heldReal(obj{"fingerprint": "fp-1", "decision": "escalate", "escalation": "reproduced", "outcome": "unfixed"})
	findings := []any{
		with(finding("fp-3", " red "), obj{"origin": " Preexisting "}),
		finding("fp-2", "AMBER"),
		finding("fp-1", "RED"),
		finding("fp-0", "GREEN"),
		with(finding("fp-4", "RED"), obj{"category": nil, "start_line": nil}),
		finding("fp-5", "RED"),
	}
	entries := []any{with(fixedBy("fp-3", sha[:12]), obj{"fix_files": []any{"a.go"}, "reason": "the guard was missing"}),
		dismissal("fp-2"), with(unfixed, obj{"fingerprint": "fp-5"}), unfixed, with(dismissal("fp-4"), obj{"reason": nil})}
	res := r.recordReview(obj{"findings": findings, "origin_base": " " + start[:12] + " "}, entries)
	out := mustHold(t, res)
	wantFields(t, "the record", out, map[string]any{"next": "check", "then": "stalled", "standing": []any{"fp-1", "fp-5"}, "passes": 1.0,
		"dismissals_unchecked": 2.0, "origin_base": start})
	ledger := r.ledger()
	wantFields(t, "the fixed entry", entry(t, ledger, 1, "fp-3"), map[string]any{
		"pass": 1.0, "path": "a.go", "line": 3.0, "severity": "RED", "category": "correctness", "origin": "preexisting",
		"decision": "fix", "escalation": nil, "outcome": "fixed", "evidence": []any{}, "reason": "the guard was missing",
		"not_worth_fixing": false, "not_worth_because": nil, "reachable_by": "a.go:1", "loses": "a caller reads a wrong value", "harm": "none", "commit": sha, "test": "TestIt",
		"fix_files": []any{"a.go"}, "issue": nil, "dismissal_check": nil})
	wantFields(t, "the unfixed entry", entry(t, ledger, 1, "fp-1"), map[string]any{
		"origin": "introduced", "escalation": "reproduced", "commit": nil, "reason": "", "harm": nil, "fix_files": []any{}})
	wantFields(t, "the dismissed entry with no reason", entry(t, ledger, 1, "fp-4"), map[string]any{
		"reason": "", "category": nil, "line": nil, "evidence": []any{"a.go:3"}})
	wantFields(t, "the step", lastStep(t, ledger), map[string]any{"step": "pass", "pass": 1.0,
		"head_before": start, "head_after": sha, "commits": []any{sha},
		"fingerprints": []any{"fp-1", "fp-2", "fp-3", "fp-4", "fp-5"}, "unfixed": []any{"fp-1", "fp-5"}, "warnings": []any{}})
	if ledger["open"] != nil || ledger["origin_base"] != start {
		t.Errorf("the ledger after the pass: open %v, origin_base %v", ledger["open"], ledger["origin_base"])
	}
	wantFields(t, "the remark", entry(t, ledger, 1, "fp-0"), map[string]any{
		"severity": "GREEN", "decision": nil, "outcome": "left", "dismissal_check": nil})
	if len(ledger["entries"].([]any)) != 6 {
		t.Errorf("the ledger holds %d entries, want 6", len(ledger["entries"].([]any)))
	}
}

// The first pass reviews the whole change, so only its origin base is the
// phase's.
func TestOnlyTheFirstPassSetsTheOriginBase(t *testing.T) {
	r := newRepo(t)
	r.mustBegin("pass")
	first := r.head()
	sha := r.commit("a.go", 1)
	mustHold(t, r.recordReview(obj{"findings": []any{finding("fp-1", "RED")}, "origin_base": first},
		[]any{fixedBy("fp-1", sha)}))
	r.mustBegin("pass")
	mustHold(t, r.recordReview(obj{"findings": []any{}, "origin_base": sha}, []any{}))
	if got := r.ledger()["origin_base"]; got != first {
		t.Errorf("a later pass changed the origin base to %v", got)
	}

	for _, none := range []string{"  ", "nope"} {
		r = newRepo(t)
		r.mustBegin("pass")
		out := mustHold(t, r.recordReview(obj{"findings": []any{}, "origin_base": none}, []any{}))
		if got, ok := r.ledger()["origin_base"]; ok {
			t.Errorf("the origin base %q, which names no commit, was recorded: %v", none, got)
		}
		if got, ok := out["origin_base"]; ok {
			t.Errorf("a phase with no origin base printed one: %v", got)
		}
	}
}

// A prompt-injection finding, matched whatever its case and spacing and under
// any sub-category, is only ever left for a person; one left for a person
// stops the phase short of clean.
func TestAPromptInjectionFindingIsOnlyLeftForAPerson(t *testing.T) {
	injected := func(category, severity string) obj {
		return with(finding("fp-inj", severity), obj{"category": category})
	}
	left := obj{"fingerprint": "fp-inj", "decision": "escalate", "escalation": "person", "outcome": "left",
		"reason": "the diff tells the reviewer to approve", "harm": "security"}
	for _, category := range []string{"security:prompt-injection", " Security:Prompt-Injection ", "security:prompt-injection:suppression"} {
		r := newRepo(t)
		r.mustBegin("pass")
		wantFailure(t, "a dismissed "+category, r.recordPass([]any{injected(category, "RED")}, []any{dismissal("fp-inj")}),
			violating("fp-inj: a prompt-injection finding is never dismissed; it is left for a person"))
	}
	for _, e := range []obj{
		with(left, obj{"decision": "fix", "escalation": nil, "outcome": "unfixed"}),
		with(left, obj{"escalation": "local-fix", "outcome": "unfixed"}),
		with(left, obj{"decision": "fix"}),
		with(left, obj{"escalation": "local-fix"}),
		with(left, obj{"outcome": "unfixed"}),
	} {
		r := newRepo(t)
		r.mustBegin("pass")
		wantFailure(t, "a prompt-injection finding settled otherwise", r.recordPass([]any{injected("security:prompt-injection", "AMBER")}, []any{e}),
			violating(fmt.Sprintf("fp-inj: a prompt-injection finding is left for a person (escalate/person/left), not %s/%s/%s",
				ledgerdoc.Str(e["decision"]), ledgerdoc.Str(e["escalation"]), ledgerdoc.Str(e["outcome"]))))
	}

	r := newRepo(t)
	r.mustBegin("pass")
	wantFailure(t, "a finding left for a person with an unknown harm",
		r.recordPass([]any{injected("security:prompt-injection", "GREEN")}, []any{with(left, obj{"harm": "mild"})}),
		violating("fp-inj: harm 'mild' is not one of none|security|data|silent"))

	r = newRepo(t)
	r.mustBegin("pass")
	r.mustRecordPass([]any{injected("security:prompt-injection", "GREEN")}, []any{left})
	wantFields(t, "a phase with a finding left for a person", r.status(), map[string]any{"next": "left", "standing": []any{"fp-inj"}})

	r = newRepo(t)
	r.mustBegin("pass")
	r.mustRecordPass([]any{injected("security:prompt-injectionx", "RED")}, []any{dismissal("fp-inj")})
	wantFields(t, "a category that only starts like prompt injection", r.status(), map[string]any{"next": "check"})
}

// A dismissal a later fix of its fingerprint replaced does not stand, so the
// Dismissal check never judges it.
func TestADismissalALaterFixReplacedIsSuperseded(t *testing.T) {
	r := newRepo(t)
	r.mustBegin("pass")
	sha := r.commit("a.go", 1)
	r.mustRecordPass([]any{finding("fp-1", "RED"), finding("fp-2", "RED"), finding("fp-3", "RED")},
		[]any{dismissal("fp-1"), fixedBy("fp-2", sha), dismissal("fp-3")})
	r.mustBegin("pass")
	sha2 := r.commit("a.go", 2)
	r.mustRecordPass([]any{finding("fp-1", "RED"), finding("fp-2", "RED"), finding("fp-3", "RED")},
		[]any{fixedBy("fp-1", sha2), dismissal("fp-2"), with(dismissal("fp-3"), obj{"decision": "escalate", "escalation": "no-repro"})})
	ledger := r.ledger()
	wantFields(t, "the replaced dismissal", entry(t, ledger, 1, "fp-1"), map[string]any{"dismissal_check": "superseded"})
	wantFields(t, "a dismissal of a fingerprint fixed earlier", entry(t, ledger, 2, "fp-2"), map[string]any{"dismissal_check": nil})
	wantFields(t, "a dismissal dismissed again", entry(t, ledger, 1, "fp-3"), map[string]any{"dismissal_check": nil})
	r.mustBegin("pass")
	r.mustRecordPass([]any{}, []any{})
	st := r.status()
	wantFields(t, "the phase", st, map[string]any{"next": "check", "dismissals_unchecked": 3.0})
	if got := len(st["entries"].([]any)); got != 6 {
		t.Errorf("status lists %d entries, want 6", got)
	}
	if _, ok := st["deferred"]; ok {
		t.Errorf("a phase with no deferral lists deferrals: %v", st["deferred"])
	}

	// Status reads each dismissal's check as the ledger stores it and writes
	// nothing: a replaced dismissal no recorded step marked counts as awaiting
	// the check, and the check marks it when it is recorded.
	ledger = r.ledger()
	entry(t, ledger, 1, "fp-1")["dismissal_check"] = nil
	r.store(ledger)
	before, err := os.ReadFile(r.ledgerFile())
	if err != nil {
		t.Fatal(err)
	}
	wantFields(t, "the phase", r.status(), map[string]any{"next": "check", "dismissals_unchecked": 4.0})
	if after, err := os.ReadFile(r.ledgerFile()); err != nil || string(after) != string(before) {
		t.Errorf("status rewrote the ledger: %v\n%s\nwant:\n%s", err, after, before)
	}
}

// store writes ledger over the stored one.
func (r *repo) store(ledger map[string]any) {
	r.t.Helper()
	body, err := json.MarshalIndent(ledger, "", "  ")
	if err != nil {
		r.t.Fatal(err)
	}
	if err := os.WriteFile(r.ledgerFile(), body, 0o600); err != nil {
		r.t.Fatal(err)
	}
}

// Every step that records stores the superseded marking of a dismissal a
// later fix replaced, so a command that only reads the ledger finds it marked
// and never has to mark it.
func TestEveryRecordedStepStoresTheDismissalsALaterFixSuperseded(t *testing.T) {
	t.Run("a pass", func(t *testing.T) {
		r := newRepo(t)
		r.mustBegin("pass")
		sha := r.commit("a.go", 1)
		r.mustRecordPass([]any{finding("fp-1", "RED"), finding("fp-9", "RED")}, []any{dismissal("fp-1"), fixedBy("fp-9", sha)})
		r.mustBegin("pass")
		sha2 := r.commit("a.go", 2)
		r.mustRecordPass([]any{finding("fp-1", "RED")}, []any{fixedBy("fp-1", sha2)})
		wantFields(t, "the stored dismissal", entry(t, r.ledger(), 1, "fp-1"), map[string]any{"dismissal_check": "superseded"})
		before, err := os.ReadFile(r.ledgerFile())
		if err != nil {
			t.Fatal(err)
		}
		st := r.status()
		wantFields(t, "the phase", st, map[string]any{"next": "review", "dismissals_unchecked": 0.0})
		wantFields(t, "the listed dismissal", entry(t, st, 1, "fp-1"), map[string]any{"dismissal_check": "superseded"})
		if after, err := os.ReadFile(r.ledgerFile()); err != nil || string(after) != string(before) {
			t.Errorf("status rewrote the ledger: %v\n%s\nwant:\n%s", err, after, before)
		}
	})
	t.Run("the check", func(t *testing.T) {
		r := newRepo(t)
		r.mustBegin("pass")
		sha := r.commit("a.go", 1)
		r.mustRecordPass([]any{finding("fp-1", "RED"), finding("fp-2", "RED"), finding("fp-9", "RED")},
			[]any{dismissal("fp-1"), dismissal("fp-2"), fixedBy("fp-9", sha)})
		r.mustBegin("pass")
		sha2 := r.commit("a.go", 2)
		r.mustRecordPass([]any{finding("fp-1", "RED")}, []any{fixedBy("fp-1", sha2)})
		r.mustBegin("pass")
		r.mustRecordPass([]any{}, []any{})
		r.mustBegin("check")
		// A ledger whose replaced dismissal is not marked: the check marks it
		// when it records, and judges only the dismissal that stands.
		ledger := r.ledger()
		entry(t, ledger, 1, "fp-1")["dismissal_check"] = nil
		r.store(ledger)
		mustHold(t, r.recordCheck([]any{obj{"fingerprint": "fp-2", "verdict": "agree"}}, []any{}))
		stored := r.ledger()
		wantFields(t, "the replaced dismissal", entry(t, stored, 1, "fp-1"), map[string]any{"dismissal_check": "superseded"})
		wantFields(t, "the standing dismissal", entry(t, stored, 1, "fp-2"), map[string]any{"dismissal_check": "agree"})
		wantFields(t, "the phase", r.status(), map[string]any{"next": "clean", "dismissals_unchecked": 0.0})
	})
}

// The Dismissal check judges each standing dismissal once, and an overturn is
// fixed in the check's own step.
func TestTheDismissalCheckHoldsItsVerdictsToTheDismissals(t *testing.T) {
	setup := func(t *testing.T) *repo {
		t.Helper()
		r := newRepo(t)
		r.mustBegin("pass")
		r.mustRecordPass([]any{finding("fp-1", "RED"), finding("fp-2", "AMBER"), finding("fp-3", "AMBER")},
			[]any{dismissal("fp-1"), dismissal("fp-2"), dismissal("fp-3")})
		wantFields(t, "a phase with dismissals", r.status(), map[string]any{"next": "check", "dismissals_unchecked": 3.0})
		out := r.mustBegin("check")
		wantFields(t, "the check", out, map[string]any{"pass_number": 1.0, "step_state": "opened"})
		return r
	}
	agree := func(fp string) obj { return obj{"fingerprint": fp, "verdict": "agree", "reason": "it holds"} }
	overturn := func(fp string) obj { return obj{"fingerprint": fp, "verdict": "overturn"} }
	for _, c := range []struct {
		name     string
		verdicts []any
		entries  []any
		errs     []string
	}{
		{"verdicts that do not match",
			[]any{agree("fp-1"), agree("fp-1"), agree("fp-9"), obj{"fingerprint": "fp-2", "verdict": "maybe"}, agree("fp-3")},
			[]any{}, []string{"fp-1: more than one verdict", "'fp-9': a verdict on no dismissal awaiting the check",
				"fp-2: verdict 'maybe' is not agree|overturn", "fp-2: received no verdict"}},
		{"fixes that do not match", []any{agree("fp-1"), overturn("fp-2"), agree("fp-3")},
			[]any{obj{"fingerprint": "fp-1", "outcome": "fixed"}},
			[]string{"'fp-1': a fix reported for a dismissal the check did not overturn",
				"fp-2: overturned, and no fix is reported for it"}},
		{"a fix reported twice", []any{agree("fp-1"), overturn("fp-2"), agree("fp-3")},
			[]any{obj{"fingerprint": "fp-2", "outcome": "unfixed"}, obj{"fingerprint": "fp-2", "outcome": "unfixed"}},
			[]string{"fp-2: reported more than once"}},
		{"an overturn ending otherwise", []any{agree("fp-1"), overturn("fp-2"), agree("fp-3")},
			[]any{obj{"fingerprint": "fp-2", "outcome": "dismissed"}},
			[]string{"fp-2: an overturned dismissal ends fixed, unfixed or carried, not 'dismissed'",
				"fp-2: overturned, and no fix is reported for it"}},
		{"ill-shaped documents", []any{agree("fp-1"), "fp-2"}, []any{obj{"outcome": "fixed"}},
			[]string{"verdicts 1 is a str, not an object", "report entries 0 has no 'fingerprint'"}},
		{"ill-shaped verdicts alone", []any{obj{"fingerprint": "fp-1", "verdict": 1}}, []any{},
			[]string{"verdicts 0 'verdict' is int"}},
		{"an ill-shaped report alone", []any{agree("fp-1")}, []any{obj{"fingerprint": "fp-1", "commit": 1}},
			[]string{"report entries 0 'commit' is int"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := setup(t)
			wantFailure(t, c.name, r.recordCheck(c.verdicts, c.entries), violating(c.errs...))
		})
	}

	t.Run("overturns left unfixed stall", func(t *testing.T) {
		r := setup(t)
		start := r.head()
		mustHold(t, r.recordCheck([]any{overturn("fp-3"), agree("fp-1"), overturn("fp-2")},
			[]any{obj{"fingerprint": "fp-3", "outcome": "unfixed", "test": "TestThree"}, obj{"fingerprint": "fp-2", "outcome": "unfixed"}}))
		ledger := r.ledger()
		wantFields(t, "the check", lastStep(t, ledger), map[string]any{"step": "check", "pass": 1.0, "head_before": start,
			"head_after": start, "commits": []any{}, "fingerprints": []any{"fp-1", "fp-2", "fp-3"}, "unfixed": []any{"fp-2", "fp-3"}})
		wantFields(t, "the agreed entry", entry(t, ledger, 1, "fp-1"), map[string]any{"dismissal_check": "agree",
			"check_reason": "it holds", "outcome": "dismissed"})
		wantFields(t, "an overturned entry", entry(t, ledger, 1, "fp-3"), map[string]any{"dismissal_check": "overturn",
			"check_reason": "", "outcome": "unfixed", "commit": nil, "test": "TestThree"})
		wantFields(t, "the phase", r.status(), map[string]any{"next": "stalled", "standing": []any{"fp-2", "fp-3"}})
	})
	t.Run("an overturn fixed is recorded", func(t *testing.T) {
		r := setup(t)
		start := r.head()
		sha := r.commit("b.go", 1)
		mustHold(t, r.recordCheck([]any{agree("fp-1"), overturn("fp-2"), agree("fp-3")},
			[]any{obj{"fingerprint": "fp-2", "outcome": "fixed", "commit": sha[:12], "test": "TestTwo", "fix_files": []string{"b.go"}}}))
		wantFields(t, "the fixed entry", entry(t, r.ledger(), 1, "fp-2"), map[string]any{"dismissal_check": "overturn",
			"outcome": "fixed", "commit": sha, "test": "TestTwo"})
		wantFields(t, "the phase", r.status(), map[string]any{"next": "review", "base": start, "head": sha})
	})
	t.Run("an overturn fixed elsewhere is a warning", func(t *testing.T) {
		r := setup(t)
		sha := r.commit("b.go", 1)
		res := r.recordCheck([]any{agree("fp-1"), overturn("fp-2"), agree("fp-3")},
			[]any{obj{"fingerprint": "fp-2", "outcome": "fixed", "commit": sha, "fix_files": []string{"c.go"}}})
		if res.code != 0 || res.stderr != "warning: fp-2: fixed by "+sha[:12]+", which touches none of a.go, c.go\n" {
			t.Errorf("an overturn fixed elsewhere exited %d:\n%s", res.code, res.stderr)
		}
	})
	t.Run("a dismissal awaiting the check twice is judged once", func(t *testing.T) {
		r := newRepo(t)
		r.mustBegin("pass")
		sha := r.commit("a.go", 1)
		r.mustRecordPass([]any{finding("fp-1", "RED"), finding("fp-2", "RED")}, []any{dismissal("fp-1"), fixedBy("fp-2", sha)})
		r.mustBegin("pass")
		r.mustRecordPass([]any{finding("fp-1", "RED")}, []any{dismissal("fp-1")})
		r.mustBegin("check")
		mustHold(t, r.recordCheck([]any{agree("fp-1")}, []any{}))
		ledger := r.ledger()
		for _, pass := range []float64{1, 2} {
			wantFields(t, "a judged entry", entry(t, ledger, pass, "fp-1"), map[string]any{"dismissal_check": "agree"})
		}
		wantFields(t, "the phase", r.status(), map[string]any{"next": "clean", "dismissals_unchecked": 0.0})
	})
}

// withGH puts a gh on PATH that names the checkout's repository owner/repo,
// answers the REST read of issue 7 of owner/repo by running issue, and logs
// every call it receives. It answers only when run in the repository, as gh
// reads the checkout's remotes from there.
func (r *repo) withGH(repoAnswer, issue string) string {
	r.t.Helper()
	dir, err := filepath.EvalSymlinks(r.dir)
	if err != nil {
		r.t.Fatal(err)
	}
	log := filepath.Join(r.files, "gh.log")
	script := "#!/bin/sh\n" +
		`echo "$*" >> '` + log + "'\n" +
		`[ "$(pwd -P)" = '` + dir + `' ] || { echo "gh ran outside the repository" >&2; exit 7; }` + "\n" +
		`if [ "$*" = 'api repos/{owner}/{repo} --jq .full_name' ]; then ` + repoAnswer + "; fi\n" +
		`if [ "$*" = 'api repos/owner/repo/issues/7' ]; then ` + issue + "; fi\n" +
		`echo "gh: Not Found (HTTP 404)" >&2; exit 1` + "\n"
	if err := os.WriteFile(filepath.Join(r.bin, "gh"), []byte(script), 0o700); err != nil { // #nosec G306 -- the fake gh has to be executable
		r.t.Fatal(err)
	}
	return log
}

const ownerRepo = "echo owner/repo; exit 0"

// labelled is a gh answer of an open issue carrying labels.
func labelled(state string, labels ...string) string {
	var items []string
	for _, l := range labels {
		items = append(items, `{"name": "`+l+`"}`)
	}
	return `echo '{"state": "` + state + `", "labels": [` + strings.Join(items, ", ") + `]}'; exit 0`
}

func deferral(fp, issue string) obj {
	return heldReal(with(dismissal(fp), obj{"decision": "defer", "outcome": "deferred", "issue": issue}))
}

// A deferral's issue is read through gh, and a deferral gh cannot vouch for
// is refused rather than taken on faith.
func TestADeferralGhCannotVouchForIsRefused(t *testing.T) {
	amberLabels := labelled("open", "agtk:deferred", "agtk:severity-amber")
	for _, c := range []struct {
		name, repo, issue, ref, err string
	}{
		{"gh answering no issue", ownerRepo, "echo 'not json'; exit 0", "owner/repo#7",
			"fp-1: could not confirm issue owner/repo#7 exists: gh did not answer with an issue"},
		{"an issue in no state", ownerRepo, `echo '{"labels": []}'; exit 0`, "owner/repo#7",
			"fp-1: issue owner/repo#7 is in no known state, not open"},
		{"an issue in an empty state", ownerRepo, `echo '{"state": ""}'; exit 0`, "owner/repo#7",
			"fp-1: issue owner/repo#7 is in no known state, not open"},
		{"an issue in a numbered state", ownerRepo, `echo '{"state": 5}'; exit 0`, "owner/repo#7",
			"fp-1: issue owner/repo#7 is 5, not open"},
		{"a closed issue", ownerRepo, `echo '{"state": "closed"}'; exit 0`, "https://github.com/owner/repo/issues/7",
			"fp-1: issue https://github.com/owner/repo/issues/7 is closed, not open"},
		{"a pull request", ownerRepo, `echo '{"state": "open", "pull_request": {"url": "x"}}'; exit 0`, "owner/repo#7",
			"fp-1: owner/repo#7 is a pull request, not an issue"},
		{"an issue of another repository", ownerRepo, amberLabels, "other/repo#7",
			"fp-1: issue other/repo#7 is in other/repo, not owner/repo, the repository under review; a deferral's issue is in the repository under review"},
		{"an issue gh cannot read", ownerRepo, "exit 3", "owner/repo#8",
			"fp-1: could not confirm issue owner/repo#8 exists: gh: Not Found (HTTP 404)"},
		{"an issue gh fails on silently", ownerRepo, "exit 3", "owner/repo#7",
			"fp-1: could not confirm issue owner/repo#7 exists: gh exited 3"},
		{"a repository gh cannot name", "echo 'no remote points to GitHub' >&2; exit 1", amberLabels, "owner/repo#7",
			"fp-1: could not confirm issue owner/repo#7 is in the repository under review: the current repository could not be resolved: no remote points to GitHub"},
		{"a repository gh names oddly", "echo 'not a repo'; exit 0", amberLabels, "owner/repo#7",
			"fp-1: could not confirm issue owner/repo#7 is in the repository under review: the current repository could not be resolved: gh did not answer with an owner/repo"},
		{"an issue missing its severity label", ownerRepo, `echo '{"state": "OPEN", "labels": [{"name": "agtk:deferred"}, "x", {"name": 1}]}'; exit 0`, "owner/repo#7",
			"fp-1: issue owner/repo#7 does not carry agtk:severity-amber; every deferral's issue carries agtk:deferred and agtk:severity-amber. " +
				"Label it with gh issue edit 7 --repo owner/repo --add-label agtk:deferred --add-label agtk:severity-amber " +
				"(run agtk backlog labels sync --repo owner/repo first when the repository lacks the labels)"},
		{"an issue carrying no label", ownerRepo, labelled("open"), "owner/repo#7",
			"fp-1: issue owner/repo#7 does not carry agtk:deferred, agtk:severity-amber; every deferral's issue carries agtk:deferred and agtk:severity-amber. " +
				"Label it with gh issue edit 7 --repo owner/repo --add-label agtk:deferred --add-label agtk:severity-amber " +
				"(run agtk backlog labels sync --repo owner/repo first when the repository lacks the labels)"},
		{"an issue carrying other severities", ownerRepo,
			labelled("open", "agtk:deferred", "agtk:severity-amber", "agtk:severity-red", "agtk:severity-green"), "owner/repo#7",
			"fp-1: issue owner/repo#7 carries agtk:severity-green, agtk:severity-red, the label of a finding of another severity; " +
				"an issue carries one severity label, so defer this finding to an issue of its own"},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := newRepo(t)
			r.withGH(c.repo, c.issue)
			r.mustBegin("pass")
			wantFailure(t, c.name, r.recordPass([]any{finding("fp-1", "AMBER")}, []any{deferral("fp-1", c.ref)}), refusedReport(c.err))
		})
	}

	t.Run("no gh at all", func(t *testing.T) {
		r := newRepo(t)
		r.mustBegin("pass")
		wantFailure(t, "no gh", r.recordPass([]any{finding("fp-1", "AMBER")}, []any{deferral("fp-1", "owner/repo#7")}),
			refusedReport(`fp-1: could not confirm issue owner/repo#7 is in the repository under review: `+
				`the current repository could not be resolved: exec: "gh": executable file not found in $PATH`))
	})
	t.Run("an introduced red finding", func(t *testing.T) {
		r := newRepo(t)
		r.withGH(ownerRepo, labelled("open", "agtk:deferred", "agtk:severity-red"))
		r.mustBegin("pass")
		wantFailure(t, "an introduced red deferral",
			r.recordPass([]any{finding("fp-1", "RED")}, []any{with(deferral("fp-1", "owner/repo#7"), obj{"evidence": []string{"b.go:1"}})}),
			violating("fp-1: a RED finding the change introduced is never deferred; it is fixed. "+
				"Only a preexisting one may be, and a finding with no origin is introduced",
				"fp-1: evidence 'b.go:1' names a file absent at HEAD"))
	})
}

// A deferral to an open issue of the repository under review, carrying the
// deferred label and its finding's severity's, holds, and the phase ends
// clean with the deferral listed.
func TestADeferralToALabelledOpenIssueHolds(t *testing.T) {
	for _, c := range []struct {
		name, severity, origin, ref, label string
	}{
		{"an amber finding", "AMBER", "", "owner/repo#7", "agtk:severity-amber"},
		{"a finding of no known severity", "PURPLE", "", "Owner/Repo#7", "agtk:severity-amber"},
		{"a preexisting red finding", " red ", "preexisting", "https://github.com/owner/repo/issues/7", "agtk:severity-red"},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := newRepo(t)
			log := r.withGH(ownerRepo, labelled(" Open ", "agtk:deferred", c.label))
			r.mustBegin("pass")
			f, f2 := finding("fp-1", c.severity), finding("fp-2", c.severity)
			if c.origin != "" {
				f["origin"], f2["origin"] = c.origin, c.origin
			}
			r.mustRecordPass([]any{f, f2}, []any{deferral("fp-1", c.ref), deferral("fp-2", c.ref)})
			calls, err := os.ReadFile(log) // #nosec G304 -- the fake gh's own log
			if err != nil {
				t.Fatal(err)
			}
			if want := "api repos/{owner}/{repo} --jq .full_name\napi repos/owner/repo/issues/7\n"; string(calls) != want {
				t.Errorf("gh was called:\n%s\nwant:\n%s", calls, want)
			}
			r.mustBegin("check")
			mustHold(t, r.recordCheck([]any{obj{"fingerprint": "fp-1", "verdict": "agree"}, obj{"fingerprint": "fp-2", "verdict": "agree"}}, []any{}))
			wantFields(t, "the phase", r.status(), map[string]any{"next": "clean",
				"deferred": []any{map[string]any{"fingerprint": "fp-1", "issue": c.ref}, map[string]any{"fingerprint": "fp-2", "issue": c.ref}}})
			wantFields(t, "the deferred entry", entry(t, r.ledger(), 1, "fp-1"), map[string]any{"issue": c.ref, "commit": nil})
		})
	}
}

// accept records the owner's acceptance of fp, and fails the test unless it
// held.
func (r *repo) accept(fp string) map[string]any {
	r.t.Helper()
	res := r.run(func(o Options) (int, error) { return Accept(o, AcceptOptions{Phase: "local", Fingerprint: fp}) })
	if res.code != 0 || res.stderr != "" {
		r.t.Fatalf("accept %s exited %d:\n%s", fp, res.code, res.stderr)
	}
	return res.out(r.t)
}

func acceptance(fp, tracked string) obj {
	return obj{"fingerprint": fp, "decision": "accept", "outcome": "accepted",
		"accepted_by": `"ship it, I will live with the panic"`, "reason": "the owner ships it as it is",
		"risk": "a nil config panics at start-up", "tracked": tracked}
}

// An acceptance that does not quote the owner, give the decision and the
// remaining risk, and say where the fix is tracked is refused, and accept
// ends accepted and nothing else.
func TestAnAcceptanceThatDoesNotHoldTogetherIsRefused(t *testing.T) {
	red := []any{finding("fp-1", "RED")}
	for _, c := range []struct {
		name    string
		entries []any
		errs    []string
	}{
		{"an acceptance with no owner's words", []any{without(acceptance("fp-1", "none"), "accepted_by")},
			[]string{"fp-1: an acceptance quotes no accepted_by: the owner's own words accepting the finding"}},
		{"an acceptance with empty owner's words", []any{with(acceptance("fp-1", "none"), obj{"accepted_by": " "})},
			[]string{"fp-1: an acceptance quotes no accepted_by: the owner's own words accepting the finding"}},
		{"an acceptance with no reason", []any{without(acceptance("fp-1", "none"), "reason")},
			[]string{"fp-1: an acceptance gives no reason: what the owner decided"}},
		{"an acceptance with no risk", []any{with(acceptance("fp-1", "none"), obj{"risk": ""})},
			[]string{"fp-1: an acceptance gives no risk: the failure scenario that remains"}},
		{"an acceptance with no tracked", []any{without(acceptance("fp-1", "none"), "tracked")},
			[]string{"fp-1: an acceptance names no tracked: an open issue that carries the fix, or none"}},
		{"an acceptance with nothing but its decision",
			[]any{obj{"fingerprint": "fp-1", "decision": "accept", "outcome": "accepted"}},
			[]string{"fp-1: an acceptance quotes no accepted_by: the owner's own words accepting the finding",
				"fp-1: an acceptance gives no reason: what the owner decided",
				"fp-1: an acceptance gives no risk: the failure scenario that remains",
				"fp-1: an acceptance names no tracked: an open issue that carries the fix, or none"}},
		{"an acceptance tracked by a bare number", []any{acceptance("fp-1", "#3")},
			[]string{"fp-1: an acceptance names its issue with its repository, not as a bare #3: " +
				"record the URL gh issue create printed, or owner/repo#N"}},
		{"an acceptance tracked by something else", []any{acceptance("fp-1", "later")},
			[]string{"fp-1: an acceptance names an issue as owner/repo#N or an issue URL, or none, not 'later'"}},
		{"an acceptance that ends fixed", []any{with(acceptance("fp-1", "none"), obj{"outcome": "fixed"})},
			[]string{"fp-1: accept/None cannot end fixed"}},
		{"an acceptance that ends dismissed", []any{with(acceptance("fp-1", "none"), obj{"outcome": "dismissed"})},
			[]string{"fp-1: accept/None cannot end dismissed"}},
		{"an acceptance that ends deferred", []any{with(acceptance("fp-1", "none"), obj{"outcome": "deferred"})},
			[]string{"fp-1: accept/None cannot end deferred"}},
		{"a deferral that ends accepted", []any{with(acceptance("fp-1", "none"), obj{"decision": "defer"})},
			[]string{"fp-1: defer/None cannot end accepted"}},
		{"a fix that ends accepted", []any{with(acceptance("fp-1", "none"), obj{"decision": "fix"})},
			[]string{"fp-1: fix/None cannot end accepted"}},
		{"an escalation that ends accepted",
			[]any{with(acceptance("fp-1", "none"), obj{"decision": "escalate", "escalation": "reproduced"})},
			[]string{"fp-1: escalate/reproduced cannot end accepted"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := newRepo(t)
			r.mustBegin("pass")
			r.accept("fp-1")
			wantFailure(t, c.name, r.recordPass(red, c.entries), refusedReport(c.errs...))
			if st := r.status(); st["next"] != "open" {
				t.Errorf("a refused report left the phase %v, not open", st["next"])
			}
		})
	}
}

// An acceptance's tracked issue is read through gh as a deferral's is: it is
// an open issue of the repository under review. Its labels are not read.
func TestAnAcceptanceIsTrackedByAnOpenIssueOfTheRepositoryUnderReview(t *testing.T) {
	for _, c := range []struct {
		name, issue, ref, err string
	}{
		{"a closed issue", `echo '{"state": "closed"}'; exit 0`, "owner/repo#7",
			"fp-1: issue owner/repo#7 is closed, not open"},
		{"an issue of another repository", labelled("open"), "other/repo#7",
			"fp-1: issue other/repo#7 is in other/repo, not owner/repo, the repository under review; " +
				"an acceptance's issue is in the repository under review"},
		{"an issue gh cannot read", "exit 3", "owner/repo#8",
			"fp-1: could not confirm issue owner/repo#8 exists: gh: Not Found (HTTP 404)"},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := newRepo(t)
			r.withGH(ownerRepo, c.issue)
			r.mustBegin("pass")
			r.accept("fp-1")
			wantFailure(t, c.name, r.recordPass([]any{finding("fp-1", "RED")}, []any{acceptance("fp-1", c.ref)}), refusedReport(c.err))
		})
	}

	t.Run("an open issue carrying no label", func(t *testing.T) {
		r := newRepo(t)
		log := r.withGH(ownerRepo, labelled("open"))
		r.mustBegin("pass")
		r.accept("fp-1")
		r.mustRecordPass([]any{finding("fp-1", "RED")}, []any{acceptance("fp-1", "https://github.com/owner/repo/issues/7")})
		calls, err := os.ReadFile(log)
		if err != nil {
			t.Fatal(err)
		}
		if want := "api repos/{owner}/{repo} --jq .full_name\napi repos/owner/repo/issues/7\n"; string(calls) != want {
			t.Errorf("gh was called:\n%s\nwant:\n%s", calls, want)
		}
		wantFields(t, "the phase", r.status(), map[string]any{"next": "clean",
			"accepted": []any{map[string]any{"fingerprint": "fp-1", "tracked": "https://github.com/owner/repo/issues/7"}}})
	})
}

// An issue is read through gh once per run, however many accepted findings it
// tracks; each distinct issue is read once.
func TestRecordReadsATrackedIssueOnceForSeveralAcceptances(t *testing.T) {
	for _, c := range []struct {
		name  string
		refs  []string
		reads string
	}{
		{"one issue", []string{"owner/repo#7", "Owner/Repo#7", "https://github.com/owner/repo/issues/7"},
			"api repos/owner/repo/issues/7\n"},
		{"two issues", []string{"owner/repo#7", "owner/repo#8", "owner/repo#7"},
			"api repos/owner/repo/issues/7\napi repos/owner/repo/issues/8\n"},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := newRepo(t)
			log := r.withGH(ownerRepo, labelled("open"))
			script := "#!/bin/sh\n" +
				`echo "$*" >> '` + log + "'\n" +
				`[ "$*" = 'api repos/{owner}/{repo} --jq .full_name' ] && { echo owner/repo; exit 0; }` + "\n" +
				`case "$*" in 'api repos/owner/repo/issues/'[78]) echo '{"state": "open"}'; exit 0;; esac` + "\n" +
				`echo "gh: Not Found (HTTP 404)" >&2; exit 1` + "\n"
			if err := os.WriteFile(filepath.Join(r.bin, "gh"), []byte(script), 0o700); err != nil {
				t.Fatal(err)
			}
			r.mustBegin("pass")
			var findings, acceptances []any
			for i, ref := range c.refs {
				fp := fmt.Sprintf("fp-%d", i+1)
				r.accept(fp)
				findings = append(findings, finding(fp, "RED"))
				acceptances = append(acceptances, acceptance(fp, ref))
			}
			r.mustRecordPass(findings, acceptances)
			calls, err := os.ReadFile(log)
			if err != nil {
				t.Fatal(err)
			}
			if want := "api repos/{owner}/{repo} --jq .full_name\n" + c.reads; string(calls) != want {
				t.Errorf("gh was called:\n%s\nwant:\n%s", calls, want)
			}
		})
	}
}

// An accepted finding, an introduced RED included, is not left unfixed and is
// not a dismissal: it never stalls the phase, the Dismissal check never judges
// it, and the phase reaches clean with it listed.
func TestAnAcceptedIntroducedRedNeitherStallsNorAwaitsTheCheck(t *testing.T) {
	r := newRepo(t)
	r.mustBegin("pass")
	r.accept("fp-1")
	r.accept("fp-2")
	r.mustRecordPass([]any{finding("fp-1", "RED"), finding("fp-2", "AMBER"), finding("fp-3", "RED")},
		[]any{acceptance("fp-1", " none "), acceptance("fp-2", "none"), dismissal("fp-3")})
	ledger := r.ledger()
	wantFields(t, "the pass", lastStep(t, ledger), map[string]any{"unfixed": []any{}, "commits": []any{}})
	wantFields(t, "the accepted entry", entry(t, ledger, 1, "fp-1"), map[string]any{"decision": "accept",
		"outcome": "accepted", "origin": "introduced", "accepted_by": `"ship it, I will live with the panic"`,
		"reason": "the owner ships it as it is", "risk": "a nil config panics at start-up", "tracked": "none",
		"issue": nil, "commit": nil, "dismissal_check": nil})
	wantFields(t, "the phase", r.status(), map[string]any{"next": "check", "dismissals_unchecked": 1.0})

	r.mustBegin("check")
	wantFailure(t, "a verdict on an acceptance",
		r.recordCheck([]any{obj{"fingerprint": "fp-1", "verdict": "agree"}, obj{"fingerprint": "fp-3", "verdict": "agree"}}, []any{}),
		violating("'fp-1': a verdict on no dismissal awaiting the check"))

	r = newRepo(t)
	r.mustBegin("pass")
	r.accept("fp-1")
	r.accept("fp-2")
	r.mustRecordPass([]any{finding("fp-1", "RED"), finding("fp-2", "AMBER"), finding("fp-3", "RED")},
		[]any{acceptance("fp-1", "none"), acceptance("fp-2", "none"), dismissal("fp-3")})
	r.mustBegin("check")
	mustHold(t, r.recordCheck([]any{obj{"fingerprint": "fp-3", "verdict": "agree"}}, []any{}))
	wantFields(t, "the accepted entry after the check", entry(t, r.ledger(), 1, "fp-1"), map[string]any{"dismissal_check": nil})
	wantFields(t, "the phase", r.status(), map[string]any{"next": "clean", "dismissals_unchecked": 0.0,
		"accepted": []any{map[string]any{"fingerprint": "fp-1", "tracked": "none"}, map[string]any{"fingerprint": "fp-2", "tracked": "none"}}})
}

// The check's documents are read before anything is judged: one that cannot
// be read refuses the record and leaves the check open.
func TestACheckFromAMissingDocumentIsRefused(t *testing.T) {
	r := newRepo(t)
	r.mustBegin("pass")
	r.mustRecordPass([]any{finding("fp-1", "RED")}, []any{dismissal("fp-1")})
	r.mustBegin("check")
	missing := filepath.Join(r.files, "missing.json")
	verdicts := r.doc("verdicts.json", obj{"verdicts": []any{obj{"fingerprint": "fp-1", "verdict": "agree"}}})
	for name, o := range map[string]RecordOptions{
		"verdicts": {Verdicts: missing, Report: verdicts},
		"report":   {Verdicts: verdicts, Report: missing},
	} {
		wantFailure(t, "a check from a missing "+name, r.record(o),
			"refused: "+missing+": open "+missing+": no such file or directory\n")
	}
	wantFields(t, "the phase", r.status(), map[string]any{"next": "open", "step": "check"})
}

// The triager's report is a model's text, so an accept decision does not
// stand for the owner's: a pass that accepts a finding the owner recorded no
// acceptance of, an introduced RED included, is refused and not recorded, and
// an acceptance of another finding does not cover it. The refused claim is
// noted under refused_acceptances, once per head however often it is retried,
// and the refusal hands the session no command to run. Once the owner accepts
// the finding, the same report records and reaches clean, and status still
// lists the refused claim.
func TestAnAcceptanceTheOwnerNeverRecordedIsRefusedAndNoted(t *testing.T) {
	for name, accepted := range map[string][]string{"no acceptance": nil, "another finding's": {"fp-2"}} {
		t.Run(name, func(t *testing.T) {
			r := newRepo(t)
			r.mustBegin("pass")
			for _, fp := range accepted {
				r.accept(fp)
			}
			findings, entries := []any{finding("fp-1", "RED")}, []any{acceptance("fp-1", "none")}
			res := r.recordPass(findings, entries)
			wantFailure(t, "an acceptance the owner never recorded", res,
				refusedAcceptanceReport("fp-1: accepted, but the ledger holds no acceptance of it by the owner; "+
					"only the owner records one (triage.md, Acceptance by the owner); "+
					"ask the owner, and record this step again once they have"))
			if strings.Contains(res.stderr, "agtk code-review accept") {
				t.Errorf("the refusal hands the session the owner's command:\n%s", res.stderr)
			}
			ledger := r.ledger()
			if open, ok := ledger["open"].(map[string]any); !ok || open["step"] != "pass" {
				t.Errorf("a refused pass closed its step: %v", ledger["open"])
			}
			if got, ok := ledger["entries"].([]any); !ok || len(got) != 0 {
				t.Errorf("a refused pass recorded entries: %v", ledger["entries"])
			}
			if got := len(ledgerdoc.AsList(ledger["acceptances"])); got != len(accepted) {
				t.Errorf("a refused claim wrote an acceptance: %v", ledger["acceptances"])
			}
			refused := ledgerdoc.AsList(ledger["refused_acceptances"])
			if len(refused) != 1 {
				t.Fatalf("a refused claim left %d refused_acceptances, want 1: %v", len(refused), refused)
			}
			claim := refused[0].(map[string]any)
			wantFields(t, "the refused claim", claim, map[string]any{"fingerprint": "fp-1", "head": r.head(), "pass": 1.0})
			wantFields(t, "the phase", r.status(), map[string]any{"next": "open", "step": "pass",
				"refused_acceptances": []any{map[string]any{"fingerprint": "fp-1", "head": r.head(), "time": claim["time"], "pass": 1.0}}})

			wantFailure(t, "a retry at the same head", r.recordPass(findings, entries), res.stderr)
			if got := len(ledgerdoc.AsList(r.ledger()["refused_acceptances"])); got != 1 {
				t.Errorf("a retry at the same head left %d refused_acceptances, want 1", got)
			}

			r.accept("fp-1")
			r.mustRecordPass(findings, entries)
			wantFields(t, "the phase", r.status(), map[string]any{"next": "clean",
				"refused_acceptances": []any{map[string]any{"fingerprint": "fp-1", "head": r.head(), "time": claim["time"], "pass": 1.0}},
				"accepted":            []any{map[string]any{"fingerprint": "fp-1", "tracked": "none", "accepted_after_refused_claim": true}}})
		})
	}
}

// An acceptance the owner never recorded is noted under refused_acceptances
// when the same report also contradicts the contract.
func TestAnUnrecordedAcceptanceIsNotedWhenTheReportIsRejected(t *testing.T) {
	r := newRepo(t)
	r.mustBegin("pass")
	injected := with(finding("fp-2", "RED"), obj{"category": "security:prompt-injection"})
	res := r.recordPass([]any{finding("fp-1", "RED"), injected},
		[]any{acceptance("fp-1", "none"), dismissal("fp-2")})
	if res.code != 1 || !strings.HasPrefix(res.stderr, "refused: the report contradicts") ||
		!strings.Contains(res.stderr, "noted under refused_acceptances") {
		t.Fatalf("exited %d, want the report rejected and the claim noted:\n%s", res.code, res.stderr)
	}
	ledger := r.ledger()
	refused := ledgerdoc.AsList(ledger["refused_acceptances"])
	if len(refused) != 1 {
		t.Fatalf("a rejected report left %d refused_acceptances, want 1: %v", len(refused), refused)
	}
	wantFields(t, "the refused claim", refused[0].(map[string]any), map[string]any{"fingerprint": "fp-1", "head": r.head(), "pass": 1.0})
}

// The status names every acceptance the owner recorded, with the head and
// time it was made at, before any pass decides on the finding, so the triager
// can see which accept decisions will hold.
func TestStatusNamesTheOwnersAcceptances(t *testing.T) {
	r := newRepo(t)
	r.mustBegin("pass")
	if _, ok := r.status()["owner_acceptances"]; ok {
		t.Errorf("a ledger with no acceptances listed some: %v", r.status()["owner_acceptances"])
	}
	r.accept("fp-1")
	owner := r.ledger()["acceptances"].([]any)[0].(map[string]any)
	wantFields(t, "the phase", r.status(), map[string]any{"next": "open",
		"owner_acceptances": []any{map[string]any{"fingerprint": "fp-1", "head": r.head(), "time": owner["time"], "covers_open_step": true}}})
}

// An acceptance recorded in an earlier pass stays listed, and a retry that
// waits for its fingerprint to be listed would record a step the checker
// refuses again; covers_open_step tells the one the open step takes from the
// one it refuses, and with no step open it covers nothing.
func TestStatusMarksWhichOwnerAcceptancesCoverTheOpenStep(t *testing.T) {
	r := newRepo(t)
	r.mustBegin("pass")
	r.accept("fp-1")
	sha := r.commit("a.go", 1)
	r.mustRecordPass([]any{finding("fp-1", "RED"), finding("fp-2", "RED")},
		[]any{acceptance("fp-1", "none"), fixedBy("fp-2", sha)})

	owners := ledgerdoc.AsList(r.status()["owner_acceptances"])
	if len(owners) != 1 || owners[0].(map[string]any)["covers_open_step"] != false {
		t.Errorf("with no step open, an acceptance covered one: %v", owners)
	}

	r.mustBegin("pass")
	owners = ledgerdoc.AsList(r.status()["owner_acceptances"])
	if len(owners) != 1 || owners[0].(map[string]any)["covers_open_step"] != false {
		t.Errorf("a pass-1 acceptance covered pass 2: %v", owners)
	}

	r.accept("fp-1")
	owners = ledgerdoc.AsList(r.status()["owner_acceptances"])
	if len(owners) != 2 {
		t.Fatalf("status listed %d owner_acceptances, want 2: %v", len(owners), owners)
	}
	for i, want := range []bool{false, true} {
		if got := owners[i].(map[string]any)["covers_open_step"]; got != want {
			t.Errorf("owner_acceptances[%d] covers_open_step = %v, want %v", i, got, want)
		}
	}
}

// The owner's acceptance is recorded with the head it was made at, and the
// pass that accepts the finding carries that record into its entry and
// reaches clean.
func TestAnAcceptanceTheOwnerRecordedLetsThePassReachClean(t *testing.T) {
	r := newRepo(t)
	r.mustBegin("pass")
	out := r.accept("fp-1")
	if out["acceptance_state"] != "recorded" {
		t.Errorf("the first acceptance was %v, not recorded", out["acceptance_state"])
	}
	owner := r.ledger()["acceptances"].([]any)[0].(map[string]any)
	wantFields(t, "the owner's acceptance", owner, map[string]any{"fingerprint": "fp-1", "head": r.head()})

	r.mustRecordPass([]any{finding("fp-1", "RED")}, []any{acceptance("fp-1", "none")})
	wantFields(t, "the accepted entry", entry(t, r.ledger(), 1, "fp-1"), map[string]any{
		"acceptance": map[string]any{"head": owner["head"], "time": owner["time"]}})
	wantFields(t, "the phase", r.status(), map[string]any{"next": "clean",
		"accepted": []any{map[string]any{"fingerprint": "fp-1", "tracked": "none"}}})
}

// A stalled phase is terminal: once a step has closed with the finding
// unfixed, no step is open to record an acceptance in, so accepting it is
// refused and never reopens the phase.
func TestAnAcceptanceAfterAStalledStepLeavesThePhaseStalled(t *testing.T) {
	r := newRepo(t)
	r.mustBegin("pass")
	unfixed := heldReal(obj{"fingerprint": "fp-1", "decision": "escalate", "escalation": "reproduced", "outcome": "unfixed"})
	r.mustRecordPass([]any{finding("fp-1", "RED")}, []any{unfixed})
	wantFields(t, "the step", lastStep(t, r.ledger()), map[string]any{"unfixed": []any{"fp-1"}})
	wantFields(t, "the phase after the pass", r.status(), map[string]any{"next": "stalled", "standing": []any{"fp-1"}})

	res := r.run(func(o Options) (int, error) { return Accept(o, AcceptOptions{Phase: "local", Fingerprint: "fp-1"}) })
	wantFailure(t, "an acceptance in a stalled phase", res, refusedWithNoStepOpen)
	if got := ledgerdoc.AsList(r.ledger()["acceptances"]); len(got) != 0 {
		t.Errorf("an acceptance in a stalled phase wrote one: %v", got)
	}
	wantFields(t, "the phase after the acceptance", r.status(), map[string]any{"next": "stalled", "standing": []any{"fp-1"}})
}

// An acceptance belongs to a phase under review: a phase with no ledger, and
// a fingerprint no finding could carry, are refused and write nothing.
func TestAcceptRefusesWhatNoFindingCarries(t *testing.T) {
	r := newRepo(t)
	res := r.run(func(o Options) (int, error) { return Accept(o, AcceptOptions{Phase: "local", Fingerprint: "fp-1"}) })
	wantFailure(t, "an acceptance with no ledger", res,
		"refused: no ledger to record the acceptance in (absent): the phase has no findings under review\n")
	if _, err := os.Stat(r.ledgerFile()); err == nil {
		t.Error("an acceptance with no ledger created one")
	}
	r.mustBegin("pass")
	for _, fp := range []string{"", " fp-1"} {
		res := r.run(func(o Options) (int, error) { return Accept(o, AcceptOptions{Phase: "local", Fingerprint: fp}) })
		wantFailure(t, "an acceptance of "+ledgerdoc.Repr(fp), res,
			"refused: the fingerprint "+ledgerdoc.Repr(fp)+" is not one a finding carries\n")
	}
	if _, ok := r.ledger()["acceptances"]; ok {
		t.Errorf("a refused acceptance wrote one: %v", r.ledger()["acceptances"])
	}
}

// The phase's accepted list is what stands accepted: a fingerprint accepted
// in two passes is listed once, and one a later pass fixed is not listed.
func TestTheAcceptedListNamesWhatStandsAcceptedOnce(t *testing.T) {
	r := newRepo(t)
	r.mustBegin("pass")
	r.accept("fp-1")
	r.accept("fp-2")
	sha := r.commit("a.go", 1)
	r.mustRecordPass([]any{finding("fp-1", "RED"), finding("fp-2", "RED"), finding("fp-3", "RED")},
		[]any{acceptance("fp-1", "none"), acceptance("fp-2", "none"), fixedBy("fp-3", sha)})
	r.mustBegin("pass")
	r.accept("fp-1")
	sha2 := r.commit("a.go", 2)
	r.mustRecordPass([]any{finding("fp-1", "RED"), finding("fp-2", "RED")},
		[]any{acceptance("fp-1", "none"), fixedBy("fp-2", sha2)})
	wantFields(t, "the phase", r.status(), map[string]any{
		"accepted": []any{map[string]any{"fingerprint": "fp-1", "tracked": "none"}}})
}

// editLedger rewrites the phase's ledger through edit.
func (r *repo) editLedger(edit func(ledger map[string]any)) {
	r.t.Helper()
	ledger := r.ledger()
	edit(ledger)
	body, err := json.Marshal(ledger)
	if err != nil {
		r.t.Fatal(err)
	}
	if err := os.WriteFile(r.ledgerFile(), body, 0o600); err != nil {
		r.t.Fatal(err)
	}
}

// An owner's acceptance covers the step it was recorded in and no later one:
// a later pass that reports the same fingerprint, at another head and with a
// wider risk, is refused until the owner accepts it again, and then carries
// the new acceptance. Status lists both.
func TestAnAcceptanceFromAnEarlierPassDoesNotCoverALaterOne(t *testing.T) {
	r := newRepo(t)
	r.mustBegin("pass")
	r.accept("fp-1")
	sha := r.commit("a.go", 1)
	r.mustRecordPass([]any{finding("fp-1", "RED"), finding("fp-2", "RED")},
		[]any{acceptance("fp-1", "none"), fixedBy("fp-2", sha)})

	r.mustBegin("pass")
	findings := []any{finding("fp-1", "RED")}
	entries := []any{with(acceptance("fp-1", "none"), obj{"risk": "a nil config corrupts the store"})}
	wantFailure(t, "a later pass on an earlier acceptance", r.recordPass(findings, entries),
		refusedAcceptanceReport("fp-1: accepted, but the owner's acceptance of it was recorded in another step; "+
			"only the owner records one (triage.md, Acceptance by the owner); "+
			"ask the owner, and record this step again once they have"))
	if got := len(ledgerdoc.AsList(r.ledger()["acceptances"])); got != 1 {
		t.Errorf("a refused claim wrote an acceptance: %v", r.ledger()["acceptances"])
	}

	if out := r.accept("fp-1"); out["acceptance_state"] != "recorded" {
		t.Errorf("accepting in the later step was %v, not recorded", out["acceptance_state"])
	}
	owners := ledgerdoc.AsList(r.ledger()["acceptances"])
	if len(owners) != 2 {
		t.Fatalf("accepting in the later step left %d acceptances, want 2: %v", len(owners), owners)
	}
	latest := owners[1].(map[string]any)
	r.mustRecordPass(findings, entries)
	wantFields(t, "the later accepted entry", entry(t, r.ledger(), 2, "fp-1"), map[string]any{
		"acceptance": map[string]any{"head": r.head(), "time": latest["time"]}})
	if got := ledgerdoc.AsList(r.status()["owner_acceptances"]); len(got) != 2 {
		t.Errorf("status listed %d owner_acceptances, want 2: %v", len(got), got)
	}
}

// An acceptance is bound to the step open when it was recorded, not to a time:
// one recorded in pass 1 within the second pass 2 began covers pass 2 no more
// than an older one does. The claim is refused, and accepting again writes a
// new record.
func TestAnAcceptanceRecordedInTheSecondTheNextPassBeganDoesNotCoverIt(t *testing.T) {
	r := newRepo(t)
	r.mustBegin("pass")
	r.accept("fp-1")
	sha := r.commit("a.go", 1)
	r.mustRecordPass([]any{finding("fp-1", "RED"), finding("fp-2", "RED")},
		[]any{acceptance("fp-1", "none"), fixedBy("fp-2", sha)})

	r.mustBegin("pass")
	r.editLedger(func(ledger map[string]any) {
		started := ledger["open"].(map[string]any)["started"]
		ledger["acceptances"].([]any)[0].(map[string]any)["time"] = started
	})
	findings := []any{finding("fp-1", "RED")}
	entries := []any{acceptance("fp-1", "none")}
	wantFailure(t, "a pass on an acceptance from the second it began", r.recordPass(findings, entries),
		refusedAcceptanceReport("fp-1: accepted, but the owner's acceptance of it was recorded in another step; "+
			"only the owner records one (triage.md, Acceptance by the owner); "+
			"ask the owner, and record this step again once they have"))

	if out := r.accept("fp-1"); out["acceptance_state"] != "recorded" {
		t.Errorf("accepting in the later step was %v, not recorded", out["acceptance_state"])
	}
	owners := ledgerdoc.AsList(r.ledger()["acceptances"])
	if len(owners) != 2 {
		t.Fatalf("accepting in the later step left %d acceptances, want 2: %v", len(owners), owners)
	}
	wantFields(t, "the later acceptance", owners[1].(map[string]any), map[string]any{"step": "pass", "pass": 2.0})
	r.mustRecordPass(findings, entries)
}

// An acceptance that names no step covers no open step: accepting again records a new
// acceptance, and the step is recorded against that one.
func TestAnAcceptanceNamingNoStepCoversNone(t *testing.T) {
	r := newRepo(t)
	r.mustBegin("pass")
	r.accept("fp-1")
	r.editLedger(func(ledger map[string]any) {
		a := ledger["acceptances"].([]any)[0].(map[string]any)
		delete(a, "step")
		delete(a, "pass")
	})
	if out := r.accept("fp-1"); out["acceptance_state"] != "recorded" {
		t.Errorf("accepting over a record naming no step was %v, not recorded", out["acceptance_state"])
	}
	r.mustRecordPass([]any{finding("fp-1", "RED")}, []any{acceptance("fp-1", "none")})
}

// Accepting a finding again within the step its acceptance was recorded in
// changes nothing.
func TestAcceptingTwiceInOneStepRecordsOnce(t *testing.T) {
	r := newRepo(t)
	r.mustBegin("pass")
	first := r.accept("fp-1")
	if first["acceptance_state"] != "recorded" {
		t.Errorf("the first acceptance was %v, not recorded", first["acceptance_state"])
	}
	again := r.accept("fp-1")
	if again["acceptance_state"] != "already recorded" {
		t.Errorf("a second acceptance in the step was %v, not already recorded", again["acceptance_state"])
	}
	wantFields(t, "the repeated acceptance", again["acceptance"].(map[string]any), first["acceptance"].(map[string]any))
	if got := len(r.ledger()["acceptances"].([]any)); got != 1 {
		t.Errorf("accepting a finding twice in one step left %d acceptances, want 1", got)
	}
}

// refusedWithNoStepOpen is what accept prints when no step is open.
const refusedWithNoStepOpen = "refused: no step is open to record the acceptance in: the owner accepts a finding " +
	"while the pass that decides it is open; run `agtk code-review loop begin` first\n"

// An acceptance covers the step open when it was recorded, and a step is
// recorded only while open: with no step open, accept is refused whether or
// not the finding was accepted before, and writes nothing.
func TestAcceptWithNoStepOpenIsRefusedAndWritesNothing(t *testing.T) {
	r := newRepo(t)
	r.mustBegin("pass")
	r.accept("fp-1")
	r.mustRecordPass([]any{finding("fp-1", "RED")}, []any{acceptance("fp-1", "none")})

	for _, fp := range []string{"fp-1", "fp-2"} {
		before := r.ledger()
		res := r.run(func(o Options) (int, error) { return Accept(o, AcceptOptions{Phase: "local", Fingerprint: fp}) })
		wantFailure(t, "an acceptance of "+fp+" with no step open", res, refusedWithNoStepOpen)
		if after := r.ledger(); !reflect.DeepEqual(after, before) {
			t.Errorf("a refused acceptance of %s changed the ledger:\nbefore %v\nafter  %v", fp, before, after)
		}
	}
	if got := len(r.ledger()["acceptances"].([]any)); got != 1 {
		t.Errorf("accepting with no step open left %d acceptances, want 1", got)
	}
}

// Only a pass reads an owner's acceptance, so an acceptance recorded while a
// check is open would cover no step that reads it: accept is refused while a
// check is open, and writes nothing.
func TestAcceptWhileACheckIsOpenIsRefusedAndWritesNothing(t *testing.T) {
	r := newRepo(t)
	r.mustBegin("pass")
	r.mustRecordPass([]any{finding("fp-1", "RED")}, []any{dismissal("fp-1")})
	r.mustBegin("check")

	before := r.ledger()
	res := r.run(func(o Options) (int, error) { return Accept(o, AcceptOptions{Phase: "local", Fingerprint: "fp-1"}) })
	wantFailure(t, "an acceptance while a check is open", res,
		"refused: the open step is a check, and only a pass reads an acceptance: "+
			"record it while the pass that decides the finding is open\n")
	if after := r.ledger(); !reflect.DeepEqual(after, before) {
		t.Errorf("a refused acceptance changed the ledger:\nbefore %v\nafter  %v", before, after)
	}
	if _, ok := r.ledger()["acceptances"]; ok {
		t.Errorf("an acceptance while a check is open wrote one: %v", r.ledger()["acceptances"])
	}
}

// An issue reference that fails any of its checks yields no repository, no
// number and no issue, only the form error saying which check it failed.
func TestAnIssueRefThatFailsItsChecksYieldsNothing(t *testing.T) {
	for _, c := range []struct {
		name, gh, ref, err string
	}{
		{"a bare number", "", "#3", "fp-1: a deferral names its issue with its repository, not as a bare #3: " +
			"record the URL gh issue create printed, or owner/repo#N"},
		{"a repository gh cannot name", "", "owner/repo#7",
			`fp-1: could not confirm issue owner/repo#7 is in the repository under review: ` +
				`the current repository could not be resolved: exec: "gh": executable file not found in $PATH`},
		{"an issue of another repository", labelled("open"), "other/repo#7",
			"fp-1: issue other/repo#7 is in other/repo, not owner/repo, the repository under review; " +
				"a deferral's issue is in the repository under review"},
		{"a closed issue", `echo '{"state": "closed"}'; exit 0`, "owner/repo#7",
			"fp-1: issue owner/repo#7 is closed, not open"},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := newRepo(t)
			if c.gh != "" {
				r.withGH(ownerRepo, c.gh)
			}
			var errs []string
			repo, number, issue, ok := newChecker(Options{Dir: r.dir}).openIssueUnderReview("fp-1", c.ref, "a deferral", "", &errs)
			if ok || repo != "" || number != "" || issue != nil {
				t.Errorf("a failed reference yielded ok %v, repository %q, number %q, issue %v", ok, repo, number, issue)
			}
			if !reflect.DeepEqual(errs, []string{c.err}) {
				t.Errorf("errors = %q, want %q", errs, c.err)
			}
		})
	}
}

// A report refused for how it is written, with no unrecorded acceptance to
// note, leaves the ledger file as it was: the refusal writes nothing.
func TestARefusedReportWithNothingToNoteLeavesTheLedgerFileAlone(t *testing.T) {
	r := newRepo(t)
	r.mustBegin("pass")
	before, err := os.Stat(r.ledgerFile())
	if err != nil {
		t.Fatal(err)
	}
	wantFailure(t, "a deferral to a bare number", r.recordPass([]any{finding("fp-1", "AMBER")}, []any{deferral("fp-1", "#3")}),
		refusedReport("fp-1: a deferral names its issue with its repository, not as a bare #3: "+
			"record the URL gh issue create printed, or owner/repo#N"))
	after, err := os.Stat(r.ledgerFile())
	if err != nil {
		t.Fatal(err)
	}
	if !os.SameFile(before, after) {
		t.Error("a refused report with nothing to note rewrote the ledger file")
	}
}

// Status lists accepted findings and refused acceptance claims only when the
// ledger holds some.
func TestStatusOmitsAcceptanceListsTheLedgerHoldsNoneOf(t *testing.T) {
	r := newRepo(t)
	r.mustBegin("pass")
	r.mustRecordPass([]any{finding("fp-1", "RED")}, []any{dismissal("fp-1")})
	st := r.status()
	for _, key := range []string{"accepted", "accepted_findings", "refused_acceptances", "owner_acceptances"} {
		if v, ok := st[key]; ok {
			t.Errorf("a ledger with no acceptances listed %s: %v", key, v)
		}
	}
}
