package reviewanswers

import (
	"cmp"
	"strconv"
	"strings"

	"go.pedromvgomes.dev/agentic-toolkit/github"
	"go.pedromvgomes.dev/agentic-toolkit/posttext"
	"go.pedromvgomes.dev/agentic-toolkit/reviewloop"
)

// QuestionMarkerPrefix opens the HTML comment an Owner question's thread
// carries. It is a marker of its own, so a question is never read as a finding,
// as a carried one or as a review.
const QuestionMarkerPrefix = "<!-- agtk:question "

// questionMarkerVersion is the version of the marker's fields.
const questionMarkerVersion = "v1"

// What a question is about.
const (
	// AskBug is a bug the loop tries no further fix of.
	AskBug = "bug"
	// AskInjection is a standing prompt-injection finding.
	AskInjection = "injection"
	// AskRejected is a step of the loop that takes no further report.
	AskRejected = "rejected"
)

// The options a question offers. A reply takes one as "agtk: <option>".
const (
	OptionDefer   = reviewloop.AnswerDefer
	OptionDirect  = reviewloop.AnswerDirect
	OptionMore    = reviewloop.AnswerMore
	OptionCleared = reviewloop.AnswerCleared
	OptionStop    = reviewloop.AnswerStop
)

// QuestionRef is what a question's marker says: which question it is, and what
// approval reads, which has the pull request alone to go by.
type QuestionRef struct {
	// ID names one asking. The same subject asked again after an answer has
	// another.
	ID string
	// Finding is the fingerprint asked about, and empty for a rejected step.
	Finding string
	Pass    int64
	Options []string
}

// Question is an Owner question as its thread states it.
type Question struct {
	QuestionRef
	// About is one of the Ask constants, and Step the rejected step of an
	// AskRejected.
	About, Step string
	Path        string
	Line        int
	// Why is why the loop cannot go on without an answer.
	Why string
	// Issue and Trigger are the finding's claim and its failure scenario, and
	// ReachableBy and Loses what its triage said.
	Issue, Trigger, ReachableBy, Loses string
	// Redesigned names the chain the finding was carried from, redesigned before the
	// pull request.
	Redesigned string
	Tried      []Attempt
	// Errors is why the reports of a rejected step were refused, and empty when
	// none was.
	Errors []string
}

// Attempt is one finding of a bug's chain and what became of it.
type Attempt struct {
	Pass    int64
	Path    string
	Line    int64
	Issue   string
	Outcome string
}

// questionOpening is how the marker of the question id names starts, and so how its
// thread does.
func questionOpening(id string) string {
	return QuestionMarkerPrefix + questionMarkerVersion + " id=" + markerValue(id) + " "
}

// markerValue is s as one value of the marker: through posttext.Label, so that it
// opens no marker of its own, and without the spaces that would add a field.
func markerValue(s string) string { return strings.ReplaceAll(posttext.Label(s), " ", "_") }

// Asks reports whether body opens the thread of the question id names. It says
// nothing of who wrote it.
func Asks(body, id string) bool { return strings.HasPrefix(body, questionOpening(id)) }

// QuestionMarker renders r.
func QuestionMarker(r QuestionRef) string {
	fields := []string{"pass=" + strconv.FormatInt(r.Pass, 10), "options=" + markerValue(strings.Join(r.Options, ","))}
	if r.Finding != "" {
		fields = append(fields, "finding="+markerValue(r.Finding))
	}
	return questionOpening(r.ID) + strings.Join(fields, " ") + " -->"
}

// ParseQuestionMarker reads the one question marker body carries. A body that
// carries none, or more than one, asks nothing.
//
// It says what the text claims, never who wrote it: a caller that acts on a
// question checks its author.
func ParseQuestionMarker(body string) (QuestionRef, bool) {
	_, rest, found := strings.Cut(body, QuestionMarkerPrefix)
	if !found || strings.Contains(rest, QuestionMarkerPrefix) {
		return QuestionRef{}, false
	}
	text, _, closed := strings.Cut(rest, "-->")
	fields := strings.Fields(text)
	if !closed || len(fields) == 0 || fields[0] != questionMarkerVersion {
		return QuestionRef{}, false
	}
	values := map[string]string{}
	for _, f := range fields[1:] {
		key, value, _ := strings.Cut(f, "=")
		values[key] = value
	}
	r := QuestionRef{ID: values["id"], Finding: values["finding"]}
	r.Pass, _ = strconv.ParseInt(values["pass"], 10, 64)
	if v := values["options"]; v != "" {
		r.Options = strings.Split(v, ",")
	}
	return r, r.ID != ""
}

// AskedAfter reports whether question a, on thread on, was asked after b, on
// thread than, for approval, which has the threads alone to go by. The pass each
// names only settles a tie: a ledger lost to a rewritten history starts its passes
// at 1 again.
func AskedAfter(a QuestionRef, on github.AnsweredThread, b QuestionRef, than github.AnsweredThread) bool {
	return cmp.Or(cmp.Compare(on.CreatedAt, than.CreatedAt), cmp.Compare(a.Pass, b.Pass)) > 0
}
