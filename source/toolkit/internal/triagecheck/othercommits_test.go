package triagecheck

import (
	"strings"
	"testing"

	"github.com/pedromvgomes/agentic-toolkit/internal/reviewloop"
)

func other(sha any, reason string) obj { return obj{"commit": sha, "reason": reason} }

// recordPassWith and recordCheckWith record a step whose report also names
// other commits.
func (r *repo) recordPassWith(findings, entries []any, others any) result {
	r.t.Helper()
	return r.record(RecordOptions{
		Findings: r.doc("review.json", obj{"findings": findings}),
		Report:   r.doc("report.json", obj{"entries": entries, "other_commits": others})})
}

func (r *repo) recordCheckWith(verdicts, entries []any, others any) result {
	r.t.Helper()
	return r.record(RecordOptions{
		Verdicts: r.doc("verdicts.json", obj{"verdicts": verdicts}),
		Report:   r.doc("check-report.json", obj{"entries": entries, "other_commits": others})})
}

// A pass recorded with an uncommitted change that fixes no finding, such as
// the test that kills a surviving mutant, is refused; the change is committed,
// named with its reason and recorded, and the next pass reviews it.
func TestAChangeThatFixesNoFindingIsCommittedNamedAndRecorded(t *testing.T) {
	r := newRepo(t)
	r.mustBegin("pass")
	start := r.head()
	findings, entries := []any{finding("fp-1", "AMBER")}, []any{dismissal("fp-1")}
	body := strings.Repeat("kills the mutant\n", 10)
	r.writeFile("a.go", body)
	r.wantRejected("an uncommitted change", r.recordPass(findings, entries),
		"the worktree holds changes no commit accounts for: M a.go")
	sha := r.commitFile("a.go", body)
	mustHold(t, r.recordPassWith(findings, entries, []any{other(sha, "kills a surviving mutant")}))
	wantFields(t, "the step", lastStep(t, r.ledger()), map[string]any{"commits": []any{sha},
		"other_commits": []any{map[string]any{"commit": sha, "reason": "kills a surviving mutant"}}})
	wantFields(t, "the phase", r.status(), map[string]any{"next": "review", "base": start, "head": sha})
	r.wantNoLocks()
}

// At the cap no pass is left to review such a commit, so it is listed.
func TestAnOtherCommitAtTheCapIsUnreviewed(t *testing.T) {
	r := newRepo(t)
	if res := r.begin(reviewloop.BeginOptions{Max: 1}); res.code != 0 {
		t.Fatalf("begin exited %d:\n%s", res.code, res.stderr)
	}
	sha := r.commit("a.go", 1)
	mustHold(t, r.recordPassWith([]any{}, []any{}, []any{other(sha, "kills a surviving mutant")}))
	wantFields(t, "the phase", r.status(), map[string]any{"next": "capped", "unreviewed": []any{sha}})
}

// A finding fixed by two commits names one in its entry and the other among
// the other commits, by any name git resolves to it.
func TestAFindingFixedByTwoCommitsRecords(t *testing.T) {
	r := newRepo(t)
	r.mustBegin("pass")
	first, second := r.commit("a.go", 1), r.commit("a.go", 2)
	mustHold(t, r.recordPassWith([]any{finding("fp-1", "RED")}, []any{fixedBy("fp-1", first)},
		[]any{other(second[:10], "completes the fix of fp-1")}))
	wantFields(t, "the step", lastStep(t, r.ledger()), map[string]any{"commits": []any{first, second},
		"other_commits": []any{map[string]any{"commit": second, "reason": "completes the fix of fp-1"}}})
}

// Each other commit is in the step's range and says why it is there, in a pass
// and in a check, and naming one leaves the rest of the range to be named.
func TestOtherCommitsAreHeldToTheStep(t *testing.T) {
	for _, step := range []string{"pass", "check"} {
		t.Run(step, func(t *testing.T) {
			setup := func() (*repo, func(others any) result) {
				if step == "pass" {
					r := newRepo(t)
					r.mustBegin("pass")
					return r, func(others any) result { return r.recordPassWith([]any{}, []any{}, others) }
				}
				r := checkOpen(t, "fp-1")
				return r, func(others any) result { return r.recordCheckWith([]any{agreed("fp-1")}, []any{}, others) }
			}
			r, record := setup()
			before := r.head()
			sha := r.commit("a.go", 1)
			unnamed := "commit " + sha[:12] + " is in this step's range and neither a reported fix nor other_commits names it"
			wantFailure(t, "a missing reason", record([]any{obj{"commit": sha}}),
				refusedReport("other_commits: "+sha[:12]+" gives no reason it is in this step"))
			wantFailure(t, "a blank reason", record([]any{other(sha, " ")}),
				refusedReport("other_commits: "+sha[:12]+" gives no reason it is in this step"))
			r.wantViolations()
			r.wantRejected("a commit outside the range", record([]any{other(before, "why")}),
				"other_commits: "+before[:12]+" is not in this step's range", unnamed)
			r.wantRejected("no such commit", record([]any{other("nope", "why"), obj{"reason": "why"}}),
				"other_commits: names no commit that exists ('nope')", "other_commits: names no commit that exists (None)", unnamed)
			mustHold(t, record([]any{other(sha, "corrected")}))

			r, record = setup()
			first, second := r.commit("a.go", 1), r.commit("a.go", 2)
			r.wantRejected("an unnamed commit", record([]any{other(first, "why")}),
				"commit "+second[:12]+" is in this step's range and neither a reported fix nor other_commits names it")
			r.wantRejected("a list that is not one", record("all of them"), "the other_commits are a str, not a list")
			mustHold(t, record([]any{other(first, "another reason"), other(second, "why")}))
		})
	}
}

// An ill-shaped other commit is named by its place in the list.
func TestAnIllShapedOtherCommitIsRejected(t *testing.T) {
	r := newRepo(t)
	r.mustBegin("pass")
	r.wantRejected("ill-shaped commits", r.recordPassWith([]any{}, []any{}, []any{"abc", obj{"commit": 1, "reason": 2}}),
		"other_commits 0 is a str, not an object", "other_commits 1 'commit' is int", "other_commits 1 'reason' is int")
}

// A step with no other commits holds no list of them.
func TestAStepWithNoOtherCommitsHoldsNone(t *testing.T) {
	r := newRepo(t)
	r.mustBegin("pass")
	mustHold(t, r.recordPassWith([]any{}, []any{}, []any{}))
	if v, ok := lastStep(t, r.ledger())["other_commits"]; ok {
		t.Errorf("the step holds other commits: %v", v)
	}
}
