package prwait

import (
	"context"
	"errors"
	"fmt"

	"go.pedromvgomes.dev/agentic-toolkit/github"
	"go.pedromvgomes.dev/agentic-toolkit/reviewloop"
)

// FileReader reads a file of the repository. A token's github.ReadClient satisfies
// it.
type FileReader interface {
	ReadFile(ctx context.Context, branch, path string) ([]byte, error)
}

// LoopQuestions is the questions pr's review loop asked, as its state at statePath on
// stateBranch holds them, for Options.Questions. The loop never runs on a fork, whose
// branch can be named as one of this repository's that has a loop.
func LoopQuestions(ctx context.Context, reader FileReader, pr github.PullRequest, stateBranch, statePath string) ([]Question, error) {
	if pr.Fork {
		return nil, nil
	}
	data, err := reader.ReadFile(ctx, stateBranch, statePath)
	// The file or its branch is absent: no loop asked. The token is one that may read
	// the repository's contents, as the caller requires.
	if errors.Is(err, github.ErrNotFound) {
		return nil, nil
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
