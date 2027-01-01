package github

import (
	"context"
	"errors"
	"fmt"
	"net/http"
)

// PullRequest is what a review is posted to, as GitHub reports it.
type PullRequest struct {
	Number int
	// BaseSHA and HeadSHA are the commits the change is measured between.
	// The head is what a posted review is bound to: reviews are per-commit,
	// which is what makes "this commit was reviewed" a fact.
	BaseSHA string
	HeadSHA string
	BaseRef string
	HeadRef string
	// StackBaseRef is the branch the pull request's stack lands on, empty when
	// it is in no stack. BaseRef is then the branch of the pull request below.
	StackBaseRef string
	// StackNumber is the stack's number, 0 when the pull request is in none.
	StackNumber int
	// Fork reports that the head branch is in another repository, or in one
	// since deleted, so HeadRef is a name its author chose and not a branch of
	// the reviewed repository.
	Fork bool
	// State is "open" or "closed"; a merged pull request is closed.
	State  string
	Merged bool
	Title  string
	Draft  bool
}

// ReadPullRequest fetches one pull request's commits and refs.
func (r *ReadClient) ReadPullRequest(ctx context.Context, number int) (PullRequest, error) {
	if number < 1 {
		return PullRequest{}, fmt.Errorf("%d is not a pull request number", number)
	}
	var payload struct {
		Number int    `json:"number"`
		State  string `json:"state"`
		Merged bool   `json:"merged"`
		Title  string `json:"title"`
		Draft  bool   `json:"draft"`
		Base   struct {
			SHA  string `json:"sha"`
			Ref  string `json:"ref"`
			Repo struct {
				FullName string `json:"full_name"`
			} `json:"repo"`
		} `json:"base"`
		Head struct {
			SHA  string `json:"sha"`
			Ref  string `json:"ref"`
			Repo struct {
				FullName string `json:"full_name"`
			} `json:"repo"`
		} `json:"head"`
		// Stack is absent or null outside a stack. Its base SHA can be null,
		// so only the ref is read.
		Stack *struct {
			Number int `json:"number"`
			Base   struct {
				Ref string `json:"ref"`
			} `json:"base"`
		} `json:"stack"`
	}
	path := fmt.Sprintf("/repos/%s/pulls/%d", r.t.slug, number)
	if err := r.t.Call(ctx, http.MethodGet, path, nil, &payload); err != nil {
		var apiErr *Error
		if errors.As(err, &apiErr) && apiErr.StatusCode == http.StatusNotFound {
			return PullRequest{}, fmt.Errorf("%s has no pull request %d", r.t.slug, number)
		}
		return PullRequest{}, err
	}
	if payload.Head.SHA == "" || payload.Base.SHA == "" {
		return PullRequest{}, fmt.Errorf("GitHub reported pull request %d with no base or head commit", number)
	}
	var stackBaseRef string
	var stackNumber int
	if payload.Stack != nil {
		// An empty ref reads as "no stack", which would let a stacked review
		// fall back to the unmerged branch below it.
		if payload.Stack.Base.Ref == "" {
			return PullRequest{}, fmt.Errorf("GitHub reported pull request %d in a stack with no base branch", number)
		}
		stackBaseRef = payload.Stack.Base.Ref
		stackNumber = payload.Stack.Number
	}
	return PullRequest{
		Number:  payload.Number,
		BaseSHA: payload.Base.SHA,
		HeadSHA: payload.Head.SHA,
		BaseRef: payload.Base.Ref,
		HeadRef: payload.Head.Ref,
		Fork:    payload.Head.Repo.FullName != payload.Base.Repo.FullName,
		State:   payload.State,
		Merged:  payload.Merged,
		Title:   payload.Title,
		Draft:   payload.Draft,

		StackBaseRef: stackBaseRef,
		StackNumber:  stackNumber,
	}, nil
}

// Stack is a GitHub stack: pull requests each based on the head branch of the one
// below it.
type Stack struct {
	Number int
	// BaseRef is the branch the stack lands on.
	BaseRef string
	Open    bool
	// PullRequests run from the bottom of the stack to the top.
	PullRequests []StackedPullRequest
}

// StackedPullRequest is one pull request as its stack lists it.
type StackedPullRequest struct {
	Number  int
	State   string
	Merged  bool
	HeadRef string
}

// ReadStack fetches one stack.
func (r *ReadClient) ReadStack(ctx context.Context, number int) (Stack, error) {
	if number < 1 {
		return Stack{}, fmt.Errorf("%d is not a stack number", number)
	}
	var payload struct {
		Number int  `json:"number"`
		Open   bool `json:"open"`
		Base   struct {
			Ref string `json:"ref"`
		} `json:"base"`
		PullRequests []struct {
			Number   int    `json:"number"`
			State    string `json:"state"`
			MergedAt string `json:"merged_at"`
			Head     struct {
				Ref string `json:"ref"`
			} `json:"head"`
		} `json:"pull_requests"`
	}
	path := fmt.Sprintf("/repos/%s/stacks/%d", r.t.slug, number)
	if err := r.t.Call(ctx, http.MethodGet, path, nil, &payload); err != nil {
		return Stack{}, err
	}
	if payload.Number == 0 || payload.Base.Ref == "" {
		return Stack{}, fmt.Errorf("GitHub reported stack %d with no number or base branch", number)
	}
	// An empty list reads as a stack with nothing above any pull request.
	if len(payload.PullRequests) == 0 {
		return Stack{}, fmt.Errorf("GitHub reported stack %d with no pull requests", number)
	}
	stack := Stack{Number: payload.Number, BaseRef: payload.Base.Ref, Open: payload.Open}
	for _, p := range payload.PullRequests {
		if p.Number == 0 || p.Head.Ref == "" {
			return Stack{}, fmt.Errorf("GitHub reported stack %d with a pull request that has no number or head branch", number)
		}
		stack.PullRequests = append(stack.PullRequests, StackedPullRequest{
			Number:  p.Number,
			State:   p.State,
			Merged:  p.MergedAt != "",
			HeadRef: p.Head.Ref,
		})
	}
	return stack, nil
}
