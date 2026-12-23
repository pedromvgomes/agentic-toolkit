package tests

import (
	"context"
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

// asking is a pull request that carries the label its questions put on.
func asking() githubapp.PullRequest {
	pr := open(headA)
	pr.Labels = []string{"bug", "Agtk:needs-human"}
	return pr
}

func waitForOwner(reader *fakeReader, clock *fakeClock) prwait.Result {
	return prwait.Wait(context.Background(), reader, prwait.Options{
		Number: 7, Poll: 5 * time.Minute, Cap: 2 * time.Hour, Clock: clock,
		QuestionLabel: "agtk:needs-human",
		Question: func(t githubapp.ReviewThread) bool {
			_, asks := reviewpost.ParseQuestionMarker(t.Body)
			return asks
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
		"two questions":               {green, []githubapp.ReviewThread{questionThread(viewer), questionThread("review-app")}, prwait.QuestionOpen, 2},
		"nobody answered":             {green, []githubapp.ReviewThread{questionThread("review-app")}, prwait.QuestionOpen, 1},
		"no checks on the head":       {nil, []githubapp.ReviewThread{questionThread("review-app")}, prwait.QuestionOpen, 1},
		"a check failed too":          {red, []githubapp.ReviewThread{questionThread("review-app")}, prwait.ActionNeeded, 1},
		"another thread waits too":    {green, []githubapp.ReviewThread{questionThread("review-app"), other}, prwait.ActionNeeded, 1},
		"another account replied":     {green, []githubapp.ReviewThread{questionThread("alice")}, prwait.QuestionOpen, 1},
		"the token's account replied": {green, []githubapp.ReviewThread{questionThread(viewer)}, prwait.QuestionOpen, 1},
		"it was resolved":             {green, []githubapp.ReviewThread{resolved}, prwait.Clean, 0},
		"the label with no question":  {green, nil, prwait.Clean, 0},
	} {
		res := waitForOwner(&fakeReader{states: []state{{pr: asking(), runs: c.runs, threads: c.threads}}}, newClock())
		if res.Verdict != c.want || len(res.Questions) != c.questions {
			t.Errorf("%s: verdict %q with questions %+v, want %q with %d", name, res.Verdict, res.Questions, c.want, c.questions)
		}
	}
	if code := prwait.QuestionOpen.ExitCode(); code != 9 {
		t.Errorf("an open question exits %d, want 9", code)
	}
}

// Applying the answers takes the label off, and only a person resolves the
// threads, so what was written on them last is nobody's to act on.
func TestAQuestionIsAnsweredOnceTheLabelIsOff(t *testing.T) {
	resolved := questionThread("review-app")
	resolved.Resolved = true
	res := waitForOwner(&fakeReader{states: []state{{pr: open(headA), runs: []githubapp.CheckRun{run("build", "completed", "success")},
		threads: []githubapp.ReviewThread{questionThread("review-app"), questionThread("alice"), questionThread(viewer), resolved}}}}, newClock())
	if res.Verdict != prwait.Clean || len(res.Questions) != 0 || res.AnsweredUnresolved != 3 {
		t.Errorf("verdict %q with questions %+v and %d answered, want clean with none and 3", res.Verdict, res.Questions, res.AnsweredUnresolved)
	}
}

// A check still running can fail, and a failure is the session's to fix, so a
// question waits for the checks to settle as a waiting thread does.
func TestAnOpenQuestionWaitsForTheChecks(t *testing.T) {
	threads := []githubapp.ReviewThread{questionThread("review-app")}
	res := waitForOwner(&fakeReader{states: []state{
		{pr: asking(), runs: []githubapp.CheckRun{run("build", "in_progress", "")}, threads: threads},
		{pr: asking(), runs: []githubapp.CheckRun{run("build", "completed", "success")}, threads: threads},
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
		{pr: asking(), threads: threads},
		{pr: asking(), runs: []githubapp.CheckRun{run("build", "completed", "failure")}, threads: threads},
	}}, newClock())
	if res.Verdict != prwait.ActionNeeded || res.Polls != 2 {
		t.Errorf("verdict %q after %d polls, want action-needed after 2", res.Verdict, res.Polls)
	}
}
