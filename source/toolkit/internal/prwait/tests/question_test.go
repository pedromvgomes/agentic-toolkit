package tests

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/pedromvgomes/agentic-toolkit/internal/githubapp"
	"github.com/pedromvgomes/agentic-toolkit/internal/prwait"
	"github.com/pedromvgomes/agentic-toolkit/internal/reviewpost"
)

func questionThread(last string) githubapp.ReviewThread {
	ref := reviewpost.QuestionRef{ID: "0123456789ab.3", About: reviewpost.AskBug, Finding: "0123456789ab", Pass: 3, Options: []string{"defer", "stop"}}
	return githubapp.ReviewThread{Path: "calc.go", Body: "**This bug needs your decision.**\n\n" + reviewpost.QuestionMarker(ref),
		RootAuthor: "review-app", LastAuthor: last}
}

func waitForOwner(reader *fakeReader, clock *fakeClock) prwait.Result {
	return prwait.Wait(context.Background(), reader, prwait.Options{
		Number: 7, Poll: 5 * time.Minute, Cap: 2 * time.Hour, Clock: clock,
		Questions: func(_ context.Context, threads []githubapp.ReviewThread) (map[int]bool, error) {
			open := map[int]bool{}
			for i, t := range threads {
				_, asks := reviewpost.ParseQuestionMarker(t.Body)
				open[i] = asks && !t.Resolved && t.LastAuthor == t.RootAuthor
			}
			return open, nil
		},
	})
}

func TestAnOpenQuestionIsAVerdictOfItsOwn(t *testing.T) {
	green := []githubapp.CheckRun{run("build", "completed", "success")}
	red := []githubapp.CheckRun{run("build", "completed", "failure")}
	resolved := questionThread("review-app")
	resolved.Resolved = true
	other := githubapp.ReviewThread{Path: "b.go", Body: "why?", RootAuthor: "alice", LastAuthor: "alice"}
	for name, c := range map[string]struct {
		runs      []githubapp.CheckRun
		threads   []githubapp.ReviewThread
		want      prwait.Verdict
		questions int
	}{
		"nobody answered":              {green, []githubapp.ReviewThread{questionThread("review-app")}, prwait.QuestionOpen, 1},
		"no checks on the head":        {nil, []githubapp.ReviewThread{questionThread("review-app")}, prwait.QuestionOpen, 1},
		"a check failed too":           {red, []githubapp.ReviewThread{questionThread("review-app")}, prwait.ActionNeeded, 1},
		"another thread waits too":     {green, []githubapp.ReviewThread{questionThread("review-app"), other}, prwait.ActionNeeded, 1},
		"another account answered":     {green, []githubapp.ReviewThread{questionThread("alice")}, prwait.ActionNeeded, 0},
		"the token's account answered": {green, []githubapp.ReviewThread{questionThread(viewer)}, prwait.Clean, 0},
		"it was resolved":              {green, []githubapp.ReviewThread{resolved}, prwait.Clean, 0},
	} {
		res := waitForOwner(&fakeReader{states: []state{{pr: open(headA), runs: c.runs, threads: c.threads}}}, newClock())
		if res.Verdict != c.want || len(res.Questions) != c.questions {
			t.Errorf("%s: verdict %q with questions %+v, want %q with %d", name, res.Verdict, res.Questions, c.want, c.questions)
		}
	}
	if code := prwait.QuestionOpen.ExitCode(); code != 9 {
		t.Errorf("an open question exits %d, want 9", code)
	}
}

// A check still running can fail, and a failure is the session's to fix, so a
// question waits for the checks to settle as a waiting thread does.
func TestAnOpenQuestionWaitsForTheChecks(t *testing.T) {
	threads := []githubapp.ReviewThread{questionThread("review-app")}
	res := waitForOwner(&fakeReader{states: []state{
		{pr: open(headA), runs: []githubapp.CheckRun{run("build", "in_progress", "")}, threads: threads},
		{pr: open(headA), runs: []githubapp.CheckRun{run("build", "completed", "success")}, threads: threads},
	}}, newClock())
	if res.Verdict != prwait.QuestionOpen || res.Polls != 2 {
		t.Errorf("verdict %q after %d polls, want question-open after 2", res.Verdict, res.Polls)
	}
}

// A head just pushed has no checks for a moment, so a question does not end the
// wait before a check that then fails.
func TestAnOpenQuestionWaitsForTheFirstChecksOfAHead(t *testing.T) {
	threads := []githubapp.ReviewThread{questionThread("review-app")}
	res := waitForOwner(&fakeReader{states: []state{
		{pr: open(headA), threads: threads},
		{pr: open(headA), runs: []githubapp.CheckRun{run("build", "completed", "failure")}, threads: threads},
	}}, newClock())
	if res.Verdict != prwait.ActionNeeded || res.Polls != 2 {
		t.Errorf("verdict %q after %d polls, want action-needed after 2", res.Verdict, res.Polls)
	}
}

// What a question's thread answers may fail to be read as anything else may, which
// is no verdict until it fails three polls in a row.
func TestAQuestionThatCannotBeReadIsAFailedPoll(t *testing.T) {
	for fails, want := range map[int]prwait.Verdict{2: prwait.Clean, 3: prwait.CouldNotRead} {
		reads := 0
		res := prwait.Wait(context.Background(), &fakeReader{states: []state{{pr: open(headA), runs: []githubapp.CheckRun{run("build", "completed", "success")}}}}, prwait.Options{
			Number: 7, Poll: 5 * time.Minute, Cap: 2 * time.Hour, Clock: newClock(),
			Questions: func(context.Context, []githubapp.ReviewThread) (map[int]bool, error) {
				if reads++; reads <= fails {
					return nil, errors.New("bad gateway")
				}
				return nil, nil
			},
		})
		if res.Verdict != want {
			t.Errorf("after %d failed reads the verdict is %q, want %q", fails, res.Verdict, want)
		}
	}
}
