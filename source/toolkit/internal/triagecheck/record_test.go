package triagecheck

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pedromvgomes/agentic-toolkit/internal/ledgerdoc"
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
			[]string{"fp-1: decision 'ignore' is not one of fix|dismiss|escalate|defer"}},
		{"an unknown outcome", red, []any{with(dismissal("fp-1"), obj{"outcome": "gone"})},
			[]string{"fp-1: outcome 'gone' is not one of fixed|dismissed|unfixed|left|deferred"}},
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
			[]any{with(dismissal("fp-1"), obj{"decision": "defer", "outcome": "deferred", "reason": " ", "issue": "#3"})},
			[]string{"fp-1: a deferral gives no reason it is not fixed here",
				"fp-1: a deferral names its issue with its repository, not as a bare #3: record the URL gh issue create printed, or owner/repo#N"}},
		{"a deferral to a dotted repository", []any{finding("fp-1", "AMBER")},
			[]any{with(dismissal("fp-1"), obj{"decision": "defer", "outcome": "deferred", "issue": "../x#3"})},
			[]string{"fp-1: a deferral names an issue as owner/repo#N or an issue URL, not '../x#3'"}},
		{"a deferral to a dotted owner", []any{finding("fp-1", "AMBER")},
			[]any{with(dismissal("fp-1"), obj{"decision": "defer", "outcome": "deferred", "issue": "https://github.com/./x/issues/3"})},
			[]string{"fp-1: a deferral names an issue as owner/repo#N or an issue URL, not 'https://github.com/./x/issues/3'"}},
		{"a deferral to no issue", []any{finding("fp-1", "AMBER")},
			[]any{with(dismissal("fp-1"), obj{"decision": "defer", "outcome": "deferred"})},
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

// A step that contradicts git or the contract marks the ledger unreliable,
// naming every way it does.
func TestAStepThatContradictsTheContractIsUnreliable(t *testing.T) {
	improbable := func(set obj) obj {
		return with(dismissal("fp-1"), with(obj{"improbable": true, "improbable_because": "only a root user reaches it"}, set))
	}
	cites := func(evidence ...any) obj { return improbable(obj{"evidence": evidence}) }
	for _, c := range []struct {
		name     string
		findings []any
		entries  []any
		errs     []string
	}{
		{"evidence that is not a list", nil, []any{improbable(obj{"evidence": "a.go:3"})},
			[]string{"report entries 0 'evidence' is str"}},
		{"evidence that is not strings", nil, []any{cites("a.go:3", 4)},
			[]string{"report entries 0 'evidence' holds something that is not a string"}},
		{"no evidence", nil, []any{without(improbable(obj{}), "evidence")}, []string{"fp-1: a dismissal cites no code"}},
		{"empty evidence", nil, []any{improbable(obj{"evidence": []any{}})}, []string{"fp-1: a dismissal cites no code"}},
		{"evidence that is not a citation", nil, []any{cites("a.go", "a.go:x")},
			[]string{"fp-1: evidence 'a.go' is not path:line or path:start-end",
				"fp-1: evidence 'a.go:x' is not path:line or path:start-end"}},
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
		{"improbable but not dismissed", nil,
			[]any{improbable(obj{"decision": "escalate", "escalation": "no-repro"})},
			[]string{"fp-1: improbable is only a reason to dismiss"}},
		{"improbable but not ending dismissed", nil,
			[]any{improbable(obj{"decision": "escalate", "escalation": "local-fix", "outcome": "unfixed"})},
			[]string{"fp-1: improbable is only a reason to dismiss"}},
		{"improbable with harm", nil, []any{improbable(obj{"harm": "data"})},
			[]string{"fp-1: dismissed as improbable with harm 'data'; only harm none may be"}},
		{"improbable without preconditions", nil, []any{improbable(obj{"improbable_because": " "})},
			[]string{"fp-1: dismissed as improbable with no improbable_because naming its unlikely preconditions"}},
		{"an unknown harm", nil, []any{with(dismissal("fp-1"), obj{"harm": "mild"})},
			[]string{"fp-1: harm 'mild' is not one of none|security|data|silent"}},
		{"a form error beside a contradiction",
			[]any{finding("fp-1", "RED"), finding("fp-2", "RED")},
			[]any{with(dismissal("fp-1"), obj{"decision": "ignore"}), improbable(obj{"fingerprint": "fp-2", "harm": "data"})},
			[]string{"fp-1: decision 'ignore' is not one of fix|dismiss|escalate|defer",
				"fp-2: dismissed as improbable with harm 'data'; only harm none may be"}},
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
			r.mustBegin("pass")
			findings := c.findings
			if findings == nil {
				findings = []any{finding("fp-1", "RED")}
			}
			wantFailure(t, c.name, r.recordPass(findings, c.entries), unreliable(c.errs...))
			wantFields(t, "status", r.status(), map[string]any{"next": "unreliable",
				"reason": "pass 1: " + strings.Join(c.errs, "; ")})
		})
	}
}

// A review whose findings are not a list is judged on its own: no decision is
// matched against findings it does not hold.
func TestAReviewWhoseFindingsAreNotAListIsUnreliable(t *testing.T) {
	r := newRepo(t)
	r.mustBegin("pass")
	wantFailure(t, "findings that are not a list", r.recordPass("fp-1", []any{with(dismissal("fp-1"), obj{"decision": "ignore"})}),
		unreliable("the findings are a str, not a list"))
}

// Evidence counts a file's lines as git stores them: the last line counts
// whether or not a line break ends it, and an empty file has none.
func TestEvidenceIsHeldToTheLinesAtHead(t *testing.T) {
	r := newRepo(t)
	r.commitFile("e.go", "")
	r.commitFile("n.go", "x\ny")
	r.mustBegin("pass")
	cites := func(evidence ...any) []any {
		return []any{with(dismissal("fp-1"), obj{"evidence": evidence, "improbable": true,
			"improbable_because": "only a root user reaches it"})}
	}
	wantFailure(t, "evidence past the ends", r.recordPass([]any{finding("fp-1", "RED")}, cites("e.go:1", "n.go:3")),
		unreliable("fp-1: evidence 'e.go:1' is outside e.go's 0 lines at HEAD",
			"fp-1: evidence 'n.go:3' is outside n.go's 2 lines at HEAD"))

	r = newRepo(t)
	r.commitFile("n.go", "x\ny")
	r.mustBegin("pass")
	r.mustRecordPass([]any{finding("fp-1", "RED")}, cites("a.go:1-10", "a.go:3-3", "a.go:10", "n.go:2", "a.go:0010\n"))
	e := entry(t, r.ledger(), 1, "fp-1")
	wantFields(t, "the improbable dismissal", e, map[string]any{"improbable": true, "harm": "none",
		"improbable_because": "only a root user reaches it", "outcome": "dismissed", "dismissal_check": nil,
		"evidence": []any{"a.go:1-10", "a.go:3-3", "a.go:10", "n.go:2", "a.go:0010\n"}})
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
			unreliable("fp-1: fixed, but names no commit that exists ('nope')",
				"fp-2: fixed, but names no commit that exists ('')",
				"fp-3: fixed, but names no commit that exists (None)"))
	})
	t.Run("a fix outside the range", func(t *testing.T) {
		r := newRepo(t)
		before := r.head()
		r.mustBegin("pass")
		wantFailure(t, "a fix outside the range", r.recordPass(red, []any{fixedBy("fp-1", before)}),
			unreliable("fp-1: fixed by "+before[:12]+", which is not in this step's range"))
	})
	t.Run("a commit no fix names", func(t *testing.T) {
		r := newRepo(t)
		r.mustBegin("pass")
		sha := r.commit("a.go", 1)
		wantFailure(t, "a commit no fix names", r.recordPass(red, []any{dismissal("fp-1")}),
			unreliable("commit "+sha[:12]+" is in this step's range and no reported fix names it"))
	})
	t.Run("a head off the step's start", func(t *testing.T) {
		r := newRepo(t)
		r.commit("a.go", 1)
		r.mustBegin("pass")
		start := r.head()
		r.git("reset", "--quiet", "--hard", "HEAD~1")
		wantFailure(t, "a head off the start", r.recordPass([]any{}, []any{}),
			unreliable("HEAD "+r.head()[:12]+" does not descend from the step's start "+start[:12]))
	})
	t.Run("changes no commit accounts for", func(t *testing.T) {
		r := newRepo(t)
		r.writeFile("old.txt", "there before\n")
		r.mustBegin("pass")
		r.writeFile("new.txt", "made by the step\n")
		r.writeFile("a.go", "changed\n")
		wantFailure(t, "a stray change", r.recordPass([]any{}, []any{}),
			unreliable("the worktree holds changes no commit accounts for: M a.go, ?? new.txt"))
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
	unfixed := obj{"fingerprint": "fp-1", "decision": "escalate", "escalation": "reproduced", "outcome": "unfixed"}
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
	res := r.recordReview(obj{"findings": findings, "origin_base": " base-sha "}, entries)
	out := mustHold(t, res)
	wantFields(t, "the record", out, map[string]any{"next": "stalled", "standing": []any{"fp-1", "fp-5"}, "passes": 1.0,
		"dismissals_unchecked": 2.0, "origin_base": "base-sha"})
	ledger := r.ledger()
	wantFields(t, "the fixed entry", entry(t, ledger, 1, "fp-3"), map[string]any{
		"pass": 1.0, "path": "a.go", "line": 3.0, "severity": "RED", "category": "correctness", "origin": "preexisting",
		"decision": "fix", "escalation": nil, "outcome": "fixed", "evidence": []any{}, "reason": "the guard was missing",
		"improbable": false, "improbable_because": nil, "harm": "none", "commit": sha, "test": "TestIt",
		"fix_files": []any{"a.go"}, "issue": nil, "dismissal_check": nil})
	wantFields(t, "the unfixed entry", entry(t, ledger, 1, "fp-1"), map[string]any{
		"origin": "introduced", "escalation": "reproduced", "commit": nil, "reason": "", "harm": nil, "fix_files": []any{}})
	wantFields(t, "the dismissed entry with no reason", entry(t, ledger, 1, "fp-4"), map[string]any{
		"reason": "", "category": nil, "line": nil, "evidence": []any{"a.go:3"}})
	wantFields(t, "the step", lastStep(t, ledger), map[string]any{"step": "pass", "pass": 1.0,
		"head_before": start, "head_after": sha, "commits": []any{sha},
		"fingerprints": []any{"fp-1", "fp-2", "fp-3", "fp-4", "fp-5"}, "unfixed": []any{"fp-1", "fp-5"}, "warnings": []any{}})
	if ledger["open"] != nil || ledger["origin_base"] != "base-sha" {
		t.Errorf("the ledger after the pass: open %v, origin_base %v", ledger["open"], ledger["origin_base"])
	}
	if len(ledger["entries"].([]any)) != 5 {
		t.Errorf("the ledger holds %d entries, want 5", len(ledger["entries"].([]any)))
	}
}

// The first pass reviews the whole change, so only its origin base is the
// phase's.
func TestOnlyTheFirstPassSetsTheOriginBase(t *testing.T) {
	r := newRepo(t)
	r.mustBegin("pass")
	sha := r.commit("a.go", 1)
	mustHold(t, r.recordReview(obj{"findings": []any{finding("fp-1", "RED")}, "origin_base": "first"},
		[]any{fixedBy("fp-1", sha)}))
	r.mustBegin("pass")
	mustHold(t, r.recordReview(obj{"findings": []any{}, "origin_base": "second"}, []any{}))
	if got := r.ledger()["origin_base"]; got != "first" {
		t.Errorf("a later pass changed the origin base to %v", got)
	}

	r = newRepo(t)
	r.mustBegin("pass")
	out := mustHold(t, r.recordReview(obj{"findings": []any{}, "origin_base": "  "}, []any{}))
	if _, ok := r.ledger()["origin_base"]; ok {
		t.Errorf("a blank origin base was recorded: %v", r.ledger()["origin_base"])
	}
	if _, ok := out["origin_base"]; ok {
		t.Errorf("a phase with no origin base printed one: %v", out["origin_base"])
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
			unreliable("fp-inj: a prompt-injection finding is never dismissed; it is left for a person"))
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
			unreliable(fmt.Sprintf("fp-inj: a prompt-injection finding is left for a person (escalate/person/left), not %s/%s/%s",
				ledgerdoc.Str(e["decision"]), ledgerdoc.Str(e["escalation"]), ledgerdoc.Str(e["outcome"]))))
	}

	r := newRepo(t)
	r.mustBegin("pass")
	wantFailure(t, "a finding left for a person with an unknown harm",
		r.recordPass([]any{injected("security:prompt-injection", "GREEN")}, []any{with(left, obj{"harm": "mild"})}),
		unreliable("fp-inj: harm 'mild' is not one of none|security|data|silent"))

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
			[]string{"fp-2: an overturned dismissal ends fixed or unfixed, not 'dismissed'",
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
			wantFailure(t, c.name, r.recordCheck(c.verdicts, c.entries), unreliable(c.errs...))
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
	return with(dismissal(fp), obj{"decision": "defer", "outcome": "deferred", "issue": issue})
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
			unreliable("fp-1: a RED finding the change introduced is never deferred; it is fixed. "+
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
			if want := "api repos/{owner}/{repo} --jq .full_name\napi repos/owner/repo/issues/7\napi repos/owner/repo/issues/7\n"; string(calls) != want {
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
