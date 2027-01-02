package tests

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"go.pedromvgomes.dev/agentic-toolkit/github"

	"github.com/pedromvgomes/agentic-toolkit/internal/githubapp"
	"github.com/pedromvgomes/agentic-toolkit/internal/review"
	"github.com/pedromvgomes/agentic-toolkit/internal/reviewapprove"
)

// fakeGitHub answers the calls approval makes, and records the one it
// writes.
type fakeGitHub struct {
	reviews    []github.SubmittedReview
	threads    []github.AnsweredThread
	threadsErr error
	// baseChangedAt and baseErr are what ReadLatestBaseChange answers.
	baseChangedAt time.Time
	baseErr       error
	// sent is the payload CreateReview was called with, and is nil when it
	// was not called at all.
	sent *githubapp.ReviewPayload
	// permissionReads counts the calls to ReadPermission.
	permissionReads int
}

func (f *fakeGitHub) ReadSubmittedReviews(context.Context, int) ([]github.SubmittedReview, error) {
	return f.reviews, nil
}

func (f *fakeGitHub) ReadAnsweredThreads(context.Context, int) ([]github.AnsweredThread, error) {
	return f.threads, f.threadsErr
}

func (f *fakeGitHub) ReadLatestBaseChange(context.Context, int) (time.Time, error) {
	return f.baseChangedAt, f.baseErr
}

func (f *fakeGitHub) CreateReview(_ context.Context, _ int, payload githubapp.ReviewPayload) (githubapp.PostedReview, error) {
	f.sent = &payload
	return githubapp.PostedReview{ID: 1, HTMLURL: "https://github.test/r/1", State: "APPROVED"}, nil
}

func approve(gh *fakeGitHub) (reviewapprove.Outcome, error) {
	return reviewapprove.Approve(context.Background(), gh, reviewapprove.Options{
		Number: 7, Head: head, Floor: review.DefaultApprovalFloor,
	})
}

// An approval is a statement about one commit. GitHub attaches a review with
// no commit_id to whatever the head is when the request lands, so one without
// it would approve a commit nobody looked at.
func TestAnApprovalIsBoundToTheHeadItWasCheckedAgainst(t *testing.T) {
	gh := &fakeGitHub{
		reviews: []github.SubmittedReview{reviewOf(true, answerable(green, review.SeverityGreen))},
		threads: []github.AnsweredThread{threadFor(green)},
	}
	outcome, err := approve(gh)
	if err != nil {
		t.Fatalf("approve: %v", err)
	}
	if !outcome.Approved() {
		t.Fatalf("a head meeting every condition was not approved: %+v", outcome.Refusals)
	}
	if gh.sent == nil {
		t.Fatal("nothing was posted")
	}
	if gh.sent.CommitID != head {
		t.Errorf("the approval is bound to %q, want the head that was checked", gh.sent.CommitID)
	}
	if gh.sent.Event != "APPROVE" {
		t.Errorf("the review was posted with event %q", gh.sent.Event)
	}
	if len(gh.sent.Comments) != 0 {
		t.Errorf("the approval carries comments: %+v", gh.sent.Comments)
	}
}

// A reader of the pull request sees a green tick from a bot and has to be able
// to tell what it means.
func TestAnApprovalSaysWhatItRestsOn(t *testing.T) {
	gh := &fakeGitHub{
		reviews: []github.SubmittedReview{reviewOf(true)},
	}
	if _, err := approve(gh); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{head, string(review.DefaultApprovalFloor), "reached a verdict", "resolved"} {
		if !strings.Contains(gh.sent.Body, want) {
			t.Errorf("the approval body does not say %q:\n%s", want, gh.sent.Body)
		}
	}
}

// A refused approval writes nothing at all. The refusal is the whole outcome,
// and a comment left behind saying why would be a second statement nobody
// asked for.
func TestARefusedApprovalPostsNothing(t *testing.T) {
	gh := &fakeGitHub{}
	outcome, err := approve(gh)
	if err != nil {
		t.Fatalf("approve: %v", err)
	}
	if outcome.Approved() || len(outcome.Refusals) == 0 {
		t.Fatalf("an unreviewed head was approved: %+v", outcome)
	}
	if gh.sent != nil {
		t.Errorf("a refused approval posted %+v", gh.sent)
	}
}

// A review run treats an unreadable thread list as a gap to report; approval
// cannot. One posts a finding twice, the other is granted over conversations
// nobody closed.
func TestApprovalRefusesToDecideWithoutTheThreads(t *testing.T) {
	gh := &fakeGitHub{
		reviews:    []github.SubmittedReview{reviewOf(true)},
		threadsErr: errors.New("GraphQL is down"),
	}
	if _, err := approve(gh); err == nil {
		t.Fatal("approval was decided without reading the comment threads")
	}
	if gh.sent != nil {
		t.Errorf("an approval was posted over an unread thread list: %+v", gh.sent)
	}
}

// A review keeps its head when the base branch changes under it, and the pull
// request then has a diff the review did not read.
func TestApprovalNeedsAReviewSubmittedAfterTheBaseChanged(t *testing.T) {
	changed := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	const before, same, after = "2026-01-02T03:04:04Z", "2026-01-02T03:04:05Z", "2026-01-02T03:04:06Z"
	at := func(r github.SubmittedReview, submitted string) github.SubmittedReview {
		r.SubmittedAt = submitted
		return r
	}
	for name, tc := range map[string]struct {
		reviews []github.SubmittedReview
		changed time.Time
		refused string
	}{
		"before":              {[]github.SubmittedReview{at(reviewOf(true), before)}, changed, "the review of " + head + " was not submitted after"},
		"in the same second":  {[]github.SubmittedReview{at(reviewOf(true), same)}, changed, "was not submitted after"},
		"after":               {[]github.SubmittedReview{at(reviewOf(true), after)}, changed, ""},
		"reviewed again":      {[]github.SubmittedReview{at(reviewOf(true), before), at(reviewOf(true), after)}, changed, ""},
		"never changed":       {[]github.SubmittedReview{at(reviewOf(true), before)}, time.Time{}, ""},
		"unreadable time":     {[]github.SubmittedReview{at(reviewOf(true), "yesterday")}, changed, `unreadable time "yesterday"`},
		"chain begins before": {[]github.SubmittedReview{at(reviewAt(earlier, "", true), before), at(reviewAt(head, earlier, true), after)}, changed, "the review of " + earlier},
		"whole chain after":   {[]github.SubmittedReview{at(reviewAt(earlier, "", true), after), at(reviewAt(head, earlier, true), after)}, changed, ""},
	} {
		t.Run(name, func(t *testing.T) {
			gh := &fakeGitHub{reviews: tc.reviews, baseChangedAt: tc.changed}
			outcome, err := approve(gh)
			if err != nil {
				t.Fatal(err)
			}
			if tc.refused == "" {
				if !outcome.Approved() {
					t.Errorf("refused:\n%s", missing(outcome.Refusals))
				}
				return
			}
			if gh.sent != nil || len(outcome.Refusals) != 1 || !strings.Contains(outcome.Refusals[0].Missing, tc.refused) ||
				outcome.Refusals[0].Remedy != "agtk code-review run --pr 7 --force" {
				t.Errorf("want one refusal saying %q, got:\n%s", tc.refused, missing(outcome.Refusals))
			}
		})
	}
}

// A base change that cannot be read is not a base that never changed.
func TestApprovalRefusesToDecideWithoutTheBaseChange(t *testing.T) {
	gh := &fakeGitHub{reviews: []github.SubmittedReview{reviewOf(true)}, baseErr: errors.New("502")}
	if _, err := approve(gh); err == nil || !strings.Contains(err.Error(), "base branch") || gh.sent != nil {
		t.Errorf("approval was decided without reading when the base changed: %v, %+v", err, gh.sent)
	}
}
