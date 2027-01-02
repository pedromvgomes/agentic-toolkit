package cli

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"go.pedromvgomes.dev/agentic-toolkit/prwait"
)

// Every string GitHub supplied is quoted, so none can start a line that reads as one
// of the command's own.
func TestAPollIsReportedOnOneLineWhateverGitHubSays(t *testing.T) {
	for _, c := range []struct {
		report prwait.PollReport
		want   string
	}{
		{prwait.PollReport{Poll: 1, ReadErr: errors.New("down\nclean")}, `poll 1: could not read: "down\nclean"`},
		{prwait.PollReport{Poll: 2, Ended: prwait.Closed, State: "closed\n"}, `poll 2: the pull request is "closed\n"`},
		{prwait.PollReport{Poll: 3, Ended: prwait.HeadMoved, NewHeadSHA: "abc\n"}, `poll 3: the head moved to "abc\n"`},
		{prwait.PollReport{Poll: 4, Pending: 1, Failing: 2, WaitingThreads: 3, AnsweredThreads: 4},
			"poll 4: 1 pending, 2 failing, 3 waiting threads, 4 answered"},
		{prwait.PollReport{Poll: 5, Questions: 2}, "poll 5: 0 pending, 0 failing, 0 waiting threads, 0 answered, 2 questions for the owner"},
	} {
		var out strings.Builder
		printPollReport(&out, c.report)
		if out.String() != c.want+"\n" {
			t.Errorf("the poll is reported as %q, want %q", out.String(), c.want+"\n")
		}
	}
}

// The verdict block names everything the result holds and only that.
func TestAVerdictIsPrintedWithWhatItRestsOn(t *testing.T) {
	var out strings.Builder
	printPRWaitResult(&out, "o/r", 7, prwait.Result{Verdict: prwait.Closed, HeadSHA: "abc", NewHeadSHA: "def", State: "closed", Polls: 2, Elapsed: 90 * time.Second,
		Err: errors.New("down"), Failing: []prwait.Item{{Kind: "check-run", Name: "lint", State: "failure", URL: "https://x"}},
		WaitingThreads: []prwait.Thread{{Path: "a.go", Excerpt: "why?", Outdated: true}}, AnsweredUnresolved: 1, ReferralPending: true,
		Lydite: &prwait.LyditeDetail{Heading: "lydite", Verdict: "red", PossiblyStale: true, UpdatedAt: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC),
			Rows: []prwait.LyditeRow{{Section: "test", Mark: "❌", Text: "one\nfailed"}}}})
	want := `o/r#7: closed
head: "abc"
new head: "def"
state: "closed"
polls: 2, elapsed: 1m30s
error: "down"
failing:
  check-run "lint": "failure" "https://x"
waiting threads:
  "a.go" (outdated): "why?"
answered unresolved threads: 1, waiting on a person to resolve them
referral pending: a human clears it by commenting ` + "`/lydite clear`" + `
lydite: red "lydite", updated 2026-01-02T03:04:05Z (possibly stale: lydite was still running on this head after it was written)
  ❌ "test": "one\nfailed"
`
	if out.String() != want {
		t.Errorf("the verdict is printed as\n%s\nwant\n%s", out.String(), want)
	}

	out.Reset()
	printPRWaitResult(&out, "o/r", 7, prwait.Result{Verdict: prwait.Clean, HeadSHA: "abc", Polls: 1,
		Lydite: &prwait.LyditeDetail{Heading: "lydite", Verdict: "green"}})
	want = "o/r#7: clean\nhead: \"abc\"\npolls: 1, elapsed: 0s\nlydite: green \"lydite\", updated 0001-01-01T00:00:00Z\n"
	if out.String() != want {
		t.Errorf("a clean verdict is printed as\n%s\nwant\n%s", out.String(), want)
	}
}

// A reader of the JSON ranges over its lists, so an empty one is a list and not null,
// and a failed read is told in words.
func TestAVerdictsListsAreNeverNull(t *testing.T) {
	data, err := json.Marshal(prWaitResultJSON(prwait.Result{Verdict: prwait.CouldNotRead, Err: errors.New("down")}))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"failing":[]`, `"pending":[]`, `"waiting_threads":[]`, `"error":"down"`} {
		if !strings.Contains(string(data), want) {
			t.Errorf("the verdict is %s, want it to hold %s", data, want)
		}
	}
}

func TestAnExitCodeIsToldInWordsOnlyWhenItHasNoErrorOfItsOwn(t *testing.T) {
	cause := errors.New("no token")
	if got := (&exitCodeError{code: 8}).Error(); got != "exit status 8" {
		t.Errorf("a bare code reads %q", got)
	}
	if err := (&exitCodeError{code: 8, err: cause}); err.Error() != "no token" || !errors.Is(err, cause) {
		t.Errorf("a code with an error reads %q", err.Error())
	}
}

func TestAPullRequestNumberPastAnyIntegerIsRefused(t *testing.T) {
	if _, _, err := parsePullRequestRef("o/r#99999999999999999999"); err == nil || !strings.Contains(err.Error(), "out of range") {
		t.Errorf("the reference gave %v", err)
	}
}

// Outside a repository there is no ledger, which is not a loop that asks nothing.
func TestTheQuestionsOfNoRepositoryAreAnError(t *testing.T) {
	if ledger, asking, err := loadAsking(&Env{}, t.TempDir()); err == nil || ledger != nil || len(asking.Questions) != 0 {
		t.Errorf("read %v, %+v, %v; want an error", ledger, asking, err)
	}
}
