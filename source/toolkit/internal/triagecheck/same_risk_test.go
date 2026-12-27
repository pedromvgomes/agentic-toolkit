package triagecheck

import (
	"strings"
	"testing"

	"github.com/pedromvgomes/agentic-toolkit/internal/ledgerdoc"
)

const decideAgain = "; decide it as if nothing had been accepted, and record this step again"

// sameRisk dismisses fp as the risk of the accepted finding same, on evidence.
func sameRisk(fp, same string, evidence ...string) obj {
	return obj{"fingerprint": fp, "decision": "dismiss", "outcome": "dismissed", "same_as": same,
		"evidence": evidence, "reason": "the same unpinned node", "harm": "security"}
}

// at is a finding of severity on line of doc.md.
func at(fp, severity string, line int) obj {
	return with(finding(fp, severity), obj{"path": "doc.md", "start_line": line, "failure_scenario": "a job runs another node"})
}

// acceptedOnce is a phase whose first pass accepted fp-1 on line 2 of doc.md, which
// held was, with its second pass open once doc.md holds now.
func acceptedOnce(t *testing.T, was, now string) *repo {
	t.Helper()
	r := newRepo(t)
	r.commitFile("doc.md", was)
	r.mustBegin("pass")
	r.accept("fp-1")
	sha := r.commitFile("doc.md", now)
	r.mustRecordPass([]any{at("fp-1", "AMBER", 2), at("fp-0", "RED", 1)},
		[]any{acceptance("fp-1", "none"), fixedBy("fp-0", sha)})
	r.mustBegin("pass")
	return r
}

const unpinned = "title\nnode is unpinned\nend\n"

// A review names one risk under another category or quote and so another
// fingerprint. The owner's acceptance settles it while the code is what it was, for
// the same fingerprint too, in every later pass and wherever other lines pushed it.
// It stays the owner's of the one finding they accepted.
func TestAnAcceptanceSettlesTheSameRiskInEveryLaterPass(t *testing.T) {
	r := acceptedOnce(t, unpinned, "title\nadded\nadded\nnode is unpinned\nend\n")
	found := ledgerdoc.AsList(r.status()["accepted_findings"])
	if len(found) != 1 {
		t.Fatalf("status hands the triager %v, not the accepted finding", found)
	}
	began := r.ledger()["steps"].([]any)[0].(map[string]any)["head_before"]
	wantFields(t, "the accepted finding", found[0].(map[string]any), map[string]any{"fingerprint": "fp-1",
		"failure_scenario": "a job runs another node", "accepted_head": began})

	sha := r.commit("a.go", 3)
	r.mustRecordPass([]any{at("fp-2", "AMBER", 4), at("fp-1", "AMBER", 4), finding("fp-3", "RED")},
		[]any{sameRisk("fp-2", "fp-1", "doc.md:4"), sameRisk("fp-1", "fp-1", "doc.md:4"), fixedBy("fp-3", sha)})
	wantFields(t, "the match", entry(t, r.ledger(), 2, "fp-2"), map[string]any{"outcome": "dismissed", "same_as": "fp-1",
		"accepted_by": nil, "acceptance": nil, "risk": nil, "tracked": nil})
	r.mustBegin("pass")
	// The review read another head, so its line is another's here.
	r.mustRecordPass([]any{at("fp-4", "AMBER", 2)}, []any{sameRisk("fp-4", "fp-1", "doc.md:4")})
	wantFields(t, "the phase", r.status(), map[string]any{"next": "check", "dismissals_unchecked": 3.0,
		"accepted": []any{map[string]any{"fingerprint": "fp-1", "tracked": "none"}}})
	r.mustBegin("check")
	agree := func(fp string) obj { return obj{"fingerprint": fp, "verdict": "agree"} }
	mustHold(t, r.recordCheck([]any{agree("fp-1"), agree("fp-2"), agree("fp-4")}, []any{}))
	wantFields(t, "the checked phase", r.status(), map[string]any{"next": "clean"})
}

// What the owner did not accept is not settled by what they did: code that changed
// since, a finding elsewhere or more severe, and one matched to a finding they never
// accepted. No refusal asks the owner, notes a claim against them or holds the
// finding to another decision.
func TestAnAcceptanceIsNotStretchedToAnotherRisk(t *testing.T) {
	const changed = "and the evidence cites code that changed since the review of the finding the owner accepted"
	const elsewhere = "and the two are not in one file that the evidence cites"
	const notTheirs = "which the owner did not accept in an earlier pass, or which no longer stands accepted"
	const region = "title\none\ntwo\nthree\nend\n"
	for name, c := range map[string]struct {
		was, now string
		finding  obj
		match    obj
		why      string
	}{
		"changed code":        {unpinned, "title\nnode and npm are unpinned\nend\n", at("fp-2", "AMBER", 2), sameRisk("fp-2", "fp-1", "doc.md:2"), changed},
		"an inner line":       {region, "title\none\n2\nthree\nend\n", at("fp-2", "AMBER", 2), sameRisk("fp-2", "fp-1", "doc.md:2-4"), changed},
		"a line taken out":    {region, "title\none\nthree\nend\n", at("fp-2", "AMBER", 2), sameRisk("fp-2", "fp-1", "doc.md:2-3"), changed},
		"a copy added since":  {unpinned, unpinned + "node is unpinned\n", at("fp-2", "AMBER", 4), sameRisk("fp-2", "fp-1", "doc.md:4"), changed},
		"one of two cites":    {unpinned, unpinned + "more\n", at("fp-2", "AMBER", 2), sameRisk("fp-2", "fp-1", "doc.md:2", "doc.md:4"), changed},
		"another file":        {unpinned, unpinned + "more\n", finding("fp-2", "AMBER"), sameRisk("fp-2", "fp-1", "a.go:3"), elsewhere},
		"evidence elsewhere":  {unpinned, unpinned + "more\n", at("fp-2", "AMBER", 2), sameRisk("fp-2", "fp-1", "a.go:3"), elsewhere},
		"more severe":         {unpinned, unpinned + "more\n", at("fp-2", "RED", 2), sameRisk("fp-2", "fp-1", "doc.md:2"), "which the owner accepted at a lower severity"},
		"a fixed finding":     {unpinned, unpinned + "more\n", at("fp-2", "AMBER", 2), sameRisk("fp-2", "fp-0", "doc.md:2"), notTheirs},
		"an unknown finding":  {unpinned, unpinned + "more\n", at("fp-2", "AMBER", 2), sameRisk("fp-2", "fp-9", "doc.md:2"), notTheirs},
		"one of its own pass": {unpinned, unpinned + "more\n", at("fp-2", "AMBER", 2), sameRisk("fp-2", "fp-2", "doc.md:2"), notTheirs},
	} {
		t.Run(name, func(t *testing.T) {
			r := acceptedOnce(t, c.was, c.now)
			res := r.recordPass([]any{c.finding}, []any{c.match})
			wantFailure(t, name, res, refusedReport("fp-2: dismissed as the same risk as '"+c.match["same_as"].(string)+"', "+c.why+decideAgain))
			r.mustRecordPass([]any{c.finding}, []any{dismissal("fp-2")})
		})
	}
}

// The owner reads a finding as its review reported it and accepts once other fixes of
// the pass have landed, so code those fixes changed is not code they accepted.
func TestAFixLandedBeforeTheAcceptanceIsNotAccepted(t *testing.T) {
	r := newRepo(t)
	r.commitFile("doc.md", unpinned)
	r.mustBegin("pass")
	sha := r.commitFile("doc.md", "title\nnode is unpinned and reads the token\nend\n")
	r.accept("fp-1")
	r.mustRecordPass([]any{at("fp-1", "AMBER", 2), at("fp-0", "RED", 1)},
		[]any{acceptance("fp-1", "none"), fixedBy("fp-0", sha)})
	r.mustBegin("pass")
	res := r.recordPass([]any{at("fp-2", "AMBER", 2)}, []any{sameRisk("fp-2", "fp-1", "doc.md:2")})
	wantFailure(t, "a match to code a fix of the accepting pass changed", res, refusedReport(
		"fp-2: dismissed as the same risk as 'fp-1', and the evidence cites code that changed since the review of the finding the owner accepted"+decideAgain))
}

// A match rests on what the owner accepted, never on another match, and on nothing
// once a later pass decided the accepted finding otherwise.
func TestAMatchRestsOnTheOwnersOwnAcceptance(t *testing.T) {
	r := acceptedOnce(t, unpinned, unpinned+"more\n")
	sha := r.commit("a.go", 3)
	found := []any{at("fp-2", "AMBER", 2), at("fp-1", "AMBER", 2), finding("fp-3", "RED")}
	wantFailure(t, "a match beside a decision that withdraws the acceptance",
		r.recordPass(found, []any{sameRisk("fp-2", "fp-1", "doc.md:2"), dismissal("fp-1"), fixedBy("fp-3", sha)}),
		refusedReport("fp-2: dismissed as the same risk as 'fp-1', which this pass decides otherwise"+decideAgain))
	r.mustRecordPass(found, []any{sameRisk("fp-2", "fp-1", "doc.md:2"), sameRisk("fp-1", "fp-1", "doc.md:2"), fixedBy("fp-3", sha)})
	r.mustBegin("pass")
	res := r.recordPass([]any{at("fp-4", "AMBER", 2)}, []any{sameRisk("fp-4", "fp-2", "doc.md:2")})
	if res.code != 1 || !strings.Contains(res.stderr, "did not accept in an earlier pass") {
		t.Errorf("a match to a match was not refused: %s", res.stderr)
	}
	sha = r.commit("a.go", 4)
	r.mustRecordPass([]any{at("fp-1", "AMBER", 2), finding("fp-5", "RED")}, []any{dismissal("fp-1"), fixedBy("fp-5", sha)})
	r.mustBegin("pass")
	for _, same := range []string{"fp-1", "fp-2"} {
		res := r.recordPass([]any{at("fp-4", "AMBER", 2)}, []any{sameRisk("fp-4", same, "doc.md:2")})
		if res.code != 1 || !strings.Contains(res.stderr, "did not accept in an earlier pass") {
			t.Errorf("a match to %s was not refused: %s", same, res.stderr)
		}
	}
}

// A match the check could not settle is the owner's even where a redesign is due: no
// fix was tried, so none is claimed and the chain keeps its redesign.
func TestAnUnsettledMatchClaimsNoRedesign(t *testing.T) {
	r, _, c2 := corrected(t, "local")
	r.accept("fp-0")
	sha := r.commitFile("doc.md", "title\n")
	r.mustRecordPass([]any{finding("fp-0", "RED"), at("fp-5", "RED", 1)}, []any{acceptance("fp-0", "none"), fixedBy("fp-5", sha)})
	r.mustBegin("pass")
	r.mustRecordPass([]any{finding("fp-3", "RED")}, []any{sameRisk("fp-3", "fp-0", "a.go:3")})
	r.mustBegin("check")
	left := obj{"fingerprint": "fp-3", "outcome": "unfixed"}
	wantFailure(t, "a failed redesign left unfixed", r.recordCheck([]any{overturned("fp-3")}, []any{redesigned(left)}), refusedReport(needsRedesign(c2)))
	out := mustHold(t, r.recordCheck([]any{overturned("fp-3")}, []any{left}))
	wantFields(t, "the phase", out, map[string]any{"next": "stalled", "standing": []any{"fp-3"}})
	if e := entry(t, r.ledger(), 4, "fp-3"); e["redesign"] != nil {
		t.Errorf("the match records a redesign that never ran: %v", e)
	}
}

// The check cannot agree with a match once a later pass withdrew what it rests on,
// and a rejected report that agreed holds nobody to it.
func TestTheCheckAgreesOnlyWithAMatchThatStillRestsOnAnAcceptance(t *testing.T) {
	r := acceptedOnce(t, unpinned, unpinned+"more\n")
	sha := r.commit("a.go", 3)
	r.mustRecordPass([]any{at("fp-2", "AMBER", 2), finding("fp-3", "RED")}, []any{sameRisk("fp-2", "fp-1", "doc.md:2"), fixedBy("fp-3", sha)})
	r.mustBegin("pass")
	r.mustRecordPass([]any{at("fp-1", "AMBER", 2)}, []any{dismissal("fp-1")})
	r.mustBegin("check")
	agree := func(fp string) obj { return obj{"fingerprint": fp, "verdict": "agree"} }
	const gone = "fp-2: agreed as the same risk as 'fp-1', which no longer stands accepted; overturn it and record this step again"
	both := []any{agree("fp-1"), agree("fp-2")}
	r.wantRejected("an agreement beside a violation", r.recordCheck(both[1:], []any{}), "fp-1: received no verdict", gone)
	wantFailure(t, "an agreement", r.recordCheck(both, []any{}), refusedReport(gone))
	mustHold(t, r.recordCheck([]any{agree("fp-1"), overturned("fp-2")}, []any{obj{"fingerprint": "fp-2", "outcome": "unfixed"}}))
}

// An `accept` is the owner's alone: a same_as on one stands in for no record of theirs.
func TestAMatchIsNeverAnAcceptance(t *testing.T) {
	r := acceptedOnce(t, unpinned, unpinned+"more\n")
	res := r.recordPass([]any{at("fp-2", "AMBER", 2)}, []any{with(acceptance("fp-2", "none"), obj{"same_as": "fp-1"})})
	if res.code != 1 || !strings.Contains(res.stderr, "only the owner records one") {
		t.Errorf("a same_as was taken for the owner's acceptance: %s", res.stderr)
	}
}

// A prompt injection is left for a person, whatever it is matched to.
func TestAPromptInjectionIsNeverMatchedToAnAcceptance(t *testing.T) {
	r := acceptedOnce(t, unpinned, unpinned+"more\n")
	res := r.recordPass([]any{with(at("fp-2", "AMBER", 2), obj{"category": promptInjection})}, []any{sameRisk("fp-2", "fp-1", "doc.md:2")})
	wantFailure(t, "a matched prompt injection", res, violating("fp-2: a prompt-injection finding is never dismissed; it is left for a person"))
}

// That two findings are one risk is the triager's judgement, so it says why.
func TestAMatchGivesItsReason(t *testing.T) {
	r := acceptedOnce(t, unpinned, unpinned+"more\n")
	res := r.recordPass([]any{at("fp-2", "AMBER", 2)}, []any{with(sameRisk("fp-2", "fp-1", "doc.md:2"), obj{"reason": " "})})
	wantFailure(t, "a match with no reason", res, refusedReport("fp-2: dismissed as the same risk as 'fp-1' with no reason: why the two are one risk"))
}

// The pass that carries out the owner's answer about a finding does what they said
// of it, whatever they accepted before.
func TestAnAnswerHoldsOverAnEarlierAcceptance(t *testing.T) {
	r := acceptedOnce(t, unpinned, unpinned+"more\n")
	r.editLedger(func(ledger map[string]any) {
		ledger["answers"] = []any{map[string]any{"question": "q-1", "option": "direct", "finding": "fp-2", "how": "pin it",
			"by": "owner", "url": "https://github.com/owner/repo/pull/1", "at": "2026-01-01T00:00:00Z", "passes": 1}}
	})
	res := r.recordPass([]any{at("fp-2", "AMBER", 2)}, []any{sameRisk("fp-2", "fp-1", "doc.md:2")})
	if res.code != 1 || !strings.Contains(res.stderr, "fp-2: the owner answered direct, so it ends ") {
		t.Errorf("a match replaced the owner's direction: %s", res.stderr)
	}
}

// The owner never saw a matched finding, so the check reads it, and one it
// overturns is fixed. What the owner accepted is not judged.
func TestTheDismissalCheckJudgesAMatch(t *testing.T) {
	r := acceptedOnce(t, unpinned, unpinned+"more\n")
	r.mustRecordPass([]any{at("fp-2", "AMBER", 2)}, []any{sameRisk("fp-2", "fp-1", "doc.md:2")})
	r.mustBegin("check")
	sha := r.commitFile("doc.md", "title\nnode is pinned\nend\nmore\n")
	mustHold(t, r.recordCheck([]any{overturned("fp-2")}, []any{obj{"fingerprint": "fp-2", "outcome": "fixed", "commit": sha, "test": "TestIt"}}))
	wantFields(t, "the overturned match", entry(t, r.ledger(), 2, "fp-2"), map[string]any{"outcome": "fixed", "dismissal_check": "overturn"})
	wantFields(t, "the owner's acceptance", entry(t, r.ledger(), 1, "fp-1"), map[string]any{"outcome": "accepted", "dismissal_check": nil})
	wantFields(t, "the phase", r.status(), map[string]any{"next": "review"})
}

// A dismissal does not outlive the owner's own acceptance of its finding, so no check
// can overturn it into a fix of code they decided to leave.
func TestADismissalTheOwnerLaterAcceptedIsSuperseded(t *testing.T) {
	for name, dismissed := range map[string]obj{"a match": sameRisk("fp-2", "fp-1", "doc.md:2"), "any other": dismissal("fp-2")} {
		t.Run(name, func(t *testing.T) {
			r := acceptedOnce(t, unpinned, unpinned+"more\n")
			sha := r.commit("a.go", 3)
			r.mustRecordPass([]any{at("fp-2", "AMBER", 2), finding("fp-3", "RED")}, []any{dismissed, fixedBy("fp-3", sha)})
			r.mustBegin("pass")
			r.accept("fp-2")
			r.mustRecordPass([]any{at("fp-2", "RED", 2)}, []any{acceptance("fp-2", "none")})
			wantFields(t, "the dismissal", entry(t, r.ledger(), 2, "fp-2"), map[string]any{"dismissal_check": "superseded"})
			wantFields(t, "the phase", r.status(), map[string]any{"next": "clean"})
		})
	}
}

// A same_as grounds a dismissal and nothing else: beside another decision it neither
// reaches the ledger nor frees the finding to be dismissed once the report is rejected.
func TestASameAsBesideAnotherDecisionChangesNothing(t *testing.T) {
	r := acceptedOnce(t, unpinned, unpinned+"more\n")
	found := []any{at("fp-2", "AMBER", 2), finding("fp-3", "AMBER")}
	fix := with(fixedBy("fp-2", r.commitFile("doc.md", "title\nnode is pinned\nend\nmore\n")), obj{"same_as": "fp-1"})
	res := r.recordPass(found, []any{fix, with(dismissal("fp-3"), obj{"evidence": []string{"a.go:999"}})})
	if res.code != 1 || !strings.Contains(res.stderr, "contradicts git") {
		t.Fatalf("the report was not rejected for its evidence: %s", res.stderr)
	}
	res = r.recordPass(found, []any{dismissal("fp-2"), dismissal("fp-3")})
	if res.code != 1 || !strings.Contains(res.stderr, "fp-2: dismissed, and a rejected report decided it otherwise") {
		t.Fatalf("a finding held worth fixing was dismissed: %s", res.stderr)
	}
	r.mustRecordPass(found, []any{fix, dismissal("fp-3")})
	if got, ok := entry(t, r.ledger(), 2, "fp-2")["same_as"]; ok {
		t.Errorf("a fix was recorded as the same risk as %v", got)
	}
}

// A match rests on the owner's record and not on the threat model, so it may cite
// that file where the change wrote it: the accepted risk can be in the document.
func TestAMatchMayCiteAThreatModelTheChangeWrote(t *testing.T) {
	r := newRepo(t)
	base := r.head()
	r.commitFile(threatModel, unpinned)
	on := func(fp string) obj { return with(at(fp, "AMBER", 2), obj{"path": threatModel, "category": "security"}) }
	r.mustBegin("pass")
	r.accept("fp-1")
	sha := r.commit("a.go", 3)
	mustHold(t, r.recordReview(obj{"findings": []any{on("fp-1"), finding("fp-0", "RED")}, "origin_base": base},
		[]any{acceptance("fp-1", "none"), fixedBy("fp-0", sha)}))
	r.mustBegin("pass")
	res := r.recordPass([]any{on("fp-2")}, []any{without(sameRisk("fp-2", "", threatModel+":2"), "same_as")})
	if res.code != 1 || !strings.Contains(res.stderr, "on evidence the change itself wrote") {
		t.Errorf("the change's own threat model dismissed a finding: %s", res.stderr)
	}
	r.mustRecordPass([]any{on("fp-2")}, []any{sameRisk("fp-2", "fp-1", threatModel+":2")})
}
