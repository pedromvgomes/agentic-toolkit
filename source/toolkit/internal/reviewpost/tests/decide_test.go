package tests

import (
	"context"
	"os/exec"
	"testing"

	"go.pedromvgomes.dev/agentic-toolkit/github"
	"go.pedromvgomes.dev/agentic-toolkit/reviewanswers"

	"github.com/pedromvgomes/agentic-toolkit/internal/reviewloop"
	"github.com/pedromvgomes/agentic-toolkit/internal/reviewpost"
)

// access is the permission of each account.
type access map[string]string

func (a access) ReadPermission(_ context.Context, login string) (github.Permission, error) {
	return github.Permission{Permission: a[login]}, nil
}

// Every question decided before one the ledger does not take is still returned, and
// that one says it was not recorded.
func TestAnAnswerTheLedgerDoesNotTakeIsReturnedUnrecorded(t *testing.T) {
	dir := t.TempDir()
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-c", "user.email=t@t", "-c", "user.name=t", "-c", "commit.gpgsign=false"}, args...)...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	git("init", "--quiet", "-b", "feat")
	git("commit", "--quiet", "--allow-empty", "-m", "start")
	if code, err := reviewloop.Begin(reviewloop.Options{Dir: dir}, reviewloop.BeginOptions{Phase: "local", Step: "pass", Max: 5}); code != 0 || err != nil {
		t.Fatalf("begin gave %d, %v", code, err)
	}
	ledger, lost, err := reviewloop.Load(dir, "local")
	if err != nil || ledger == nil {
		t.Fatalf("no ledger: %v %q", err, lost)
	}
	defer ledger.Release()

	asking := reviewanswers.Asking{Questions: []reviewanswers.Question{
		{QuestionRef: reviewanswers.QuestionRef{Finding: "unposted", Options: []string{reviewanswers.OptionStop}}},
		{QuestionRef: reviewanswers.QuestionRef{Finding: "unanswered", Options: []string{reviewanswers.OptionStop}}},
		{QuestionRef: reviewanswers.QuestionRef{Pass: 1, Options: []string{reviewanswers.OptionMore}}, Step: "pass"},
		{QuestionRef: reviewanswers.QuestionRef{Finding: "unreached", Options: []string{reviewanswers.OptionStop}}},
	}}
	for i, q := range asking.Questions {
		saved := ledger.Ask(q.Saved())
		saved.Thread = int64(i + 1)
		ledger.SetQuestion(saved)
	}
	threads := []github.CommentThread{
		{ID: 2, Replies: []github.ThreadReply{{Author: "reader", Body: "agtk: stop"}}},
		{ID: 3, Replies: []github.ThreadReply{{Author: "owner", Body: "agtk: more"}}},
		{ID: 4, Replies: []github.ThreadReply{{Author: "owner", Body: "agtk: stop"}}},
	}
	// More asks git for HEAD, which then names no commit.
	git("update-ref", "-d", "refs/heads/feat")
	decisions, _, err := reviewpost.DecideAnswers(context.Background(), ledger.Ledger, asking, threads, access{"owner": "write", "reader": "read"})
	if err == nil || len(decisions) != 3 {
		t.Fatalf("got %+v, %v; want three decisions and an error", decisions, err)
	}
	if d := decisions[0]; d.Asked || d.Answer != nil {
		t.Errorf("a question on no thread reads %+v", d)
	}
	if d := decisions[1]; !d.Asked || d.Answer != nil || len(d.Refused) != 1 {
		t.Errorf("a question only a reader answered reads %+v", d)
	}
	if d := decisions[2]; d.Answer == nil || d.Recorded {
		t.Errorf("an answer the ledger did not take reads %+v", d)
	}
	if applied := ledger.Answers(); len(applied) != 0 {
		t.Errorf("the ledger holds %+v", applied)
	}
}
