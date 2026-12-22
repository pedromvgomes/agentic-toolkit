package triagecheck

import (
	"testing"

	"github.com/pedromvgomes/agentic-toolkit/internal/reviewloop"
)

// remarkEntries is every ledger entry that records a GREEN remark.
func remarkEntries(ledger map[string]any) []map[string]any {
	var out []map[string]any
	for _, raw := range ledger["entries"].([]any) {
		if e := raw.(map[string]any); reviewloop.Remark(e) {
			out = append(out, e)
		}
	}
	return out
}

// A pass records every GREEN remark its review reported, once per
// fingerprint, left when the report does not name it, and the remarks alone
// leave the phase clean: a remark left is no finding left for a person.
func TestAPassRecordsEveryRemarkItsReviewReportedAsLeft(t *testing.T) {
	r := newRepo(t)
	r.mustBegin("pass")
	start := r.head()
	out := r.mustRecordPass([]any{finding("fp-g1", " green "), finding("fp-g2", "GREEN"), finding("fp-g1", "GREEN")}, []any{})
	wantFields(t, "a pass with only remarks", out, map[string]any{"next": "clean", "passes": 1.0, "dismissals_unchecked": 0.0})
	if _, ok := out["standing"]; ok {
		t.Errorf("a pass with only remarks printed standing %v", out["standing"])
	}
	ledger := r.ledger()
	if got := remarkEntries(ledger); len(got) != 2 {
		t.Fatalf("the ledger holds %d remark entries, want 2: %v", len(got), ledger["entries"])
	}
	wantFields(t, "the remark", entry(t, ledger, 1, "fp-g1"), map[string]any{
		"pass": 1.0, "path": "a.go", "line": 3.0, "severity": "GREEN", "category": "correctness", "origin": "introduced",
		"decision": nil, "escalation": nil, "outcome": "left", "reason": "", "commit": nil, "dismissal_check": nil})
	wantFields(t, "the step", lastStep(t, ledger), map[string]any{"head_before": start, "head_after": start,
		"commits": []any{}, "fingerprints": []any{}, "unfixed": []any{}})
}

// A remark the report sweeps with a commit of the step is recorded fixed by
// it, and one it leaves keeps the reason it gave.
func TestARemarkSweptByACommitOfThePassIsRecordedFixed(t *testing.T) {
	r := newRepo(t)
	r.mustBegin("pass")
	first := r.head()
	sha := r.commit("a.go", 1)
	out := r.mustRecordPass([]any{finding("fp-g1", "GREEN"), finding("fp-g2", "GREEN"), finding("fp-g3", "GREEN")},
		[]any{obj{"fingerprint": "fp-g1", "outcome": "fixed", "commit": sha[:10]},
			obj{"fingerprint": "fp-g2", "outcome": "left", "reason": "changes an error message"},
			obj{"fingerprint": "fp-g3", "outcome": "noted"}})
	wantFields(t, "a pass that swept a remark", out, map[string]any{"next": "review", "base": first, "head": sha,
		"dismissals_unchecked": 0.0})
	ledger := r.ledger()
	wantFields(t, "the swept remark", entry(t, ledger, 1, "fp-g1"), map[string]any{"outcome": "fixed", "commit": sha, "decision": nil})
	wantFields(t, "the remark left", entry(t, ledger, 1, "fp-g2"), map[string]any{"outcome": "left",
		"reason": "changes an error message", "commit": nil})
	wantFields(t, "the remark noted", entry(t, ledger, 1, "fp-g3"), map[string]any{"outcome": "noted"})
	wantFields(t, "the step", lastStep(t, ledger), map[string]any{"commits": []any{sha}, "fingerprints": []any{}})
}

// A remark's fix commit is held as any fix commit is, and a commit no entry
// names is still one nothing accounts for.
func TestARemarksFixCommitIsHeldToTheStep(t *testing.T) {
	r := newRepo(t)
	r.mustBegin("pass")
	wantFailure(t, "a remark fixed by no commit",
		r.recordPass([]any{finding("fp-g", "GREEN")}, []any{obj{"fingerprint": "fp-g", "outcome": "fixed", "commit": "nope"}}),
		violating("fp-g: fixed, but names no commit that exists ('nope')"))

	r = newRepo(t)
	r.mustBegin("pass")
	sha := r.commit("a.go", 1)
	wantFailure(t, "a commit only a remark left unnamed", r.recordPass([]any{finding("fp-g", "GREEN")}, []any{}),
		violating("commit "+sha[:12]+" is in this step's range and neither a reported fix nor other_commits names it"))
}

// A remark is not triaged, so a report entry that decides one, or ends it as
// only a triaged finding ends, is refused with nothing recorded.
func TestAReportThatTriagesARemarkIsRefused(t *testing.T) {
	green := []any{finding("fp-g", "GREEN")}
	decided := []string{"'fp-g': a decision for a finding this pass's review did not report as needing one"}
	for _, c := range []struct {
		name    string
		entries []any
		errs    []string
	}{
		{"a dismissal", []any{dismissal("fp-g")}, decided},
		{"a fix as a triaged finding", []any{fixedBy("fp-g", "HEAD")}, decided},
		{"a deferral", []any{with(dismissal("fp-g"), obj{"decision": "defer", "outcome": "deferred"})}, decided},
		{"an escalation", []any{obj{"fingerprint": "fp-g", "escalation": "person", "outcome": "left"}}, decided},
		{"a dismissed outcome", []any{obj{"fingerprint": "fp-g", "outcome": "dismissed"}},
			[]string{"fp-g: a GREEN remark is not triaged and ends fixed|left|noted, not 'dismissed'"}},
		{"an unfixed outcome", []any{obj{"fingerprint": "fp-g", "outcome": "unfixed"}},
			[]string{"fp-g: a GREEN remark is not triaged and ends fixed|left|noted, not 'unfixed'"}},
		{"a remark reported twice", []any{obj{"fingerprint": "fp-g"}, obj{"fingerprint": "fp-g", "outcome": "noted"}},
			[]string{"fp-g: reported more than once"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := newRepo(t)
			r.mustBegin("pass")
			wantFailure(t, c.name, r.recordPass(green, c.entries), refusedReport(c.errs...))
			if st := r.status(); st["next"] != "open" {
				t.Errorf("a refused report left the phase %v, not open", st["next"])
			}
		})
	}
}

// A remark never changes what the phase does next: the phase answers what the
// triaged findings alone leave it to do.
func TestARemarkNeverChangesWhatThePhaseDoesNext(t *testing.T) {
	r := newRepo(t)
	if res := r.begin(reviewloop.BeginOptions{Max: 1}); res.code != 0 {
		t.Fatalf("begin exited %d:\n%s", res.code, res.stderr)
	}
	sha := r.commit("a.go", 1)
	r.mustRecordPass([]any{finding("fp-1", "RED"), finding("fp-g", "GREEN")}, []any{fixedBy("fp-1", sha)})
	wantFields(t, "a capped phase with a remark", r.status(), map[string]any{"next": "capped", "unreviewed": []any{sha}, "passes": 1.0})

	r = newRepo(t)
	r.mustBegin("pass")
	unfixed := heldReal(obj{"fingerprint": "fp-1", "decision": "escalate", "escalation": "reproduced", "outcome": "unfixed"})
	r.mustRecordPass([]any{finding("fp-1", "RED"), finding("fp-g", "GREEN")}, []any{unfixed})
	wantFields(t, "a stalled phase with a remark", r.status(), map[string]any{"next": "stalled", "standing": []any{"fp-1"}})

	r = newRepo(t)
	r.mustBegin("pass")
	r.mustRecordPass([]any{finding("fp-1", "RED"), finding("fp-g", "GREEN")}, []any{dismissal("fp-1")})
	wantFields(t, "a phase awaiting the check with a remark", r.status(), map[string]any{"next": "check", "dismissals_unchecked": 1.0})
}

// A remark swept under the fingerprint of a dismissal closes no dismissed
// finding, so the dismissal still awaits the Dismissal check.
func TestARemarkFixedUnderADismissedFingerprintSupersedesNothing(t *testing.T) {
	r := newRepo(t)
	r.mustBegin("pass")
	sha := r.commit("a.go", 1)
	r.mustRecordPass([]any{finding("fp-1", "RED"), finding("fp-2", "RED")}, []any{dismissal("fp-1"), fixedBy("fp-2", sha)})
	r.mustBegin("pass")
	sha2 := r.commit("a.go", 2)
	out := r.mustRecordPass([]any{finding("fp-1", "GREEN")}, []any{obj{"fingerprint": "fp-1", "outcome": "fixed", "commit": sha2}})
	wantFields(t, "a pass that swept a remark under a dismissed fingerprint", out, map[string]any{"dismissals_unchecked": 1.0})
	if check := entry(t, r.ledger(), 1, "fp-1")["dismissal_check"]; check != nil {
		t.Errorf("the dismissal's check is %v, want none", check)
	}
}
