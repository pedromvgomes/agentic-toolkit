package triagecheck

import (
	"slices"
	"strings"
	"testing"

	"github.com/pedromvgomes/agentic-toolkit/internal/ledgerdoc"
)

const askAgain = "; triage it again as if nothing had been accepted, and record this step again"

// sameRisk accepts fp as the risk of the finding same.
func sameRisk(fp, same string) obj {
	return obj{"fingerprint": fp, "decision": "accept", "outcome": "accepted", "same_as": same,
		"reason": "the same unpinned node"}
}

// at is a finding of severity on line of doc.md.
func at(fp, severity string, line int) obj {
	return with(finding(fp, severity), obj{"path": "doc.md", "start_line": line, "end_line": line})
}

// acceptedOnce is a phase whose first pass accepted fp-1 on line 2 of doc.md, with
// its second pass open once doc.md holds now.
func acceptedOnce(t *testing.T, now string) *repo {
	t.Helper()
	r := newRepo(t)
	r.commitFile("doc.md", "title\nnode is unpinned\nend\n")
	r.mustBegin("pass")
	r.accept("fp-1")
	sha := r.commitFile("doc.md", now)
	r.mustRecordPass([]any{at("fp-1", "AMBER", 2), at("fp-0", "RED", 1)},
		[]any{acceptance("fp-1", "none"), fixedBy("fp-0", sha)})
	r.mustBegin("pass")
	return r
}

// A review names one risk under another category or quote and so another
// fingerprint. The owner's acceptance holds for it while the accepted lines are
// what they were, wherever they moved to, and for the same fingerprint too.
func TestAnAcceptanceHoldsForTheSameRiskInALaterPass(t *testing.T) {
	r := acceptedOnce(t, "title\nadded\nadded\nnode is unpinned\nend\n")
	found := ledgerdoc.AsList(r.status()["accepted_findings"])
	if len(found) != 1 || found[0].(map[string]any)["fingerprint"] != "fp-1" {
		t.Errorf("status hands the triager %v, not the accepted finding", found)
	}
	r.mustRecordPass([]any{at("fp-2", "AMBER", 4), at("fp-1", "AMBER", 4)}, []any{sameRisk("fp-2", "fp-1"), sameRisk("fp-1", "fp-1")})
	first := entry(t, r.ledger(), 1, "fp-1")
	wantFields(t, "the matched entry", entry(t, r.ledger(), 2, "fp-2"), map[string]any{"same_as": "fp-1",
		"accepted_by": first["accepted_by"], "risk": first["risk"], "tracked": "none", "acceptance": first["acceptance"]})
	wantFields(t, "the phase", r.status(), map[string]any{"next": "check", "dismissals_unchecked": float64(2)})
	r.mustBegin("check")
	mustHold(t, r.recordCheck([]any{obj{"fingerprint": "fp-2", "verdict": "agree"}, obj{"fingerprint": "fp-1", "verdict": "agree"}}, []any{}))
	wantFields(t, "the checked phase", r.status(), map[string]any{"next": "clean"})
	if n := len(ledgerdoc.AsList(r.ledger()["acceptances"])); n != 1 {
		t.Errorf("a match left %d acceptances of the owner, want the 1 they made", n)
	}
}

// What the owner did not accept is not accepted for them: a finding elsewhere, on changed
// lines or more severe, and a match to one they never accepted themselves.
func TestAnAcceptanceIsNotStretchedToAnotherRisk(t *testing.T) {
	const same = "title\nnode is unpinned\nend\n"
	const lines = "and it is not shown to be within the lines the owner accepted, unchanged and standing once in the file"
	const notTheirs = "which the owner did not accept in an earlier pass, or which no longer stands accepted"
	for name, c := range map[string]struct {
		doc     string
		finding obj
		sameAs  string
		why     string
	}{
		"changed lines":      {"title\nnode and npm are unpinned\nend\n", at("fp-2", "AMBER", 2), "fp-1", lines},
		"a copy added since": {same + "node is unpinned\n", at("fp-2", "AMBER", 4), "fp-1", lines},
		"a wider range":      {same + "more\n", with(at("fp-2", "AMBER", 1), obj{"end_line": 3}), "fp-1", lines},
		"another line":       {same + "more\n", at("fp-2", "AMBER", 3), "fp-1", lines},
		"another file":       {same + "more\n", with(at("fp-2", "AMBER", 2), obj{"path": "a.go"}), "fp-1", lines},
		"no end given":       {same + "more\n", without(at("fp-2", "AMBER", 2), "end_line"), "fp-1", lines},
		"no line":            {same + "more\n", with(at("fp-2", "AMBER", 2), obj{"start_line": nil, "end_line": nil}), "fp-1", lines},
		"more severe":        {same + "more\n", at("fp-2", "RED", 2), "fp-1", "which the owner accepted at a lower severity"},
		"a fixed finding":    {same + "more\n", at("fp-2", "AMBER", 2), "fp-0", notTheirs},
		"an unknown one":     {same + "more\n", at("fp-2", "AMBER", 2), "fp-9", notTheirs},
		"one of this pass":   {same + "more\n", at("fp-2", "AMBER", 2), "fp-2", notTheirs},
	} {
		t.Run(name, func(t *testing.T) {
			r := acceptedOnce(t, c.doc)
			res := r.recordPass([]any{c.finding}, []any{sameRisk("fp-2", c.sameAs)})
			wantFailure(t, name, res, refusedAcceptanceReport("fp-2: accepted as the same risk as '"+c.sameAs+"', "+c.why+askAgain))
			r.accept("fp-2")
			r.mustRecordPass([]any{c.finding}, []any{acceptance("fp-2", "none")})
		})
	}
}

// A match rests on what the owner accepted, never on another match, and on
// nothing once a later pass decided the accepted finding otherwise.
func TestAMatchRestsOnTheOwnersOwnAcceptance(t *testing.T) {
	r := acceptedOnce(t, "title\nnode is unpinned\nend\nmore\n")
	sha := r.commit("a.go", 3)
	r.mustRecordPass([]any{at("fp-2", "AMBER", 2), at("fp-1", "AMBER", 2), finding("fp-3", "RED")},
		[]any{sameRisk("fp-2", "fp-1"), dismissal("fp-1"), fixedBy("fp-3", sha)})
	r.mustBegin("pass")
	for _, same := range []string{"fp-1", "fp-2"} {
		res := r.recordPass([]any{at("fp-4", "AMBER", 2)}, []any{sameRisk("fp-4", same)})
		if res.code != 1 || !strings.Contains(res.stderr, "did not accept in an earlier pass") {
			t.Errorf("a match to %s was not refused: %s", same, res.stderr)
		}
	}
}

// A prompt injection is left for a person, whatever it is matched to.
func TestAPromptInjectionIsNeverMatchedToAnAcceptance(t *testing.T) {
	r := acceptedOnce(t, "title\nnode is unpinned\nend\nmore\n")
	res := r.recordPass([]any{with(at("fp-2", "AMBER", 2), obj{"category": promptInjection})}, []any{sameRisk("fp-2", "fp-1")})
	if res.code == 0 {
		t.Error("a prompt injection was accepted as an accepted risk")
	}
	if got := r.ledger()["entries"].([]any); slices.ContainsFunc(got, func(e any) bool { return e.(map[string]any)["fingerprint"] == "fp-2" }) {
		t.Error("a refused match was recorded")
	}
}

// Text that already stood twice when the owner accepted one copy does not say
// which, even once the other copy is gone.
func TestAnAcceptedLineThatStoodTwiceMatchesNothing(t *testing.T) {
	r := newRepo(t)
	r.commitFile("doc.md", "title\nnode is unpinned\nend\nnode is unpinned\n")
	r.mustBegin("pass")
	r.accept("fp-1")
	sha := r.commitFile("doc.md", "title\nend\nnode is unpinned\n")
	r.mustRecordPass([]any{at("fp-1", "AMBER", 2), at("fp-0", "RED", 1)}, []any{acceptance("fp-1", "none"), fixedBy("fp-0", sha)})
	r.mustBegin("pass")
	res := r.recordPass([]any{at("fp-2", "AMBER", 3)}, []any{sameRisk("fp-2", "fp-1")})
	if res.code != 1 || !strings.Contains(res.stderr, "standing once in the file") {
		t.Errorf("a match to one of two copies was not refused: %s", res.stderr)
	}
}

// That two findings are one risk is the triager's judgement, so it says why.
func TestAMatchGivesItsReason(t *testing.T) {
	r := acceptedOnce(t, "title\nnode is unpinned\nend\nmore\n")
	res := r.recordPass([]any{at("fp-2", "AMBER", 2)}, []any{with(sameRisk("fp-2", "fp-1"), obj{"reason": " "})})
	wantFailure(t, "a match with no reason", res, refusedReport("fp-2: accepted as the same risk as 'fp-1' with no reason: why the two are one risk"))
}

// What the owner answered about a finding holds over a match to what they accepted
// before it, and not over an acceptance they made after it.
func TestAnAnswerHoldsOverAnEarlierAcceptance(t *testing.T) {
	for name, c := range map[string]struct {
		passes  int
		refused bool
	}{"answered after the acceptance": {1, true}, "answered before it": {0, false}} {
		t.Run(name, func(t *testing.T) {
			r := acceptedOnce(t, "title\nnode is unpinned\nend\nmore\n")
			r.editLedger(func(ledger map[string]any) {
				ledger["answers"] = []any{map[string]any{"question": "q-1", "option": "direct", "finding": "fp-2", "how": "pin it",
					"by": "owner", "url": "https://github.com/owner/repo/pull/1", "at": "2026-01-01T00:00:00Z", "passes": c.passes}}
			})
			findings, match := []any{at("fp-2", "AMBER", 2)}, []any{sameRisk("fp-2", "fp-1")}
			if !c.refused {
				r.mustRecordPass(findings, match)
				return
			}
			wantFailure(t, name, r.recordPass(findings, match),
				refusedAcceptanceReport("fp-2: accepted as the same risk as 'fp-1', and the owner has answered about it since"+askAgain))
			r.accept("fp-2")
			r.mustRecordPass(findings, []any{acceptance("fp-2", "none")})
		})
	}
}

// A finding over several lines is matched while every one of them is unchanged,
// and one that covers part of them is within them. An accepted finding that does
// not say where it ends matches nothing, since its other lines may have changed.
func TestAMatchReadsEveryAcceptedLine(t *testing.T) {
	const doc = "title\none\ntwo\nthree\nend\n"
	region := func(fp string, start, end int) obj { return with(at(fp, "AMBER", start), obj{"end_line": end}) }
	oneLine := func(fp string, line int) obj {
		f := at(fp, "AMBER", line)
		f["end_line"] = nil
		return f
	}
	for name, c := range map[string]struct {
		accepted, found obj
		doc             string
		held            bool
	}{
		"moved whole":              {region("fp-1", 2, 4), region("fp-2", 3, 5), "added\n" + doc, true},
		"part of them":             {region("fp-1", 2, 4), region("fp-2", 3, 3), doc + "more\n", true},
		"an inner line changed":    {region("fp-1", 2, 4), region("fp-2", 2, 4), "title\none\n2\nthree\nend\n", false},
		"a null end is one line":   {oneLine("fp-1", 2), oneLine("fp-2", 2), doc + "more\n", true},
		"an accepted end not said": {without(region("fp-1", 2, 4), "end_line"), region("fp-2", 2, 2), doc + "more\n", false},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRepo(t)
			r.commitFile("doc.md", doc)
			r.mustBegin("pass")
			r.accept("fp-1")
			sha := r.commitFile("doc.md", c.doc)
			r.mustRecordPass([]any{c.accepted, at("fp-0", "RED", 1)}, []any{acceptance("fp-1", "none"), fixedBy("fp-0", sha)})
			r.mustBegin("pass")
			res := r.recordPass([]any{c.found}, []any{sameRisk("fp-2", "fp-1")})
			if held := res.code == 0; held != c.held {
				t.Errorf("held is %v, want %v: %s", held, c.held, res.stderr)
			}
		})
	}
}

// The owner never saw a matched finding, so the check reads it, and one it
// overturns is fixed. What the owner accepted themselves is not judged.
func TestTheDismissalCheckJudgesAMatch(t *testing.T) {
	r := acceptedOnce(t, "title\nnode is unpinned\nend\nmore\n")
	r.mustRecordPass([]any{at("fp-2", "AMBER", 2)}, []any{sameRisk("fp-2", "fp-1")})
	r.mustBegin("check")
	sha := r.commitFile("doc.md", "title\nnode is pinned\nend\nmore\n")
	mustHold(t, r.recordCheck([]any{overturned("fp-2")}, []any{obj{"fingerprint": "fp-2", "outcome": "fixed", "commit": sha, "test": "TestIt"}}))
	wantFields(t, "the overturned match", entry(t, r.ledger(), 2, "fp-2"), map[string]any{"outcome": "fixed", "dismissal_check": "overturn"})
	wantFields(t, "the owner's acceptance", entry(t, r.ledger(), 1, "fp-1"), map[string]any{"outcome": "accepted", "dismissal_check": nil})
	wantFields(t, "the phase", r.status(), map[string]any{"next": "review"})
}

// A refused match is triaged again as if nothing had been accepted, so a report
// rejected for something else beside it does not keep it from being dismissed.
func TestARefusedMatchMayStillBeDismissed(t *testing.T) {
	r := acceptedOnce(t, "title\nnode and npm are unpinned\nend\n")
	found := []any{at("fp-2", "AMBER", 2), finding("fp-3", "RED")}
	sha := r.commit("a.go", 3)
	res := r.recordPass(found, []any{sameRisk("fp-2", "fp-1"), with(dismissal("fp-3"), obj{"evidence": []string{"a.go:999"}})})
	if res.code != 1 || !strings.Contains(res.stderr, "contradicts git") {
		t.Fatalf("the report was not rejected for its evidence: %s", res.stderr)
	}
	r.mustRecordPass(found, []any{dismissal("fp-2"), fixedBy("fp-3", sha)})
}
