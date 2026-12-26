package reviewloop

import (
	"crypto/rand"
	"slices"
	"strconv"
	"strings"

	"github.com/pedromvgomes/agentic-toolkit/internal/ledgerdoc"
)

// Question is a question the phase asks its owner, as the ledger holds it under
// questions.
//
// It is saved before it is posted and completed once its thread is found, so a run
// that dies between the two leaves enough to find the thread by, or to know that
// there is none.
type Question struct {
	// ID is the question's own, drawn at random when it is first saved. Its thread
	// opens with it, so a thread that carries it was written after that.
	ID string
	// Finding is the fingerprint asked about, and Step the rejected step with its
	// Pass; one of them is empty.
	Finding, Step string
	Pass          int64
	Options       []string
	// Thread is the id of the comment that opens the question's thread, and Bot the
	// login that wrote it. They are zero until the thread is found.
	Thread int64
	Bot    string
	// Run is the relay's run that was handed the question to post, and zero when
	// none was.
	Run int64
	// Closed reports that the phase waits for no answer to it.
	Closed bool
}

// Subject is what the question is about, whichever asking it is.
func (q Question) Subject() string {
	if q.Finding != "" {
		return q.Finding
	}
	return q.Step + strconv.FormatInt(q.Pass, 10)
}

func (q Question) doc() obj {
	out := obj{"id": q.ID, "pass": q.Pass, "options": ledgerdoc.StrsToAny(q.Options), "closed": q.Closed}
	for key, v := range map[string]string{"finding": q.Finding, "step": q.Step, "bot": q.Bot} {
		if v != "" {
			out[key] = v
		}
	}
	for key, v := range map[string]int64{"thread": q.Thread, "relay_run": q.Run} {
		if v != 0 {
			out[key] = v
		}
	}
	return out
}

func questionsOf(ledger obj) []Question {
	var out []Question
	for _, raw := range ledgerdoc.AsList(ledger["questions"]) {
		q := raw.(obj)
		out = append(out, Question{ID: ledgerdoc.AsString(q["id"]), Finding: ledgerdoc.AsString(q["finding"]), Step: ledgerdoc.AsString(q["step"]),
			Pass: ledgerdoc.AsInt(q["pass"]), Options: ledgerdoc.AsStrings(q["options"]), Thread: ledgerdoc.AsInt(q["thread"]),
			Bot: ledgerdoc.AsString(q["bot"]), Run: ledgerdoc.AsInt(q["relay_run"]), Closed: ledgerdoc.Truthy(q["closed"])})
	}
	return out
}

func questionDocs(questions []Question) []any {
	out := make([]any, len(questions))
	for i, q := range questions {
		out[i] = q.doc()
	}
	return out
}

// Questions is every question the phase asked, oldest first.
func (l *Ledger) Questions() []Question { return questionsOf(l.doc) }

// OpenQuestion is the question about subject that waits for an answer, and false
// when none does.
func (l *Ledger) OpenQuestion(subject string) (Question, bool) {
	for _, q := range l.Questions() {
		if !q.Closed && q.Subject() == subject {
			return q, true
		}
	}
	return Question{}, false
}

// Ask adds q to the ledger under an id of its own and returns it.
func (l *Ledger) Ask(q Question) Question {
	q.ID = strings.ToLower(rand.Text()[:12])
	l.doc["questions"] = append(ledgerdoc.AsList(l.doc["questions"]), q.doc())
	return q
}

// SetQuestion replaces the question q names by its id.
func (l *Ledger) SetQuestion(q Question) {
	questions := l.Questions()
	for i := range questions {
		if questions[i].ID == q.ID {
			questions[i] = q
		}
	}
	l.doc["questions"] = questionDocs(questions)
}

// CloseQuestions closes every open question that waits is false for.
func (l *Ledger) CloseQuestions(waits func(Question) bool) {
	questions := l.Questions()
	if len(questions) == 0 {
		return
	}
	for i := range questions {
		questions[i].Closed = questions[i].Closed || !waits(questions[i])
	}
	l.doc["questions"] = questionDocs(questions)
}

// ParseQuestions is every question the pr phase of branch asked, as data, the state
// loopstate keeps for it, holds them. State that is no ledger is an error.
func ParseQuestions(data []byte, branch string) ([]Question, error) {
	ledger, err := parseState(data, branch)
	if err != nil {
		return nil, err
	}
	return questionsOf(ledger), nil
}

// ParseInjections is the fingerprint of every prompt-injection finding that
// stands on branch, sorted: left for a person and not cleared by the owner. data is
// as ParseQuestions takes it. A finding the local phase left counts from when it is
// carried in, before any pass records it.
func ParseInjections(data []byte, branch string) ([]string, error) {
	ledger, err := parseState(data, branch)
	if err != nil {
		return nil, err
	}
	return standingLeft(ledger, slices.Concat(ledgerdoc.AsList(ledger["entries"]), ledgerdoc.AsList(ledger["carried_in"]))), nil
}

func parseState(data []byte, branch string) (obj, error) {
	doc, err := ledgerdoc.ParseJSON(data)
	if err == nil {
		err = checkShape(doc)
	}
	if err != nil {
		return nil, ledgerdoc.Refuse("the review loop's state of %s is unreadable: %v", branch, err)
	}
	return doc.(obj), nil
}
