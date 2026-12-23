package reviewpost

import (
	"cmp"
	"context"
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
	// AskRejected is a step of the loop whose reports were rejected.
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

// QuestionRef is what a question's marker says, enough for a machine with no
// ledger to act on an answer.
type QuestionRef struct {
	// ID names one asking. The same subject asked again after an answer has
	// another.
	ID    string
	About string
	// Finding is the fingerprint asked about, and empty for a rejected step.
	Finding string
	// Step is the rejected step, pass or check, and empty otherwise.
	Step string
	Pass int64
	// Passes is how many passes the phase had recorded when it asked, and
	// Reviewed the commit its last review read.
	Passes   int64
	Reviewed string
	// Ledger is the ID of the ledger that asks, and Recorded the last commit it
	// recorded, if any: the ledger is lost when the branch no longer holds it.
	Ledger, Recorded string
	// Head is the pull request's head when the question was asked.
	Head string
	// Redesign reports that the bug's chain of fixes had its redesign.
	Redesign bool
	// Redesigned names the chain the finding was carried from, redesigned
	// before the pull request.
	Redesigned string
	// Chain is the findings of the bug's chain of fixes, oldest first.
	Chain   []ChainLink
	Options []string
}

// ChainLink is one finding of a chain and the commit that fixed it, if any.
type ChainLink struct {
	Finding, Commit string
}

// Subject is what the question is about, whatever the asking.
func (r QuestionRef) Subject() string {
	if r.Finding != "" {
		return r.Finding
	}
	return r.Step + strconv.FormatInt(r.Pass, 10)
}

// Question is an Owner question as its thread states it.
type Question struct {
	QuestionRef
	Path string
	Line int
	// Why is why the loop cannot go on without an answer.
	Why string
	// Issue and Trigger are the finding's claim and its failure scenario, and
	// ReachableBy and Loses what its triage said.
	Issue, Trigger, ReachableBy, Loses string
	Tried                              []Attempt
	// Errors is why the reports of a rejected step were refused.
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

// QuestionMarker renders r.
func QuestionMarker(r QuestionRef) string {
	fields := []string{questionMarkerVersion, "id=" + r.ID, "about=" + r.About}
	add := func(key, value string) {
		if value != "" {
			fields = append(fields, key+"="+value)
		}
	}
	add("ledger", r.Ledger)
	add("finding", r.Finding)
	add("step", r.Step)
	add("pass", strconv.FormatInt(r.Pass, 10))
	add("passes", strconv.FormatInt(r.Passes, 10))
	add("reviewed", r.Reviewed)
	add("recorded", r.Recorded)
	add("head", r.Head)
	if r.Redesign {
		add("redesign", "yes")
	}
	add("redesigned", r.Redesigned)
	links := make([]string, len(r.Chain))
	for i, l := range r.Chain {
		links[i] = l.Finding
		if l.Commit != "" {
			links[i] += "@" + l.Commit
		}
	}
	add("chain", strings.Join(links, ","))
	add("options", strings.Join(r.Options, ","))
	return QuestionMarkerPrefix + strings.Join(fields, " ") + " -->"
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
	r := QuestionRef{ID: values["id"], About: values["about"], Ledger: values["ledger"], Finding: values["finding"], Step: values["step"],
		Head: values["head"], Reviewed: values["reviewed"], Recorded: values["recorded"], Redesign: values["redesign"] == "yes", Redesigned: values["redesigned"]}
	r.Pass, _ = strconv.ParseInt(values["pass"], 10, 64)
	r.Passes, _ = strconv.ParseInt(values["passes"], 10, 64)
	if v := values["chain"]; v != "" {
		for _, link := range strings.Split(v, ",") {
			finding, commit, _ := strings.Cut(link, "@")
			r.Chain = append(r.Chain, ChainLink{Finding: finding, Commit: commit})
		}
	}
	if v := values["options"]; v != "" {
		r.Options = strings.Split(v, ",")
	}
	return r, r.ID != "" && r.Subject() != ""
}

// OpenQuestion reports whether thread asks a question that is not resolved and has
// no answer that counts, as ReadAnswer judges it. replies reads the pull request's
// threads with their replies, and is called only when somebody other than whoever
// asked spoke last. A question whose replies cannot be read is open.
func OpenQuestion(ctx context.Context, thread githubapp.ReviewThread, replies func() ([]githubapp.AnsweredThread, error), perms PermissionReader) bool {
	ref, ok := ParseQuestionMarker(thread.Body)
	if !ok || thread.Resolved {
		return false
	}
	if strings.EqualFold(thread.LastAuthor, thread.RootAuthor) {
		return true
	}
	threads, err := replies()
	if err != nil {
		return true
	}
	return !slices.ContainsFunc(threads, func(t githubapp.AnsweredThread) bool {
		if t.Body != thread.Body || t.RootAuthor != thread.RootAuthor {
			return false
		}
		answer, _ := ReadAnswer(ctx, ref, t, t.RootAuthor, perms)
		return answer != nil
	})
}

// questionTitles opens a question's thread, by what it is about.
var questionTitles = map[string]string{
	AskBug:       "This bug needs your decision",
	AskInjection: "This text needs your decision",
	AskRejected:  "The review loop needs your decision",
}

// optionEffects says what each option does.
var optionEffects = map[string]string{
	OptionDefer: "an issue is opened for the bug, the patches that did not work are taken out, and the loop goes on. " +
		"The bug stays in this change until that issue is done.",
	OptionDirect: "write how to fix it in place of `<how>`. That gets one attempt and one more review pass, " +
		"and you are asked again if it does not work.",
	OptionMore:    "the count of refused reports starts again and the step is tried again.",
	OptionCleared: "you have read the text and it is harmless. It is recorded as cleared by you.",
	OptionStop:    "the loop ends. The pull request stays open, and its backlog item, if it has one, is marked `agtk:failed`.",
}

// questionErrors is the most refusals a rejected step's question lists.
const questionErrors = 10

// triedInFull is the most findings of a chain a question shows unfolded.
const triedInFull = 3

// QuestionBody renders q as its thread's markdown.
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
	fmt.Fprintf(&b, "**%s.** %s\n\n", questionTitles[q.About], oneLine(q.Why, carriedField))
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
		fmt.Fprintf(&b, "- `%s`: %s\n", reply, optionEffects[o])
	}
	fmt.Fprintf(&b, "\n<sub>A reply counts from any account that can push to this repository.</sub>\n\n%s\n", QuestionMarker(q.QuestionRef))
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
	body := fmt.Sprintf("%s\n## The review loop needs its owner\n\nIt cannot go on without a decision on %d thread(s) below. "+
		"Each says what happened and which reply decides it. This is not a review: nothing was read for it.\n",
		QuestionReviewMarker, len(questions))
	return githubapp.ReviewPayload{CommitID: pr.HeadSHA, Body: body, Event: githubapp.EventComment, Comments: comments}, files
}
