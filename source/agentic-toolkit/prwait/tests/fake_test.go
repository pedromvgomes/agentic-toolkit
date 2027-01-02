package tests

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"go.pedromvgomes.dev/agentic-toolkit/github"
)

const (
	headA = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	headB = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
)

// state is what GitHub answers on one poll.
type state struct {
	pr        github.PullRequest
	workflows []github.WorkflowRun
	runs      []github.CheckRun
	statuses  []github.CommitStatus
	comments  []github.IssueComment
	threads   []github.ReviewThread
	// err fails the poll's check run read.
	err error
	// atHead are the pull requests at the head, and number 7 alone when nil.
	atHead []int
	// workflowsErr fails the poll's GitHub Actions workflow run read.
	workflowsErr error
}

// fakeReader answers poll n with states[n-1], and the last state for every
// poll after the list ends.
type fakeReader struct {
	states []state
	polls  int
	// shas are the commits the check reads were asked about.
	shas []string
	// viewerErrs fail the viewer reads in turn; once they run out the viewer
	// read answers login, or viewer when login is empty.
	login       string
	viewerErrs  []error
	viewerCalls int
}

// viewer is the login every fake token belongs to.
const viewer = "agent-bot"

func (f *fakeReader) current() state {
	return f.states[min(f.polls, len(f.states))-1]
}

func (f *fakeReader) ReadPullRequest(context.Context, int) (github.PullRequest, error) {
	f.polls++
	return f.current().pr, nil
}

func (f *fakeReader) ReadWorkflowRuns(context.Context, string) ([]github.WorkflowRun, error) {
	s := f.current()
	return s.workflows, s.workflowsErr
}

func (f *fakeReader) ReadPullRequestsAtHead(_ context.Context, owner, headRef, sha string) ([]int, error) {
	s := f.current()
	if owner != s.pr.HeadOwner || headRef != s.pr.HeadRef || sha != s.pr.HeadSHA {
		return nil, fmt.Errorf("asked for %s:%s at %s", owner, headRef, sha)
	}
	if s.atHead == nil {
		return []int{7}, nil
	}
	return s.atHead, nil
}

func (f *fakeReader) ReadCheckRuns(_ context.Context, sha string) ([]github.CheckRun, error) {
	f.shas = append(f.shas, sha)
	s := f.current()
	return s.runs, s.err
}

func (f *fakeReader) ReadCommitStatuses(context.Context, string) (github.CombinedStatus, error) {
	return github.CombinedStatus{State: "success", Statuses: f.current().statuses}, nil
}

func (f *fakeReader) ReadIssueComments(context.Context, int) ([]github.IssueComment, error) {
	return f.current().comments, nil
}

func (f *fakeReader) ReadReviewThreads(context.Context, int) ([]github.ReviewThread, error) {
	return f.current().threads, nil
}

func (f *fakeReader) ReadViewer(context.Context) (string, error) {
	f.viewerCalls++
	if f.viewerCalls <= len(f.viewerErrs) {
		return "", f.viewerErrs[f.viewerCalls-1]
	}
	return cmp.Or(f.login, viewer), nil
}

// fakeClock advances only when slept on.
type fakeClock struct {
	now    time.Time
	sleeps []time.Duration
}

func newClock() *fakeClock {
	return &fakeClock{now: time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)}
}

func (c *fakeClock) Now() time.Time { return c.now }

func (c *fakeClock) Sleep(_ context.Context, d time.Duration) error {
	c.sleeps = append(c.sleeps, d)
	c.now = c.now.Add(d)
	return nil
}

func open(head string) github.PullRequest {
	return github.PullRequest{
		Number: 7, State: "open", HeadSHA: head, BaseSHA: strings.Repeat("c", 40),
		HeadRef: "feat", HeadRepo: "o/r", HeadOwner: "o",
	}
}

func run(name, status, conclusion string) github.CheckRun {
	return github.CheckRun{Name: name, Status: status, Conclusion: conclusion, HTMLURL: "https://github.com/o/r/runs/" + name}
}

func status(name, st string) github.CommitStatus {
	return github.CommitStatus{Context: name, State: st, TargetURL: "https://ci.example/" + name}
}

var errTransient = errors.New("GitHub answered 502")
