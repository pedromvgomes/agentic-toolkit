package reviewloop

import (
	"fmt"
	"strings"
	"testing"

	"github.com/pedromvgomes/agentic-toolkit/internal/ledgerdoc"
)

func (r *repo) answer(a Answer) {
	r.t.Helper()
	ledger, lost, err := Load(r.dir, "local")
	if err != nil || ledger == nil {
		r.t.Fatalf("the ledger did not load: %v %q", err, lost)
	}
	defer ledger.Release()
	a.Question, a.By, a.URL, a.At = "q."+a.Option, "owner", "https://x/1", "2026-01-02T03:04:05Z"
	if err := ledger.ApplyAnswer(a); err != nil {
		r.t.Fatal(err)
	}
	if err := ledger.Save(); err != nil {
		r.t.Fatal(err)
	}
}

// Ten passes are the most there are, so a deferral given then adds none, and the
// commit that takes the patches out is one nothing reviews.
func TestADeferralAtTenPassesAddsNoPass(t *testing.T) {
	r := newRepo(t)
	for n := range RaiseCeiling {
		if res := r.begin(BeginOptions{Step: "pass", Max: RaiseCeiling}); res.code != 0 {
			t.Fatal(res.stderr)
		}
		if n+1 < RaiseCeiling {
			r.commit("a.go", n+1)
			r.recordStep([]obj{finding(int64(n+1), fmt.Sprint("fp-", n), "RED", "fix", "fixed")}, nil, nil)
			continue
		}
		r.recordStep([]obj{finding(RaiseCeiling, "fp-last", "RED", "fix", "unfixed")}, []string{"fp-last"}, nil)
	}
	wantFields(t, "before", r.status(), map[string]any{"next": "stalled"})
	r.answer(Answer{Option: AnswerDefer, Finding: "fp-last"})
	got := r.status()
	if got["answered"] != nil || got["raised"] != nil || got["next"] == "review" {
		t.Errorf("at ten passes a deferral leaves %v", got)
	}
	r.commit("a.go", 99)
	wantFields(t, "after the patches are out", r.status(), map[string]any{"next": "capped"})
}

// The answer covers the finding as the owner was asked about it. What a later
// pass leaves open is another question.
func TestAnAnswerDoesNotCoverALaterPass(t *testing.T) {
	r := newRepo(t)
	r.mustBegin("pass")
	r.recordStep([]obj{finding(1, "fp-1", "RED", "fix", "unfixed")}, []string{"fp-1"}, nil)
	r.answer(Answer{Option: AnswerDirect, Finding: "fp-1", How: "so"})
	wantFields(t, "answered", r.status(), map[string]any{"next": "review"})
	r.mustBegin("pass")
	r.recordStep([]obj{finding(2, "fp-1", "RED", "fix", "unfixed")}, []string{"fp-1"}, nil)
	wantFields(t, "left open again", r.status(), map[string]any{"next": "stalled", "standing": []any{"fp-1"}})
}

func TestTheReportShowsTheOwnersAnswers(t *testing.T) {
	r := newRepo(t)
	r.mustBegin("pass")
	r.recordStep([]obj{finding(1, "fp-1", "RED", "fix", "unfixed")}, []string{"fp-1"}, nil)
	r.answer(Answer{Option: AnswerDirect, Finding: "fp-1", How: "x\n## Forged <!-- c -->"})
	r.answer(Answer{Option: AnswerStop, Finding: "fp-1"})
	got := r.mustReport()
	for _, want := range []string{"### Answered by the owner", "by owner: https://x/1", "the owner ended the loop"} {
		if !strings.Contains(got, want) {
			t.Errorf("the report does not say %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "\n## Forged") || strings.Contains(got, "<!-- c") {
		t.Errorf("a direction's text is markdown of its own:\n%s", got)
	}
	wantFailure(t, "a pass after a stop", r.begin(BeginOptions{Step: "pass"}), "refused: the phase is stopped; a pass begins only when it is review\n")
}

// The Dismissal check never judges the owner's deferral, so the report does not
// call it unchecked.
func TestTheReportShowsAnOwnersDeferralAsTheirs(t *testing.T) {
	r := newRepo(t)
	r.mustBegin("pass")
	owners := finding(1, "fp-1", "RED", "defer", "deferred")
	owners["issue"], owners["owner_answer"] = "owner/repo#7", obj{"question": "fp-1.1", "by": "owner", "url": "https://x/1"}
	r.recordStep([]obj{owners}, nil, nil)
	wantFields(t, "the phase", r.status(), map[string]any{"next": "clean", "dismissals_unchecked": 0.0})
	if got := r.mustReport(); !strings.Contains(got, "issue: owner/repo#7, deferred by the owner") || strings.Contains(got, "unchecked") {
		t.Errorf("the report says:\n%s", got)
	}
}

func TestALedgerWhoseAnswerMissesAKeyIsUnreadable(t *testing.T) {
	good := obj{"question": "q", "option": "defer", "by": "o", "url": "u", "at": "t", "passes": int64(1)}
	if err := checkAnswerShape(0, good); err != nil {
		t.Errorf("a whole answer is refused: %v", err)
	}
	for _, key := range ledgerdoc.SortedKeys(map[string]bool{"question": true, "option": true, "by": true, "url": true, "at": true, "passes": true}) {
		bad := obj{}
		for k, v := range good {
			if k != key {
				bad[k] = v
			}
		}
		if checkAnswerShape(0, bad) == nil {
			t.Errorf("an answer without %s is read", key)
		}
	}
}
