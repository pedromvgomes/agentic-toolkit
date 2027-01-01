package tests

import (
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"

	"go.pedromvgomes.dev/agentic-toolkit/ledgerdoc"
	"go.pedromvgomes.dev/agentic-toolkit/reviewanswers"
	"go.pedromvgomes.dev/agentic-toolkit/reviewloop"
)

// branch is a history of the one commit it names, whose head cannot be read when err
// is set.
type branch struct {
	reviewloop.History
	head string
	err  error
}

func (b branch) Head() (string, error)                    { return b.head, b.err }
func (b branch) IsAncestor(x, y string) (bool, error)     { return x == y, nil }
func (b branch) ResolveCommit(ref string) (string, error) { return ref, nil }

// entry is a finding of pass the pr phase triaged, with the changes more makes to it.
func entry(pass int64, fp, outcome string, more ledgerdoc.Obj) ledgerdoc.Obj {
	e := ledgerdoc.Obj{"pass": pass, "fingerprint": fp, "path": fp + ".go", "line": int64(3), "severity": "RED", "decision": "fix",
		"outcome": outcome, "reason": "", "dismissal_check": nil, "finding": ledgerdoc.Obj{"issue": fp + " breaks", "failure_scenario": "when " + fp},
		"reachable_by": "anyone", "loses": "data"}
	for k, v := range more {
		e[k] = v
	}
	return e
}

// phase is a pr phase that recorded passes passes at one head, the last of which left
// the findings unfixed names unfixed.
func phase(passes int64, entries []any, unfixed ...any) ledgerdoc.Obj {
	doc := ledgerdoc.Obj{"phase": "pr", "branch": "feat", "max": int64(5), "entries": entries}
	var steps []any
	for n := range passes {
		steps = append(steps, ledgerdoc.Obj{"step": "pass", "pass": n + 1, "head_before": "h", "head_after": "h", "unfixed": []any{}})
	}
	steps[passes-1].(ledgerdoc.Obj)["unfixed"] = unfixed
	doc["steps"] = steps
	return doc
}

func asking(t *testing.T, doc ledgerdoc.Obj) reviewanswers.Asking {
	t.Helper()
	a, err := reviewanswers.AskingOf(reviewloop.New(doc, branch{head: "h"}))
	if err != nil {
		t.Fatal(err)
	}
	if a.Branch != "feat" {
		t.Errorf("the questions are of branch %q, want feat", a.Branch)
	}
	return a
}

func subjects(a reviewanswers.Asking) []string {
	var out []string
	for _, q := range a.Questions {
		out = append(out, q.Saved().Subject())
	}
	return out
}

// The owner is asked about each finding the phase left standing, once, by the entry
// that last left it so, and about nothing that was settled.
func TestTheOwnerIsAskedAboutWhatStandsAndNothingElse(t *testing.T) {
	given := func(option, fp string) []any {
		return []any{ledgerdoc.Obj{"question": "q", "option": option, "finding": fp, "by": "o", "url": "u", "at": "t", "passes": int64(1)}}
	}
	for _, c := range []struct {
		name    string
		doc     ledgerdoc.Obj
		answers []any
		want    []string
	}{
		{"a phase that left nothing", phase(1, []any{entry(1, "a", "fixed", nil)}), nil, nil},
		{"one finding of each kind", phase(1, []any{entry(1, "b", "unfixed", nil), entry(1, "left", "left", nil), entry(1, "a", "asked", nil)}, "b"), nil,
			[]string{"b", "left", "a"}},
		{"a finding asked about in two passes", phase(2, []any{entry(1, "a", "asked", nil), entry(1, "b", "asked", nil), entry(2, "a", "asked", nil)}), nil, []string{"b", "a"}},
		{"a finding left unfixed and then fixed", phase(2, []any{entry(1, "a", "unfixed", nil), entry(2, "a", "fixed", nil)}), nil, nil},
		{"a remark left", phase(1, []any{entry(1, "a", "left", ledgerdoc.Obj{"severity": "GREEN", "decision": nil})}), nil, nil},
		{"a finding the owner cleared", phase(1, []any{entry(1, "a", "left", nil)}), given(reviewanswers.OptionCleared, "a"), nil},
		{"a bug the owner deferred", phase(1, []any{entry(1, "a", "asked", nil)}), given(reviewanswers.OptionDefer, "a"), nil},
		{"a phase the owner stopped", phase(1, []any{entry(1, "a", "asked", nil)}), given(reviewanswers.OptionStop, "b"), nil},
	} {
		c.doc["answers"] = c.answers
		if got := subjects(asking(t, c.doc)); !slices.Equal(got, c.want) {
			t.Errorf("%s: the owner is asked about %v, want %v", c.name, got, c.want)
		}
	}
}

// A question says why the loop stopped at the finding, and offers a direction only
// while there are passes left to carry one out.
func TestAQuestionSaysWhyItIsAskedAndOffersWhatCanBeDone(t *testing.T) {
	bug := []string{reviewanswers.OptionDefer, reviewanswers.OptionDirect, reviewanswers.OptionStop}
	for _, c := range []struct {
		name    string
		doc     ledgerdoc.Obj
		about   string
		why     string
		options []string
	}{
		{"unfixed", phase(1, []any{entry(1, "a", "unfixed", nil)}, "a"), reviewanswers.AskBug, "left it unfixed", bug},
		{"a failed redesign", phase(1, []any{entry(1, "a", "asked", ledgerdoc.Obj{"redesign": true})}), reviewanswers.AskBug, "a redesign that was to replace them failed", bug},
		{"on a redesign", phase(1, []any{entry(1, "a", "asked", nil)}), reviewanswers.AskBug, "already redesigned once", bug},
		{"no pass left", phase(reviewloop.RaiseCeiling-1, []any{entry(1, "a", "asked", nil)}), reviewanswers.AskBug, "already redesigned once",
			[]string{reviewanswers.OptionDefer, reviewanswers.OptionStop}},
		{"an instruction to the reviewer", phase(1, []any{entry(1, "a", "left", nil)}), reviewanswers.AskInjection, "which only a person may judge",
			[]string{reviewanswers.OptionCleared, reviewanswers.OptionStop}},
	} {
		a := asking(t, c.doc)
		if len(a.Questions) != 1 {
			t.Errorf("%s: the owner is asked %+v, want one question", c.name, a.Questions)
			continue
		}
		q := a.Questions[0]
		if q.About != c.about || !strings.Contains(q.Why, c.why) || !slices.Equal(q.Options, c.options) || q.Path != "a.go" || q.Line != 3 {
			t.Errorf("%s: the question is %+v, want one about a %s offering %v because %q", c.name, q, c.about, c.options, c.why)
		}
		if c.about == reviewanswers.AskInjection {
			if q.Issue != "" || q.Trigger != "" {
				t.Errorf("the question repeats the text it asks about: %+v", q)
			}
		} else if q.Issue != "a breaks" || q.Trigger != "when a" || q.ReachableBy != "anyone" || q.Loses != "data" {
			t.Errorf("%s: the question does not say what the bug is: %+v", c.name, q)
		}
	}
}

// A question about a bug tells every attempt of its chain, oldest first, and what came
// of each. The chain of another bug is not its history.
func TestAQuestionTellsEachAttemptOfItsChain(t *testing.T) {
	lands := func(commit string) ledgerdoc.Obj {
		return ledgerdoc.Obj{"commit": commit, "fingerprints": []any{}}
	}
	doc := phase(4, []any{
		entry(1, "other", "fixed", ledgerdoc.Obj{"commit": "ffffffffffffffff"}), entry(2, "on-other", "fixed", ledgerdoc.Obj{"commit": "eeeeeeeeeeeeeeee", "lands_on": lands("ffffffffffffffff")}),
		entry(1, "first", "fixed", ledgerdoc.Obj{"commit": "aaaaaaaaaaaaaaaa"}),
		entry(2, "second", "fixed", ledgerdoc.Obj{"commit": "bbbbbbbbbbbbbbbb", "lands_on": lands("aaaaaaaaaaaaaaaa"), "redesign": true}),
		entry(3, "third", "unfixed", ledgerdoc.Obj{"lands_on": lands("bbbbbbbbbbbbbbbb"), "redesign": true, "reason": "tests failed"}),
		entry(4, "last", "asked", ledgerdoc.Obj{"lands_on": lands("bbbbbbbbbbbbbbbb")}),
	})
	a := asking(t, doc)
	if got := subjects(a); !slices.Equal(got, []string{"last"}) {
		t.Fatalf("the owner is asked about %v, want last", got)
	}
	want := []reviewanswers.Attempt{
		{Pass: 1, Path: "first.go", Line: 3, Issue: "first breaks", Outcome: "fixed in aaaaaaaaaaaa"},
		{Pass: 2, Path: "second.go", Line: 3, Issue: "second breaks", Outcome: "redesigned in bbbbbbbbbbbb"},
		{Pass: 3, Path: "third.go", Line: 3, Issue: "third breaks", Outcome: "the redesign failed: tests failed"},
		{Pass: 4, Path: "last.go", Line: 3, Outcome: "no fix tried"},
	}
	if got := a.Questions[0].Tried; !reflect.DeepEqual(got, want) {
		t.Errorf("the question tells\n%+v\nwant\n%+v", got, want)
	}
}

// A step that takes no further report is asked about with every reason its reports were
// refused for, and may be tried again or stopped.
func TestARejectedStepIsAskedAboutWithItsErrors(t *testing.T) {
	var violations []any
	for _, said := range []string{"no reason", "no evidence", "no line"} {
		violations = append(violations, ledgerdoc.Obj{"head": "h", "errors": []any{said}})
	}
	doc := ledgerdoc.Obj{"phase": "pr", "branch": "feat", "max": int64(5), "open": ledgerdoc.Obj{"step": "check", "pass": int64(2), "head": "h", "violations": violations}}
	a := asking(t, doc)
	if len(a.Questions) != 1 {
		t.Fatalf("the owner is asked %+v, want one question", a.Questions)
	}
	q := a.Questions[0]
	if q.About != reviewanswers.AskRejected || q.Step != "check" || q.Pass != 2 || !strings.Contains(q.Why, "3 reports of this check were rejected") ||
		!slices.Equal(q.Options, []string{reviewanswers.OptionMore, reviewanswers.OptionStop}) || !slices.Equal(q.Errors, []string{"no reason", "no evidence", "no line"}) {
		t.Errorf("the question is %+v", q)
	}
	if !a.Waits(reviewloop.Question{Step: "check", Pass: 2}) || a.Waits(reviewloop.Question{Step: "check", Pass: 3}) || a.Waits(reviewloop.Question{Finding: "fp"}) {
		t.Error("the loop waits for an answer to a question it does not ask, or not to the one it does")
	}
}

// A phase that cannot be decided asks nothing and says so: read as no question, the
// owner would never be asked.
func TestAPhaseThatCannotBeDecidedIsAnErrorAndNoQuestion(t *testing.T) {
	unread := errors.New("the history cannot be reached")
	a, err := reviewanswers.AskingOf(reviewloop.New(phase(1, []any{entry(1, "a", "asked", nil)}), branch{err: unread}))
	if !errors.Is(err, unread) || len(a.Questions) != 0 {
		t.Errorf("the owner is asked %+v, %v", a, err)
	}
}
