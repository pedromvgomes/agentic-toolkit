// Package reviewapprove decides whether a reviewed head may be approved, and
// posts the approval when it may.
//
// It owns the approval event and the call that sends it, and nothing else in
// the binary names either. No code path from a review run reaches this package
// — a run that could approve the code it just reviewed is the hazard GitHub
// blocks GITHUB_TOKEN approvals to prevent, and ADR 0006 makes it a property
// of the import graph rather than of a prompt. A person types the command.
package reviewapprove

import (
	"strings"
	"unicode"

	"github.com/pedromvgomes/agentic-toolkit/internal/githubapp"
)

// Marking is what a reply says to clear a finding.
//
// A written statement rather than a click. Resolving a thread says the
// conversation is finished, which is a different claim from "this is not a
// defect", and a defect cleared by a click is the checklist this design
// removed --force to avoid.
const Marking = "agtk: false positive"

// markingForm is the first line of a reply that marks one, as a refusal asks for it.
const markingForm = Marking + ": <reason>"

// FalsePositive is one finding somebody with write access has said is not a
// defect.
type FalsePositive struct {
	// Reason is what they wrote. Required: a marking with no reason is the
	// click this asks for a sentence instead of.
	Reason string
}

// markFalsePositive reads a reply as a marking, or reports that it is not one.
//
// Written and read here, in the package that acts on it, for the reason the
// markers are written and read in one file: the syntax a refusal tells somebody
// to type and the syntax approval accepts are one format, and two definitions
// of it drift into a gate nobody can pass.
//
// The marking opens the reply, after any lines quoted with ">", and is followed
// by a punctuation mark or the end of its line, then the reason, which holds a
// letter or a digit. Anywhere else the words are talked about rather than said:
// a reply arguing against the marking, a question about it and an example of it
// in a code block clear nothing.
func markFalsePositive(body string) (FalsePositive, bool) {
	text := strings.TrimSpace(body)
	for strings.HasPrefix(text, ">") {
		_, text, _ = strings.Cut(text, "\n")
		text = strings.TrimSpace(text)
	}
	opening := text[:min(len(text), len(Marking))]
	if !strings.EqualFold(opening, Marking) {
		return FalsePositive{}, false
	}
	tail := strings.TrimLeft(text[len(opening):], " \t\r")
	reason := strings.TrimLeft(tail, "\n:.,-–—")
	if reason == tail || !strings.ContainsFunc(reason, func(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }) {
		return FalsePositive{}, false
	}
	return FalsePositive{Reason: strings.TrimSpace(reason)}, true
}

// clearedBy reports whether any reply on a thread marks its finding a false
// positive from an account that can push.
//
// Write access rather than anyone who can comment, because the author of a
// change is the party a review does not trust: a finding its own author could
// dismiss is one an injected instruction can dismiss too, which is the
// conversion ADR 0007 exists to prevent reached at the last step instead of
// the first.
func clearedBy(thread githubapp.AnsweredThread) (FalsePositive, bool) {
	for _, reply := range thread.Replies {
		if !reply.CanWrite() {
			continue
		}
		if marked, ok := markFalsePositive(reply.Body); ok {
			return marked, true
		}
	}
	return FalsePositive{}, false
}
