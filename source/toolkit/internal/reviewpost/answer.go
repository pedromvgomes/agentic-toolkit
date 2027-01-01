package reviewpost

import (
	"context"

	"go.pedromvgomes.dev/agentic-toolkit/github"
	"go.pedromvgomes.dev/agentic-toolkit/reviewanswers"
	"go.pedromvgomes.dev/agentic-toolkit/reviewloop"
)

// Decision is what the thread of one question decides, and what became of it.
type Decision struct {
	reviewanswers.Decision
	// Recorded reports that the ledger took Answer. It is false when that failed.
	Recorded bool
}

// DecideAnswers reads what the thread of each question of asking decides, as
// reviewanswers.Decide does, and records each answer in ledger, which the caller
// saves or drops.
//
// An answer the ledger does not take is an error, returned with every decision up to
// that one. A reply whose author's access could not be read is among its decision's
// Refused. No answer of that account counts, and an older one of another account
// stands.
func DecideAnswers(ctx context.Context, ledger *reviewloop.Ledger, asking reviewanswers.Asking, threads []github.CommentThread, perms reviewanswers.PermissionReader) (decisions []Decision, waiting bool, err error) {
	// The error repeats what the decisions' Refused say, which the caller prints.
	decided, waiting, _ := reviewanswers.Decide(ctx, ledger, asking, threads, perms)
	for i, d := range decided {
		if d.Answer == nil {
			decisions = append(decisions, Decision{Decision: d})
			continue
		}
		q, reply := asking.Questions[i], d.Answer.Reply
		err := ledger.ApplyAnswer(reviewloop.Answer{Question: d.ID, Option: d.Answer.Option, Finding: q.Finding, Step: q.Step,
			How: d.Answer.How, By: reply.Author, URL: reply.URL, At: reply.CreatedAt})
		decisions = append(decisions, Decision{Decision: d, Recorded: err == nil})
		if err != nil {
			return decisions, waiting, err
		}
	}
	return decisions, waiting, nil
}
