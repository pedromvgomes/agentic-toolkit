package backlog

import (
	"context"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/pedromvgomes/agentic-toolkit/internal/githubapp"
)

// PullReader reads a pull request and the stack it is in.
type PullReader interface {
	ReadPullRequest(ctx context.Context, number int) (githubapp.PullRequest, error)
	ReadStack(ctx context.Context, number int) (githubapp.Stack, error)
}

// StackReader is what DecideStack reads through.
type StackReader interface {
	PullReader
	ReadIssue(ctx context.Context, number int) (githubapp.Issue, error)
	ReadPredecessors(ctx context.Context, number int) ([]githubapp.Issue, error)
	// HasStandingInjection reports whether the review loop of branch holds a
	// suspected prompt injection its owner has not cleared. It is false when no
	// loop ran there.
	HasStandingInjection(ctx context.Context, branch string) (bool, error)
}

// StackReason names why an item may not build on a pull request.
type StackReason string

const (
	// StackFork is a pull request whose branch is in another repository.
	StackFork StackReason = "fork"
	// StackClosed is a pull request closed without merging.
	StackClosed StackReason = "closed"
	// StackPredecessorMissing is a predecessor that is neither completed nor
	// in the work the item would build on.
	StackPredecessorMissing StackReason = "predecessor-not-in-stack"
	// StackInjection is an open pull request the item would build on whose
	// review suspects a prompt injection the owner has not cleared.
	StackInjection StackReason = "suspected-injection"
	// StackUndetermined is a failed read, or an answer that contradicts itself.
	StackUndetermined StackReason = "could-not-determine"
)

// Kind reports whether the reason is a failed read or a failed condition.
func (r StackReason) Kind() Kind {
	if r == StackUndetermined {
		return Undetermined
	}
	return Untrusted
}

// StackRefusal is why an item may not build on a pull request.
type StackRefusal struct {
	Reason  StackReason
	Message string
	// Predecessors are the numbers of the predecessors that refuse the item,
	// set only with StackPredecessorMissing.
	Predecessors []int
	// PullRequests are the numbers of the pull requests that refuse the item,
	// set only with StackInjection.
	PullRequests []int
}

func refuseStack(reason StackReason, format string, args ...any) *StackRefusal {
	return &StackRefusal{Reason: reason, Message: fmt.Sprintf(format, args...)}
}

// StackDecision says where an item that may build on a pull request starts.
type StackDecision struct {
	Number  int `json:"number"`
	StackOn int `json:"stack_on"`
	// StackOnState is "open" or "merged".
	StackOnState string `json:"stack_on_state"`
	// Base is the branch to build on: the pull request's own while it is
	// open, and LandsOn once it has merged.
	Base    string `json:"base"`
	LandsOn string `json:"lands_on"`
	// Stack is the stack's number, 0 when the pull request is in none.
	Stack int `json:"stack"`
	// Above are the pull requests above the named one, from the bottom up.
	Above []int `json:"above"`
}

// DecideStack decides whether item number of repo may build on pull request
// stackOn. Each predecessor has to be closed as completed, or have its pull
// request at or below stackOn, and no open pull request the item would build on
// may hold a suspected prompt injection its owner has not cleared. repo is the
// repository reader is bound to.
func DecideStack(ctx context.Context, reader StackReader, repo string, number, stackOn int) (StackDecision, *StackRefusal) {
	item := fmt.Sprintf("%s#%d", repo, number)
	issue, err := reader.ReadIssue(ctx, number)
	if err != nil {
		return StackDecision{}, refuseStack(StackUndetermined, "could not read %s: %v", item, err)
	}
	if issue.PullRequest {
		return StackDecision{}, refuseStack(StackUndetermined, "%s is a pull request, not an issue", item)
	}
	predecessors, err := reader.ReadPredecessors(ctx, number)
	if err != nil {
		return StackDecision{}, refuseStack(StackUndetermined, "could not read the predecessors of %s: %v", item, err)
	}
	at, refusal := readStackPlace(ctx, reader, repo, stackOn)
	if refusal != nil {
		return StackDecision{}, refusal
	}

	var missing []int
	var names []string
	for _, p := range predecessors {
		// An item's own pull request never vouches for the item.
		if done(p) || p.Number != number && at.holds(p) {
			continue
		}
		missing = append(missing, p.Number)
		names = append(names, fmt.Sprintf("%s#%d", p.Repository, p.Number))
	}
	if len(missing) > 0 {
		refusal := refuseStack(StackPredecessorMissing,
			"not closed as completed, and with no pull request at or below #%d that has merged, or is open while #%d is: %s",
			stackOn, stackOn, strings.Join(names, ", "))
		refusal.Predecessors = missing
		return StackDecision{}, refusal
	}
	if refusal := refuseInjected(ctx, reader, repo, at.open); refusal != nil {
		return StackDecision{}, refusal
	}

	decision := StackDecision{
		Number: number, StackOn: stackOn, StackOnState: "open",
		Base: at.pull.HeadRef, LandsOn: at.landsOn, Stack: at.pull.StackNumber, Above: at.above,
	}
	if at.pull.Merged {
		decision.StackOnState = "merged"
		decision.Base = at.landsOn
	}
	return decision, nil
}

// refuseInjected refuses when the review of one of open suspects a prompt
// injection that stands. The session would run that text's branch with its own
// credentials.
func refuseInjected(ctx context.Context, reader StackReader, repo string, open []githubapp.StackedPullRequest) *StackRefusal {
	var suspected []int
	var names []string
	for _, p := range open {
		name := fmt.Sprintf("%s#%d", repo, p.Number)
		stands, err := reader.HasStandingInjection(ctx, p.HeadRef)
		if err != nil {
			return refuseStack(StackUndetermined, "could not read the review of pull request %s: %v", name, err)
		}
		if stands {
			suspected = append(suspected, p.Number)
			names = append(names, name)
		}
	}
	if len(suspected) == 0 {
		return nil
	}
	refusal := refuseStack(StackInjection,
		"the review suspects a prompt injection its owner has not cleared on pull request: %s", strings.Join(names, ", "))
	refusal.PullRequests = suspected
	return refusal
}

// stackPlace is a pull request's place in its stack.
type stackPlace struct {
	repo    string
	pull    githubapp.PullRequest
	landsOn string
	above   []int
	// items are the items whose pull request is at or below pull.
	items map[int]bool
	// open are the open pull requests whose work the branch to build on holds,
	// from the bottom up. There are none once pull has merged.
	open []githubapp.StackedPullRequest
}

// holds reports whether issue's pull request is at or below the named one.
// An issue number means something only in its own repository, so an issue from
// another one, or from none GitHub named, is never held.
func (s stackPlace) holds(issue githubapp.Issue) bool {
	return strings.EqualFold(issue.Repository, s.repo) && s.items[issue.Number]
}

// itemBranchRE is the branch an item's pull request is recognised by. Only an
// account with write access can push it, while anybody can write a pull
// request's text.
var itemBranchRE = regexp.MustCompile(`^feat/backlog-([1-9][0-9]*)-[a-z0-9-]+$`)

// readStackPlace reads pull request stackOn and its stack, and answers which
// items have their pull request at or below it. A pull request in no stack is
// a stack of its own.
func readStackPlace(ctx context.Context, reader PullReader, repo string, stackOn int) (stackPlace, *StackRefusal) {
	name := fmt.Sprintf("pull request %s#%d", repo, stackOn)
	pull, err := reader.ReadPullRequest(ctx, stackOn)
	if err != nil {
		return stackPlace{}, refuseStack(StackUndetermined, "could not read %s: %v", name, err)
	}
	switch {
	case pull.Fork:
		return stackPlace{}, refuseStack(StackFork, "the branch of %s is in another repository", name)
	case pull.State != "open" && !pull.Merged:
		return stackPlace{}, refuseStack(StackClosed, "%s is %q and has not merged", name, pull.State)
	case pull.StackNumber == 0 && pull.StackBaseRef != "":
		return stackPlace{}, refuseStack(StackUndetermined, "GitHub reported %s in a stack with no number", name)
	}

	at := stackPlace{repo: repo, pull: pull, landsOn: pull.BaseRef, above: []int{}, items: map[int]bool{}}
	stacked := []githubapp.StackedPullRequest{{Number: stackOn, State: pull.State, Merged: pull.Merged, HeadRef: pull.HeadRef}}
	if pull.StackNumber != 0 {
		stack, err := reader.ReadStack(ctx, pull.StackNumber)
		if err != nil {
			return stackPlace{}, refuseStack(StackUndetermined, "could not read stack %d, which holds %s: %v", pull.StackNumber, name, err)
		}
		at.landsOn = stack.BaseRef
		stacked = stack.PullRequests
	}

	found := false
	for _, p := range stacked {
		if found {
			at.above = append(at.above, p.Number)
			continue
		}
		found = p.Number == stackOn
		// Once the named pull request has merged, the branch to build on is
		// the one the stack lands on, which holds nothing still open.
		if !p.Merged && (p.State != "open" || pull.Merged) {
			continue
		}
		if !p.Merged {
			at.open = append(at.open, p)
		}
		if m := itemBranchRE.FindStringSubmatch(p.HeadRef); m != nil {
			if n, err := strconv.Atoi(m[1]); err == nil {
				at.items[n] = true
			}
		}
	}
	if !found {
		return stackPlace{}, refuseStack(StackUndetermined, "stack %d does not list %s, which GitHub reported in it", pull.StackNumber, name)
	}
	return at, nil
}
