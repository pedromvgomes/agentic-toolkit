package triagecheck

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/pedromvgomes/agentic-toolkit/internal/reviewloop"
)

func agreed(fp string) obj     { return obj{"fingerprint": fp, "verdict": "agree", "reason": "it holds"} }
func overturned(fp string) obj { return obj{"fingerprint": fp, "verdict": "overturn"} }

// wantRejected fails unless res refused the report for exactly errs and left
// the step open.
func (r *repo) wantRejected(what string, res result, errs ...string) {
	r.t.Helper()
	wantFailure(r.t, what, res, violating(errs...))
	if next := r.status()["next"]; next != "open" {
		r.t.Errorf("%s left the phase %v, not open", what, next)
	}
}

// rejectedPass is a repository with a pass open whose report was rejected once:
// entries is recorded against findings while a file no commit accounts for sits
// in the worktree, which is gone when it returns.
func rejectedPass(t *testing.T, findings, entries []any) *repo {
	t.Helper()
	r := newRepo(t)
	r.mustBegin("pass")
	r.writeFile("a.go", "changed\n")
	res := r.recordPass(findings, entries)
	if res.code != 1 || !strings.Contains(res.stderr, "the worktree holds changes no commit accounts for: M a.go\n") {
		t.Fatalf("a dirty worktree was recorded (exit %d):\n%s", res.code, res.stderr)
	}
	r.git("checkout", "--quiet", "--", "a.go")
	return r
}

// checkOpen is a repository with the Dismissal check open on fingerprints.
func checkOpen(t *testing.T, fingerprints ...string) *repo {
	t.Helper()
	r := newRepo(t)
	r.mustBegin("pass")
	var findings, entries []any
	for _, fp := range fingerprints {
		findings = append(findings, finding(fp, "AMBER"))
		entries = append(entries, dismissal(fp))
	}
	r.mustRecordPass(findings, entries)
	r.mustBegin("check")
	return r
}

// A check recorded with no fix for a dismissal it overturned is corrected in
// the same step: the fix is reported and the check records, holding nothing
// of the rejected report.
func TestACheckMissingAnOverturnedFixIsCorrectedAndRecorded(t *testing.T) {
	r := checkOpen(t, "fp-1", "fp-2")
	verdicts := []any{overturned("fp-1"), agreed("fp-2")}
	r.wantRejected("a check with no fix for its overturn", r.recordCheck(verdicts, []any{}),
		"fp-1: overturned, and no fix is reported for it")
	sha := r.commit("a.go", 1)
	mustHold(t, r.recordCheck(verdicts, []any{obj{"fingerprint": "fp-1", "outcome": "fixed", "commit": sha, "test": "TestIt"}}))
	wantFields(t, "the overturned dismissal", entry(t, r.ledger(), 1, "fp-1"),
		map[string]any{"dismissal_check": "overturn", "outcome": "fixed", "commit": sha})
	wantFields(t, "the phase", r.status(), map[string]any{"next": "review"})
	r.wantNoLocks()
}

// wantNoLocks fails when the ledger holds a step open, or its last recorded
// step kept anything of a rejected report.
func (r *repo) wantNoLocks() {
	r.t.Helper()
	ledger := r.ledger()
	if ledger["open"] != nil {
		r.t.Errorf("a step is still open: %v", ledger["open"])
	}
	step := lastStep(r.t, ledger)
	for _, key := range []string{"locks", "violations"} {
		if _, ok := step[key]; ok {
			r.t.Errorf("the recorded step holds %s: %v", key, step[key])
		}
	}
	r.mustBeginClean()
}

// mustBeginClean opens the phase's next pass, when it takes one, and fails the
// test if it holds a lock.
func (r *repo) mustBeginClean() {
	r.t.Helper()
	if r.status()["next"] != "review" {
		return
	}
	r.mustBegin("pass")
	for _, key := range []string{"locks", "violations"} {
		if v, ok := r.status()[key]; ok {
			r.t.Errorf("the next pass opened holding %s: %v", key, v)
		}
	}
}

// A pass recorded while the worktree held an uncommitted change is corrected
// in the same step: the change is committed, a fix names it and the pass
// records.
func TestAPassWithAnUncommittedChangeIsCorrectedAndRecorded(t *testing.T) {
	r := newRepo(t)
	r.mustBegin("pass")
	start := r.head()
	findings := []any{finding("fp-1", "RED"), finding("fp-2", "AMBER")}
	first := r.commit("a.go", 1)
	r.writeFile("a.go", "the second fix, not committed\n")
	r.wantRejected("an uncommitted fix", r.recordPass(findings, []any{fixedBy("fp-1", first), fixedBy("fp-2", first)}),
		"the worktree holds changes no commit accounts for: M a.go")
	second := r.commitFile("a.go", "the second fix\n")
	r.wantRejected("a commit nothing names", r.recordPass(findings, []any{fixedBy("fp-1", first), fixedBy("fp-2", first)}),
		"commit "+second[:12]+" is in this step's range and neither a reported fix nor other_commits names it")
	r.mustRecordPass(findings, []any{fixedBy("fp-1", first), fixedBy("fp-2", second)})
	wantFields(t, "the step", lastStep(t, r.ledger()),
		map[string]any{"head_before": start, "head_after": second, "commits": []any{first, second}})
	r.wantNoLocks()
}

// A verdict stays as the verifier first gave it, whatever else in the report
// was wrong, the shape of a document included.
func TestAVerdictStaysAsFirstGiven(t *testing.T) {
	fix := func(outcome string) []any { return []any{obj{"fingerprint": "fp-1", "outcome": outcome}} }
	for name, entries := range map[string]any{"no fix reported": []any{}, "an ill-shaped report": "none"} {
		t.Run(name, func(t *testing.T) {
			r := checkOpen(t, "fp-1")
			if res := r.recordCheck([]any{overturned("fp-1")}, entries); res.code != 1 {
				t.Fatalf("the check recorded (exit %d)", res.code)
			}
			r.wantRejected("an overturn sent again as agree", r.recordCheck([]any{agreed("fp-1")}, []any{}),
				"fp-1: verdict is 'agree', and a rejected report gave 'overturn'; it stays as first given")
			mustHold(t, r.recordCheck([]any{overturned("fp-1")}, fix("unfixed")))
		})
	}
	t.Run("agree", func(t *testing.T) {
		r := checkOpen(t, "fp-1")
		r.wantRejected("a fix for an agreed dismissal", r.recordCheck([]any{agreed("fp-1")}, fix("unfixed")),
			"'fp-1': a fix reported for a dismissal the check did not overturn")
		r.wantRejected("an agree sent again as overturn", r.recordCheck([]any{overturned("fp-1")}, fix("unfixed")),
			"fp-1: verdict is 'overturn', and a rejected report gave 'agree'; it stays as first given")
	})
	t.Run("an invalid verdict is corrected", func(t *testing.T) {
		r := checkOpen(t, "fp-1")
		r.wantRejected("an unknown verdict", r.recordCheck([]any{obj{"fingerprint": "fp-1", "verdict": "maybe"}}, []any{}),
			"fp-1: verdict 'maybe' is not agree|overturn", "fp-1: received no verdict")
		mustHold(t, r.recordCheck([]any{agreed("fp-1")}, []any{}))
	})
}

// What a rejected pass validly judged stays as first given: a report that
// changes it is rejected for that, and the report that keeps it records.
func TestARejectedPassHoldsItsJudgements(t *testing.T) {
	red, amber := finding("fp-1", "RED"), finding("fp-2", "AMBER")
	fix := heldReal(obj{"fingerprint": "fp-1", "decision": "fix", "outcome": "unfixed", "harm": "data"})
	findings, entries := []any{red, amber}, []any{fix, dismissal("fp-2")}
	stays := func(fp, name, value, first string) string {
		return fp + ": " + name + " is " + value + ", and a rejected report gave " + first + "; it stays as first given"
	}
	const newDismissal = "fp-1: dismissed, and a rejected report decided it otherwise; a decision may move to fix or defer, never to a new dismissal"
	for _, c := range []struct {
		name     string
		findings []any
		entries  []any
		errs     []string
	}{
		{"a dropped finding", []any{red}, []any{fix},
			[]string{"the findings document leaves out findings a rejected report held: fp-2"}},
		{"another severity", []any{with(red, obj{"severity": "AMBER"}), amber}, entries,
			[]string{stays("fp-1", "severity", "'AMBER'", "'RED'")}},
		{"a finding turned remark", []any{red, with(amber, obj{"severity": "GREEN"})}, []any{fix},
			[]string{stays("fp-2", "severity", "'GREEN'", "'AMBER'")}},
		{"another category", []any{with(red, obj{"category": "style"}), amber}, entries,
			[]string{stays("fp-1", "category", "'style'", "'correctness'")}},
		{"another origin", []any{with(red, obj{"origin": "preexisting"}), amber}, entries,
			[]string{stays("fp-1", "origin", "'preexisting'", "'introduced'")}},
		{"harm moved to none", findings, []any{with(fix, obj{"harm": "none"}), dismissal("fp-2")},
			[]string{stays("fp-1", "harm", "'none'", "'data'")}},
		{"harm left out", findings, []any{without(fix, "harm"), dismissal("fp-2")},
			[]string{stays("fp-1", "harm", "''", "'data'")}},
		{"a fix turned dismissal", findings, []any{with(dismissal("fp-1"), obj{"harm": "data"}), dismissal("fp-2")},
			[]string{newDismissal}},
		{"a fix turned no-repro", findings,
			[]any{with(dismissal("fp-1"), obj{"harm": "data", "decision": "escalate", "escalation": "no-repro"}), dismissal("fp-2")},
			[]string{newDismissal}},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := rejectedPass(t, findings, entries)
			r.wantRejected(c.name, r.recordPass(c.findings, c.entries), c.errs...)
			r.mustRecordPass(findings, entries)
		})
	}
	t.Run("a spelling the checker sets aside", func(t *testing.T) {
		r := rejectedPass(t, findings, entries)
		r.mustRecordPass([]any{with(red, obj{"severity": " red ", "category": "Correctness ", "origin": "Introduced"}), amber}, entries)
	})
	t.Run("a dismissal turned fix and never back", func(t *testing.T) {
		r := rejectedPass(t, findings, entries)
		moved := []any{fix, fixedBy("fp-2", "nope")}
		r.wantRejected("a fix naming no commit", r.recordPass(findings, moved),
			"fp-2: fixed, but names no commit that exists ('nope')")
		if res := r.recordPass(findings, entries); res.code != 1 || !strings.Contains(res.stderr, strings.Replace(newDismissal, "fp-1", "fp-2", 1)) {
			t.Errorf("a fix turned back to a dismissal exited %d:\n%s", res.code, res.stderr)
		}
	})
	t.Run("a dismissal turned fix", func(t *testing.T) {
		r := rejectedPass(t, findings, entries)
		sha := r.commit("a.go", 1)
		mustHold(t, r.recordPass(findings, []any{fix, fixedBy("fp-2", sha)}))
	})
	t.Run("several dropped findings, named in order", func(t *testing.T) {
		var all, dismissed []any
		for _, fp := range []string{"fp-f", "fp-b", "fp-d", "fp-a", "fp-e", "fp-c"} {
			all, dismissed = append(all, finding(fp, "AMBER")), append(dismissed, dismissal(fp))
		}
		r := rejectedPass(t, append(all, red), append(dismissed, fix))
		r.wantRejected("six findings dropped", r.recordPass([]any{red}, []any{fix}),
			"the findings document leaves out findings a rejected report held: fp-a, fp-b, fp-c, fp-d, fp-e, fp-f")
	})
	t.Run("an escalation settled as no-repro is a dismissal", func(t *testing.T) {
		escalated := with(dismissal("fp-2"), obj{"decision": "escalate", "escalation": "no-repro"})
		r := rejectedPass(t, findings, []any{fix, escalated})
		r.mustRecordPass(findings, entries)
	})
	t.Run("an escalation settled as reproduced is not", func(t *testing.T) {
		reproduced := heldReal(obj{"fingerprint": "fp-1", "decision": "escalate", "escalation": "reproduced", "outcome": "unfixed"})
		r := rejectedPass(t, findings, []any{reproduced, dismissal("fp-2")})
		r.wantRejected("a reproduced finding dismissed", r.recordPass(findings, []any{dismissal("fp-1"), dismissal("fp-2")}), newDismissal)
	})
	t.Run("a finding added after it was left out", func(t *testing.T) {
		r := rejectedPass(t, []any{red}, []any{fix})
		r.mustRecordPass(findings, entries)
	})
	t.Run("harm raised from none", func(t *testing.T) {
		r := rejectedPass(t, findings, entries)
		r.mustRecordPass(findings, []any{fix, with(dismissal("fp-2"), obj{"harm": "silent"})})
	})
}

// A finding the pass's own review reported, and the first document left out,
// is added and the pass records.
func TestAFindingTheReviewReportedIsAddedToARejectedPass(t *testing.T) {
	r := newRepo(t)
	r.reviewedPass([]string{"fp-1", "fp-2"})
	r.wantRejected("a finding left out", r.recordPass([]any{finding("fp-1", "RED")}, []any{dismissal("fp-1")}),
		"the findings document leaves out findings the pass's review reported: fp-2")
	r.mustRecordPass([]any{finding("fp-1", "RED"), finding("fp-2", "RED")}, []any{dismissal("fp-1"), dismissal("fp-2")})
}

// The findings of a document the review did not record may be left out of the
// corrected one, as a first report may leave them out: they may belong to
// another review, whose document was recorded by mistake.
func TestAnotherReviewsFindingsAreNotRequiredOfThePass(t *testing.T) {
	for name, c := range map[string]struct {
		reviewed  []string
		corrected []any
	}{
		"a review of other findings":   {[]string{"fp-1"}, []any{finding("fp-1", "RED")}},
		"a review sharing one finding": {[]string{"fp-shared"}, []any{finding("fp-shared", "RED")}},
		"a review that found nothing":  {[]string{}, []any{}},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRepo(t)
			r.reviewedPass(c.reviewed)
			r.writeFile("a.go", "a change, not committed\n")
			if res := r.recordPass([]any{finding("fp-old", "RED"), finding("fp-shared", "RED"), finding("fp-remark", "GREEN")},
				[]any{dismissal("fp-old"), dismissal("fp-shared")}); res.code != 1 {
				t.Fatalf("another review's document exited %d:\n%s", res.code, res.stderr)
			}
			kept, _ := r.ledger()["open"].(map[string]any)["findings"].(map[string]any)
			for fp := range kept {
				if !slices.Contains(c.reviewed, fp) {
					t.Errorf("the open step keeps %s, which its review did not report", fp)
				}
			}
			r.git("checkout", "--", "a.go")
			var entries []any
			for _, fp := range c.reviewed {
				entries = append(entries, dismissal(fp))
			}
			r.mustRecordPass(c.corrected, append([]any{}, entries...))
		})
	}
}

// A pull request's findings document also carries the threads it already held,
// and a refused report's decision on one stands like any other.
func TestADecisionOnAThreadHeldBesideTheReviewStands(t *testing.T) {
	r := newRepo(t)
	r.reviewedPass([]string{"fp-new"})
	findings := []any{finding("fp-new", "RED"), finding("fp-held", "RED")}
	fix := with(dismissal("fp-held"), obj{"decision": "fix", "outcome": "unfixed",
		"reachable_by": "a.go:1", "loses": "the caller's data", "needs": []any{}})
	r.writeFile("a.go", "a change, not committed\n")
	if res := r.recordPass(findings, []any{fix, dismissal("fp-new")}); res.code != 1 {
		t.Fatalf("an uncommitted change exited %d:\n%s", res.code, res.stderr)
	}
	r.git("checkout", "--", "a.go")
	r.wantRejected("the held finding dismissed", r.recordPass(findings, []any{dismissal("fp-held"), dismissal("fp-new")}),
		"fp-held: dismissed, and a rejected report decided it otherwise; a decision may move to fix or defer, never to a new dismissal")
}

// The review recorded the finding as one to decide, so a remark's severity on
// it is the document's mistake, and is corrected.
func TestAReviewedFindingWrittenAsARemarkIsCorrected(t *testing.T) {
	r := newRepo(t)
	r.reviewedPass([]string{"fp-1"})
	r.wantRejected("the finding written GREEN", r.recordPass([]any{finding("fp-1", "GREEN")}, []any{}),
		"the findings document leaves out findings the pass's review reported: fp-1")
	r.mustRecordPass([]any{finding("fp-1", "RED")}, []any{dismissal("fp-1")})
}

// A value the contract does not know is not locked, so it is corrected, but a
// finding whose severity was no known one is a finding to decide and never
// becomes a remark.
func TestAnInvalidValueOfARejectedPassIsCorrected(t *testing.T) {
	odd := with(finding("fp-1", "HIGH"), obj{"origin": "elsewhere"})
	entries := []any{with(dismissal("fp-1"), obj{"harm": "mild"})}
	r := rejectedPass(t, []any{finding("fp-1", "HIGH")}, entries)
	r.wantRejected("a finding turned remark", r.recordPass([]any{finding("fp-1", "GREEN")}, []any{}),
		"fp-1: a remark now, and a rejected report held it as a finding to decide")

	r = newRepo(t)
	r.mustBegin("pass")
	r.wantRejected("unknown values", r.recordPass([]any{odd}, entries),
		"fp-1: origin 'elsewhere' is not one of introduced|preexisting", "fp-1: harm 'mild' is not one of none|security|data|silent")
	r.mustRecordPass([]any{with(finding("fp-1", "AMBER"), obj{"origin": "preexisting"})}, []any{dismissal("fp-1")})
}

// A prompt-injection finding whose dismissal was rejected stays one: only
// leaving it for a person records.
func TestARejectedPromptInjectionFindingStaysOne(t *testing.T) {
	injected := with(finding("fp-1", "RED"), obj{"category": "security:prompt-injection"})
	r := newRepo(t)
	r.mustBegin("pass")
	r.wantRejected("a dismissed prompt injection", r.recordPass([]any{injected}, []any{dismissal("fp-1")}),
		"fp-1: a prompt-injection finding is never dismissed; it is left for a person")
	r.wantRejected("a prompt injection filed elsewhere", r.recordPass([]any{finding("fp-1", "RED")}, []any{dismissal("fp-1")}),
		"fp-1: category is 'correctness', and a rejected report gave 'security:prompt-injection'; it stays as first given")
	r.mustRecordPass([]any{injected}, []any{obj{"fingerprint": "fp-1", "decision": "escalate", "escalation": "person",
		"outcome": "left", "harm": "security"}})
	wantFields(t, "the phase", r.status(), map[string]any{"next": "left"})
}

// The third rejected report leaves the phase rejected: status lists every
// violation, and begin and record ask for the owner and name no command.
func TestTheThirdRejectedReportRejectsThePhase(t *testing.T) {
	r := newRepo(t)
	r.mustBegin("pass")
	findings, wrong := []any{finding("fp-1", "RED")}, []any{fixedBy("fp-1", "nope")}
	const violation = "fp-1: fixed, but names no commit that exists ('nope')"
	const reason = "3 reports of this pass were rejected"
	r.wantRejected("the first", r.recordPass(findings, wrong), violation)
	r.wantRejected("the second", r.recordPass(findings, wrong), violation)
	final := rejectedFor(reason, violation, violation, violation)
	wantFailure(t, "the third", r.recordPass(findings, wrong), final)

	st := r.status()
	wantFields(t, "the phase", st, map[string]any{"next": "rejected", "step": "pass", "began_at": r.head(), "reason": reason})
	if missing, ok := st["missing"]; ok {
		t.Errorf("no commit left the history, and the phase names missing ones: %v", missing)
	}
	if n := len(st["violations"].([]any)); n != 3 {
		t.Errorf("status lists %d violations, want 3: %v", n, st["violations"])
	}
	before := r.ledger()
	wantFailure(t, "a sound report", r.recordPass(findings, []any{dismissal("fp-1")}), final)
	for _, b := range []reviewloop.BeginOptions{{}, {Resume: true}, {Step: "check"}} {
		res := r.begin(b)
		wantFailure(t, "begin", res, "refused: the phase is rejected: "+reason+". The owner decides what happens to the step: ask them\n")
		if strings.Contains(res.stderr, "agtk ") {
			t.Errorf("the refusal names a command:\n%s", res.stderr)
		}
	}
	if after := r.ledger(); !reflect.DeepEqual(before, after) {
		t.Errorf("a refused step changed the ledger:\n%v\n%v", before, after)
	}
}

// A form error is no violation: however often one is refused, nothing is
// counted or locked.
func TestAFormErrorIsNeitherCountedNorLocked(t *testing.T) {
	r := newRepo(t)
	r.mustBegin("pass")
	for range 4 {
		wantFailure(t, "an undecided finding", r.recordPass([]any{finding("fp-1", "RED"), finding("fp-2", "RED")},
			[]any{heldReal(obj{"fingerprint": "fp-1", "decision": "fix", "outcome": "unfixed", "harm": "data"})}),
			refusedReport("fp-2: received no decision"))
	}
	r.wantViolations()
	if locks, ok := r.status()["locks"]; ok {
		t.Errorf("a form error locked %v", locks)
	}
	r.mustRecordPass([]any{finding("fp-1", "AMBER")}, []any{dismissal("fp-1")})
}

// A commit a rejected report covered that is amended away rejects the phase,
// naming the commit, and the step is open again once the history holds it.
func TestAnAmendedAwayCommitRejectsThePhase(t *testing.T) {
	r := newRepo(t)
	r.mustBegin("pass")
	findings := []any{finding("fp-1", "RED")}
	sha := r.commit("a.go", 1)
	const violation = "fp-1: fixed, but names no commit that exists ('nope')"
	res := r.recordPass(findings, []any{fixedBy("fp-1", "nope")})
	if res.code != 1 {
		t.Fatalf("the report recorded")
	}
	unnamed := "commit " + sha[:12] + " is in this step's range and neither a reported fix nor other_commits names it"
	r.wantViolations([]string{violation, unnamed})
	r.git("commit", "--quiet", "--amend", "-m", "fix: amended")
	amended := r.head()
	reason := "commits a rejected report covered are not in this branch's history: " + sha[:12]
	wantFields(t, "the phase", r.status(), map[string]any{"next": "rejected", "reason": reason, "missing": []any{sha}})
	wantFailure(t, "the amended commit", r.recordPass(findings, []any{fixedBy("fp-1", amended)}), rejectedFor(reason, violation, unnamed))
	r.git("reset", "--quiet", "--hard", sha)
	r.mustRecordPass(findings, []any{fixedBy("fp-1", sha)})
}

// markUnreliable rewrites the ledger as one whose open step was marked
// unreliable, with nothing of the rejected report kept.
func (r *repo) markUnreliable() {
	r.t.Helper()
	r.editLedger(func(ledger map[string]any) {
		ledger["unreliable"] = "pass 1: fp-1: overturned, and no fix is reported for it"
		open := ledger["open"].(map[string]any)
		delete(open, "violations")
		delete(open, "locks")
	})
}

// A ledger that holds its step unreliable reads as that step open from its
// start, with nothing counted or locked, so its check runs again.
func TestAnUnreliableLedgerReopensItsStep(t *testing.T) {
	r := checkOpen(t, "fp-1")
	start := r.head()
	r.markUnreliable()
	sha := r.commit("a.go", 1)
	st := r.status()
	wantFields(t, "the phase", st, map[string]any{"next": "open", "step": "check", "began_at": start, "head_moved": true})
	for _, key := range []string{"violations", "locks"} {
		if v, ok := st[key]; ok {
			t.Errorf("the reopened step holds %s: %v", key, v)
		}
	}
	if r.ledger()["unreliable"] == nil {
		t.Error("status rewrote the ledger")
	}
	mustHold(t, r.recordCheck([]any{overturned("fp-1")}, []any{obj{"fingerprint": "fp-1", "outcome": "fixed", "commit": sha}}))
	ledger := r.ledger()
	if ledger["unreliable"] != nil {
		t.Errorf("the recorded ledger is still unreliable: %v", ledger["unreliable"])
	}
	wantFields(t, "the step", lastStep(t, ledger), map[string]any{"head_before": start, "head_after": sha})
}

// An unreliable step whose start left the history has nothing to reopen from.
func TestAnUnreliableLedgerWhoseStartIsGoneIsRejected(t *testing.T) {
	r := newRepo(t)
	start := r.commit("a.go", 1)
	r.mustBegin("pass")
	r.markUnreliable()
	r.git("reset", "--quiet", "--hard", "HEAD~1")
	wantFields(t, "the phase", r.status(), map[string]any{"next": "rejected", "began_at": start,
		"reason":     "commits a rejected report covered are not in this branch's history: " + start[:12],
		"violations": []any{map[string]any{"errors": []any{"pass 1: fp-1: overturned, and no fix is reported for it"}}}})
	if res := r.begin(reviewloop.BeginOptions{Resume: true}); res.code != 1 || !strings.Contains(res.stderr, "the phase is rejected") {
		t.Errorf("begin exited %d:\n%s", res.code, res.stderr)
	}
}
