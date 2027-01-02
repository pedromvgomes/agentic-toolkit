package prwait

import (
	"context"
	"errors"
	"fmt"

	"go.pedromvgomes.dev/agentic-toolkit/github"
	"go.pedromvgomes.dev/agentic-toolkit/reviewloop"
)

// FileReader reads a file of the repository and looks a commit of it up. A token's
// github.ReadClient satisfies it.
type FileReader interface {
	ReadFile(ctx context.Context, branch, path string) ([]byte, error)
	ReadCommitID(ctx context.Context, sha string) (string, error)
}

// LoopQuestions is the questions pr's review loop asked, as its state at statePath on
// stateBranch holds them, for Options.Questions. The loop never runs on a fork, whose
// branch can be named as one of this repository's that has a loop.
func LoopQuestions(ctx context.Context, reader FileReader, pr github.PullRequest, stateBranch, statePath string) ([]Question, error) {
	if pr.Fork {
		return nil, nil
	}
	data, err := reader.ReadFile(ctx, stateBranch, statePath)
	// GitHub answers alike for an absent file or branch and for contents the token
	// cannot read, so no loop asked only when the head commit, which exists, is readable.
	if errors.Is(err, github.ErrNotFound) {
		if _, err = reader.ReadCommitID(ctx, pr.HeadSHA); err == nil {
			return nil, nil
		}
	}
	if err != nil {
		return nil, fmt.Errorf("the review loop's state of %s could not be read: %w", pr.HeadRef, err)
	}
	asked, err := reviewloop.ParseQuestions(data, pr.HeadRef)
	var out []Question
	for _, q := range asked {
		out = append(out, Question{Thread: q.Thread, Open: !q.Closed})
	}
	return out, err
}
