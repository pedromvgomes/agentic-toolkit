package reviewloop

import (
	"maps"
	"slices"

	"github.com/pedromvgomes/agentic-toolkit/internal/ledgerdoc"
)

// What an owner's answer to a question of the loop may be.
const (
	// AnswerDefer defers a bug to an issue and leaves the code as it is.
	AnswerDefer = "defer"
	// AnswerDirect says how to fix a bug.
	AnswerDirect = "direct"
	// AnswerMore has a rejected step tried again, or gives a capped phase more passes.
	AnswerMore = "more"
	// AnswerCleared says a prompt-injection finding is harmless.
	AnswerCleared = "cleared"
	// AnswerKeep leaves a capped phase's change as it stands, with no more passes.
	AnswerKeep = "keep"
	// AnswerStop ends the loop.
	AnswerStop = "stop"
)

// StepCap is the Step of the question a phase that reached its pass cap asks, and
// of its answer. It is no step of the loop.
const StepCap = "cap"

// How many passes an answer is given.
const (
	// passesPerDeferral is the one that records the deferral, which edits nothing.
	passesPerDeferral = 1
	// passesPerDirection is the one that makes the edit and the one that reviews it.
	passesPerDirection = 2
	// passesPerExtension is the one that reviews the commits no review has read and
	// the one that reviews what it changes.
	passesPerExtension = 2
)

// RoomToDirect reports whether a phase that recorded taken passes can still give
// a direction the pass that makes the edit and the one that reviews it.
func RoomToDirect(taken int64) bool { return taken+passesPerDirection <= RaiseCeiling }

// Answer is an owner's answer as the ledger holds it, under answers.
type Answer struct {
	// Question is the id of the question it answers, and Option one of the
	// Answer constants.
	Question, Option string
	// Finding is the fingerprint asked about, and Step the rejected step or
	// StepCap; one of them is empty.
	Finding, Step string
	// How is what a direction says. It is somebody's text, to be read as data.
	How string
	// By is the login that answered, URL the reply and At when it was written.
	By, URL, At string
	// Passes is how many passes the phase had recorded when it was applied, set
	// by ApplyAnswer.
	Passes int64
}

func (a Answer) doc() obj {
	out := obj{"question": a.Question, "option": a.Option, "by": a.By, "url": a.URL, "at": a.At, "passes": a.Passes}
	for key, v := range map[string]string{"finding": a.Finding, "step": a.Step, "how": a.How} {
		if v != "" {
			out[key] = v
		}
	}
	return out
}

func answersOf(ledger obj) []Answer {
	var out []Answer
	for _, raw := range ledgerdoc.AsList(ledger["answers"]) {
		a := raw.(obj)
		text := func(key string) string { return ledgerdoc.AsString(a[key]) }
		out = append(out, Answer{Question: text("question"), Option: text("option"), Finding: text("finding"), Step: text("step"),
			How: text("how"), By: text("by"), URL: text("url"), At: text("at"), Passes: ledgerdoc.AsInt(a["passes"])})
	}
	return out
}

// Answers is every answer applied to the phase, oldest first.
func (l *Ledger) Answers() []Answer { return answersOf(l.doc) }

// OwnerAnswer is the last answer applied about the finding, and false when
// there is none.
func (l *Ledger) OwnerAnswer(fingerprint string) (Answer, bool) {
	for _, a := range slices.Backward(answersOf(l.doc)) {
		if a.Finding == fingerprint {
			return a, true
		}
	}
	return Answer{}, false
}

// Cleared reports whether the owner cleared the prompt-injection finding. It
// holds for every later pass, whose review file lists the finding again.
func (l *Ledger) Cleared(fingerprint string) bool {
	return cleared(l.doc)[fingerprint]
}

func cleared(ledger obj) map[string]bool {
	out := map[string]bool{}
	for _, a := range answersOf(ledger) {
		if a.Option == AnswerCleared {
			out[a.Finding] = true
		}
	}
	return out
}

// bugAnswers is the last deferral or direction the owner gave for each finding.
func bugAnswers(ledger obj) map[string]Answer {
	out := map[string]Answer{}
	for _, a := range answersOf(ledger) {
		if a.Option == AnswerDefer || a.Option == AnswerDirect {
			out[a.Finding] = a
		}
	}
	return out
}

// answers reports whether a decides what pass left open: the finding as a later
// pass leaves it is another question.
func (a Answer) answers(pass int64) bool {
	return a.Option != "" && pass <= a.Passes
}

// DueAnswers is each deferral and direction the next recorded pass carries out,
// by fingerprint. None is due once the phase has taken the most passes there
// are: a deferral given then is carried out with no pass to record it.
func (l *Ledger) DueAnswers() map[string]Answer { return dueAnswers(l.doc) }

func dueAnswers(ledger obj) map[string]Answer {
	taken := passes(ledger)
	due := bugAnswers(ledger)
	maps.DeleteFunc(due, func(_ string, a Answer) bool { return a.Passes != taken || taken >= RaiseCeiling })
	return due
}

// stopped is the answer that ended the loop, and nil when none did.
func stopped(ledger obj) obj {
	for _, a := range answersOf(ledger) {
		if a.Option == AnswerStop {
			return a.doc()
		}
	}
	return nil
}

// ApplyAnswer records a and its effect on the phase, and closes the question it
// answers. The caller has checked that the phase still asks the question and who
// answered it.
//
// A deferral or a direction gives the phase the passes that carry it out, never
// past RaiseCeiling, and so does More at the cap. Keep is only recorded, so the
// phase stays capped. About a rejected step, More starts
// the count of its rejected reports again and keeps its locks, since the owner
// allowed another report and not another answer. A stop closes every question: a phase that ended asks none.
func (l *Ledger) ApplyAnswer(a Answer) error {
	a.Passes = passes(l.doc)
	switch a.Option {
	case AnswerDefer:
		l.givePasses(passesPerDeferral, a)
	case AnswerDirect:
		l.givePasses(passesPerDirection, a)
	case AnswerMore:
		if a.Step == StepCap {
			l.givePasses(passesPerExtension, a)
			break
		}
		if err := l.retryStep(); err != nil {
			return err
		}
	}
	doc := a.doc()
	doc["applied"] = now()
	l.doc["answers"] = append(ledgerdoc.AsList(l.doc["answers"]), doc)
	l.CloseQuestions(func(q Question) bool { return a.Option != AnswerStop && q.ID != a.Question })
	return nil
}

// givePasses has the phase take n passes past those it had when a was applied,
// never past RaiseCeiling. A cap that allows them already stays as it is.
func (l *Ledger) givePasses(n int64, a Answer) {
	from, to := ledgerdoc.AsInt(l.doc["max"]), min(a.Passes+n, RaiseCeiling)
	if to > from {
		l.doc["max"] = to
		l.doc["raised"] = append(ledgerdoc.AsList(l.doc["raised"]), obj{"from": from, "to": to, "at": now(), "answer": a.Question})
	}
}

// retryStep has the rejected open step take reports again.
//
// A step that began at a commit no longer in the history cannot be accounted
// for, so it is dropped and the phase opens another in its place.
func (l *Ledger) retryStep() error {
	head, err := l.home.head()
	if err != nil {
		return err
	}
	l.doc["unreliable"] = nil
	open := l.doc["open"].(obj)
	if !l.git.IsAncestor(ledgerdoc.AsString(open["head"]), head) {
		l.ClearOpen()
		return nil
	}
	delete(open, "violations")
	return nil
}

// answerSummary adds to out the answers the next pass carries out.
func answerSummary(ledger, out obj) {
	due := dueAnswers(ledger)
	var answered []any
	for _, fp := range slices.Sorted(maps.Keys(due)) {
		answered = append(answered, due[fp].doc())
	}
	if len(answered) > 0 {
		out["answered"] = answered
	}
}
