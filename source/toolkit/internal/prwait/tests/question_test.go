package tests

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/pedromvgomes/agentic-toolkit/internal/githubapp"
	"github.com/pedromvgomes/agentic-toolkit/internal/prwait"
	"github.com/pedromvgomes/agentic-toolkit/internal/reviewpost"
)

// questionThread is thread id, opened as the review loop's question is and last
// written on by last.
func questionThread(id int64, last string) githubapp.ReviewThread {
	ref := reviewpost.QuestionRef{ID: "0123456789ab", Finding: "0123456789ab", Pass: 3, Options: []string{"defer", "stop"}}
	return githubapp.ReviewThread{ID: id, Path: "calc.go", Body: reviewpost.QuestionMarker(ref) + "\n\n**This bug needs your decision.**",
		RootAuthor: "review-app", RootBot: true, LastAuthor: last}
}

func opened(id int64) prwait.Question { return prwait.Question{Thread: id, Open: true} }

func waitForOwner(reader *fakeReader, questions ...prwait.Question) prwait.Result {
	return prwait.Wait(context.Background(), reader, prwait.Options{
		Number: 7, Poll: 5 * time.Minute, Cap: 2 * time.Hour, Clock: newClock(),
		Questions: func(pr githubapp.PullRequest) ([]prwait.Question, error) {
			if pr.HeadSHA != headA {
				return nil, errors.New("another pull request")
			}
			return questions, nil
		},
	})
}

func TestAnOpenQuestionIsAVerdictOfItsOwn(t *testing.T) {
	green := []githubapp.CheckRun{run("build", "completed", "success")}
	red := []githubapp.CheckRun{run("build", "completed", "failure")}
	resolved := questionThread(1, "review-app")
	resolved.Resolved = true
	other := githubapp.ReviewThread{ID: 5, Path: "b.go", Body: "why?", RootAuthor: "alice", LastAuthor: "alice"}
	asked := []githubapp.ReviewThread{questionThread(1, "review-app")}
	closed := prwait.Question{Thread: 1}
	for name, c := range map[string]struct {
		runs                         []githubapp.CheckRun
		threads                      []githubapp.ReviewThread
		loop                         []prwait.Question
		want                         prwait.Verdict
		questions, waiting, answered int
	}{
		"two questions":               {green, []githubapp.ReviewThread{questionThread(1, viewer), questionThread(2, "review-app")}, []prwait.Question{opened(1), opened(2)}, prwait.QuestionOpen, 2, 0, 0},
		"nobody answered":             {green, asked, []prwait.Question{opened(1)}, prwait.QuestionOpen, 1, 0, 0},
		"no checks on the head":       {nil, asked, []prwait.Question{opened(1)}, prwait.QuestionOpen, 1, 0, 0},
		"a check failed too":          {red, asked, []prwait.Question{opened(1)}, prwait.ActionNeeded, 1, 0, 0},
		"another thread waits too":    {green, append([]githubapp.ReviewThread{other}, asked...), []prwait.Question{opened(1)}, prwait.ActionNeeded, 1, 1, 0},
		"another account replied":     {green, []githubapp.ReviewThread{questionThread(1, "alice")}, []prwait.Question{opened(1)}, prwait.QuestionOpen, 1, 0, 0},
		"resolved before its answer":  {green, []githubapp.ReviewThread{resolved}, []prwait.Question{opened(1)}, prwait.QuestionOpen, 1, 0, 0},
		"on no thread":                {green, nil, []prwait.Question{opened(0)}, prwait.QuestionOpen, 1, 0, 0},
		"open on an unnumbered one":   {green, []githubapp.ReviewThread{{Path: "c.go", Resolved: true}}, []prwait.Question{opened(0)}, prwait.QuestionOpen, 1, 0, 0},
		"its comment deleted":         {green, []githubapp.ReviewThread{questionThread(2, "review-app")}, []prwait.Question{opened(1), opened(2)}, prwait.QuestionOpen, 2, 0, 0},
		"closed, its comment deleted": {green, nil, []prwait.Question{closed}, prwait.Clean, 0, 0, 0},
		"answered":                    {green, []githubapp.ReviewThread{questionThread(1, "alice")}, []prwait.Question{closed}, prwait.Clean, 0, 0, 1},
		"answered and resolved":       {green, []githubapp.ReviewThread{resolved}, []prwait.Question{closed}, prwait.Clean, 0, 0, 0},
		"never posted and closed":     {green, []githubapp.ReviewThread{{Path: "c.go", LastAuthor: "alice"}}, []prwait.Question{{}}, prwait.ActionNeeded, 0, 1, 0},
		"a marker the loop never put": {green, []githubapp.ReviewThread{questionThread(3, "review-app")}, []prwait.Question{closed}, prwait.ActionNeeded, 0, 1, 0},
		"a loop that asked nothing":   {green, asked, nil, prwait.ActionNeeded, 0, 1, 0},
	} {
		res := waitForOwner(&fakeReader{states: []state{{pr: open(headA), runs: c.runs, threads: c.threads}}}, c.loop...)
		if res.Verdict != c.want || len(res.Questions) != c.questions || len(res.WaitingThreads) != c.waiting || res.AnsweredUnresolved != c.answered {
			t.Errorf("%s: verdict %q with questions %+v, waiting %+v and %d answered, want %q with %d, %d and %d",
				name, res.Verdict, res.Questions, res.WaitingThreads, res.AnsweredUnresolved, c.want, c.questions, c.waiting, c.answered)
		}
	}
	if code := prwait.QuestionOpen.ExitCode(); code != 9 {
		t.Errorf("an open question exits %d, want 9", code)
	}
}

// The marker a question opens with is hidden on GitHub, so the line shown is the
// one a person reads there.
func TestAQuestionIsNamedByTheLineAPersonReads(t *testing.T) {
	bare := githubapp.ReviewThread{ID: 2, Path: "b.go", Body: "<!-- agtk -->"}
	cut := githubapp.ReviewThread{ID: 3, Path: "c.go", Body: "<!-- never closed"}
	res := waitForOwner(&fakeReader{states: []state{{pr: open(headA), runs: []githubapp.CheckRun{run("build", "completed", "success")},
		threads: []githubapp.ReviewThread{questionThread(1, "review-app"), bare, cut}}}}, opened(1), opened(2), opened(3), opened(0))
	want := []string{"**This bug needs your decision.**", "<!-- agtk -->", "<!-- never closed",
		"a question of the review loop is on no thread: run `agtk code-review ask` again"}
	var got []string
	for _, q := range res.Questions {
		got = append(got, q.Excerpt)
	}
	if !slices.Equal(got, want) {
		t.Errorf("the questions are named %q, want %q", got, want)
	}
}

// State nobody can read hides a question that may be open, so it is a failed read.
func TestQuestionsThatCannotBeReadAreNoVerdict(t *testing.T) {
	res := prwait.Wait(context.Background(), &fakeReader{states: []state{{pr: open(headA), runs: []githubapp.CheckRun{run("build", "completed", "success")}}}},
		prwait.Options{Number: 7, Poll: time.Minute, Cap: time.Hour, Clock: newClock(),
			Questions: func(githubapp.PullRequest) ([]prwait.Question, error) { return nil, errors.New("no remote") }})
	if res.Verdict != prwait.CouldNotRead || res.Polls != 3 {
		t.Errorf("verdict %q after %d polls, want could-not-read after 3", res.Verdict, res.Polls)
	}
}

// A check still running can fail, and a failure is the session's to fix, so a
// question waits for the checks to settle as a waiting thread does. A head just
// pushed has none for a moment.
func TestAnOpenQuestionWaitsForTheChecks(t *testing.T) {
	threads := []githubapp.ReviewThread{questionThread(1, "review-app")}
	for name, c := range map[string]struct {
		first, second []githubapp.CheckRun
		want          prwait.Verdict
	}{
		"one still running":   {[]githubapp.CheckRun{run("build", "in_progress", "")}, []githubapp.CheckRun{run("build", "completed", "success")}, prwait.QuestionOpen},
		"none registered yet": {nil, []githubapp.CheckRun{run("build", "completed", "failure")}, prwait.ActionNeeded},
	} {
		res := waitForOwner(&fakeReader{states: []state{{pr: open(headA), runs: c.first, threads: threads}, {pr: open(headA), runs: c.second, threads: threads}}}, opened(1))
		if res.Verdict != c.want || res.Polls != 2 {
			t.Errorf("%s: verdict %q after %d polls, want %q after 2", name, res.Verdict, res.Polls, c.want)
		}
	}
}
