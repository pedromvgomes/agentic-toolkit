package tests

import (
	"context"
	"errors"
	"strings"
	"testing"

	"go.pedromvgomes.dev/agentic-toolkit/github"
	"go.pedromvgomes.dev/agentic-toolkit/reviewanswers"

	"github.com/pedromvgomes/agentic-toolkit/internal/review"
	"github.com/pedromvgomes/agentic-toolkit/internal/reviewpost"
	"github.com/pedromvgomes/agentic-toolkit/internal/reviewrun"
)

// permissions are the accounts the owner-question cases reply from.
var permissions = map[string]github.Permission{
	"owner":  {Permission: "admin", RoleName: "admin"},
	"agent":  {Permission: "write", RoleName: "write"},
	"reader": {Permission: "read", RoleName: "read"},
}

func (f *fakeGitHub) ReadPermission(_ context.Context, login string) (github.Permission, error) {
	f.permissionReads++
	if perm, ok := permissions[login]; ok {
		return perm, nil
	}
	return github.Permission{}, errors.New("GitHub is down")
}

// saying is a reply of who, as a collaborator whatever their access is.
func saying(who, body string) github.ThreadReply {
	return github.ThreadReply{Author: who, Body: body, AuthorAssociation: github.AssociationCollaborator}
}

// question is the resolved thread of the App's question about a finding as pass
// left it.
func question(fingerprint, about string, pass int64, replies ...github.ThreadReply) github.AnsweredThread {
	options := []string{reviewanswers.OptionDefer, reviewanswers.OptionDirect, reviewanswers.OptionStop}
	if about == reviewanswers.AskInjection {
		options = []string{reviewanswers.OptionCleared, reviewanswers.OptionStop}
	}
	body := reviewpost.QuestionBody(reviewanswers.Question{About: about, QuestionRef: reviewanswers.QuestionRef{
		ID: fingerprint + "." + string(rune('0'+pass)), Finding: fingerprint, Pass: pass, Options: options}})
	return github.AnsweredThread{
		ReviewThread: github.ReviewThread{Path: "a.go", Resolved: true, Body: body, ByViewer: true},
		Replies:      replies,
	}
}

func aboutBug(replies ...github.ThreadReply) github.AnsweredThread {
	return question(red, reviewanswers.AskBug, 3, replies...)
}

// bothChains is the RED finding as the head's review reports it, and as an
// earlier review did that the head's read on from.
func bothChains() map[string][]github.SubmittedReview {
	return map[string][]github.SubmittedReview{
		"the head's review": {reviewOf(true, answerable(red, review.SeverityRed))},
		"an earlier review": {reviewAt(earlier, "", true, answerable(red, review.SeverityRed)), reviewAt(head, earlier, true)},
	}
}

func approves(t *testing.T, reviews []github.SubmittedReview, threads ...github.AnsweredThread) (bool, string) {
	t.Helper()
	gh := &fakeGitHub{reviews: reviews, threads: threads}
	outcome, err := approve(gh)
	if err != nil {
		t.Fatal(err)
	}
	return gh.sent != nil, missing(outcome.Refusals)
}

// A finding its owner deferred or cleared no longer blocks once its own thread
// and the question's are resolved, whichever review made it.
func TestTheOwnersAnswerClearsAFinding(t *testing.T) {
	left := answer("this one is left for a person")
	for name, reviews := range bothChains() {
		for answered, q := range map[string]github.AnsweredThread{
			"defer":   aboutBug(saying("owner", "agtk: defer")),
			"cleared": question(red, reviewanswers.AskInjection, 3, saying("agent", "agtk: cleared")),
		} {
			if ok, said := approves(t, reviews, threadFor(red, left), q); !ok {
				t.Errorf("%s in %s was refused:\n%s", answered, name, said)
			}
			if ok, _ := approves(t, reviews, threadFor(red), q); !ok {
				t.Errorf("%s in %s was refused where the finding's thread has no reply", answered, name)
			}
			if ok, _ := approves(t, reviews, open(threadFor(red, left)), q); ok {
				t.Errorf("%s in %s was approved with the finding's thread open", answered, name)
			}
			if ok, _ := approves(t, reviews, threadFor(red, left), open(q)); ok {
				t.Errorf("%s in %s was approved with the question's thread open", answered, name)
			}
		}
	}
}

// Every reply that decides nothing leaves the finding blocking, although its
// own thread carries a writer's reply and both threads are resolved.
func TestAQuestionNobodyAnsweredKeepsItsFindingBlocking(t *testing.T) {
	forged := aboutBug(saying("owner", "agtk: defer"))
	forged.ByViewer, forged.RootAuthor = false, "owner"
	truncated := aboutBug(saying("owner", "agtk: defer"))
	truncated.Truncated = true
	app := saying("agtk-code-review", "agtk: defer")
	app.Bot, app.ByViewer = true, true

	for name, c := range map[string]struct {
		q    github.AnsweredThread
		says string
	}{
		"no reply":                {aboutBug(), "no reply on it counts"},
		"a reader's answer":       {aboutBug(saying("reader", "agtk: defer")), "reader cannot push"},
		"the App's answer":        {aboutBug(app), "may not answer it"},
		"an unreadable author":    {aboutBug(saying("owner", "agtk: defer"), saying("ghost", "agtk: stop")), "could not be read"},
		"more replies than read":  {truncated, "holds more than the 20 comments that are read"},
		"an option not offered":   {aboutBug(saying("owner", "agtk: cleared")), "not \"cleared\""},
		"a stop":                  {aboutBug(saying("owner", "agtk: stop")), "answered stop"},
		"a deferral taken back":   {aboutBug(saying("owner", "agtk: defer"), saying("owner", "agtk: stop")), "answered stop"},
		"the finding's own reply": {aboutBug(saying("owner", "yes, resolve it")), "no reply on it counts"},
	} {
		for chain, reviews := range bothChains() {
			ok, said := approves(t, reviews, threadFor(red, answer("a redesign failed, so its owner decides")), c.q)
			if ok || !strings.Contains(said, red) || !strings.Contains(said, c.says) || !strings.Contains(said, "agtk: defer") {
				t.Errorf("%s, %s: approved %v, want a refusal that says %q:\n%s", name, chain, ok, c.says, said)
			}
		}
	}
	if ok, said := approves(t, bothChains()["the head's review"], threadFor(red), forged); ok || !strings.Contains(said, red) {
		t.Errorf("a question somebody else wrote cleared a finding:\n%s", said)
	}
	if ok, said := approves(t, bothChains()["an earlier review"], threadFor(red), forged); ok || !strings.Contains(said, red) {
		t.Errorf("a question somebody else wrote cleared an earlier finding:\n%s", said)
	}
}

// Anybody can write any number of replies, so an approval reads an account's access
// once, across every question.
func TestAnApprovalReadsEachAccountsAccessOnce(t *testing.T) {
	noise := saying("reader", "agtk: defer")
	gh := &fakeGitHub{reviews: bothChains()["the head's review"], threads: []github.AnsweredThread{
		aboutBug(noise, noise), question(amber, reviewanswers.AskBug, 3, noise, noise)}}
	if _, err := approve(gh); err != nil || gh.permissionReads != 1 {
		t.Errorf("four replies of one account cost %d reads: %v", gh.permissionReads, err)
	}
}

// An answer decides the finding its question names and no other.
func TestAnAnswerClearsOnlyTheFindingItsQuestionNames(t *testing.T) {
	reviews := []github.SubmittedReview{reviewOf(true, answerable(red, review.SeverityRed), answerable(amber, review.SeverityAmber))}
	ok, said := approves(t, reviews, threadFor(red), threadFor(amber), aboutBug(saying("owner", "agtk: defer")))
	if ok || !strings.Contains(said, amber) || strings.Contains(said, red) {
		t.Errorf("one answer about %s leaves:\n%s", red, said)
	}
}

// A finding asked about again waits for the newer answer, in whatever order the
// threads are read.
func TestTheNewestQuestionAboutAFindingDecides(t *testing.T) {
	deferred := question(red, reviewanswers.AskBug, 3, saying("owner", "agtk: defer"))
	again := question(red, reviewanswers.AskBug, 5)
	directed := question(red, reviewanswers.AskBug, 2, saying("owner", "agtk: direct hold the lock"))
	for name, reviews := range bothChains() {
		for _, threads := range [][]github.AnsweredThread{{threadFor(red, answer("x")), deferred, again}, {again, deferred, threadFor(red, answer("x"))}} {
			if ok, _ := approves(t, reviews, threads...); ok {
				t.Errorf("%s: an older deferral answered a newer question", name)
			}
		}
		if ok, said := approves(t, reviews, threadFor(red), deferred, directed); !ok {
			t.Errorf("%s: a deferral that followed a direction was refused:\n%s", name, said)
		}
	}
}

// A ledger lost to a rewritten history starts its passes at 1 again, so the
// newest question is the one asked last and not the one of the highest pass.
func TestTheQuestionAskedLastDecidesWhateverItsPass(t *testing.T) {
	deferred := question(red, reviewanswers.AskBug, 3, saying("owner", "agtk: defer"))
	stopped := question(red, reviewanswers.AskBug, 1, saying("owner", "agtk: stop"))
	deferred.CreatedAt, stopped.CreatedAt = "2026-01-02T03:00:00Z", "2026-01-03T03:00:00Z"
	for name, reviews := range bothChains() {
		if ok, _ := approves(t, reviews, threadFor(red, answer("x")), deferred, stopped); ok {
			t.Errorf("%s: an older deferral of a higher pass was read over a newer stop", name)
		}
	}
}

// A direction has the code changed, so its finding is cleared as any fixed one
// is: a reply that says so, on a resolved thread, once the head's review no
// longer reports it.
func TestADirectedFindingIsHeldToTheRuleOfAFixedOne(t *testing.T) {
	q := aboutBug(saying("owner", "agtk: direct hold the lock"))
	if ok, said := approves(t, bothChains()["an earlier review"], threadFor(red, answer("fixed in abc123")), q); !ok {
		t.Errorf("a directed fix was refused:\n%s", said)
	}
	if ok, _ := approves(t, bothChains()["the head's review"], threadFor(red, answer("fixed in abc123")), q); ok {
		t.Error("a finding the head's review still reports was cleared by a direction")
	}
}

// The Fixer defers a finding by a reply on its own thread, which is no answer.
func TestTheFixersDeferralClearsNothing(t *testing.T) {
	deferral := answer("Deferred, not fixed in this change.\n\nTracked in: acme/widgets#9")
	if ok, _ := approves(t, bothChains()["the head's review"], threadFor(red, deferral)); ok {
		t.Error("the Fixer's deferral cleared a finding of the head's review")
	}
	for name, reviews := range bothChains() {
		if ok, _ := approves(t, reviews, open(threadFor(red, deferral))); ok {
			t.Errorf("%s: the Fixer's deferral cleared a finding whose thread waits for a person", name)
		}
	}
}

// A finding carried from the local phase is one of the pull request's first
// review, and resolving its thread is no answer.
func TestACarriedFindingBlocksWhenItsThreadIsOnlyResolved(t *testing.T) {
	carried := threadFor(red)
	carried.Body += reviewpost.CarriedMarker(reviewrun.Carried{Outcome: "carried", Redesigned: "aaaaaaaaaaaa"})
	for name, reviews := range bothChains() {
		if ok, _ := approves(t, reviews, carried); ok {
			t.Errorf("%s: a carried finding was approved over with no answer", name)
		}
	}
}

// The post that asks a question sits on the head it was asked at, as a review
// GitHub lists. It read nothing, so it neither is a review of that head nor
// replaces the one before it.
func TestTheReviewThatPostsAQuestionIsNotAReview(t *testing.T) {
	payload, _ := reviewpost.BuildQuestions([]reviewanswers.Question{{About: reviewanswers.AskBug, QuestionRef: reviewanswers.QuestionRef{
		ID: "x.1", Finding: red, Options: []string{reviewanswers.OptionDefer}}}}, github.PullRequest{HeadSHA: head}, nil)
	post := github.SubmittedReview{CommitSHA: head, Body: payload.Body, ByViewer: true}
	if ok, said := approves(t, []github.SubmittedReview{post}); ok || !strings.Contains(said, "carries no review by this installation") {
		t.Errorf("a post of questions counts as a review:\n%s", said)
	}
	if ok, _ := approves(t, []github.SubmittedReview{reviewOf(true, answerable(red, review.SeverityRed)), post}, threadFor(red)); ok {
		t.Error("a post of questions replaced the head's review")
	}
}
