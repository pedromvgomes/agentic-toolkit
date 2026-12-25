package triagecheck

import (
	"testing"

	"github.com/pedromvgomes/agentic-toolkit/internal/reviewloop"
)

// A pass `loop run` reviewed holds its review, and records as any pass does:
// the recorded step keeps the review beside what the triage established.
func TestRecordTakesAPassThatHoldsItsReview(t *testing.T) {
	r := newRepo(t)
	var p reviewloop.Pass
	if res := r.run(func(o Options) (int, error) {
		var code int
		var err error
		p, code, err = reviewloop.OpenReview(o, "local", nil)
		return code, err
	}); res.code != 0 {
		t.Fatalf("the review's pass did not open (exit %d):\n%s", res.code, res.stderr)
	}
	if res := r.run(func(o Options) (int, error) {
		return reviewloop.RecordReview(o, "local", p, reviewloop.Reviewed{Head: p.Head, Available: true, CostUSD: 0.5})
	}); res.code != 0 {
		t.Fatalf("the review was not recorded (exit %d):\n%s", res.code, res.stderr)
	}
	sha := r.commit("a.go", 1)
	r.mustRecordPass([]any{finding("fp-1", "RED")}, []any{fixedBy("fp-1", sha)})
	steps, _ := r.ledger()["steps"].([]any)
	if len(steps) != 1 {
		t.Fatalf("the ledger holds %d steps, want 1", len(steps))
	}
	reviewed, _ := steps[0].(map[string]any)["reviewed"].(map[string]any)
	wantFields(t, "the recorded pass's review", reviewed, map[string]any{"head": p.Head, "available": true, "cost_usd": 0.5})
}

// A pass opened by begin holds no review, and records as it always has.
func TestRecordTakesAPassThatHoldsNoReview(t *testing.T) {
	r := newRepo(t)
	r.mustBegin("pass")
	r.mustRecordPass([]any{}, []any{})
	steps, _ := r.ledger()["steps"].([]any)
	if len(steps) != 1 {
		t.Fatalf("the ledger holds %d steps, want 1", len(steps))
	}
	if _, ok := steps[0].(map[string]any)["reviewed"]; ok {
		t.Errorf("a pass that ran no review through loop run records one: %v", steps[0])
	}
}

// reviewedPass opens a pass for a review and records the review with the
// fingerprints it reported.
func (r *repo) reviewedPass(fingerprints []string) {
	r.reviewedPassIn("local", fingerprints)
}

// reviewedPassIn is reviewedPass for the named phase.
func (r *repo) reviewedPassIn(phase string, fingerprints []string) {
	r.t.Helper()
	r.reviewedPassAt(phase, reviewloop.Reviewed{Fingerprints: fingerprints})
}

// reviewedPassAt opens a pass of phase and records rv as its review, reached at
// the pass's head.
func (r *repo) reviewedPassAt(phase string, rv reviewloop.Reviewed) {
	r.t.Helper()
	var p reviewloop.Pass
	if res := r.run(func(o Options) (int, error) {
		var code int
		var err error
		p, code, err = reviewloop.OpenReview(o, phase, nil)
		return code, err
	}); res.code != 0 {
		r.t.Fatalf("the review's pass did not open (exit %d):\n%s", res.code, res.stderr)
	}
	if res := r.run(func(o Options) (int, error) {
		rv.Head, rv.Available = p.Head, true
		return reviewloop.RecordReview(o, phase, p, rv)
	}); res.code != 0 {
		r.t.Fatalf("the review was not recorded (exit %d):\n%s", res.code, res.stderr)
	}
}

// A pass whose review reported findings cannot be recorded against a findings
// document that leaves one out, and the omission is a violation, not a form
// error: the pass would read as triaged with a finding undecided.
func TestRecordRefusesAPassAgainstFewerFindingsThanItsReviewReported(t *testing.T) {
	r := newRepo(t)
	r.reviewedPass([]string{"fp-1", "fp-2"})
	sha := r.commit("a.go", 1)
	wantFailure(t, "a smaller findings document", r.recordPass([]any{finding("fp-1", "RED")}, []any{fixedBy("fp-1", sha)}),
		violating("the findings document leaves out findings the pass's review reported: fp-2"))
}

// A findings document that holds every finding the review reported records,
// and so does one that holds more; a GREEN finding is no decision to make, so
// the review's list never names one.
func TestRecordTakesAPassAgainstEveryFindingItsReviewReported(t *testing.T) {
	r := newRepo(t)
	r.reviewedPass([]string{"fp-1"})
	sha := r.commit("a.go", 1)
	r.mustRecordPass([]any{finding("fp-1", "RED"), finding("fp-2", "AMBER"), finding("fp-3", "GREEN")},
		[]any{fixedBy("fp-1", sha), dismissal("fp-2")})
}

func TestRecordTakesAnEmptyFindingsDocumentWhenItsReviewReportedNone(t *testing.T) {
	r := newRepo(t)
	r.reviewedPass([]string{})
	r.mustRecordPass([]any{}, []any{})
}

// A pull request pass is handed the findings that have a thread, so a record
// against exactly those holds when the review's stored fingerprints are the
// threaded findings' alone.
func TestRecordTakesAPullRequestPassAgainstTheThreadedFindingsItsReviewReported(t *testing.T) {
	r := newRepo(t)
	r.push()
	r.reviewedPassIn("pr", []string{"fp-1"})
	sha := r.commit("a.go", 1)
	r.push()
	res := r.record(RecordOptions{
		Phase:    "pr",
		Findings: r.doc("review.json", obj{"findings": []any{finding("fp-1", "AMBER")}}),
		Report:   r.doc("report.json", obj{"entries": []any{fixedBy("fp-1", sha)}})})
	mustHold(t, res)
}

// The fingerprints a findings document leaves out are named in sorted order,
// whatever order the ledger holds the review's list in.
func TestRecordNamesTheFindingsItLeavesOutInSortedOrder(t *testing.T) {
	r := newRepo(t)
	r.reviewedPass([]string{"fp-a", "fp-b", "fp-c", "fp-d"})
	r.editLedger(func(ledger map[string]any) {
		open, _ := ledger["open"].(map[string]any)
		reviewed, _ := open["reviewed"].(map[string]any)
		reviewed["fingerprints"] = []any{"fp-c", "fp-a", "fp-d", "fp-b"}
	})
	sha := r.commit("a.go", 1)
	wantFailure(t, "a smaller findings document", r.recordPass([]any{finding("fp-b", "RED")}, []any{fixedBy("fp-b", sha)}),
		violating("the findings document leaves out findings the pass's review reported: fp-a, fp-c, fp-d"))
}
