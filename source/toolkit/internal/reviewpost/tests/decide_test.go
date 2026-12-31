package tests

import (
	"context"
	"os/exec"
	"testing"

	"github.com/pedromvgomes/agentic-toolkit/internal/githubapp"
	"github.com/pedromvgomes/agentic-toolkit/internal/reviewloop"
	"github.com/pedromvgomes/agentic-toolkit/internal/reviewpost"
)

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

	asking := reviewpost.Asking{Questions: []reviewpost.Question{
		{QuestionRef: reviewpost.QuestionRef{Finding: "unposted", Options: []string{reviewpost.OptionStop}}},
		{QuestionRef: reviewpost.QuestionRef{Finding: "unanswered", Options: []string{reviewpost.OptionStop}}},
		{QuestionRef: reviewpost.QuestionRef{Pass: 1, Options: []string{reviewpost.OptionMore}}, Step: "pass"},
		{QuestionRef: reviewpost.QuestionRef{Finding: "unreached", Options: []string{reviewpost.OptionStop}}},
	}}
	for i, q := range asking.Questions {
		saved := ledger.Ask(q.Saved())
		saved.Thread = int64(i + 1)
		ledger.SetQuestion(saved)
	}
	threads := []githubapp.CommentThread{
		{ID: 2, Replies: []githubapp.ThreadReply{{Author: "reader", Body: "agtk: stop"}}},
		{ID: 3, Replies: []githubapp.ThreadReply{{Author: "owner", Body: "agtk: more"}}},
		{ID: 4, Replies: []githubapp.ThreadReply{{Author: "owner", Body: "agtk: stop"}}},
	}
	// More asks git for HEAD, which then names no commit.
	git("update-ref", "-d", "refs/heads/feat")
	decisions, _, err := reviewpost.DecideAnswers(context.Background(), ledger, asking, threads, access{"owner": "write", "reader": "read"})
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
