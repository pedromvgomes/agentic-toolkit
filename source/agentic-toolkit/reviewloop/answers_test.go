package reviewloop

import (
	"testing"

	"go.pedromvgomes.dev/agentic-toolkit/ledgerdoc"
)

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

// A deferral takes one pass and a direction two, and the cap is raised only when it
// leaves less, never past the ceiling.
func TestAnAnswerRaisesTheCapByThePassesItTakes(t *testing.T) {
	for _, c := range []struct {
		name             string
		option           string
		max, passed, cap int64
	}{
		{"a deferral at the cap", AnswerDefer, 2, 2, 3},
		{"a direction at the cap", AnswerDirect, 2, 2, 4},
		{"a direction with room", AnswerDirect, 5, 2, 5},
		{"a direction at the ceiling", AnswerDirect, Cap - 1, Cap - 1, RaiseCeiling},
		{"a clearance at the cap", AnswerCleared, 2, 2, 2},
	} {
		doc := obj{"max": c.max}
		for n := range c.passed {
			doc["steps"] = append(ledgerdoc.AsList(doc["steps"]), step("pass", n+1, "a", "a"))
		}
		l := New(doc, nil)
		if err := l.ApplyAnswer(Answer{Question: "q", Finding: "fp", Option: c.option}); err != nil {
			t.Fatal(err)
		}
		if doc["max"] != c.cap {
			t.Errorf("%s: the cap is %v, want %d", c.name, doc["max"], c.cap)
		}
		if raised := ledgerdoc.AsList(doc["raised"]); (len(raised) == 1) != (c.cap > c.max) {
			t.Errorf("%s: the raises are %v", c.name, raised)
		}
		if got := l.Answers(); len(got) != 1 || got[0].Passes != c.passed {
			t.Errorf("%s: the answers are %+v, want one given after %d passes", c.name, got, c.passed)
		}
	}
}

// More has a step report again and keeps what its rejected reports locked. A step whose
// start left the history is dropped, and the phase opens another.
func TestMoreTriesAStepAgainOnlyFromAStartInTheHistory(t *testing.T) {
	one, gone := commitAt(0), commitAt(2)
	for start, kept := range map[string]bool{one: true, gone: false} {
		doc := obj{"unreliable": "why", "open": obj{"step": "pass", "pass": int64(1), "head": start,
			"violations": []any{obj{"errors": []any{"wrong"}}}, "locks": obj{"fp": obj{LockFinding: LockSet}}}}
		l := New(doc, &asked{line: []string{one}})
		if err := l.ApplyAnswer(Answer{Question: "q", Option: AnswerMore, Step: "pass"}); err != nil {
			t.Fatal(err)
		}
		open, held := doc["open"].(obj)
		if held != kept || doc["unreliable"] != nil {
			t.Errorf("a step begun at %.1s: open %v, unreliable %v; want it kept: %v", start, doc["open"], doc["unreliable"], kept)
		}
		if held && (open["violations"] != nil || open["locks"] == nil) {
			t.Errorf("the step tried again is %v, want its locks and no rejected report", open)
		}
	}
}

// An answer is due until a pass is recorded after it, and the last one about a finding
// is the one that holds.
func TestTheLastAnswerAboutAFindingHoldsAndIsDueOnce(t *testing.T) {
	doc := obj{"steps": []any{step("pass", 1, "a", "a")},
		"answers": []any{answer(AnswerDefer, "a", 1), answer(AnswerDirect, "a", 1), answer(AnswerDefer, "old", 0), answer(AnswerCleared, "text", 1)}}
	l := New(doc, nil)
	if got, ok := l.OwnerAnswer("a"); !ok || got.Option != AnswerDirect {
		t.Errorf("the answer about a is %+v, %v; want the direction", got, ok)
	}
	if got, ok := l.OwnerAnswer("none"); ok {
		t.Errorf("a finding nobody answered about has %+v", got)
	}
	if !l.Cleared("text") || l.Cleared("a") {
		t.Error("the finding cleared is not the one the owner cleared")
	}
	if due := l.DueAnswers(); len(due) != 1 || due["a"].Option != AnswerDirect {
		t.Errorf("the answers due are %+v, want the direction about a", due)
	}
	for n := int64(2); n <= RaiseCeiling; n++ {
		doc["steps"] = append(doc["steps"].([]any), step("pass", n, "a", "a"))
	}
	doc["answers"] = []any{answer(AnswerDefer, "a", RaiseCeiling)}
	if due := l.DueAnswers(); len(due) != 0 {
		t.Errorf("a phase with no pass left has %+v due", due)
	}
}

// A direction needs the pass that makes the edit and the one that reviews it.
func TestADirectionFitsWhileTwoPassesAreLeft(t *testing.T) {
	for taken, want := range map[int64]bool{0: true, RaiseCeiling - 2: true, RaiseCeiling - 1: false, RaiseCeiling: false} {
		if got := RoomToDirect(taken); got != want {
			t.Errorf("after %d passes there is room: %v, want %v", taken, got, want)
		}
	}
}
