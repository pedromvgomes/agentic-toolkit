package tests

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"testing"
	"time"

	"go.pedromvgomes.dev/agentic-toolkit/github"
	"go.pedromvgomes.dev/agentic-toolkit/prwait"
)

// pollThroughJSON makes the wait one poll at a time, on a schedule of its own, and
// keeps nothing between two polls but the state's JSON.
func pollThroughJSON(t *testing.T, reader prwait.Reader, opts prwait.Options) prwait.Result {
	t.Helper()
	clock := newClock()
	opts.Clock = clock
	state := prwait.NewState(clock.now)
	for range 20 {
		next, verdict := prwait.Poll(context.Background(), reader, state, opts)
		if verdict != next.Result.Verdict {
			t.Fatalf("verdict %q beside a result of %q", verdict, next.Result.Verdict)
		}
		data, err := json.Marshal(next)
		if err != nil {
			t.Fatal(err)
		}
		state = prwait.State{}
		if err := json.Unmarshal(data, &state); err != nil {
			t.Fatal(err)
		}
		if verdict != "" {
			if len(clock.sleeps) != 0 {
				t.Errorf("a poll slept %v", clock.sleeps)
			}
			return state.Result
		}
		clock.now = clock.now.Add(opts.Poll)
	}
	t.Fatal("no verdict")
	return prwait.Result{}
}

// Each wait is decided by something an earlier poll saw, so a field the JSON dropped
// changes how it ends.
func TestAWaitKeptAsJSONBetweenPollsEndsAsOneThatRunsThrough(t *testing.T) {
	running := []github.CheckRun{run("lydite", "in_progress", "")}
	red := []github.CheckRun{run("lint", "completed", "failure"), run("slow", "in_progress", "")}
	comment := []github.IssueComment{{ID: 1, Author: "lydite[bot]", Body: redComment, UpdatedAt: newClock().now.Add(-time.Hour)}}
	closed := open(headA)
	closed.State = "closed"
	for name, c := range map[string]struct {
		states []state
		want   prwait.Verdict
	}{
		"the head moves":             {[]state{{pr: open(headA), runs: running}, {pr: open(headB)}}, prwait.HeadMoved},
		"two polls find no checks":   {[]state{{pr: open(headA)}}, prwait.NoChecks},
		"three reads fail":           {[]state{{pr: open(headA), err: errTransient}}, prwait.CouldNotRead},
		"closed after a failed read": {[]state{{pr: open(headA), err: errTransient}, {pr: closed}}, prwait.Closed},
		"the comment is older than lydite's run": {[]state{{pr: open(headA), runs: running}, {pr: open(headA),
			runs: []github.CheckRun{run("lydite", "completed", "failure")}, comments: comment}}, prwait.ActionNeeded},
		"the cap passes on a failed read": {[]state{{pr: open(headA), runs: red, comments: comment}, {pr: open(headA), runs: red, comments: comment},
			{pr: open(headA), err: errTransient}}, prwait.CapReached},
	} {
		opts := prwait.Options{Number: 7, Poll: time.Minute, Cap: 2 * time.Minute}
		got := pollThroughJSON(t, &fakeReader{states: c.states}, opts)
		opts.Clock = newClock()
		want := prwait.Wait(context.Background(), &fakeReader{states: c.states}, opts)
		if (got.Err == nil) != (want.Err == nil) || got.Err != nil && got.Err.Error() != want.Err.Error() {
			t.Errorf("%s: read failure %v, want %v", name, got.Err, want.Err)
		}
		got.Err, want.Err = nil, nil
		if got.Verdict != c.want || !reflect.DeepEqual(got, want) {
			t.Errorf("%s: ended as\n%+v, want %q as\n%+v", name, got, c.want, want)
		}
	}
}

// An installation token cannot read whose it is, so an App names itself. A user can
// hold its slug as their login, and their last word is not the App's.
func TestTheViewerGivenIsNeverReadAndIsTheAppsOnlyWhenTypedABot(t *testing.T) {
	said := func(login string, bot bool) github.ReviewThread {
		return github.ReviewThread{Path: login, Body: "why?", RootAuthor: "alice", LastAuthor: login, LastBot: bot}
	}
	reader := &fakeReader{viewerErrs: []error{errors.New("403"), errors.New("403"), errors.New("403")}, states: []state{{pr: open(headA),
		runs:    []github.CheckRun{run("build", "completed", "success")},
		threads: []github.ReviewThread{said("factory", true), said("factory[bot]", true), said("factory", false), said(viewer, false)}}}}
	res := prwait.Wait(context.Background(), reader, prwait.Options{Number: 7, Poll: time.Minute, Cap: time.Hour, Clock: newClock(), Viewer: "factory[bot]"})
	if res.Verdict != prwait.ActionNeeded || res.AnsweredUnresolved != 2 || len(res.WaitingThreads) != 2 || res.Viewer != "factory[bot]" {
		t.Errorf("ended as %+v, want two threads answered and two waiting", res)
	}
	if reader.viewerCalls != 0 {
		t.Errorf("the viewer was read %d times", reader.viewerCalls)
	}
}

// files answers every read of a file alike, and every read of the head commit.
type files struct {
	data      []byte
	err       error
	commitErr error
}

func (f files) ReadCommitID(_ context.Context, sha string) (string, error) {
	if sha != headA {
		return "", errors.New("another commit")
	}
	return sha, f.commitErr
}

func (f files) ReadFile(_ context.Context, branch, path string) ([]byte, error) {
	if branch != "state" || path != "feat.json" {
		return nil, errors.New("another file")
	}
	return f.data, f.err
}

// Only a file absent from readable contents says that no loop asked: state that cannot be read, or is none,
// is an error.
func TestALoopAskedNothingOnlyWhereItHasNoState(t *testing.T) {
	pr, fork := open(headA), open(headA)
	pr.HeadRef, fork.HeadRef, fork.Fork = "feat", "feat", true
	for name, c := range map[string]struct {
		pr   github.PullRequest
		file files
		fail bool
	}{
		"absent":      {pr, files{err: github.ErrNotFound}, false},
		"a fork's":    {fork, files{err: errTransient}, false},
		"unread":      {pr, files{err: errTransient}, true},
		"forbidden":   {pr, files{err: github.ErrForbidden}, true},
		"unreadable":  {pr, files{err: github.ErrNotFound, commitErr: github.ErrNotFound}, true},
		"not a state": {pr, files{data: []byte("{}")}, true},
	} {
		asked, err := prwait.LoopQuestions(context.Background(), c.file, c.pr, "state", "feat.json")
		if len(asked) != 0 || (err != nil) != c.fail {
			t.Errorf("%s: asked %+v, %v; want an error: %v", name, asked, err, c.fail)
		}
	}
}

// A question of the loop is open until its state says it is closed.
func TestTheQuestionsOfALoopAreReadFromItsState(t *testing.T) {
	state := `{"version":1,"phase":"pr","branch":"feat","max":5,"unreliable":null,"open":null,"entries":[],"steps":[],"questions":[
		{"id":"aaaabbbb2222","finding":"0123456789ab","pass":1,"options":["stop"],"thread":11,"bot":"b","relay_run":0,"closed":false},
		{"id":"aaaabbbb3333","finding":"0123456789ac","pass":1,"options":["stop"],"thread":12,"bot":"b","relay_run":0,"closed":true}]}`
	pr := open(headA)
	pr.HeadRef = "feat"
	asked, err := prwait.LoopQuestions(context.Background(), files{data: []byte(state)}, pr, "state", "feat.json")
	if want := []prwait.Question{{Thread: 11, Open: true}, {Thread: 12}}; err != nil || !slices.Equal(asked, want) {
		t.Errorf("asked %+v, %v; want %+v", asked, err, want)
	}
}
