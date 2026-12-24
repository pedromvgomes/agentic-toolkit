package triagecheck

import (
	"strings"
	"testing"

	"github.com/pedromvgomes/agentic-toolkit/internal/reviewloop"
)

func landing(commit string, fps ...any) map[string]any {
	return map[string]any{"commit": commit, "fingerprints": fps}
}

// redesigned is e as a redesign's result.
func redesigned(e obj) obj { return with(e, obj{"redesign": true}) }

func notFixed(fp, outcome string) obj {
	return with(fixedBy(fp, ""), obj{"commit": nil, "outcome": outcome})
}

func (r *repo) beginIn(phase string) {
	r.t.Helper()
	r.publish(phase)
	if res := r.begin(reviewloop.BeginOptions{Phase: phase}); res.code != 0 {
		r.t.Fatalf("begin exited %d:\n%s", res.code, res.stderr)
	}
}

// publish pushes what the pr phase reads on GitHub.
func (r *repo) publish(phase string) {
	r.t.Helper()
	if phase == "pr" {
		r.push()
	}
}

func (r *repo) recordIn(phase string, findings, entries []any) result {
	r.t.Helper()
	r.publish(phase)
	return r.record(RecordOptions{Phase: phase, Findings: r.doc("review.json", obj{"findings": findings}),
		Report: r.doc("report.json", obj{"entries": entries})})
}

// corrected is a repository whose phase fixed fp-1 in pass 1 and corrected
// that fix for fp-2 in pass 2, with pass 3 open on the correction's lines. It
// returns the two commits.
func corrected(t *testing.T, phase string) (*repo, string, string) {
	t.Helper()
	r := newRepo(t)
	var commits []string
	for n, fp := range []string{"fp-1", "fp-2"} {
		r.beginIn(phase)
		commits = append(commits, r.commit("a.go", n+1))
		mustHold(t, r.recordIn(phase, []any{finding(fp, "RED")}, []any{fixedBy(fp, commits[n])}))
	}
	r.beginIn(phase)
	return r, commits[0], commits[1]
}

func needsRedesign(commit string) string {
	return "fp-3: lands on " + commit[:12] + ", in a chain whose fix was already corrected once: a redesign fixes it (redesign: true), " +
		"and it ends carried when the redesign fails"
}

// A fix takes one correction. The finding that lands on the correction is not
// fixed by one more patch, and the refusal counts and locks nothing, so the
// redesign is reported in the same step.
func TestAFixTakesOneCorrectionThenARedesign(t *testing.T) {
	r, c1, c2 := corrected(t, "local")
	first := entry(t, r.ledger(), 1, "fp-1")
	if _, ok := first["lands_on"]; ok {
		t.Errorf("the first finding lands on %v, and no fix came before it", first["lands_on"])
	}
	wantFields(t, "the correction", entry(t, r.ledger(), 2, "fp-2"), map[string]any{"lands_on": landing(c1, "fp-1")})

	findings := []any{finding("fp-3", "RED")}
	c3 := r.commit("a.go", 3)
	for name, e := range map[string]obj{
		"a plain fix":           fixedBy("fp-3", c3),
		"a plain local fix":     with(fixedBy("fp-3", c3), obj{"decision": "escalate", "escalation": "local-fix"}),
		"a plain unfixed":       notFixed("fp-3", "unfixed"),
		"a carried, none tried": notFixed("fp-3", "carried"),
		"an unfixed redesign":   redesigned(notFixed("fp-3", "unfixed")),
	} {
		wantFailure(t, name, r.recordPass(findings, []any{e}), refusedReport(needsRedesign(c2)))
	}
	r.wantViolations()
	r.mustRecordPass(findings, []any{redesigned(fixedBy("fp-3", c3))})
	wantFields(t, "the redesign", entry(t, r.ledger(), 3, "fp-3"),
		map[string]any{"redesign": true, "outcome": "fixed", "commit": c3, "lands_on": landing(c2, "fp-2")})
	wantFields(t, "the phase after a redesign", r.status(), map[string]any{"next": "review"})
}

// A redesign that fails leaves its finding standing: carried before the pull
// request, asked on it. The phase is neither stalled nor clean, and the
// outcome of the other phase is refused.
func TestAFailedRedesignIsCarriedLocallyAndAskedOnThePullRequest(t *testing.T) {
	for phase, c := range map[string]struct{ outcome, other string }{"local": {"carried", "asked"}, "pr": {"asked", "carried"}} {
		t.Run(phase, func(t *testing.T) {
			r, _, _ := corrected(t, phase)
			findings := []any{finding("f00000000003", "RED")}
			wantFailure(t, "the other phase's outcome", r.recordIn(phase, findings, []any{redesigned(notFixed("f00000000003", c.other))}),
				refusedReport("f00000000003: fix/None cannot end "+c.other))
			out := mustHold(t, r.recordIn(phase, findings, []any{redesigned(notFixed("f00000000003", c.outcome))}))
			wantFields(t, "the phase", out, map[string]any{"next": c.outcome, "standing": []any{"f00000000003"}, c.outcome: []any{"f00000000003"}})
		})
	}
}

// Nothing more is tried on a redesign: a finding worth fixing that lands on
// one is handed on, and one that is not worth fixing is still dismissed.
func TestAFindingThatLandsOnARedesignIsHandedOn(t *testing.T) {
	r, _, _ := corrected(t, "local")
	c3 := r.commit("a.go", 3)
	r.mustRecordPass([]any{finding("fp-3", "RED")}, []any{redesigned(fixedBy("fp-3", c3))})
	r.mustBegin("pass")
	findings := []any{finding("fp-4", "RED"), finding("fp-5", "AMBER")}
	c4 := r.commit("a.go", 4)
	wantFailure(t, "a fix of a redesign", r.recordPass(findings, []any{redesigned(fixedBy("fp-4", c4)), dismissal("fp-5")}),
		refusedReport("fp-4: lands on "+c3[:12]+", in a chain already redesigned: no further fix is tried on it, and it ends carried"))
	r.git("reset", "--quiet", "--hard", c3)
	r.mustRecordPass(findings, []any{notFixed("fp-4", "carried"), dismissal("fp-5")})
	wantFields(t, "the dismissal", entry(t, r.ledger(), 4, "fp-5"), map[string]any{"outcome": "dismissed", "lands_on": landing(c3, "fp-3")})
	wantFields(t, "the phase", r.status(), map[string]any{"next": "check", "carried": []any{"fp-4"}})
}

// Carried is no way past a fix that has not been tried: a finding on no fix's
// lines, or on a fix not yet corrected, ends fixed or unfixed.
func TestOnlyARedesignsFindingIsCarried(t *testing.T) {
	r := newRepo(t)
	const early = ": carried, and no redesign is due: only a finding whose redesign failed, or that lands on one, is handed on"
	r.mustBegin("pass")
	wantFailure(t, "a first finding carried", r.recordPass([]any{finding("fp-1", "RED")}, []any{notFixed("fp-1", "carried")}),
		refusedReport("fp-1"+early))
	sha := r.commit("a.go", 1)
	r.mustRecordPass([]any{finding("fp-1", "RED")}, []any{fixedBy("fp-1", sha)})
	r.mustBegin("pass")
	wantFailure(t, "a finding on a first fix carried", r.recordPass([]any{finding("fp-2", "RED")}, []any{notFixed("fp-2", "carried")}),
		refusedReport("fp-2"+early))
}

// A finding with no lines lands on nothing, so it takes a plain fix however
// often the code was corrected.
func TestAFindingWithNoLinesTakesAPlainFix(t *testing.T) {
	r, _, _ := corrected(t, "local")
	sha := r.commit("a.go", 3)
	r.mustRecordPass([]any{with(finding("fp-3", "RED"), obj{"start_line": nil})}, []any{fixedBy("fp-3", sha)})
	if v, ok := entry(t, r.ledger(), 3, "fp-3")["lands_on"]; ok {
		t.Errorf("a finding with no lines lands on %v", v)
	}
}

// A ledger that holds no attribution loads, and the report of a finding on one
// of its fixes records with no redesign: nothing says the fix was a correction.
func TestALedgerWithNoAttributionStillRecords(t *testing.T) {
	r, _, _ := corrected(t, "local")
	r.editLedger(func(ledger map[string]any) {
		for _, e := range ledger["entries"].([]any) {
			delete(e.(map[string]any), "lands_on")
		}
	})
	sha := r.commit("a.go", 3)
	r.mustRecordPass([]any{finding("fp-3", "RED")}, []any{fixedBy("fp-3", sha)})
}

// The landing the pass's review recorded is the one the report is held to.
func TestAPassIsHeldToTheLandingItsReviewRecorded(t *testing.T) {
	r, _, c2 := corrected(t, "local")
	r.editLedger(func(ledger map[string]any) {
		open := ledger["open"].(map[string]any)
		open["reviewed"] = obj{"head": c2, "at": "2026-01-01T00:00:00Z", "available": true, "already_reviewed": false,
			"cost_usd": 0, "scope": "", "lands_on": obj{"fp-3": landing(c2, "fp-2")}}
	})
	wantFailure(t, "a plain unfixed", r.recordPass([]any{with(finding("fp-3", "RED"), obj{"start_line": nil})},
		[]any{notFixed("fp-3", "unfixed")}), refusedReport(needsRedesign(c2)))
}

// An overturned dismissal is worth fixing after all, so what it lands on
// decides its fix as it would have in its pass.
func TestAnOverturnedDismissalOnACorrectionIsRedesigned(t *testing.T) {
	open := func(t *testing.T) (*repo, string) {
		r, _, c2 := corrected(t, "local")
		r.mustRecordPass([]any{finding("fp-3", "RED")}, []any{dismissal("fp-3")})
		r.mustBegin("check")
		return r, c2
	}
	verdicts := []any{overturned("fp-3")}

	r, c2 := open(t)
	sha := r.commit("a.go", 3)
	fix := obj{"fingerprint": "fp-3", "outcome": "fixed", "commit": sha, "test": "TestIt"}
	wantFailure(t, "a plain fix", r.recordCheck(verdicts, []any{fix}), refusedReport(needsRedesign(c2)))
	mustHold(t, r.recordCheck(verdicts, []any{redesigned(fix)}))
	wantFields(t, "the redesign", entry(t, r.ledger(), 3, "fp-3"), map[string]any{"outcome": "fixed", "redesign": true})

	r, _ = open(t)
	out := mustHold(t, r.recordCheck(verdicts, []any{obj{"fingerprint": "fp-3", "outcome": "carried", "redesign": true}}))
	wantFields(t, "the phase", out, map[string]any{"next": "carried", "standing": []any{"fp-3"}})
}

// carryIn hands the pr phase findings fps, which the review of the branch left
// open with their chain redesigned once.
func (r *repo) carryIn(chain string, fps ...string) {
	r.t.Helper()
	r.push()
	var open []reviewloop.OpenFinding
	for _, fp := range fps {
		open = append(open, reviewloop.OpenFinding{Fingerprint: fp, Outcome: reviewloop.OpenCarried, Redesigned: chain})
	}
	if err := reviewloop.CarryIn(r.dir, "feat", open); err != nil {
		r.t.Fatal(err)
	}
}

// A carried finding gets one more redesign on the pull request and then its
// owner is asked. The pr phase's ledger alone says it was redesigned, since a clone
// holds no ledger of the review that did it.
func TestACarriedFindingGetsOneMoreRedesignThenIsAsked(t *testing.T) {
	const due = ": was carried here after a redesign: one more redesign fixes it (redesign: true), and it ends asked when the redesign fails"
	const chain = "aaaaaaaaaaaa"
	machine := newRepo(t)
	machine.carryIn(chain, "f00000000001", "f00000000002", "f00000000003")
	r := machine.clone()
	r.beginIn("pr")
	sha := r.commit("a.go", 1)
	both := []any{finding("f00000000001", "RED"), finding("f00000000002", "RED")}
	wantFailure(t, "plain fixes", r.recordIn("pr", both, []any{fixedBy("f00000000001", sha), notFixed("f00000000002", "asked")}),
		refusedReport("f00000000001"+due, "f00000000002"+due))
	mustHold(t, r.recordIn("pr", both, []any{redesigned(fixedBy("f00000000001", sha)), redesigned(fixedBy("f00000000002", sha))}))

	r.beginIn("pr")
	late := []any{finding("f00000000003", "RED"), finding("f00000000004", "RED")}
	wantFailure(t, "a second redesign", r.recordIn("pr", late, []any{redesigned(notFixed("f00000000003", "unfixed")), notFixed("f00000000004", "asked")}),
		refusedReport("f00000000003: was carried here, and its chain was redesigned again: no further fix is tried on it, and it ends asked"))
	out := mustHold(t, r.recordIn("pr", late, []any{notFixed("f00000000003", "asked"), notFixed("f00000000004", "asked")}))
	wantFields(t, "the phase", out, map[string]any{"asked": []any{"f00000000003", "f00000000004"}})
}

// A redesign that fails here is the last: nothing landed, and the chain still
// takes no other.
func TestACarriedFindingWhoseSecondRedesignFailsIsAsked(t *testing.T) {
	const chain = "aaaaaaaaaaaa"
	r := newRepo(t)
	r.carryIn(chain, "f00000000001")
	r.beginIn("pr")
	out := mustHold(t, r.recordIn("pr", []any{finding("f00000000001", "RED")}, []any{redesigned(notFixed("f00000000001", "asked"))}))
	wantFields(t, "the phase", out, map[string]any{"next": "asked", "standing": []any{"f00000000001"}})
	last := out["chains"].([]any)[0].(map[string]any)
	wantFields(t, "the chain", last, map[string]any{"next_fix": "asked"})
}

// A dismissal of a carried finding the check overturns takes the same redesign.
func TestAnOverturnedDismissalOfACarriedFindingIsRedesigned(t *testing.T) {
	r := newRepo(t)
	r.carryIn("aaaaaaaaaaaa", "fp-1")
	r.beginIn("pr")
	mustHold(t, r.recordIn("pr", []any{finding("fp-1", "RED")}, []any{dismissal("fp-1")}))
	if res := r.begin(reviewloop.BeginOptions{Phase: "pr", Step: "check"}); res.code != 0 {
		t.Fatal(res.stderr)
	}
	sha := r.commit("a.go", 1)
	r.push()
	check := func(e obj) result {
		return r.record(RecordOptions{Phase: "pr", Verdicts: r.doc("verdicts.json", obj{"verdicts": []any{overturned("fp-1")}}),
			Report: r.doc("report.json", obj{"entries": []any{e}})})
	}
	fix := obj{"fingerprint": "fp-1", "outcome": "fixed", "commit": sha}
	if res := check(fix); res.code != 1 || !strings.Contains(res.stderr, "one more redesign fixes it") {
		t.Errorf("a plain fix was not refused: %d\n%s", res.code, res.stderr)
	}
	mustHold(t, check(redesigned(fix)))
}
