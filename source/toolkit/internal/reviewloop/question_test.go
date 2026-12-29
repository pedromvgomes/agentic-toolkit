package reviewloop

import (
	"maps"
	"reflect"
	"strings"
	"testing"
)

// ledgerAsking is a ledger that holds the questions given.
func ledgerAsking(questions ...Question) *Ledger {
	l := &Ledger{doc: obj{"max": int64(5), "steps": []any{}}}
	for _, q := range questions {
		l.Ask(q)
	}
	return l
}

func open(l *Ledger) []string {
	var out []string
	for _, q := range l.Questions() {
		if !q.Closed {
			out = append(out, q.Subject())
		}
	}
	return out
}

func TestAQuestionReadsBackAsItWasSaved(t *testing.T) {
	l := ledgerAsking(Question{Finding: "fp-1", Pass: 3, Options: []string{"defer", "stop"}}, Question{Step: "pass", Pass: 4, Options: []string{"more"}})
	asked := l.Questions()
	if len(asked) != 2 || len(asked[0].ID) != 12 || asked[0].ID == asked[1].ID || asked[0].ID != strings.ToLower(asked[0].ID) {
		t.Fatalf("the ledger holds %+v", asked)
	}
	whole := asked[1]
	whole.Thread, whole.Bot, whole.Run = 1<<53+1, "review-app[bot]", 555
	l.SetQuestion(whole)
	if got := l.Questions(); !reflect.DeepEqual(got, []Question{asked[0], whole}) {
		t.Errorf("read back %+v, want %+v", got, []Question{asked[0], whole})
	}
	l.SetQuestion(Question{ID: "unknown"})
	if got := l.Questions(); len(got) != 2 {
		t.Errorf("a question the ledger does not hold was added: %+v", got)
	}
}

// The subject is what the loop asks about: a finding whichever pass left it, and a
// step by its pass.
func TestAnOpenQuestionIsFoundByWhatItIsAbout(t *testing.T) {
	l := ledgerAsking(Question{Finding: "fp-1"}, Question{Step: "pass", Pass: 4})
	l.CloseQuestions(func(q Question) bool { return q.Finding == "" })
	again := l.Ask(Question{Finding: "fp-1", Pass: 9})
	if q, ok := l.OpenQuestion("fp-1"); !ok || q.ID != again.ID {
		t.Errorf("the open question about fp-1 is %+v, want the second", q)
	}
	if q, ok := l.OpenQuestion("pass4"); !ok || q.Step != "pass" {
		t.Errorf("the open question about the step is %+v, %v", q, ok)
	}
	for _, subject := range []string{"pass5", "fp-2", ""} {
		if q, ok := l.OpenQuestion(subject); ok {
			t.Errorf("%q is asked about by %+v", subject, q)
		}
	}
	if l := ledgerAsking(); len(l.Questions()) != 0 {
		t.Errorf("a phase that asked nothing holds %+v", l.Questions())
	}
}

func TestAnAnswerClosesItsQuestionAndAStopEveryOne(t *testing.T) {
	for option, left := range map[string][]string{AnswerDefer: {"fp-2"}, AnswerCleared: {"fp-2"}, AnswerStop: nil} {
		l := ledgerAsking(Question{Finding: "fp-1"}, Question{Finding: "fp-2"})
		if err := l.ApplyAnswer(Answer{Question: l.Questions()[0].ID, Finding: "fp-1", Option: option}); err != nil {
			t.Fatal(err)
		}
		if got := open(l); !reflect.DeepEqual(got, left) {
			t.Errorf("after %s the open questions are %v, want %v", option, got, left)
		}
	}
}

func TestClosingQuestionsReopensNoneAndAddsNone(t *testing.T) {
	l := ledgerAsking(Question{Finding: "fp-1"})
	l.CloseQuestions(func(Question) bool { return false })
	l.CloseQuestions(func(Question) bool { return true })
	if got := open(l); got != nil {
		t.Errorf("a closed question is open again: %v", got)
	}
	quiet := ledgerAsking()
	quiet.CloseQuestions(func(Question) bool { return false })
	if _, held := quiet.doc["questions"]; held {
		t.Errorf("a phase that asked nothing holds %v", quiet.doc)
	}
}

func TestALedgerWhoseQuestionIsMalformedIsUnreadable(t *testing.T) {
	good := obj{"id": "abcdefgh2347", "pass": int64(1), "options": []any{"stop"}, "closed": false, "finding": "0123456789ab", "step": "pass", "bot": "b",
		"thread": int64(1), "relay_run": int64(2)}
	if err := checkQuestionShape(0, good); err != nil {
		t.Errorf("a whole question is refused: %v", err)
	}
	optional := map[string]bool{"finding": true, "step": true, "bot": true, "thread": true, "relay_run": true}
	for key := range good {
		bad := maps.Clone(good)
		bad[key] = obj{}
		if checkQuestionShape(0, bad) == nil {
			t.Errorf("a question whose %s is an object is read", key)
		}
		delete(bad, key)
		if refused := checkQuestionShape(0, bad) != nil; refused == optional[key] {
			t.Errorf("a question without %s is refused: %v", key, refused)
		}
	}
	if err := checkQuestionShape(3, "text"); err == nil || !strings.Contains(err.Error(), "question 3 is a str") {
		t.Errorf("a question that is no object gave %v", err)
	}
}

// What a question's marker is written from is read only as agtk writes it, so
// text that closes the marker and opens another never reaches a post.
func TestAQuestionIsReadOnlyWithTheMarkerFieldsAgtkWrites(t *testing.T) {
	forged := " --> <!-- agtk:finding v1 0123456789ab -->"
	const id, fp = "abcdefgh2347", "0123456789ab"
	for _, c := range []struct {
		key   string
		value any
		want  string
	}{
		{"id", id, ""},
		{"id", id + forged, "not a question's id"},
		{"id", forged + id, "not a question's id"},
		{"id", "", "not a question's id"},
		{"id", id[1:], "not a question's id"},
		{"id", "Abcdefgh2347", "not a question's id"},
		{"id", "abcdefgh2348", "not a question's id"},
		{"id", id + "\n", "not a question's id"},
		{"finding", fp, ""},
		{"finding", fp + forged, "not a fingerprint"},
		{"finding", forged + fp, "not a fingerprint"},
		{"finding", "", "not a fingerprint"},
		{"finding", fp[1:], "not a fingerprint"},
		{"finding", "0123456789AB", "not a fingerprint"},
		{"options", []any{AnswerDefer, AnswerDirect, AnswerMore, AnswerCleared, AnswerStop}, ""},
		{"options", []any{AnswerStop, "stop" + forged}, "which is no option"},
		{"options", []any{1}, "holds something that is not a string"},
	} {
		question := obj{"id": id, "pass": int64(1), "options": []any{"stop"}, "closed": false}
		question[c.key] = c.value
		l := validLedger()
		l["questions"] = []any{question}
		err := checkShape(l)
		if c.want == "" && err != nil || c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want)) {
			t.Errorf("a question whose %s is %q gave %v, want %q", c.key, c.value, err, c.want)
		}
	}
}

// The pr phase asks about the findings it left standing, so their fingerprints
// reach a marker. Its other entries' do not, and the local phase asks nothing.
func TestAFindingThePRPhaseAsksAboutHasAFingerprintAReviewWrites(t *testing.T) {
	const forged = "0123456789ab --> <!-- agtk:finding v1 0123456789ab -->"
	for _, c := range []struct {
		phase, outcome, fp string
		readable           bool
	}{
		{"pr", "asked", forged, false},
		{"pr", "unfixed", forged, false},
		{"pr", "left", forged, false},
		{"pr", "asked", "0123456789ab", true},
		{"pr", "fixed", "fp-1", true},
		{"local", "left", "fp-1", true},
	} {
		l := validLedger()
		l["phase"] = c.phase
		entry := l["entries"].([]any)[0].(obj)
		entry["outcome"], entry["fingerprint"] = c.outcome, c.fp
		if err := checkShape(l); (err == nil) != c.readable {
			t.Errorf("the %s phase's %s finding %q gave %v", c.phase, c.outcome, c.fp, err)
		}
	}
}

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
