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

// Ten passes are the most there are, so a deferral given then adds none, and a
// commit that lands after it is one nothing reviews.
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
	wantFields(t, "after a later commit", r.status(), map[string]any{"next": "capped"})
}

// The answer covers the finding as the owner was asked about it. What a later
// pass leaves open is another question.
func TestAnAnswerDoesNotCoverALaterPass(t *testing.T) {
	r := newRepo(t)
	r.mustBegin("pass")
	r.recordStep([]obj{finding(1, "fp-1", "RED", "fix", "unfixed")}, []string{"fp-1"}, nil)
	r.answer(Answer{Option: AnswerDirect, Finding: "fp-1", How: "so"})
	wantFields(t, "answered", r.status(), map[string]any{"next": "review", "answered": []any{map[string]any{
		"question": "q.direct", "option": "direct", "finding": "fp-1", "how": "so", "by": "owner", "url": "https://x/1",
		"at": "2026-01-02T03:04:05Z", "passes": 1.0}}})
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
	for _, want := range []string{"### Answered by the owner", "direct, by owner: https://x/1. x ## Forged", "stop, by owner: https://x/1\n", "the owner ended the loop"} {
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

// A step that began at a commit since rewritten cannot be accounted for, so
// another opens in its place.
func TestMoreDropsAStepOfAnotherHistory(t *testing.T) {
	r := newRepo(t)
	r.mustBegin("pass")
	r.onPhase(func(l *Ledger) {
		l.RejectReport([]string{"wrong"}, r.head(), nil, nil)
		if err := l.Save(); err != nil {
			t.Fatal(err)
		}
	})
	r.git("commit", "--quiet", "--amend", "-m", "reworded")
	r.onPhase(func(l *Ledger) {
		if err := l.ApplyAnswer(Answer{Question: "q", Option: AnswerMore, Step: "pass"}); err != nil {
			t.Fatal(err)
		}
		if l.doc["open"] != nil {
			t.Errorf("the step stays open: %v", l.doc["open"])
		}
		if got := ledgerdoc.AsList(l.doc["answers"]); len(got) != 1 {
			t.Errorf("the ledger holds the answers %v, want the one given", got)
		}
	})
}

// onPhase runs do on the stored local ledger under its lock.
func (r *repo) onPhase(do func(*Ledger)) {
	r.t.Helper()
	l, lost, err := Load(r.dir, "local")
	if err != nil || l == nil {
		r.t.Fatalf("the ledger did not load: %v %q", err, lost)
	}
	defer l.Release()
	do(l)
}

func TestAStatusWithoutAnswersNamesNone(t *testing.T) {
	r := newRepo(t)
	r.mustBegin("pass")
	got := r.status()
	for _, key := range []string{"answered", "carried", "chains"} {
		if v, ok := got[key]; ok {
			t.Errorf("a phase nobody answered and that found nothing has %v %s", v, key)
		}
	}
	r.onPhase(func(l *Ledger) {
		if a, ok := l.OwnerAnswer("fp-1"); ok {
			t.Errorf("an owner who answered nothing answered %+v", a)
		}
		l.RejectReport([]string{"wrong"}, r.head(), Locks{"fp-1": {"severity": "RED"}}, nil)
		if v, ok := l.doc["open"].(obj)["findings"]; ok {
			t.Errorf("a refused report of no finding holds findings %v", v)
		}
	})
	if l, lost, err := readLocal(r.dir, "feat", r.head()); l == nil || lost != "" || err != nil {
		t.Errorf("a ledger that is read is lost: %q %v", lost, err)
	}
}

// A deferral edits nothing and takes the pass that records it; a direction takes the
// one that edits and the one that reviews that.
func TestAnAnswerGivesThePassesItTakes(t *testing.T) {
	for _, c := range []struct {
		answers []string
		max     int64
	}{{[]string{AnswerDefer}, 2}, {[]string{AnswerDirect}, 3}, {[]string{AnswerDefer, AnswerDirect}, 3}, {[]string{AnswerDirect, AnswerDefer}, 3}, {[]string{AnswerStop}, 1}} {
		r := newRepo(t)
		r.begin(BeginOptions{Step: "pass", Max: 1, MaxGiven: true})
		r.recordStep([]obj{finding(1, "fp-1", "RED", "fix", "unfixed")}, []string{"fp-1"}, nil)
		for _, option := range c.answers {
			r.answer(Answer{Option: option, Finding: "fp-1"})
		}
		wantFields(t, strings.Join(c.answers, " and "), r.status(), map[string]any{"max": float64(c.max)})
	}
}
