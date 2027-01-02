package reviewloop

import (
	"reflect"
	"strings"
	"testing"
)

// A loop that asked nothing has no question, and state nobody can read is never that.
func TestTheQuestionsOfABranchAreReadFromItsStateAlone(t *testing.T) {
	r := newRepo(t)
	r.share()
	r.mustBeginPR()
	if asked, err := ParseQuestions(r.state(), "feat"); asked != nil || err != nil {
		t.Errorf("a loop that asked nothing asks %+v: %v", asked, err)
	}
	l, _, err := Load(r.dir, "pr")
	if err != nil {
		t.Fatal(err)
	}
	q := l.Ask(Question{Finding: "0123456789ab", Options: []string{"stop"}})
	if err := l.Save(); err != nil {
		t.Fatal(err)
	}
	if asked, err := ParseQuestions(r.state(), "feat"); err != nil || !reflect.DeepEqual(asked, []Question{q}) {
		t.Errorf("read %+v, %v; want %+v", asked, err, q)
	}
	for name, body := range map[string]string{"empty": "", "not JSON": "{", "no ledger": `{"questions": []}`,
		"a question that is none": `{"version":1,"phase":"pr","branch":"feat","max":5,"created":"t","unreliable":null,"open":null,"steps":[],"entries":[],"questions":["x"]}`} {
		if _, err := ParseQuestions([]byte(body), "feat"); err == nil || !strings.Contains(err.Error(), "the review loop's state of feat is unreadable") {
			t.Errorf("state that is %s gave %v", name, err)
		}
	}
}

// A question about a step the loop does not open holds nobody up, while the
// ledger it is stored in still holds it open.
func TestAQuestionAboutNoStepOfTheLoopIsReadClosed(t *testing.T) {
	r := newRepo(t)
	r.share()
	r.mustBeginPR()
	l, _, err := Load(r.dir, "pr")
	if err != nil {
		t.Fatal(err)
	}
	other := l.Ask(Question{Step: "cap", Pass: 1, Options: []string{"stop"}})
	pass := l.Ask(Question{Step: "pass", Pass: 1, Options: []string{"stop"}})
	if err := l.Save(); err != nil {
		t.Fatal(err)
	}
	if _, open := l.OpenQuestion(other.Subject()); !open {
		t.Error("the ledger holds the question as closed")
	}
	other.Closed = true
	if asked, err := ParseQuestions(r.state(), "feat"); err != nil || !reflect.DeepEqual(asked, []Question{other, pass}) {
		t.Errorf("read %+v, %v; want %+v", asked, err, []Question{other, pass})
	}
}

// The threads of a loop that started over stay on the pull request, so what they
// ask is kept as settled.
func TestALoopThatStartsOverKeepsItsQuestionsClosed(t *testing.T) {
	r := newRepo(t)
	r.share()
	r.mustBeginPR()
	one := r.commit("a.go", 1)
	r.push()
	r.recordPR(one)
	l, _, err := Load(r.dir, "pr")
	if err != nil {
		t.Fatal(err)
	}
	q := l.Ask(Question{Finding: "0123456789ab", Options: []string{"stop"}})
	if err := l.Save(); err != nil {
		t.Fatal(err)
	}
	r.git("reset", "--quiet", "--hard", "HEAD~1")
	r.commit("a.go", 2)
	r.push()
	wantFields(t, "after the rewrite", r.mustBeginPR(), map[string]any{"ledger_state": "lost"})
	q.Closed = true
	if asked, err := ParseQuestions(r.state(), "feat"); err != nil || !reflect.DeepEqual(asked, []Question{q}) {
		t.Errorf("the new loop holds %+v, %v; want %+v", asked, err, q)
	}
}
