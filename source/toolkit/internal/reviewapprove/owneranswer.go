package reviewapprove

import (
	"context"
	"fmt"
	"slices"

	"go.pedromvgomes.dev/agentic-toolkit/github"
	"go.pedromvgomes.dev/agentic-toolkit/reviewanswers"
)

// OwnerAnswer is what the newest Owner question about a finding came to.
type OwnerAnswer struct {
	// Option is what the owner answered, and empty when no reply counts.
	Option string
	// Why is why no reply counts, and empty when one does.
	Why string
	// Clears is the option of the question that clears its finding.
	Clears string
	// Resolved reports whether the question's thread is.
	Resolved bool

	ref    reviewanswers.QuestionRef
	thread github.AnsweredThread
}

// clears reports whether the owner's answer clears the finding thread carries:
// both threads have to be resolved.
func (a OwnerAnswer) clears(thread github.AnsweredThread) bool {
	return a.Option != "" && a.Option == a.Clears && a.Resolved && thread.Resolved
}

// refusal is the refusal of a finding whose question did not clear it.
func (a OwnerAnswer) refusal(number int, finding string) Refusal {
	missing := finding + " waits for its owner's decision: no reply on it counts"
	switch a.Option {
	case "":
		missing += ", " + a.Why
	case a.Clears:
		missing = fmt.Sprintf("%s: its owner answered %s, which clears it once its own thread and the question's are both resolved", finding, a.Option)
	default:
		missing = fmt.Sprintf("%s: its owner answered %s, which does not clear it", finding, a.Option)
	}
	return Refusal{
		Missing: missing,
		Remedy: fmt.Sprintf("reply `agtk: %s` on its question's thread, from an account that can push, and resolve both threads; "+
			"or change the code and run agtk code-review run --pr %d --full; or start a reply on the finding's own thread with %q",
			a.Clears, number, markingForm),
	}
}

// readOwnerAnswers is what the newest Owner question about each finding came
// to, by fingerprint.
//
// It is read from the threads and from nothing else: a relay that approves reads no
// loop's state, and anybody who can push can write that. An answer older than a
// reply whose author's access cannot be read, and one on a thread that was not read
// whole, is no answer: approval refuses on what it did not see.
func readOwnerAnswers(ctx context.Context, threads []github.AnsweredThread, perms reviewanswers.PermissionReader) map[string]OwnerAnswer {
	perms = reviewanswers.ReadPermissionsOnce(perms)
	out := map[string]OwnerAnswer{}
	for _, thread := range threads {
		// The App reads these threads itself, so ByViewer knows its own and its
		// login is not needed.
		ref, ok := reviewanswers.ParseQuestionMarker(thread.Body)
		if !ok || ref.Finding == "" || !thread.ByViewer {
			continue
		}
		if newest, asked := out[ref.Finding]; asked && reviewanswers.AskedAfter(newest.ref, newest.thread, ref, thread) {
			continue
		}
		a := OwnerAnswer{Clears: reviewanswers.OptionDefer, Resolved: thread.Resolved, ref: ref, thread: thread}
		if slices.Contains(ref.Options, reviewanswers.OptionCleared) {
			a.Clears = reviewanswers.OptionCleared
		}
		answer, refused := reviewanswers.ReadAnswer(ctx, ref.Options, thread.Replies, "", perms)
		unread := slices.ContainsFunc(refused, func(r reviewanswers.RefusedReply) bool { return r.Unreadable != nil })
		switch {
		case thread.Truncated:
			a.Why = fmt.Sprintf("since its thread holds more than the %d comments that are read, so delete some of them first", github.CommentsPerThread)
		case answer != nil && !unread:
			a.Option = answer.Option
		case len(refused) > 0:
			a.Why = "since " + refused[0].Reason
		default:
			a.Why = "and none starts with `agtk:`"
		}
		out[ref.Finding] = a
	}
	return out
}
