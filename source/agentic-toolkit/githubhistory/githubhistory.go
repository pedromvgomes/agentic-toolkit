// Package githubhistory answers what the review loop asks about commits from GitHub
// alone, so a caller with no clone reads the state of a pull request's loop (Status) as
// agtk reads it from one.
//
// GitHub holds a commit after a force push takes it off its branch, and a clone may not.
// Such a commit is in no branch's history here either: what decides is how it compares
// with the branch's head, never that GitHub holds it.
package githubhistory

import (
	"context"
	"errors"
	"fmt"

	"go.pedromvgomes.dev/agentic-toolkit/github"
	"go.pedromvgomes.dev/agentic-toolkit/ledgerdoc"
	"go.pedromvgomes.dev/agentic-toolkit/reviewloop"
)

// History is a reviewloop.History of one branch on GitHub. It stands at the commit the
// branch was at when Head was first asked for, so one is made for each decision.
type History struct {
	// ctx bounds every read: the questions of a reviewloop.History carry none.
	ctx    context.Context
	client *github.ReadClient
	branch string
	head   string
}

var _ reviewloop.History = (*History)(nil)

// New is the history of branch in the repository client reads. It reads nothing.
func New(ctx context.Context, client *github.ReadClient, branch string) *History {
	return &History{ctx: ctx, client: client, branch: branch}
}

// Head is the commit the branch is at, and an error when GitHub has no such branch.
func (h *History) Head() (string, error) {
	if h.head == "" {
		head, err := h.client.ReadRef(h.ctx, "refs/heads/"+h.branch)
		if err != nil {
			return "", fmt.Errorf("the head of %s could not be read: %w", h.branch, err)
		}
		h.head = head
	}
	return h.head, nil
}

// IsAncestor reports whether a is in the history of b, which is no when GitHub does not
// hold one of them.
func (h *History) IsAncestor(a, b string) (bool, error) {
	held, err := h.client.ReadIsAncestor(h.ctx, a, b)
	if !errors.Is(err, github.ErrNotFound) {
		return held, err
	}
	for _, commit := range []string{a, b} {
		if sha, readErr := h.ResolveCommit(commit); readErr != nil || sha == "" {
			return false, readErr
		}
	}
	return false, err
}

// CommitsBetween is the commits after before up to after, oldest first. Commits with no
// common ancestor are an error: GitHub does not compare them.
func (h *History) CommitsBetween(before, after string) ([]string, error) {
	return h.client.ReadCommitsBetween(h.ctx, before, after)
}

// ResolveCommit is ref, a full commit id, when GitHub holds it, and "" when it does not.
func (h *History) ResolveCommit(ref string) (string, error) {
	sha, err := h.client.ReadCommitID(h.ctx, ref)
	return sha, h.missing(err)
}

// PullRequestHead is the commit GitHub keeps as the head of pull request number.
func (h *History) PullRequestHead(number int) (string, error) {
	sha, err := h.client.ReadRef(h.ctx, fmt.Sprintf("refs/pull/%d/head", number))
	return sha, h.missing(err)
}

// missing is nil when err, a read's, says that what was asked for does not exist, and the
// error otherwise. GitHub answers alike for a repository the token cannot read, so the
// branch's head, which exists, has to be readable after it.
func (h *History) missing(err error) error {
	if !errors.Is(err, github.ErrNotFound) {
		return err
	}
	head, err := h.Head()
	if err == nil {
		_, err = h.client.ReadCommitID(h.ctx, head)
	}
	return err
}

// Status is what the pr phase of pr's review loop does next, as reviewloop's Status and
// NoLedger give it, and the commit it was judged at: an answer, clean above all, holds for
// that commit alone. The loop never runs on a fork, whose branch can be named as one of
// this repository's that has a loop, so a fork has no ledger and no commit.
//
// The ledger is read before the branch's head. Read after it, a ledger could name a commit
// newer than the head, which would read as one that left the history.
func Status(ctx context.Context, client *github.ReadClient, pr github.PullRequest) (state ledgerdoc.Obj, head string, err error) {
	if pr.Fork {
		return reviewloop.NoLedger(""), "", nil
	}
	data, err := client.ReadFile(ctx, reviewloop.StateBranch, reviewloop.StatePath(pr.HeadRef))
	if err != nil && !errors.Is(err, github.ErrNotFound) {
		return nil, "", fmt.Errorf("the review loop's state of %s could not be read: %w", pr.HeadRef, err)
	}
	history := New(ctx, client, pr.HeadRef)
	// A head that is read shows that a ledger reported missing is, and not hidden from
	// the token.
	if head, err = history.Head(); err != nil {
		return nil, "", err
	}
	ledger, lost, err := reviewloop.Read(data, history)
	if err != nil {
		return nil, "", err
	}
	if ledger == nil {
		return reviewloop.NoLedger(lost), head, nil
	}
	if state, err = ledger.Status(); err != nil {
		return nil, "", err
	}
	return state, head, nil
}
