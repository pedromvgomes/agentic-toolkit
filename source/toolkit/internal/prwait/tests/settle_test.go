package tests

import (
	"context"
	"testing"
	"time"

	"github.com/pedromvgomes/agentic-toolkit/internal/githubapp"
	"github.com/pedromvgomes/agentic-toolkit/internal/prwait"
)

func waitWith(reader *fakeReader, clock *fakeClock, opts prwait.Options) prwait.Result {
	opts.Number, opts.Poll, opts.Cap, opts.Clock = 7, time.Minute, time.Hour, clock
	return prwait.Wait(context.Background(), reader, opts)
}

func TestAFailureWaitsForTheChecksStillRunningBeforeItNeedsAction(t *testing.T) {
	reader := &fakeReader{states: []state{
		{pr: open(headA), runs: []githubapp.CheckRun{run("lint", "completed", "failure"), run("test", "in_progress", "")}},
		{pr: open(headA), runs: []githubapp.CheckRun{run("lint", "completed", "failure"), run("test", "completed", "success")}},
	}}
	res := waitWith(reader, newClock(), prwait.Options{})
	if res.Verdict != prwait.ActionNeeded || res.Polls != 2 {
		t.Fatalf("verdict %q after %d polls, want action-needed after 2", res.Verdict, res.Polls)
	}
	if len(res.Pending) != 0 || len(res.Failing) != 1 {
		t.Errorf("pending %+v, failing %+v", res.Pending, res.Failing)
	}
}

func TestAFailureThatClearsWhileOtherChecksRunDoesNotNeedAction(t *testing.T) {
	reader := &fakeReader{states: []state{
		{pr: open(headA), runs: []githubapp.CheckRun{run("test", "completed", "failure"), run("slow", "in_progress", "")}},
		{pr: open(headA), runs: []githubapp.CheckRun{run("test", "completed", "success"), run("slow", "completed", "success")}},
	}}
	res := waitWith(reader, newClock(), prwait.Options{})
	if res.Verdict != prwait.Clean || res.Polls != 2 {
		t.Errorf("verdict %q after %d polls, want clean after 2", res.Verdict, res.Polls)
	}
}

func TestAWaitingThreadWaitsForTheChecksStillRunning(t *testing.T) {
	thread := []githubapp.ReviewThread{{Path: "a.go", Body: "**Finding**: x", LastAuthor: "alice"}}
	reader := &fakeReader{states: []state{
		{pr: open(headA), runs: []githubapp.CheckRun{run("test", "in_progress", "")}, threads: thread},
		{pr: open(headA), runs: []githubapp.CheckRun{run("test", "completed", "success")}, threads: thread},
	}}
	res := waitWith(reader, newClock(), prwait.Options{})
	if res.Verdict != prwait.ActionNeeded || res.Polls != 2 || len(res.WaitingThreads) != 1 {
		t.Errorf("verdict %q after %d polls, waiting %+v", res.Verdict, res.Polls, res.WaitingThreads)
	}
}

func TestACapReachedWithAFailureStillPendingNamesBoth(t *testing.T) {
	reader := &fakeReader{states: []state{{pr: open(headA), runs: []githubapp.CheckRun{run("lint", "completed", "failure"), run("slow", "in_progress", "")}}}}
	res := waitWith(reader, newClock(), prwait.Options{})
	if res.Verdict != prwait.CapReached {
		t.Fatalf("verdict %q, want cap-reached", res.Verdict)
	}
	if len(res.Failing) != 1 || res.Failing[0].Name != "lint" || len(res.Pending) != 1 || res.Pending[0].Name != "slow" {
		t.Errorf("failing %+v, pending %+v", res.Failing, res.Pending)
	}
}

func TestFailFastEndsOnTheFirstFailureWhileChecksStillRun(t *testing.T) {
	reader := &fakeReader{states: []state{
		{pr: open(headA), runs: []githubapp.CheckRun{run("lint", "completed", "failure"), run("test", "in_progress", "")}},
	}}
	res := waitWith(reader, newClock(), prwait.Options{FailFast: true})
	if res.Verdict != prwait.ActionNeeded || res.Polls != 1 || len(res.Pending) != 1 {
		t.Errorf("verdict %q after %d polls, pending %+v; want action-needed after 1 with the running check named", res.Verdict, res.Polls, res.Pending)
	}
}

func TestAPendingReferralHoldsTheWaitOnlyWhenAskedTo(t *testing.T) {
	cleared := []githubapp.CommitStatus{status("lydite/referral", "success")}
	held := []githubapp.CommitStatus{status("lydite/referral", "pending")}
	build := []githubapp.CheckRun{run("build", "completed", "success")}
	reader := func() *fakeReader {
		return &fakeReader{states: []state{
			{pr: open(headA), runs: build, statuses: held},
			{pr: open(headA), runs: build, statuses: cleared},
		}}
	}
	if res := waitWith(reader(), newClock(), prwait.Options{}); res.Verdict != prwait.Clean || res.Polls != 1 || !res.ReferralPending {
		t.Errorf("default: verdict %q after %d polls, referral %v; want clean after 1 with the referral reported", res.Verdict, res.Polls, res.ReferralPending)
	}
	res := waitWith(reader(), newClock(), prwait.Options{WaitForReferral: true})
	if res.Verdict != prwait.Clean || res.Polls != 2 || res.ReferralPending {
		t.Errorf("wait-for-referral: verdict %q after %d polls, referral %v; want clean after 2 once cleared", res.Verdict, res.Polls, res.ReferralPending)
	}
}

func TestAReferralNeverClearedEndsAtTheCapNamingIt(t *testing.T) {
	reader := &fakeReader{states: []state{{
		pr:       open(headA),
		runs:     []githubapp.CheckRun{run("build", "completed", "success")},
		statuses: []githubapp.CommitStatus{status("lydite/referral", "pending")},
	}}}
	res := waitWith(reader, newClock(), prwait.Options{WaitForReferral: true})
	if res.Verdict != prwait.CapReached || len(res.Pending) != 1 || res.Pending[0].Name != "lydite/referral" || !res.ReferralPending {
		t.Errorf("verdict %q, pending %+v, referral %v", res.Verdict, res.Pending, res.ReferralPending)
	}
}

func TestAFailureIsNotHeldBehindAReferralWaitingForAPerson(t *testing.T) {
	reader := &fakeReader{states: []state{{
		pr:       open(headA),
		runs:     []githubapp.CheckRun{run("test", "completed", "failure")},
		statuses: []githubapp.CommitStatus{status("lydite/referral", "pending")},
	}}}
	res := waitWith(reader, newClock(), prwait.Options{WaitForReferral: true})
	if res.Verdict != prwait.ActionNeeded || res.Polls != 1 {
		t.Errorf("verdict %q after %d polls, want action-needed after 1", res.Verdict, res.Polls)
	}
}

func TestACapReachedOnAFailedReadStillReportsTheLyditeDetailOfTheLastGoodPoll(t *testing.T) {
	reader := &fakeReader{states: []state{
		{
			pr:       open(headA),
			runs:     []githubapp.CheckRun{run("lint", "completed", "failure"), run("slow", "in_progress", "")},
			comments: []githubapp.IssueComment{{ID: 1, Author: "lydite[bot]", Body: redComment}},
		},
		{pr: open(headA), err: errTransient},
	}}
	res := prwait.Wait(context.Background(), reader, prwait.Options{Number: 7, Poll: time.Minute, Cap: 90 * time.Second, Clock: newClock()})
	if res.Verdict != prwait.CapReached || res.Polls != 3 || len(res.Failing) != 1 {
		t.Fatalf("verdict %q after %d polls, failing %+v", res.Verdict, res.Polls, res.Failing)
	}
	if res.Lydite == nil || res.Lydite.Verdict != "red" {
		t.Errorf("lydite detail = %+v, want the red comment read on the last good poll", res.Lydite)
	}
}

func TestAClosedPullRequestCarriesNoLyditeDetailFromAnEarlierPoll(t *testing.T) {
	closed := open(headA)
	closed.State = "closed"
	reader := &fakeReader{states: []state{
		{
			pr:       open(headA),
			runs:     []githubapp.CheckRun{run("lint", "completed", "failure"), run("slow", "in_progress", "")},
			comments: []githubapp.IssueComment{{ID: 1, Author: "lydite[bot]", Body: redComment}},
		},
		{pr: closed},
	}}
	res := waitWith(reader, newClock(), prwait.Options{})
	if res.Verdict != prwait.Closed || res.Lydite != nil {
		t.Errorf("verdict %q, lydite %+v; want closed with no detail", res.Verdict, res.Lydite)
	}
}

func TestACapReachedWithNoFailureCarriesNoLyditeDetail(t *testing.T) {
	reader := &fakeReader{states: []state{{
		pr:       open(headA),
		runs:     []githubapp.CheckRun{run("slow", "in_progress", "")},
		comments: []githubapp.IssueComment{{ID: 1, Author: "lydite[bot]", Body: redComment}},
	}}}
	res := waitWith(reader, newClock(), prwait.Options{})
	if res.Verdict != prwait.CapReached || res.Lydite != nil {
		t.Errorf("verdict %q, lydite %+v; want cap-reached with no detail when nothing failed", res.Verdict, res.Lydite)
	}
}
