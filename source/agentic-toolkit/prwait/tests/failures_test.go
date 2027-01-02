package tests

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"go.pedromvgomes.dev/agentic-toolkit/github"
	"go.pedromvgomes.dev/agentic-toolkit/prwait"
)

// failing is a reader whose read named fails cannot be made.
type failing struct {
	*fakeReader
	fails string
}

func (f failing) errOf(read string) error {
	if f.fails == read {
		return errTransient
	}
	return nil
}

func (f failing) ReadPullRequest(ctx context.Context, n int) (github.PullRequest, error) {
	pr, _ := f.fakeReader.ReadPullRequest(ctx, n)
	return pr, f.errOf("pull request")
}

func (f failing) ReadWorkflowRuns(context.Context, string) ([]github.WorkflowRun, error) {
	return nil, f.errOf("workflow runs")
}

func (f failing) ReadCommitStatuses(context.Context, string) (github.CombinedStatus, error) {
	return github.CombinedStatus{}, f.errOf("commit statuses")
}

func (f failing) ReadIssueComments(context.Context, int) ([]github.IssueComment, error) {
	return nil, f.errOf("comments")
}

func (f failing) ReadReviewThreads(context.Context, int) ([]github.ReviewThread, error) {
	return nil, f.errOf("review threads")
}

// A read that fails is never taken for an empty answer, which would call a pull request
// clean that has a failure or a thread nobody read, and the error says which read it was.
func TestAPollThatCannotMakeOneReadGivesNoVerdict(t *testing.T) {
	green := []state{{pr: open(headA), runs: []github.CheckRun{run("build", "completed", "success")}}}
	opts := prwait.Options{Number: 7, Poll: time.Minute, Cap: time.Hour, Clock: newClock()}
	if res := prwait.Wait(context.Background(), failing{&fakeReader{states: green}, ""}, opts); res.Verdict != prwait.Clean {
		t.Fatalf("with every read made the verdict is %q, want clean", res.Verdict)
	}
	for _, read := range []string{"pull request", "workflow runs", "commit statuses", "comments", "review threads"} {
		res := prwait.Wait(context.Background(), failing{&fakeReader{states: green}, read}, opts)
		if res.Verdict != prwait.CouldNotRead || !errors.Is(res.Err, errTransient) || !strings.Contains(res.Err.Error(), read) {
			t.Errorf("without the %s the verdict is %q, %v", read, res.Verdict, res.Err)
		}
	}
}

// An account with no login would match a thread whose last author was deleted.
func TestAViewerWithNoLoginIsAFailedRead(t *testing.T) {
	reader := nameless{&fakeReader{states: []state{{pr: open(headA), runs: []github.CheckRun{run("build", "completed", "success")}}}}}
	res := prwait.Wait(context.Background(), reader, prwait.Options{Number: 7, Poll: time.Minute, Cap: time.Hour, Clock: newClock()})
	if res.Verdict != prwait.CouldNotRead || res.Err == nil || !strings.Contains(res.Err.Error(), "no login") {
		t.Errorf("the verdict is %q, %v; want could-not-read for want of a login", res.Verdict, res.Err)
	}
}

type nameless struct{ *fakeReader }

func (nameless) ReadViewer(context.Context) (string, error) { return "", nil }

// With no clock given a wait runs on the process's own, and one whose context ends while
// it sleeps stops at once with the context's error.
func TestAWaitOnTheRealClockEndsWithItsContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	reader := &fakeReader{states: []state{{pr: open(headA), runs: []github.CheckRun{run("build", "in_progress", "")}}}}
	res := prwait.Wait(ctx, reader, prwait.Options{Number: 7, Poll: time.Hour, Cap: 2 * time.Hour,
		Progress: func(prwait.PollReport) { cancel() }})
	if res.Verdict != prwait.CouldNotRead || !errors.Is(res.Err, context.Canceled) || res.Polls != 1 {
		t.Errorf("ended as %+v, want could-not-read after one poll", res)
	}
}

func TestTheRealClockSleepsUntilItsTime(t *testing.T) {
	start := prwait.RealClock{}.Now()
	if err := (prwait.RealClock{}).Sleep(context.Background(), time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if slept := time.Since(start); slept < time.Millisecond {
		t.Errorf("slept %v, want a millisecond", slept)
	}
}

// A poll made alone reads the time itself when it is given no clock.
func TestAPollWithNoClockReadsTheTime(t *testing.T) {
	reader := &fakeReader{states: []state{{pr: open(headA), runs: []github.CheckRun{run("build", "in_progress", "")}}}}
	s, verdict := prwait.Poll(context.Background(), reader, prwait.NewState(time.Now().Add(-time.Hour)), prwait.Options{Number: 7, Cap: 2 * time.Hour})
	if verdict != "" || s.Result.Elapsed < time.Hour {
		t.Errorf("the poll ended as %q after %v, want none after an hour", verdict, s.Result.Elapsed)
	}
}

func TestAResultThatIsNotOneIsNotRead(t *testing.T) {
	kept := prwait.Result{Verdict: prwait.Clean}
	if err := json.Unmarshal([]byte(`{"polls":"many"}`), &kept); err == nil || kept.Verdict != prwait.Clean {
		t.Errorf("read %+v, %v; want an error and the result as it was", kept, err)
	}
}

// A check run with no page of its own is shown by its details link.
func TestACheckWithNoPageIsShownByItsDetails(t *testing.T) {
	red := github.CheckRun{Name: "lint", Status: "completed", Conclusion: "failure", DetailsURL: "https://ci.example/lint"}
	res := prwait.Wait(context.Background(), &fakeReader{states: []state{{pr: open(headA), runs: []github.CheckRun{red}}}},
		prwait.Options{Number: 7, Poll: time.Minute, Cap: time.Hour, Clock: newClock()})
	if len(res.Failing) != 1 || res.Failing[0].URL != red.DetailsURL {
		t.Errorf("the failing checks are %+v, want lint at its details", res.Failing)
	}
}
