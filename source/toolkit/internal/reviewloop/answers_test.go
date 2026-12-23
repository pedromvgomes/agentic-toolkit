package reviewloop

import (
	"fmt"
	"reflect"
	"slices"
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

// A step that began at a commit since rewritten cannot be accounted for, so
// another opens in its place.
func TestMoreDropsAStepOfAnotherHistory(t *testing.T) {
	r := newRepo(t)
	r.mustBegin("pass")
	r.git("commit", "--quiet", "--amend", "-m", "reworded")
	r.onPhase(func(l *Ledger) {
		l.doc["open"].(obj)["violations"] = []any{}
		if err := l.ApplyAnswer(Answer{Question: "q", Option: AnswerMore, Step: "pass"}); err != nil {
			t.Fatal(err)
		}
		if l.doc["open"] != nil {
			t.Errorf("the step stays open: %v", l.doc["open"])
		}
	})
}

// A rebuilt ledger does not hold the dismissals its rejected check judged, so
// the pass that made them is tried again.
func TestMoreOnACheckWithNothingToJudgeTriesItsPassAgain(t *testing.T) {
	r := newRepo(t)
	r.mustBegin("pass")
	before := r.head()
	r.recordStep([]obj{finding(1, "fp-1", "RED", "dismiss", "dismissed")}, nil, nil)
	r.mustBegin("check")
	r.onPhase(func(l *Ledger) {
		l.doc["entries"] = []any{}
		if err := l.ApplyAnswer(Answer{Question: "q", Option: AnswerMore, Step: "check"}); err != nil {
			t.Fatal(err)
		}
		if open := openStepOf(l.doc); open.Step != "pass" || open.Head != before || len(l.doc["steps"].([]any)) != 0 {
			t.Errorf("the open step is %+v after %v", open, l.doc["steps"])
		}
		if got := l.Reviewed(); got != before {
			t.Errorf("the last review read %s, want %s", got, before)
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

func TestRebuildGivesBackTheLedgerThereIs(t *testing.T) {
	r := newRepo(t)
	if res := r.begin(BeginOptions{Phase: "pr", Step: "pass"}); res.code != 0 {
		t.Fatal(res.stderr)
	}
	l, err := Rebuild(r.dir, []Asked{{ID: "fp.1", Finding: "fp", Passes: 3, Reviewed: r.head()}}, "")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Release()
	if passes(l.doc) != 0 || l.doc["rebuilt"] != nil {
		t.Errorf("the stored ledger was replaced by %v", l.doc)
	}
	if got := (&Ledger{doc: obj{"steps": []any{}}}).Reviewed(); got != "" {
		t.Errorf("a ledger with no step read %q", got)
	}
}

func TestRebuildKeepsAChainRedesignedBeforeThePullRequest(t *testing.T) {
	r := newRepo(t)
	l, err := Rebuild(r.dir, []Asked{{ID: "fp.1", Finding: "fp", Pass: 1, Passes: 1, Reviewed: r.head(), Redesigned: "abcabcabcabc", At: "2026-01-02T03:00:00Z"}}, "")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Release()
	if e := l.Entries(); len(e) != 1 || e[0]["redesigned_chain"] != "abcabcabcabc" || l.Created() != "2026-01-02T03:00:00Z" {
		t.Errorf("the rebuilt ledger holds %v, begun %s", e, l.Created())
	}
}

// A rebuilt ledger holds what the questions state, each fix once, and nothing it
// would have to make up.
func TestRebuildPutsBackWhatTheQuestionsState(t *testing.T) {
	r := newRepo(t)
	one, two := r.commit("a.go", 1), r.commit("a.go", 2)
	chain := func(self string) []AskedFix {
		return []AskedFix{{"fp-1", one}, {"fp-2", two}, {"fp-gone", "0123456789ab"}, {"fp-none", ""}, {self, two}}
	}
	asked := []Asked{
		{ID: "fp-3.3", Finding: "fp-3", Path: "a.go", Pass: 3, Passes: 3, Reviewed: two, Redesign: true, Chain: chain("fp-3"), At: "2026-01-02T04:00:00Z"},
		{ID: "fp-4.3", Finding: "fp-4", Path: "a.go", Pass: 3, Passes: 3, Reviewed: two, Chain: chain("fp-4"), At: "2026-01-02T05:00:00Z"},
		{ID: "fp-0.1", Finding: "fp-0", Path: "a.go", Injection: true, Pass: 1, Passes: 1, Reviewed: one, At: "2026-01-02T03:00:00Z"},
	}
	fix := func(fp, commit string, on any) obj {
		e := obj{"pass": int64(2), "fingerprint": fp, "decision": "fix", "outcome": "fixed", "commit": commit, "dismissal_check": nil}
		if on != nil {
			e["lands_on"] = on
		}
		return e
	}
	open := func(fp string, pass int64) obj {
		return obj{"pass": pass, "fingerprint": fp, "path": "a.go", "decision": "fix", "outcome": "asked", "commit": nil, "dismissal_check": nil}
	}
	onOne, onTwo := Landing{Commit: one, Fingerprints: []string{"fp-1"}}.Doc(), Landing{Commit: two, Fingerprints: []string{"fp-2"}}.Doc()
	three, injected, four := open("fp-3", 3), open("fp-0", 1), open("fp-4", 3)
	three["lands_on"], three["redesign"], four["lands_on"] = onTwo, true, onTwo
	injected["decision"], injected["escalation"], injected["outcome"] = "escalate", "person", "left"
	want := []obj{fix("fp-1", one, nil), fix("fp-2", two, onOne), three, four, injected}

	l, err := Rebuild(r.dir, asked, "base")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Release()
	if got := l.Entries(); !reflect.DeepEqual(got, want) {
		t.Errorf("the entries are\n%v, want\n%v", got, want)
	}
	steps := ledgerdoc.AsList(l.doc["steps"])
	if len(steps) != 3 || l.Created() != "2026-01-02T03:00:00Z" || l.doc["origin_base"] != "base" {
		t.Fatalf("the ledger is %v", l.doc)
	}
	for n, raw := range steps {
		var commits []string
		if n == 1 {
			commits = []string{one, two}
		}
		if s := raw.(obj); ledgerdoc.AsInt(s["pass"]) != int64(n+1) || !slices.Equal(ledgerdoc.AsStrings(s["commits"]), commits) {
			t.Errorf("step %d is %v, want pass %d with %v", n, s, n+1, commits)
		}
	}
	status, err := l.Summary(nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, answered := status["answered"]; answered || status["rebuilt"] == nil {
		t.Errorf("the status does not say the ledger was put back, or names an answer: %v", status)
	}
}

// Fixes are commits of a pass before the last, so with fewer than two passes
// there is none to hold them.
func TestRebuildHoldsNoFixWithoutAPassBeforeTheLast(t *testing.T) {
	for passes, fixes := range map[int64]int{1: 0, 2: 1} {
		r := newRepo(t)
		one := r.commit("a.go", 1)
		l, err := Rebuild(r.dir, []Asked{{ID: "fp.1", Finding: "fp", Pass: passes, Passes: passes, Reviewed: one, Chain: []AskedFix{{"fp-1", one}}}}, "")
		if err != nil {
			t.Fatal(err)
		}
		if got := len(l.Entries()) - 1; got != fixes {
			t.Errorf("after %d passes the ledger holds %d fixes, want %d", passes, got, fixes)
		}
		if _, ok := l.doc["origin_base"]; ok {
			t.Errorf("an origin base nobody gave is %v", l.doc["origin_base"])
		}
		l.Release()
	}
}

func TestAStatusWithoutAnswersNamesNone(t *testing.T) {
	r := newRepo(t)
	r.mustBegin("pass")
	got := r.status()
	for _, key := range []string{"answered", "rebuilt"} {
		if v, ok := got[key]; ok {
			t.Errorf("a phase nobody answered has %s %v", key, v)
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

func TestAChainIsRedesignedWhenOneOfItsFixesWas(t *testing.T) {
	redesign := []obj{{"outcome": "fixed"}, {"outcome": "fixed", "redesign": true}}
	for name, c := range map[string]struct {
		entry obj
		chain []obj
		want  bool
	}{
		"asked": {obj{"outcome": "asked"}, nil, true}, "in a redesigned chain": {obj{"outcome": "unfixed"}, redesign, true},
		"in no redesigned chain": {obj{"outcome": "unfixed"}, redesign[:1], false},
	} {
		if got := Redesigned(c.entry, c.chain); got != c.want {
			t.Errorf("%s: %v, want %v", name, got, c.want)
		}
	}
}
