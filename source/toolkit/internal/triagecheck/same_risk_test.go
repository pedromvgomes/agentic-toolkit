package triagecheck

import (
	"slices"
	"strings"
	"testing"

	"github.com/pedromvgomes/agentic-toolkit/internal/ledgerdoc"
)

const askAgain = "; ask the owner, and record this step again once they have accepted it"

// sameRisk accepts fp as the risk of the finding same.
func sameRisk(fp, same string) obj {
	return obj{"fingerprint": fp, "decision": "accept", "outcome": "accepted", "same_as": same}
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
	wantFields(t, "the phase", r.status(), map[string]any{"next": "clean"})
	if n := len(ledgerdoc.AsList(r.ledger()["acceptances"])); n != 1 {
		t.Errorf("a match left %d acceptances of the owner, want the 1 they made", n)
	}
}

// What the owner did not accept is put to them: a finding elsewhere, on changed
// lines or more severe, and a match to one they never accepted themselves.
func TestAnAcceptanceIsNotStretchedToAnotherRisk(t *testing.T) {
	const same = "title\nnode is unpinned\nend\n"
	const lines = "and it is not on the lines the owner accepted, or they have changed since"
	const notTheirs = "which the owner did not accept in an earlier pass, or which no longer stands accepted"
	for name, c := range map[string]struct {
		doc     string
		finding obj
		sameAs  string
		why     string
	}{
		"changed lines":    {"title\nnode and npm are unpinned\nend\n", at("fp-2", "AMBER", 2), "fp-1", lines},
		"another line":     {same + "more\n", at("fp-2", "AMBER", 3), "fp-1", lines},
		"another file":     {same + "more\n", with(at("fp-2", "AMBER", 2), obj{"path": "a.go"}), "fp-1", lines},
		"no line":          {same + "more\n", with(at("fp-2", "AMBER", 2), obj{"start_line": nil, "end_line": nil}), "fp-1", lines},
		"more severe":      {same + "more\n", at("fp-2", "RED", 2), "fp-1", "which the owner accepted at a lower severity"},
		"a fixed finding":  {same + "more\n", at("fp-2", "AMBER", 2), "fp-0", notTheirs},
		"an unknown one":   {same + "more\n", at("fp-2", "AMBER", 2), "fp-9", notTheirs},
		"one of this pass": {same + "more\n", at("fp-2", "AMBER", 2), "fp-2", notTheirs},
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
