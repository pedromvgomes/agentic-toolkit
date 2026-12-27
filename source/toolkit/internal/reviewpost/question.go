package reviewpost

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/pedromvgomes/agentic-toolkit/internal/githubapp"
	"github.com/pedromvgomes/agentic-toolkit/internal/reviewloop"
)

// QuestionMarkerPrefix opens the HTML comment an Owner question's thread
// carries. It is a marker of its own, so a question is never read as a finding,
// as a carried one or as a review.
const QuestionMarkerPrefix = "<!-- agtk:question "

// questionMarkerVersion is the version of the marker's fields.
const questionMarkerVersion = "v1"

// QuestionReviewMarker opens the body of the review that posts questions. A
// review is one only by its review marker, which that body never carries.
const QuestionReviewMarker = "<!-- agtk:owner-questions -->"

// What a question is about.
const (
	// AskBug is a bug the loop tries no further fix of.
	AskBug = "bug"
	// AskInjection is a standing prompt-injection finding.
	AskInjection = "injection"
	// AskRejected is a step of the loop that takes no further report.
	AskRejected = "rejected"
	// AskCap is a phase that took every pass its cap allows.
	AskCap = "cap"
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
	// Finding is the fingerprint asked about, and empty for a rejected step and the cap.
	Finding string
	Pass    int64
	Options []string
}

// Question is an Owner question as its thread states it.
type Question struct {
	QuestionRef
	// About is one of the Ask constants, and Step the rejected step of an
	// AskRejected and reviewloop.StepCap of an AskCap.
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

// markerValue is s as one value of the marker: through label, so that it opens no
// marker of its own, and without the spaces that would add a field.
func markerValue(s string) string { return strings.ReplaceAll(label(s), " ", "_") }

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

// questionTitles opens a question's thread, by what it is about.
var questionTitles = map[string]string{
	AskBug:       "This bug needs your decision",
	AskInjection: "This text needs your decision",
	AskRejected:  "The review loop needs your decision",
	AskCap:       "The review loop used every pass it had",
}

// optionEffects says what each option does.
var optionEffects = map[string]string{
	OptionDefer: "an issue is opened for the bug, saying what is still wrong, and the loop goes on. " +
		"The code stays as it is, so the bug stays in this change until that issue is done.",
	OptionDirect: "write how to fix it in place of `<how>`. That gets one attempt and one more review pass, " +
		"and you are asked again if it does not work.",
	OptionMore:    "the count of refused reports starts again and the step is tried again.",
	OptionCleared: "you have read the text and it is harmless. It is recorded as cleared by you.",
	OptionStop:    "the loop ends. The pull request stays open, and its backlog item, if it has one, is marked `agtk:failed`.",
}

// capMoreEffect is what OptionMore does on an AskCap of a phase that took taken
// passes. The loop asks no more once it took the most it can.
func capMoreEffect(taken int64) string {
	switch left := reviewloop.RaiseCeiling - taken; {
	case left == 1:
		return "the loop gets its last pass, which reviews those commits. You are not asked again after it."
	case left == 2:
		return "the loop gets its last two passes: one reviews those commits, and one reviews what that changes. You are not asked again after them."
	}
	return "the loop gets two more passes: one reviews those commits, and one reviews what that changes. " +
		"You are asked again if fixes are still unreviewed after them."
}

// droppedMoreEffect is what OptionMore does on an AskRejected with no refused
// report: the step's start left the history, so no report of it can be judged.
const droppedMoreEffect = "the step is dropped, and the loop goes on from the last one it recorded."

// questionErrors is the most refusals a rejected step's question lists.
const questionErrors = 10

// triedInFull is the most findings of a chain a question shows unfolded.
const triedInFull = 3

// QuestionBody renders q as its thread's markdown, which starts with its marker: the
// thread is known by how it opens.
//
// Everything quoted from a finding or from a run's report is clipped, on one
// line and through prose, so it neither opens a marker nor adds an option of its
// own.
func QuestionBody(q Question) string {
	var b strings.Builder
	line := func(name, text string) {
		if text != "" {
			fmt.Fprintf(&b, "**%s** %s\n\n", name, text)
		}
	}
	fmt.Fprintf(&b, "%s\n\n**%s.** %s\n\n", QuestionMarker(q.QuestionRef), questionTitles[q.About], oneLine(q.Why, carriedField))
	if q.Path != "" {
		line("Where:", fmt.Sprintf("`%s:%d`", clip(label(q.Path), nameCap), q.Line))
	}
	if q.About == AskBug {
		line("The bug:", oneLine(q.Issue, carriedField))
		line("What triggers it:", cmp.Or(oneLine(q.Trigger, carriedField), fmt.Sprintf("see the thread of finding `%s`.", label(q.Finding))))
		if q.ReachableBy != "" {
			line("What reaches it:", "`"+clip(label(q.ReachableBy), nameCap)+"`")
		}
	}
	line("Who loses what:", oneLine(q.Loses, carriedField))
	if len(q.Tried) > 0 {
		folded := len(q.Tried) > triedInFull
		if folded {
			fmt.Fprintf(&b, "<details><summary><b>What was tried:</b> %d findings and their fixes</summary>\n\n", len(q.Tried))
		} else {
			b.WriteString("**What was tried:**\n\n")
		}
		for _, a := range q.Tried {
			fmt.Fprintf(&b, "- pass %d, `%s:%d`, %s", a.Pass, clip(label(a.Path), nameCap), a.Line, oneLine(a.Outcome, carriedField))
			if issue := oneLine(a.Issue, carriedField); issue != "" {
				fmt.Fprintf(&b, ": %s", issue)
			}
			b.WriteString("\n")
		}
		if folded {
			b.WriteString("\n</details>\n")
		}
		b.WriteString("\n")
	}
	if q.Redesigned != "" {
		fmt.Fprintf(&b, "The bug came from the review before this pull request, where its chain of fixes `%s` was already redesigned once. "+
			"The finding's own thread lists what was tried there.\n\n", label(q.Redesigned))
	}
	if len(q.Errors) > 0 {
		b.WriteString("**Why the reports were refused:**\n\n")
		for _, e := range q.Errors[:min(len(q.Errors), questionErrors)] {
			fmt.Fprintf(&b, "- %s\n", oneLine(e, carriedField))
		}
		if rest := len(q.Errors) - questionErrors; rest > 0 {
			fmt.Fprintf(&b, "- and %d more\n", rest)
		}
		b.WriteString("\n")
	}
	b.WriteString("**To decide, reply on this thread with one of these lines:**\n\n")
	for _, o := range q.Options {
		reply := "agtk: " + o
		if o == OptionDirect {
			reply += " <how>"
		}
		effect := optionEffects[o]
		switch {
		case o != OptionMore:
		case q.About == AskCap:
			effect = capMoreEffect(q.Pass)
		case q.About == AskRejected && len(q.Errors) == 0:
			effect = droppedMoreEffect
		}
		fmt.Fprintf(&b, "- `%s`: %s\n", reply, effect)
	}
	if q.About == AskCap {
		b.WriteString("\nThe loop waits for no answer. To leave the change as it stands, resolve this thread. Approval still needs a complete review of the head.\n")
	}
	b.WriteString("\n<sub>A reply counts from any account that can push to this repository.</sub>\n")
	return b.String()
}

// BuildQuestions lays questions out as the review that posts them and the
// file-level comments that follow it, one thread per question. A question whose
// line the diff does not add hangs off its file, and one whose file the change
// does not touch, or that names none, off the first file it does.
func BuildQuestions(questions []Question, pr githubapp.PullRequest, added AddedLines) (githubapp.ReviewPayload, []githubapp.FileComment) {
	comments, files := []githubapp.ReviewComment{}, []githubapp.FileComment{}
	for _, q := range questions {
		if added.holds(q.Path, q.Line) {
			comments = append(comments, githubapp.ReviewComment{Path: q.Path, Line: q.Line, Side: githubapp.SideRight, Body: QuestionBody(q)})
			continue
		}
		path := q.Path
		if paths := slices.Sorted(maps.Keys(added)); !added.touches(path) && len(paths) > 0 {
			path = paths[0]
		}
		files = append(files, githubapp.FileComment{CommitID: pr.HeadSHA, Path: path, Body: QuestionBody(q)})
	}
	why := fmt.Sprintf("## The review loop needs its owner\n\nIt cannot go on without a decision on %d thread(s) below. "+
		"Each says what happened and which reply decides it.", len(questions))
	// The cap is asked about alone, and nothing waits for its answer.
	if questions[0].About == AskCap {
		why = "## The review loop can take more passes\n\nIt has used the passes its cap allows. The thread below offers its owner more."
	}
	body := fmt.Sprintf("%s\n%s This is not a review: nothing was read for it.\n", QuestionReviewMarker, why)
	return githubapp.ReviewPayload{CommitID: pr.HeadSHA, Body: body, Event: githubapp.EventComment, Comments: comments}, files
}
