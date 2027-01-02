package tests

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"go.pedromvgomes.dev/agentic-toolkit/github"
	"go.pedromvgomes.dev/agentic-toolkit/prwait"
)

func names(items []prwait.Item) []string {
	out := []string{}
	for _, item := range items {
		out = append(out, item.Kind+" "+item.Name+" "+item.State)
	}
	return out
}

func paths(threads []prwait.Thread) []string {
	out := []string{}
	for _, thread := range threads {
		out = append(out, thread.Path)
	}
	return out
}

func expect(t *testing.T, what string, got, want []string) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Errorf("%s = %q, want %q", what, got, want)
	}
}

func TestAReadingNamesWhatIsNotGreenOnTheHead(t *testing.T) {
	reader := &fakeReader{states: []state{{
		pr: open(headA),
		workflows: []github.WorkflowRun{
			from("o/r", "feat", workflowRun(1, 9, 100, "pull_request", 4, "completed", "cancelled")),
			from("o/r", "feat", workflowRun(2, 9, 200, "pull_request", 5, "completed", "failure")),
			workflowRun(3, 8, 300, "pull_request", 5, "queued", ""),
		},
		runs: []github.CheckRun{
			inSuite(100, "test", "completed", "cancelled"),
			inSuite(200, "test", "completed", "failure"),
			inSuite(200, "build", "completed", "success"),
			inSuite(200, "lint", "in_progress", ""),
		},
		statuses: []github.CommitStatus{
			status("lydite/referral", "pending"), status("ci/slow", "pending"), status("ci/red", "error"), status("ci/green", "success"),
		},
	}}}
	got, err := prwait.ReadHead(context.Background(), reader, 7, "")
	if err != nil {
		t.Fatal(err)
	}
	expect(t, "failing", names(got.Failing), []string{"check-run test failure", "status ci/red error"})
	expect(t, "pending", names(got.Pending), []string{"check-run lint in_progress", "workflow-run CI queued", "status ci/slow pending"})
	if got.HeadSHA != headA || got.NoChecks || !got.ReferralPending || len(got.UnresolvedThreads) != 0 {
		t.Errorf("read %+v, want head A with checks, a pending referral and no thread", got)
	}
}

// from is w as a run for branch of repo.
func from(repo, branch string, w github.WorkflowRun) github.WorkflowRun {
	w.HeadRepo, w.HeadBranch = repo, branch
	return w
}

// GitHub lists the runs of every branch and pull request at the head commit, so a
// newer run's green check hides a failed one only when both are this pull request's.
func TestAReadingLetsOnlyThisPullRequestsRunsSupersedeEachOther(t *testing.T) {
	gone := open(headA)
	gone.HeadRepo, gone.HeadOwner = "", ""
	for name, tc := range map[string]struct {
		pr           github.PullRequest
		event        string
		repo, branch string
		atHead       []int
		hidden       bool
	}{
		"the only pull request":               {open(headA), "pull_request", "o/r", "feat", []int{7}, true},
		"another branch":                      {open(headA), "pull_request", "o/r", "other", []int{7}, false},
		"another repository":                  {open(headA), "pull_request", "fork/r", "feat", []int{7}, false},
		"a second pull request":               {open(headA), "pull_request", "o/r", "feat", []int{7, 8}, false},
		"a second pull request, target":       {open(headA), "pull_request_target", "o/r", "feat", []int{7, 8}, false},
		"a list without this pull request":    {open(headA), "pull_request", "o/r", "feat", []int{8}, false},
		"a deleted head repository":           {gone, "pull_request", "", "feat", nil, false},
		"a push to the branch":                {open(headA), "push", "o/r", "feat", []int{7}, true},
		"a push to a branch two requests use": {open(headA), "push", "o/r", "feat", []int{7, 8}, true},
		"a push to another branch":            {open(headA), "push", "o/r", "other", []int{7}, false},
	} {
		t.Run(name, func(t *testing.T) {
			reader := &fakeReader{states: []state{{
				pr:     tc.pr,
				atHead: tc.atHead,
				workflows: []github.WorkflowRun{
					from(tc.pr.HeadRepo, "feat", workflowRun(1, 9, 100, tc.event, 4, "completed", "failure")),
					from(tc.repo, tc.branch, workflowRun(2, 9, 200, tc.event, 5, "completed", "success")),
				},
				runs: []github.CheckRun{
					inSuite(100, "test", "completed", "failure"),
					inSuite(200, "test", "completed", "success"),
				},
			}}}
			got, err := prwait.ReadHead(context.Background(), reader, 7, "")
			if err != nil {
				t.Fatal(err)
			}
			want := []string{"check-run test failure"}
			if tc.hidden {
				want = []string{}
			}
			expect(t, "failing", names(got.Failing), want)
		})
	}
}

// A run does not say which jobs it ran, so each check is hidden only by a newer one
// of its own name that ran.
func TestAReadingHidesACheckOnlyBehindANewerOneOfItsNameThatRan(t *testing.T) {
	first := from("o/r", "feat", workflowRun(1, 9, 100, "pull_request", 4, "completed", "failure"))
	second := from("o/r", "feat", workflowRun(2, 9, 200, "pull_request", 5, "completed", "success"))
	third := from("o/r", "feat", workflowRun(3, 9, 300, "pull_request", 6, "completed", "skipped"))
	running := from("o/r", "feat", workflowRun(2, 9, 200, "pull_request", 5, "in_progress", ""))
	for name, tc := range map[string]struct {
		workflows        []github.WorkflowRun
		runs             []github.CheckRun
		failing, pending []string
	}{
		"the newer run skipped the job and ran another": {
			[]github.WorkflowRun{first, second},
			[]github.CheckRun{
				inSuite(100, "test", "completed", "failure"),
				inSuite(200, "test", "completed", "skipped"), inSuite(200, "title", "completed", "success"),
			},
			[]string{"check-run test failure"}, []string{},
		},
		"the newer run passed the job": {
			[]github.WorkflowRun{first, second},
			[]github.CheckRun{inSuite(100, "title", "completed", "failure"), inSuite(200, "title", "completed", "success")},
			[]string{}, []string{},
		},
		"a run between passed the job and the newest skipped it": {
			[]github.WorkflowRun{third, second, from("o/r", "feat", workflowRun(1, 9, 100, "pull_request", 4, "completed", "cancelled"))},
			[]github.CheckRun{
				inSuite(300, "test", "completed", "skipped"), inSuite(200, "test", "completed", "success"),
				inSuite(100, "test", "completed", "cancelled"),
			},
			[]string{}, []string{},
		},
		"the newer run is still on the job": {
			[]github.WorkflowRun{first, running},
			[]github.CheckRun{inSuite(100, "test", "completed", "failure"), inSuite(200, "test", "in_progress", "")},
			[]string{}, []string{"check-run test in_progress"},
		},
		"a newer run without check runs hides nothing": {
			[]github.WorkflowRun{first, running, third},
			[]github.CheckRun{inSuite(100, "test", "completed", "failure")},
			[]string{"check-run test failure"}, []string{"workflow-run CI in_progress"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			reader := &fakeReader{states: []state{{pr: open(headA), workflows: tc.workflows, runs: tc.runs}}}
			got, err := prwait.ReadHead(context.Background(), reader, 7, "")
			if err != nil {
				t.Fatal(err)
			}
			expect(t, "failing", names(got.Failing), tc.failing)
			expect(t, "pending", names(got.Pending), tc.pending)
			if got.NoChecks {
				t.Error("NoChecks = true, want the head to have checks")
			}
		})
	}
}

func TestAReadingNamesAFailureANewerSkippedRunDoesNotHide(t *testing.T) {
	reader := &fakeReader{states: []state{{
		pr: open(headA),
		workflows: []github.WorkflowRun{
			from("o/r", "feat", workflowRun(1, 9, 100, "pull_request", 4, "completed", "failure")),
			from("o/r", "feat", workflowRun(2, 9, 200, "pull_request", 5, "completed", "skipped")),
		},
		runs: []github.CheckRun{
			inSuite(100, "test", "completed", "failure"),
			inSuite(200, "test", "completed", "skipped"),
		},
	}}}
	got, err := prwait.ReadHead(context.Background(), reader, 7, "")
	if err != nil {
		t.Fatal(err)
	}
	expect(t, "failing", names(got.Failing), []string{"check-run test failure"})
}

func TestAReadingOfAGreenRunUnderANewerSkippedOneIsGreen(t *testing.T) {
	reader := &fakeReader{states: []state{{
		pr: open(headA),
		workflows: []github.WorkflowRun{
			from("o/r", "feat", workflowRun(1, 9, 100, "pull_request", 4, "completed", "success")),
			from("o/r", "feat", workflowRun(2, 9, 200, "pull_request", 5, "completed", "skipped")),
		},
		runs: []github.CheckRun{
			inSuite(100, "test", "completed", "success"),
			inSuite(200, "test", "completed", "skipped"),
		},
	}}}
	got, err := prwait.ReadHead(context.Background(), reader, 7, "")
	if err != nil {
		t.Fatal(err)
	}
	expect(t, "failing", names(got.Failing), []string{})
	expect(t, "pending", names(got.Pending), []string{})
	if got.NoChecks {
		t.Error("NoChecks = true, want the head to have checks")
	}
}

// A cancelled run without check runs names no job, so only a newer run that
// succeeded with every job it holds hides it.
func TestAReadingHidesABareCancelledRunOnlyBehindANewerAllGreenOne(t *testing.T) {
	cancelled := from("o/r", "feat", workflowRun(1, 9, 100, "pull_request", 4, "completed", "cancelled"))
	green := from("o/r", "feat", workflowRun(2, 9, 200, "pull_request", 5, "completed", "success"))
	running := from("o/r", "feat", workflowRun(2, 9, 200, "pull_request", 5, "in_progress", ""))
	otherWorkflow := from("o/r", "feat", workflowRun(2, 8, 200, "pull_request", 5, "completed", "success"))
	older := from("o/r", "feat", workflowRun(2, 9, 200, "pull_request", 3, "completed", "success"))
	passed := inSuite(200, "test", "completed", "success")
	for name, tc := range map[string]struct {
		by     github.WorkflowRun
		runs   []github.CheckRun
		hidden bool
	}{
		"a newer all-green run":          {green, []github.CheckRun{passed}, true},
		"a newer run that skipped a job": {green, []github.CheckRun{passed, inSuite(200, "lint", "completed", "skipped")}, false},
		"a newer run without check runs": {green, nil, false},
		"a newer run still running":      {running, []github.CheckRun{passed}, false},
		"a newer run of another key":     {otherWorkflow, []github.CheckRun{passed}, false},
		"an older all-green run":         {older, []github.CheckRun{passed}, false},
	} {
		t.Run(name, func(t *testing.T) {
			reader := &fakeReader{states: []state{{
				pr: open(headA), atHead: []int{7},
				workflows: []github.WorkflowRun{cancelled, tc.by},
				runs:      tc.runs,
			}}}
			got, err := prwait.ReadHead(context.Background(), reader, 7, "")
			if err != nil {
				t.Fatal(err)
			}
			want := []string{"workflow-run CI cancelled"}
			if tc.hidden {
				want = []string{}
			}
			expect(t, "failing", names(got.Failing), want)
		})
	}
}

// A run a pull request event triggered tests the head against the base branch of its
// time, and a push run tests the head alone.
func TestAReadingDatesTheOldestPullRequestCheckItJudges(t *testing.T) {
	old := from("o/r", "feat", workflowRun(1, 9, 100, "pull_request", 4, "completed", "success"))
	newer := from("o/r", "feat", workflowRun(2, 9, 200, "pull_request", 5, "completed", "success"))
	target := from("o/r", "feat", workflowRun(3, 8, 300, "pull_request_target", 3, "completed", "success"))
	push := from("o/r", "feat", workflowRun(4, 9, 400, "push", 2, "completed", "success"))
	passed := func(suite int64, name string) github.CheckRun { return inSuite(suite, name, "completed", "success") }
	for name, tc := range map[string]struct {
		runs []github.CheckRun
		want time.Time
	}{
		"the newer run replaced the older one's check": {[]github.CheckRun{passed(100, "test"), passed(200, "test")}, newer.CreatedAt},
		"the newer run replaced one check of two":      {[]github.CheckRun{passed(100, "test"), passed(100, "lint"), passed(200, "test")}, old.CreatedAt},
		"the newer run skipped the check":              {[]github.CheckRun{passed(100, "test"), inSuite(200, "test", "completed", "skipped")}, old.CreatedAt},
		"the older run's check is skipped":             {[]github.CheckRun{inSuite(100, "lint", "completed", "skipped"), passed(200, "test")}, newer.CreatedAt},
		"a pull_request_target run":                    {[]github.CheckRun{passed(300, "label"), passed(200, "test")}, target.CreatedAt},
		"an older push run":                            {[]github.CheckRun{passed(400, "test"), passed(200, "test")}, newer.CreatedAt},
		"only a push run and another App's check":      {[]github.CheckRun{passed(400, "test"), run("scan", "completed", "success")}, time.Time{}},
	} {
		t.Run(name, func(t *testing.T) {
			reader := &fakeReader{states: []state{{
				pr: open(headA), atHead: []int{7},
				workflows: []github.WorkflowRun{newer, old, target, push},
				runs:      tc.runs,
			}}}
			got, err := prwait.ReadHead(context.Background(), reader, 7, "")
			if err != nil || !got.OldestPullRequestCheckAt.Equal(tc.want) {
				t.Errorf("dated %s, %v; want %s", got.OldestPullRequestCheckAt, err, tc.want)
			}
		})
	}
}

// A referral excuses its own pending status and nothing else of lydite's.
func TestAPendingReferralExcusesNoOtherLyditeCheck(t *testing.T) {
	reader := &fakeReader{states: []state{{
		pr:       open(headA),
		runs:     []github.CheckRun{run("lydite / scan", "completed", "failure"), run("lydite / test", "in_progress", "")},
		statuses: []github.CommitStatus{status("lydite/referral", "pending")},
	}}}
	got, err := prwait.ReadHead(context.Background(), reader, 7, "")
	if err != nil {
		t.Fatal(err)
	}
	expect(t, "failing", names(got.Failing), []string{"check-run lydite / scan failure"})
	expect(t, "pending", names(got.Pending), []string{"check-run lydite / test in_progress"})
}

func TestAReadingOfAGreenHeadIsEmpty(t *testing.T) {
	reader := &fakeReader{states: []state{{pr: open(headA), runs: []github.CheckRun{run("build", "completed", "success")}}}}
	got, err := prwait.ReadHead(context.Background(), reader, 7, "")
	want := prwait.HeadReading{HeadSHA: headA, Failing: []prwait.Item{}, Pending: []prwait.Item{}, UnresolvedThreads: []prwait.Thread{}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("read %+v, %v; want %+v", got, err, want)
	}
}

func TestAReadingOfABareHeadSaysSoAndIsNotEmpty(t *testing.T) {
	got, err := prwait.ReadHead(context.Background(), &fakeReader{states: []state{{pr: open(headA)}}}, 7, "")
	if err != nil || !got.NoChecks || len(got.Pending) != 1 || got.Pending[0].Kind != "none" {
		t.Errorf("read %+v, %v; want no checks and the placeholder pending", got, err)
	}
}

func TestAReadingOfAHeadWithOnlyAReferralHasNoChecks(t *testing.T) {
	for _, referral := range []string{"pending", "success"} {
		reader := &fakeReader{states: []state{{pr: open(headA), statuses: []github.CommitStatus{status("lydite/referral", referral)}}}}
		got, err := prwait.ReadHead(context.Background(), reader, 7, "")
		if err != nil || !got.NoChecks || got.ReferralPending != (referral == "pending") {
			t.Fatalf("%s referral: read %+v, %v; want no checks", referral, got, err)
		}
		expect(t, "failing", names(got.Failing), []string{})
		expect(t, "pending", names(got.Pending), []string{"none no checks registered on the head pending"})
	}
}

func TestAReadingOfAHeadWithOnlySkippedChecksHasNoChecks(t *testing.T) {
	for _, statuses := range [][]github.CommitStatus{nil, {status("lydite/referral", "pending")}} {
		reader := &fakeReader{states: []state{{
			pr:        open(headA),
			workflows: []github.WorkflowRun{workflowRun(1, 9, 100, "pull_request", 4, "completed", "skipped")},
			runs:      []github.CheckRun{run("build", "completed", "skipped"), run("test", "completed", "skipped")},
			statuses:  statuses,
		}}}
		got, err := prwait.ReadHead(context.Background(), reader, 7, "")
		if err != nil || !got.NoChecks {
			t.Fatalf("%d statuses: read %+v, %v; want no checks", len(statuses), got, err)
		}
		expect(t, "failing", names(got.Failing), []string{})
		expect(t, "pending", names(got.Pending), []string{"none no checks registered on the head pending"})
	}
}

func TestAReadingOfASkippedCheckBesideASuccessfulOneIsGreen(t *testing.T) {
	reader := &fakeReader{states: []state{{
		pr:   open(headA),
		runs: []github.CheckRun{run("docs", "completed", "skipped"), run("build", "completed", "success")},
	}}}
	got, err := prwait.ReadHead(context.Background(), reader, 7, "")
	if err != nil || got.NoChecks {
		t.Fatalf("read %+v, %v; want the head to have checks", got, err)
	}
	expect(t, "failing", names(got.Failing), []string{})
	expect(t, "pending", names(got.Pending), []string{})
}

func TestAReadingCountsEveryUnresolvedThreadButLyditesOwn(t *testing.T) {
	userNamedLydite := mutantThread("lydite")
	userNamedLydite.Path = "user.go"
	replied := mutantThread("lydite[bot]")
	replied.Path, replied.LastAuthor = "replied.go", "alice"
	other := mutantThread("other[bot]")
	other.Path = "other.go"
	between := mutantThread("lydite[bot]")
	between.Path = "between.go"
	lydites := mutantThread("lydite[bot]")
	lydites.SoleAuthor, userNamedLydite.SoleAuthor, other.SoleAuthor = true, true, true
	reader := func() *fakeReader {
		return &fakeReader{states: []state{{
			pr:   open(headA),
			runs: []github.CheckRun{run("build", "completed", "success")},
			threads: []github.ReviewThread{
				{Path: "answered.go", RootAuthor: "alice", LastAuthor: viewer},
				{Path: "outdated.go", Outdated: true, RootAuthor: "alice", LastAuthor: "alice"},
				{Path: "review-app.go", RootAuthor: "reviewer", RootBot: true, LastAuthor: "reviewer", LastBot: true},
				{Path: "deleted.go"},
				{Path: "resolved.go", Resolved: true},
				lydites, userNamedLydite, replied, other, between,
			},
		}}}
	}
	always := []string{"answered.go", "outdated.go", "review-app.go", "deleted.go"}
	for app, more := range map[string][]string{
		"":      {"user.go", "replied.go", "other.go", "between.go"},
		"other": {"calc.go", "user.go", "replied.go", "between.go"},
	} {
		got, err := prwait.ReadHead(context.Background(), reader(), 7, app)
		if err != nil {
			t.Fatal(err)
		}
		expect(t, "unresolved with the App "+app, paths(got.UnresolvedThreads), append(append([]string{}, always...), more...))
	}
}

// rereadFails is a reader whose second read of the pull request cannot be made.
type rereadFails struct{ *fakeReader }

func (r rereadFails) ReadPullRequest(ctx context.Context, n int) (github.PullRequest, error) {
	pr, err := r.fakeReader.ReadPullRequest(ctx, n)
	if r.polls == 2 {
		err = errTransient
	}
	return pr, err
}

// listFails is a reader that cannot list the pull requests at the head.
type listFails struct{ *fakeReader }

func (listFails) ReadPullRequestsAtHead(context.Context, string, string, string) ([]int, error) {
	return nil, errTransient
}

// An empty reading says the head is green, so a read that fails is an error that
// names it.
func TestAReadingThatCannotMakeOneReadIsAnError(t *testing.T) {
	green := state{pr: open(headA), runs: []github.CheckRun{run("build", "completed", "success")}}
	noRuns, forbidden := green, green
	noRuns.err = errTransient
	forbidden.workflowsErr = github.ErrForbidden
	with := func(s state) *fakeReader { return &fakeReader{states: []state{s}} }
	for _, tc := range []struct {
		names  string
		reader prwait.HeadReader
		want   error
	}{
		{"read pull request 7:", failing{with(green), "pull request"}, errTransient},
		{"workflow runs", failing{with(green), "workflow runs"}, errTransient},
		{"workflow runs", with(forbidden), github.ErrForbidden},
		{"pull requests from o:feat", listFails{with(green)}, errTransient},
		{"check runs", with(noRuns), errTransient},
		{"commit statuses", failing{with(green), "commit statuses"}, errTransient},
		{"review threads", failing{with(green), "review threads"}, errTransient},
		{"pull request 7 again", rereadFails{with(green)}, errTransient},
	} {
		got, err := prwait.ReadHead(context.Background(), tc.reader, 7, "")
		if !errors.Is(err, tc.want) || !strings.Contains(err.Error(), tc.names) || !reflect.DeepEqual(got, prwait.HeadReading{}) {
			t.Errorf("without the %s: read %+v, %v", tc.names, got, err)
		}
	}
}

func TestAPullRequestThatIsNotOpenOrMovesIsNotRead(t *testing.T) {
	shut := open(headA)
	shut.State = "closed"
	for want, states := range map[string][]state{
		"is closed":           {{pr: shut}},
		"became closed":       {{pr: open(headA)}, {pr: shut}},
		"moved from " + headA: {{pr: open(headA)}, {pr: open(headB)}},
	} {
		got, err := prwait.ReadHead(context.Background(), &fakeReader{states: states}, 7, "")
		if err == nil || !strings.Contains(err.Error(), want) || !reflect.DeepEqual(got, prwait.HeadReading{}) {
			t.Errorf("read %+v, %v; want an error saying it %s", got, err, want)
		}
	}
}
