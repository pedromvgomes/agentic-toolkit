package reviewpost

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strings"

	"go.pedromvgomes.dev/agentic-toolkit/github"
	"go.pedromvgomes.dev/agentic-toolkit/reviewanswers"

	"github.com/pedromvgomes/agentic-toolkit/internal/githubapp"
)

// QuestionReviewMarker opens the body of the review that posts questions. A
// review is one only by its review marker, which that body never carries.
const QuestionReviewMarker = "<!-- agtk:owner-questions -->"

// questionTitles opens a question's thread, by what it is about.
var questionTitles = map[string]string{
	reviewanswers.AskBug:       "This bug needs your decision",
	reviewanswers.AskInjection: "This text needs your decision",
	reviewanswers.AskRejected:  "The review loop needs your decision",
}

// optionEffects says what each option does.
var optionEffects = map[string]string{
	reviewanswers.OptionDefer: "an issue is opened for the bug, saying what is still wrong, and the loop goes on. " +
		"The code stays as it is, so the bug stays in this change until that issue is done.",
	reviewanswers.OptionDirect: "write how to fix it in place of `<how>`. That gets one attempt and one more review pass, " +
		"and you are asked again if it does not work.",
	reviewanswers.OptionMore:    "the count of refused reports starts again and the step is tried again.",
	reviewanswers.OptionCleared: "you have read the text and it is harmless. It is recorded as cleared by you.",
	reviewanswers.OptionStop:    "the loop ends. The pull request stays open, and its backlog item, if it has one, is marked `agtk:failed`.",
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
func QuestionBody(q reviewanswers.Question) string {
	var b strings.Builder
	line := func(name, text string) {
		if text != "" {
			fmt.Fprintf(&b, "**%s** %s\n\n", name, text)
		}
	}
	fmt.Fprintf(&b, "%s\n\n**%s.** %s\n\n", reviewanswers.QuestionMarker(q.QuestionRef), questionTitles[q.About], oneLine(q.Why, carriedField))
	if q.Path != "" {
		line("Where:", fmt.Sprintf("`%s:%d`", clip(label(q.Path), nameCap), q.Line))
	}
	if q.About == reviewanswers.AskBug {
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
		if o == reviewanswers.OptionDirect {
			reply += " <how>"
		}
		effect := optionEffects[o]
		if o == reviewanswers.OptionMore && q.About == reviewanswers.AskRejected && len(q.Errors) == 0 {
			effect = droppedMoreEffect
		}
		fmt.Fprintf(&b, "- `%s`: %s\n", reply, effect)
	}
	b.WriteString("\n<sub>A reply counts from any account that can push to this repository.</sub>\n")
	return b.String()
}

// BuildQuestions lays questions out as the review that posts them and the
// file-level comments that follow it, one thread per question. A question whose
// line the diff does not add hangs off its file, and one whose file the change
// does not touch, or that names none, off the first file it does.
func BuildQuestions(questions []reviewanswers.Question, pr github.PullRequest, added AddedLines) (githubapp.ReviewPayload, []githubapp.FileComment) {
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
	body := fmt.Sprintf("%s\n## The review loop needs its owner\n\nIt cannot go on without a decision on %d thread(s) below. "+
		"Each says what happened and which reply decides it. This is not a review: nothing was read for it.\n",
		QuestionReviewMarker, len(questions))
	return githubapp.ReviewPayload{CommitID: pr.HeadSHA, Body: body, Event: githubapp.EventComment, Comments: comments}, files
}
