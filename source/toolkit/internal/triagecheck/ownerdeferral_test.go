package triagecheck

import (
	"testing"

	"github.com/pedromvgomes/agentic-toolkit/internal/reviewloop"
)

const introducedRed = "fp-1: a RED finding the change introduced is never deferred; it is fixed. " +
	"Only a preexisting one may be, and a finding with no origin is introduced"

// answered applies the owner's answer about fp-1 to the local phase.
func (r *repo) answered(option string) {
	r.t.Helper()
	ledger, lost, err := reviewloop.Load(r.dir, "local")
	if err != nil || ledger == nil {
		r.t.Fatalf("the ledger did not load: %v %q", err, lost)
	}
	defer ledger.Release()
	if err := ledger.ApplyAnswer(reviewloop.Answer{Question: "fp-1.1", Option: option, Finding: "fp-1", How: "so",
		By: "owner", URL: "https://x/1", At: "2026-01-02T03:04:05Z"}); err != nil {
		r.t.Fatal(err)
	}
	if err := ledger.Save(); err != nil {
		r.t.Fatal(err)
	}
}

// openRed is a phase whose first pass left the introduced RED fp-1 unfixed and
// landed a fix of another finding, which it returns.
func openRed(t *testing.T) (*repo, string) {
	t.Helper()
	r := newRepo(t)
	r.withGH(ownerRepo, labelled("open", "agtk:deferred", "agtk:severity-red"))
	r.mustBegin("pass")
	patch := r.commit("a.go", 1)
	r.mustRecordPass([]any{finding("fp-1", "RED"), finding("fp-2", "RED")}, []any{notFixed("fp-1", "unfixed"), fixedBy("fp-2", patch)})
	return r, patch
}

// The pass that carries out the owner's deferral records it with its issue and
// needs no commit: what earlier passes landed stays. The Dismissal check is not asked about the owner's
// decision, and a later pass that reports the finding again keeps it.
func TestTheOwnersDeferralOfAnIntroducedRedIsRecordedAndNotChecked(t *testing.T) {
	r, landed := openRed(t)
	r.answered(reviewloop.AnswerDefer)
	red, deferred := []any{finding("fp-1", "RED")}, deferral("fp-1", "owner/repo#7")

	r.mustBegin("pass")
	r.mustRecordPass(red, []any{deferred})
	wantFields(t, "the step", lastStep(t, r.ledger()), map[string]any{"head_before": landed, "head_after": landed, "commits": []any{}})
	wantFields(t, "the entry", entry(t, r.ledger(), 2, "fp-1"), map[string]any{"outcome": "deferred", "issue": "owner/repo#7",
		"dismissal_check": nil, "owner_answer": map[string]any{"question": "fp-1.1", "by": "owner", "url": "https://x/1"}})
	wantFields(t, "after the deferral", r.status(), map[string]any{"next": "clean", "dismissals_unchecked": 0.0})

	r.commit("a.go", 2)

	r.mustBegin("pass")
	r.mustRecordPass(red, []any{deferred})
	wantFields(t, "after the finding is reported again", r.status(), map[string]any{"next": "clean", "dismissals_unchecked": 0.0})
}

func TestTheOwnersDeferralStillNamesAnOpenIssue(t *testing.T) {
	r, _ := openRed(t)
	r.answered(reviewloop.AnswerDefer)
	r.withGH(ownerRepo, `echo '{"state": "closed"}'; exit 0`)
	r.mustBegin("pass")
	wantFailure(t, "a closed issue", r.recordPass([]any{finding("fp-1", "RED")}, []any{deferral("fp-1", "owner/repo#7")}),
		refusedReport("fp-1: issue owner/repo#7 is closed, not open"))
}

// Only an answer that defers the finding, and that no later one replaced,
// permits it.
func TestAnIntroducedRedIsNotDeferredWithoutTheOwnersDeferral(t *testing.T) {
	red, deferred := []any{finding("fp-1", "RED")}, []any{deferral("fp-1", "owner/repo#7")}

	r, _ := openRed(t)
	r.answered(reviewloop.AnswerDefer)
	r.mustBegin("pass")
	wantFailure(t, "another finding", r.recordPass([]any{finding("fp-1", "RED"), finding("fp-3", "RED")},
		[]any{deferred[0], deferral("fp-3", "owner/repo#7")}), refusedReport("fp-3"+introducedRed[len("fp-1"):]))

	r, _ = openRed(t)
	r.answered(reviewloop.AnswerDefer)
	r.answered(reviewloop.AnswerDirect)
	r.mustBegin("pass")
	fix := r.commit("a.go", 2)
	r.mustRecordPass(red, []any{fixedBy("fp-1", fix)})
	r.mustBegin("pass")
	wantFailure(t, "a direction given since", r.recordPass(red, deferred), refusedReport(introducedRed))
}

// The Fixer's own deferral is a decision the check judges.
func TestAFixersDeferralGoesToTheDismissalCheck(t *testing.T) {
	r := newRepo(t)
	r.withGH(ownerRepo, labelled("open", "agtk:deferred", "agtk:severity-amber"))
	r.mustBegin("pass")
	r.mustRecordPass([]any{finding("fp-1", "AMBER")}, []any{deferral("fp-1", "owner/repo#7")})
	wantFields(t, "the phase", r.status(), map[string]any{"next": "check", "dismissals_unchecked": 1.0})
	if _, ok := entry(t, r.ledger(), 1, "fp-1")["owner_answer"]; ok {
		t.Error("a deferral nobody answered for is recorded as the owner's")
	}
}

// The pass after an answer is the one that carries it out, so its findings
// document names the finding though the review did not raise it again.
func TestAPassThatLeavesOutAnAnsweredFindingIsRefused(t *testing.T) {
	r, _ := openRed(t)
	r.answered(reviewloop.AnswerDefer)
	r.mustBegin("pass")
	wantFailure(t, "a pass without the answered finding", r.recordPass([]any{}, []any{}),
		refusedReport("fp-1: the owner answered defer, and the findings document leaves it out; this pass carries the answer out"))
}
