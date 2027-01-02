package tests

import (
	"context"
	"strings"
	"testing"

	"go.pedromvgomes.dev/agentic-toolkit/github"
	"go.pedromvgomes.dev/agentic-toolkit/ledgerdoc"
	"go.pedromvgomes.dev/agentic-toolkit/reviewanswers"
	"go.pedromvgomes.dev/agentic-toolkit/reviewloop"
)

// asked is a ledger that asks about each finding, on the threads 1, 2 and so on.
func asked(findings ...string) (*reviewloop.Ledger, reviewanswers.Asking) {
	ledger, asking := reviewloop.New(ledgerdoc.Obj{}, nil), reviewanswers.Asking{}
	for i, fp := range findings {
		q := reviewanswers.Question{QuestionRef: reviewanswers.QuestionRef{Finding: fp, Options: []string{"defer", "stop"}}}
		saved := ledger.Ask(q.Saved())
		saved.Thread, saved.Bot = int64(i+1), "review-app[bot]"
		ledger.SetQuestion(saved)
		asking.Questions = append(asking.Questions, q)
	}
	return ledger, asking
}

func thread(id int64, replies ...github.ThreadReply) github.CommentThread {
	return github.CommentThread{ID: id, Replies: replies}
}

// What the owner decided is read and not applied, and a stop leaves nothing waiting.
func TestDecidingLeavesTheLedgerAsItIs(t *testing.T) {
	ledger, asking := asked("a", "b", "c")
	threads := []github.CommentThread{thread(9, github.ThreadReply{Author: "owner", Body: "agtk: defer"}),
		thread(2, github.ThreadReply{Author: "owner", Body: "agtk: stop"})}
	decisions, waiting, err := reviewanswers.Decide(context.Background(), ledger, asking, threads, access{"owner": "write"})
	if err != nil || waiting || len(decisions) != 2 || decisions[0].Asked || decisions[1].Answer == nil {
		t.Fatalf("decided %+v, waiting %v, %v; want the first unasked and a stop", decisions, waiting, err)
	}
	if len(ledger.Answers()) != 0 {
		t.Errorf("the ledger holds %+v", ledger.Answers())
	}
	for _, q := range ledger.Questions() {
		if q.Closed {
			t.Errorf("question %s is closed", q.Finding)
		}
	}
	if _, waiting, _ := reviewanswers.Decide(context.Background(), ledger, asking, threads[:1], access{"owner": "write"}); !waiting {
		t.Error("nothing waits though no question is answered")
	}
}

// A reply nobody could judge may be the owner's, so its question waits with an error
// whatever was answered before it, and the answer to another question stands.
func TestAnAccessThatCannotBeReadIsAnError(t *testing.T) {
	ledger, asking := asked("a", "b")
	threads := []github.CommentThread{thread(1, github.ThreadReply{Author: "owner", Body: "agtk: defer"}, github.ThreadReply{Author: "ghost", Body: "agtk: stop"}),
		thread(2, github.ThreadReply{Author: "owner", Body: "agtk: defer"})}
	decisions, waiting, err := reviewanswers.Decide(context.Background(), ledger, asking, threads, access{"owner": "write"})
	if err == nil || !strings.Contains(err.Error(), "whether ghost can push") || !strings.Contains(err.Error(), "GitHub is down") {
		t.Errorf("the failed read is reported as %v", err)
	}
	if !waiting || len(decisions) != 2 || decisions[0].Answer != nil || len(decisions[0].Refused) != 1 || decisions[1].Answer == nil {
		t.Errorf("decided %+v, waiting %v", decisions, waiting)
	}
}
