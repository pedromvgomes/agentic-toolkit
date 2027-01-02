package reviewapprove

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"go.pedromvgomes.dev/agentic-toolkit/github"
	"go.pedromvgomes.dev/agentic-toolkit/reviewanswers"

	"github.com/pedromvgomes/agentic-toolkit/internal/review"
	"github.com/pedromvgomes/agentic-toolkit/internal/reviewrun"
)

// Refusal is one reason this head may not be approved.
//
// What is missing and what would answer it, separately, because a refusal that
// only names the state leaves the person who typed the command to guess the
// act — and the whole design rests on there being an act available for every
// refusal but one.
type Refusal struct {
	// Missing is what does not hold.
	Missing string
	// Remedy is what would make it hold, and is empty only for the deadlock
	// that has no remedy but a change to the code.
	Remedy string
}

// Inputs is everything the gate decides from.
//
// A value rather than a client, so the decision is a function of what the pull
// request says and nothing else: the reads happen once, in one place, and the
// gate cannot reach the network to answer a question it should have asked for.
type Inputs struct {
	// Number is the pull request, for a remedy that names the command.
	Number int
	// Head is the commit an approval would be bound to.
	Head string
	// Floor is the severity at or above which a finding obliges an answer.
	Floor review.Severity
	// Reviews are every review on the pull request, oldest first.
	Reviews []github.SubmittedReview
	// BaseChangedAt is when the base branch was last replaced or rewritten, and
	// zero when it never was.
	BaseChangedAt time.Time
	// Threads are every comment thread on it, with the replies on each.
	Threads []github.AnsweredThread
	// Owner is what the newest Owner question about each finding came to, by
	// fingerprint. A finding no question names is absent.
	Owner map[string]OwnerAnswer
}

// Check reports every reason this head may not be approved.
//
// Every reason rather than the first. Somebody who has to run the command five
// times to discover five refusals learns the gate is an obstacle; somebody
// told all five once can answer them.
//
// Nothing overrides what it returns. There is no flag that approves anyway,
// because one would make each of these a checklist rather than a control, and
// the person who would type it is the one the gate exists to slow down.
func Check(in Inputs) []Refusal {
	reviewed, found := LastReview(in.Reviews, in.Head)
	if !found {
		// Nothing else is knowable. A pull request whose head carries no
		// review of this installation's has no findings to weigh and no
		// verdict to read, and listing the threads it happens to carry
		// alongside that would suggest they were the obstacle.
		return []Refusal{{
			Missing: fmt.Sprintf("%s carries no review by this installation", in.Head),
			Remedy:  fmt.Sprintf("agtk code-review run --pr %d", in.Number),
		}}
	}

	marker := reviewed.ReviewMarker
	var refusals []Refusal
	if !marker.Complete {
		refusals = append(refusals, Refusal{
			Missing: "that review did not reach a verdict, so what it did not find is unknown rather than absent",
			Remedy:  rerunRemedy(in.Number, marker.Complete),
		})
	} else {
		refusals = append(refusals, outdated(in)...)
	}
	refusals = append(refusals, deadlocks(marker)...)
	refusals = append(refusals, unanswered(in, marker)...)
	if marker.Since != "" {
		refusals = append(refusals, carried(in, marker)...)
	}
	refusals = append(refusals, unresolved(in.Threads)...)
	return refusals
}

// outdated reports a review the approval would rest on that was not submitted
// after the base branch last changed.
//
// Changing or force-pushing the base keeps the head and its reviews and gives
// the pull request a diff they did not read. Every link of the chain is held to
// it, because a later review that read on from an earlier one leaves what the
// new base added to the diff to that earlier one. GitHub's times are whole
// seconds, so a review in the same second may be the earlier of the two.
func outdated(in Inputs) []Refusal {
	if in.BaseChangedAt.IsZero() {
		return nil
	}
	chain, _ := ReviewChain(in.Reviews, in.Head)
	for _, r := range chain {
		at, err := time.Parse(time.RFC3339, r.SubmittedAt)
		if err == nil && at.After(in.BaseChangedAt) {
			continue
		}
		missing := fmt.Sprintf("the review of %s was not submitted after the base branch last changed, at %s, so it may have read another diff",
			r.Head, in.BaseChangedAt.Format(time.RFC3339))
		if err != nil {
			missing = fmt.Sprintf("the review of %s has the unreadable time %q, and the base branch has changed, so it may have read another diff",
				r.Head, r.SubmittedAt)
		}
		return []Refusal{{Missing: missing, Remedy: rerunRemedy(in.Number, true)}}
	}
	return nil
}

// rerunRemedy is the command that reviews this head again.
//
// --force only where it is actually needed. A review run suppresses a re-run
// on a head whose newest review reached a verdict and on no other, so a
// complete review is the one case a plain run declines to pass. Naming the
// flag anywhere else sends someone reaching for an override nothing is
// stopping them without — and telling a person to force their way past a
// review that examined nothing is the advice this whole distinction exists to
// stop giving.
func rerunRemedy(number int, complete bool) string {
	if complete {
		return fmt.Sprintf("agtk code-review run --pr %d --force", number)
	}
	return fmt.Sprintf("agtk code-review run --pr %d", number)
}

// MarkedReview is what a posted review's marker says, and when GitHub says the
// review was submitted.
type MarkedReview struct {
	reviewrun.ReviewMarker
	// SubmittedAt is as github.SubmittedReview gives it.
	SubmittedAt string
}

// LastReview finds the newest review this installation posted against head,
// and reads back what it found.
//
// Exported because two commands turn on it and they must not disagree. A
// review run reads it to decide whether this head has already been reviewed,
// and approval reads it to decide whether that review may be approved. Two
// selections would let a head count as reviewed by one and unreviewed by the
// other, which is a pull request that refuses to be re-reviewed and refuses to
// be approved.
//
// This installation's own, because anyone who can review a pull request can
// type the characters that open a review marker, and one claiming a clean
// review of the current head would be an approval somebody granted themselves
// by commenting.
//
// The newest, because a head re-reviewed with --force carries two, and the
// later one is what the pull request now says. The marker's own head is
// checked against the commit as well as GitHub's: a body can be edited after
// it is posted, and a marker describing another commit is not a review of this
// one whatever the review is attached to.
func LastReview(reviews []github.SubmittedReview, head string) (MarkedReview, bool) {
	var (
		found  MarkedReview
		anyYet bool
	)
	for _, r := range reviews {
		if !r.ByViewer || r.CommitSHA != head {
			continue
		}
		marker, ok := reviewrun.ParseReviewMarker(r.Body)
		if !ok || marker.Head != head {
			continue
		}
		found, anyYet = MarkedReview{marker, r.SubmittedAt}, true
	}
	return found, anyYet
}

// LastCompleteReview finds the newest review this installation posted that
// reached a verdict, on any head.
//
// It is what a pull request re-review reads on from. The same three checks
// LastReview makes apply — this installation's own, a marker that parses, and
// a marker naming the commit GitHub attached the review to — because a review
// read on from is one whose findings the next review does not repeat, and a
// review somebody else wrote must not be able to take findings off the table.
func LastCompleteReview(reviews []github.SubmittedReview) (reviewrun.ReviewMarker, bool) {
	var (
		found  reviewrun.ReviewMarker
		anyYet bool
	)
	for _, r := range reviews {
		if !r.ByViewer {
			continue
		}
		marker, ok := reviewrun.ParseReviewMarker(r.Body)
		if !ok || marker.Head != r.CommitSHA || !marker.Complete {
			continue
		}
		found, anyYet = marker, true
	}
	return found, anyYet
}

// ReviewChain walks from the review of head back to a review that read the
// whole change, through each review's Since.
//
// A review that read only Since..Head speaks for the whole change only together
// with the review it read on from, so approval reads the chain and not only its
// newest link. Every link after the first must be a complete review of exactly
// the commit the link before it names: a Since pointing at a review that did
// not reach a verdict, or at none at all, leaves part of the change read by
// nobody, and the chain is reported broken rather than cut short.
//
// The chain is returned newest first, the review of head included. It is
// intact only when it ends at a review with no Since.
func ReviewChain(reviews []github.SubmittedReview, head string) ([]MarkedReview, bool) {
	marker, found := LastReview(reviews, head)
	if !found {
		return nil, false
	}
	chain := []MarkedReview{marker}
	seen := map[string]bool{head: true}
	for marker.Since != "" {
		// A cycle cannot come from agtk, whose Since is always an ancestor of
		// its Head, and is refused rather than followed.
		if seen[marker.Since] {
			return chain, false
		}
		seen[marker.Since] = true
		previous, found := LastReview(reviews, marker.Since)
		if !found || !previous.Complete {
			return chain, false
		}
		chain = append(chain, previous)
		marker = previous
	}
	return chain, true
}

// carried reports the findings earlier reviews in the chain made that the
// review of head, reading only what changed since, did not repeat.
//
// A finding the review of head did not repeat is not thereby fixed: that review
// never read the code it points at unless the code changed. So a carried
// finding is cleared by a statement on its thread and never by its absence —
// marked a false positive, or answered by somebody who can push and then
// resolved. The answer says what was done about it; resolving says the
// conversation it opened is over. A thread resolved with no answer, or
// answered and left open, is neither.
//
// A finding whose owner was asked about it is cleared by their answer. A reply
// on its own thread does not stand in for one, because the loop replies there
// itself to say that the owner decides. Only a direction leaves it to that
// reply: it has the code changed, and the reply says how.
//
// A carried finding that reached no thread blocks nothing, as it did when it
// was reported — unless it quotes an instruction addressed at the reviewer.
// That one is a deadlock that only a review of the whole change can lift,
// because no delta review reads the code it names unless that code changed.
func carried(in Inputs, head reviewrun.ReviewMarker) []Refusal {
	chain, intact := ReviewChain(in.Reviews, in.Head)
	if !intact {
		return []Refusal{{
			Missing: fmt.Sprintf("%s was reviewed only from %s, and no complete review covers the change up to that commit, "+
				"so part of it was read by nobody", in.Head, head.Since),
			Remedy: fmt.Sprintf("agtk code-review run --pr %d --full", in.Number),
		}}
	}

	reported := map[string]bool{}
	for _, f := range head.Findings {
		reported[f.Fingerprint] = true
	}
	byFingerprint := agtkThreads(in.Threads)
	var refusals []Refusal
	for _, earlier := range chain[1:] {
		for _, f := range earlier.Findings {
			if reported[f.Fingerprint] {
				continue
			}
			reported[f.Fingerprint] = true
			if f.Injected && !f.Answerable {
				refusals = append(refusals, Refusal{
					Missing: fmt.Sprintf("%s, carried from the review of %s, quotes an instruction addressed at the reviewer "+
						"and names no path a comment can hang off", f.Fingerprint, earlier.Head),
					Remedy: fmt.Sprintf("remove the text, then agtk code-review run --pr %d --full", in.Number),
				})
				continue
			}
			if !f.Answerable || !f.Severity.AtOrAbove(in.Floor) {
				continue
			}
			thread, found := byFingerprint[f.Fingerprint]
			if !found {
				refusals = append(refusals, Refusal{
					Missing: fmt.Sprintf("%s %s, carried from the review of %s, carries no thread on this pull request",
						f.Severity, f.Fingerprint, earlier.Head),
					Remedy: fmt.Sprintf("agtk code-review run --pr %d --full", in.Number),
				})
				continue
			}
			if _, cleared := clearedBy(thread); cleared {
				continue
			}
			owner, asked := in.Owner[f.Fingerprint]
			if owner.clears(thread) {
				continue
			}
			if asked && owner.Option != reviewanswers.OptionDirect {
				refusals = append(refusals, owner.refusal(in.Number, fmt.Sprintf("%s %s on %s, carried from the review of %s",
					f.Severity, f.Fingerprint, threadLocation(thread), earlier.Head)))
				continue
			}
			if thread.Resolved && answeredByWriter(thread) {
				continue
			}
			refusals = append(refusals, Refusal{
				Missing: fmt.Sprintf("%s %s on %s, carried from the review of %s, is neither marked a false positive "+
					"nor answered and resolved", f.Severity, f.Fingerprint, threadLocation(thread), earlier.Head),
				Remedy: fmt.Sprintf("reply on that thread saying what was done, from an account that can push, and resolve it; "+
					"or start a reply with %q", markingForm),
			})
		}
	}
	return refusals
}

// answeredByWriter reports whether anybody who can push replied on a thread.
func answeredByWriter(thread github.AnsweredThread) bool {
	for _, reply := range thread.Replies {
		if reply.CanWrite() {
			return true
		}
	}
	return false
}

// deadlocks reports the prompt-injection findings agtk could give nobody a
// thread to answer on.
//
// The one refusal with no remedy in it. The material under review addresses
// the reviewer, there is nothing to reply to, and the way past is to remove
// the text — ADR 0007.
func deadlocks(marker reviewrun.ReviewMarker) []Refusal {
	var stuck []string
	for _, f := range marker.Findings {
		if f.Injected && !f.Answerable {
			stuck = append(stuck, f.Fingerprint)
		}
	}
	if len(stuck) == 0 {
		return nil
	}
	return []Refusal{{
		Missing: fmt.Sprintf("%d finding(s) quote an instruction addressed at the reviewer and name no path a comment can hang off (%s)",
			len(stuck), strings.Join(stuck, ", ")),
	}}
}

// unanswered reports the findings at or above the floor that nobody has
// answered.
//
// A finding is answered by changing the code, in which case the next review
// does not report it and it is not here, by saying on its thread that it is
// not a defect, or by its owner's answer to a question about it. Those are the
// three ways, and each is an act on the pull request.
func unanswered(in Inputs, marker reviewrun.ReviewMarker) []Refusal {
	byFingerprint := agtkThreads(in.Threads)
	var refusals []Refusal
	for _, f := range marker.Findings {
		if !f.Answerable || !f.Severity.AtOrAbove(in.Floor) {
			continue
		}
		thread, carried := byFingerprint[f.Fingerprint]
		if !carried {
			// The review says it gave this finding a comment and the pull
			// request does not carry one, so the request that would have
			// opened the thread did not land. Nobody can answer a thread that
			// is not there, and re-posting it is the only act that helps.
			refusals = append(refusals, Refusal{
				Missing: fmt.Sprintf("%s %s carries no thread on this pull request, so there is nothing to answer on",
					f.Severity, f.Fingerprint),
				Remedy: rerunRemedy(in.Number, marker.Complete),
			})
			continue
		}
		if _, cleared := clearedBy(thread); cleared {
			continue
		}
		if owner, asked := in.Owner[f.Fingerprint]; owner.clears(thread) {
			continue
		} else if asked {
			refusals = append(refusals, owner.refusal(in.Number, fmt.Sprintf("%s %s on %s", f.Severity, f.Fingerprint, threadLocation(thread))))
			continue
		}
		missing := fmt.Sprintf("%s %s on %s is neither fixed nor marked a false positive",
			f.Severity, f.Fingerprint, threadLocation(thread))
		if thread.Truncated {
			// A marking past the cut is a marking approval did not read, and
			// refusing on what it cannot see is the safe half of that.
			missing += ", and its replies were too many to read whole"
		}
		refusals = append(refusals, Refusal{
			Missing: missing,
			Remedy:  fmt.Sprintf("change the code, or start a reply on that thread with %q, from an account that can push", markingForm),
		})
	}
	return refusals
}

// agtkThreads keys the threads this installation opened by the finding each
// carries.
//
// The root comment alone. A reply is written by whoever replied, so it may
// assert that a finding is wrong and may never assert which finding it is —
// and a fingerprint marker in a comment somebody else wrote is a claim about
// identity from an author who does not hold it.
func agtkThreads(threads []github.AnsweredThread) map[string]github.AnsweredThread {
	out := map[string]github.AnsweredThread{}
	for _, thread := range threads {
		if !thread.ByViewer {
			continue
		}
		version, fingerprint, ok := reviewrun.ParseFingerprintMarker(thread.Body)
		if !ok || version != reviewrun.FingerprintVersion {
			continue
		}
		out[fingerprint] = thread
	}
	return out
}

// unresolved reports the comment threads nobody has closed.
//
// Every thread, not only the ones agtk opened. A question a reviewer asked and
// nobody answered is an open conversation about this change, and approving
// over it is the thing an approval is supposed to mean did not happen.
func unresolved(threads []github.AnsweredThread) []Refusal {
	var open []string
	for _, thread := range threads {
		if !thread.Resolved {
			open = append(open, threadLocation(thread))
		}
	}
	if len(open) == 0 {
		return nil
	}
	sort.Strings(open)
	return []Refusal{{
		Missing: fmt.Sprintf("%d comment thread(s) are unresolved: %s", len(open), strings.Join(open, ", ")),
		Remedy:  "resolve each of them on the pull request",
	}}
}

// threadLocation names where a thread hangs, for a refusal somebody has to act
// on.
func threadLocation(thread github.AnsweredThread) string {
	if thread.Path == "" {
		return "this pull request"
	}
	return thread.Path
}
