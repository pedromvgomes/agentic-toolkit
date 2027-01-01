package tests

import (
	"context"
	"reflect"
	"slices"
	"strings"
	"testing"

	"go.pedromvgomes.dev/agentic-toolkit/github"

	agtkbacklog "github.com/pedromvgomes/agentic-toolkit/internal/backlog"
)

const stackRepo = "acme/widgets"

func openIn(repo string, n int) github.Issue {
	return github.Issue{Number: n, State: "open", Repository: repo}
}

func stacked(number int, state, head string) github.StackedPullRequest {
	p := github.StackedPullRequest{Number: number, State: state, HeadRef: head}
	if state == "merged" {
		p.State, p.Merged = "closed", true
	}
	return p
}

// stackOf puts pull requests into stack 9, which lands on main, from the
// bottom up. Each one's own base is the branch below it.
func stackOf(prs ...github.StackedPullRequest) *fakeReader {
	f := &fakeReader{pulls: map[int]github.PullRequest{}}
	base := "main"
	for _, p := range prs {
		f.pulls[p.Number] = github.PullRequest{Number: p.Number, State: p.State, Merged: p.Merged,
			HeadRef: p.HeadRef, BaseRef: base, StackNumber: 9, StackBaseRef: "main"}
		base = p.HeadRef
	}
	f.stacks = map[int]github.Stack{9: {Number: 9, BaseRef: "main", Open: true, PullRequests: prs}}
	return f
}

// threeHigh is a stack of the pull requests #11, #12 and #13 of the items 1,
// 2 and 3.
func threeHigh() *fakeReader {
	return stackOf(
		stacked(11, "open", "feat/backlog-1-one"),
		stacked(12, "open", "feat/backlog-2-two"),
		stacked(13, "open", "feat/backlog-3-three"))
}

// alone is pull request #11 of item 1, in no stack.
func alone() *fakeReader {
	return &fakeReader{pulls: map[int]github.PullRequest{
		11: {Number: 11, State: "open", HeadRef: "feat/backlog-1-one", BaseRef: "main"}}}
}

func blockedBy(f *fakeReader, predecessors ...github.Issue) *fakeReader {
	f.predecessors = map[int][]github.Issue{7: predecessors}
	return f
}

func TestAnItemMayBuildOnAPullRequestThatHoldsItsPredecessors(t *testing.T) {
	own := func(n int) github.Issue { return openIn(stackRepo, n) }
	mergedAlone := alone()
	mergedAlone.pulls[11] = github.PullRequest{Number: 11, State: "closed", Merged: true, HeadRef: "feat/backlog-1-one", BaseRef: "main"}

	for name, tc := range map[string]struct {
		reader  *fakeReader
		stackOn int
		want    agtkbacklog.StackDecision
	}{
		"a pull request in no stack": {blockedBy(alone(), own(1)), 11,
			agtkbacklog.StackDecision{StackOnState: "open", Base: "feat/backlog-1-one", LandsOn: "main", Above: []int{}}},
		"a merged pull request in no stack": {blockedBy(mergedAlone, own(1)), 11,
			agtkbacklog.StackDecision{StackOnState: "merged", Base: "main", LandsOn: "main", Above: []int{}}},
		"the bottom of a stack": {blockedBy(threeHigh(), own(1)), 11,
			agtkbacklog.StackDecision{StackOnState: "open", Base: "feat/backlog-1-one", LandsOn: "main", Stack: 9, Above: []int{12, 13}}},
		"the middle of a stack": {blockedBy(threeHigh(), own(1), own(2)), 12,
			agtkbacklog.StackDecision{StackOnState: "open", Base: "feat/backlog-2-two", LandsOn: "main", Stack: 9, Above: []int{13}}},
		"the top of a stack": {blockedBy(threeHigh(), own(1), own(2), own(3)), 13,
			agtkbacklog.StackDecision{StackOnState: "open", Base: "feat/backlog-3-three", LandsOn: "main", Stack: 9, Above: []int{}}},
		"a merged one whose own base is the lower branch": {blockedBy(stackOf(
			stacked(11, "merged", "feat/backlog-1-one"), stacked(12, "merged", "feat/backlog-2-two")), own(1), own(2)), 12,
			agtkbacklog.StackDecision{StackOnState: "merged", Base: "main", LandsOn: "main", Stack: 9, Above: []int{}}},
		"an open one above a merged one": {blockedBy(stackOf(
			stacked(11, "merged", "feat/backlog-1-one"), stacked(12, "open", "feat/backlog-2-two")), own(1), own(2)), 12,
			agtkbacklog.StackDecision{StackOnState: "open", Base: "feat/backlog-2-two", LandsOn: "main", Stack: 9, Above: []int{}}},
		"a predecessor closed as completed": {blockedBy(alone(),
			github.Issue{Number: 5, State: "closed", StateReason: "completed", Repository: "other/gadgets"}), 11,
			agtkbacklog.StackDecision{StackOnState: "open", Base: "feat/backlog-1-one", LandsOn: "main", Above: []int{}}},
		"a repository spelled in another case": {blockedBy(alone(), openIn("Acme/Widgets", 1)), 11,
			agtkbacklog.StackDecision{StackOnState: "open", Base: "feat/backlog-1-one", LandsOn: "main", Above: []int{}}},
		"no predecessors": {alone(), 11,
			agtkbacklog.StackDecision{StackOnState: "open", Base: "feat/backlog-1-one", LandsOn: "main", Above: []int{}}},
	} {
		t.Run(name, func(t *testing.T) {
			tc.want.Number, tc.want.StackOn = 7, tc.stackOn
			got, refusal := agtkbacklog.DecideStack(context.Background(), tc.reader, stackRepo, 7, tc.stackOn)
			if refusal != nil {
				t.Fatalf("refused: %+v", refusal)
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("decision = %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestAnItemMayNotBuildWhereAPredecessorIsMissing(t *testing.T) {
	onBranch := func(head string) *fakeReader {
		f := alone()
		pr := f.pulls[11]
		pr.HeadRef, pr.Title = head, "feat/backlog-1-one"
		f.pulls[11] = pr
		return f
	}
	one := openIn(stackRepo, 1)
	for name, tc := range map[string]struct {
		reader  *fakeReader
		stackOn int
		missing []int
	}{
		"above the named one":                      {blockedBy(threeHigh(), openIn(stackRepo, 3), one), 12, []int{3}},
		"in no stack, with another pull request":   {blockedBy(alone(), one, openIn(stackRepo, 2)), 11, []int{2}},
		"in another repository":                    {blockedBy(alone(), openIn("other/gadgets", 1)), 11, []int{1}},
		"in no repository GitHub named":            {blockedBy(alone(), openIn("", 1)), 11, []int{1}},
		"a number that starts with the item's":     {blockedBy(onBranch("feat/backlog-12-x"), one), 11, []int{1}},
		"a branch with nothing after the number":   {blockedBy(onBranch("feat/backlog-1-"), one), 11, []int{1}},
		"a branch with no name at all":             {blockedBy(onBranch("feat/backlog-1"), one), 11, []int{1}},
		"a branch with a character outside a slug": {blockedBy(onBranch("feat/backlog-1-One"), one), 11, []int{1}},
		"a branch that only ends like an item's":   {blockedBy(onBranch("x/feat/backlog-1-one"), one), 11, []int{1}},
		"a number written with a leading zero":     {blockedBy(onBranch("feat/backlog-01-one"), one), 11, []int{1}},
		"closed as not planned": {blockedBy(alone(),
			github.Issue{Number: 5, State: "closed", StateReason: "not_planned", Repository: stackRepo}), 11, []int{5}},
		"with its pull request closed without merging": {blockedBy(stackOf(
			stacked(11, "closed", "feat/backlog-1-one"), stacked(12, "open", "feat/backlog-2-two")), one), 12, []int{1}},
		"still open below a merged one, whose base lacks it": {blockedBy(stackOf(
			stacked(11, "open", "feat/backlog-1-one"), stacked(12, "merged", "feat/backlog-2-two")), one), 12, []int{1}},
		"the item itself": {blockedBy(onBranch("feat/backlog-7-seven"), openIn(stackRepo, 7)), 11, []int{7}},
	} {
		t.Run(name, func(t *testing.T) {
			_, refusal := agtkbacklog.DecideStack(context.Background(), tc.reader, stackRepo, 7, tc.stackOn)
			if refusal == nil || refusal.Reason != agtkbacklog.StackPredecessorMissing || !slices.Equal(refusal.Predecessors, tc.missing) {
				t.Errorf("refusal = %+v, want %s naming %v", refusal, agtkbacklog.StackPredecessorMissing, tc.missing)
			}
		})
	}
}

// unusableStacks are the readers whose pull request #12 nothing can build on,
// each with the reason.
func unusableStacks() map[string]struct {
	reader *fakeReader
	reason agtkbacklog.StackReason
} {
	type unusable = struct {
		reader *fakeReader
		reason agtkbacklog.StackReason
	}
	with := func(change func(f *fakeReader, pr *github.PullRequest)) *fakeReader {
		f := threeHigh()
		pr := f.pulls[12]
		change(f, &pr)
		f.pulls[12] = pr
		return f
	}
	return map[string]unusable{
		"a fork": {with(func(_ *fakeReader, pr *github.PullRequest) { pr.Fork = true }), agtkbacklog.StackFork},
		"a merged fork": {with(func(_ *fakeReader, pr *github.PullRequest) {
			pr.Fork, pr.State, pr.Merged = true, "closed", true
		}), agtkbacklog.StackFork},
		"closed without merging": {with(func(_ *fakeReader, pr *github.PullRequest) { pr.State = "closed" }), agtkbacklog.StackClosed},
		"a stack with no number": {with(func(_ *fakeReader, pr *github.PullRequest) { pr.StackNumber = 0 }), agtkbacklog.StackUndetermined},
		"a stack that does not list it": {with(func(f *fakeReader, _ *github.PullRequest) {
			f.stacks[9] = github.Stack{Number: 9, BaseRef: "main", PullRequests: []github.StackedPullRequest{
				stacked(11, "open", "feat/backlog-1-one")}}
		}), agtkbacklog.StackUndetermined},
		"an unreadable pull request": {with(func(f *fakeReader, _ *github.PullRequest) { f.pullErr = errRead }), agtkbacklog.StackUndetermined},
		"an unreadable stack":        {with(func(f *fakeReader, _ *github.PullRequest) { f.stackErr = errRead }), agtkbacklog.StackUndetermined},
	}
}

// A merged pull request does not hold the work its reopened issue still needs,
// while an open one may be that work.
func TestAReopenedItemIsHeldByAnOpenPullRequestOnly(t *testing.T) {
	reopened := openIn(stackRepo, 1)
	reopened.StateReason = "reopened"
	for state, held := range map[string]bool{"open": true, "merged": false} {
		f := blockedBy(stackOf(stacked(11, state, "feat/backlog-1-one"), stacked(12, "open", "feat/backlog-2-two")), reopened)
		if _, refusal := agtkbacklog.DecideStack(context.Background(), f, stackRepo, 7, 12); (refusal == nil) != held {
			t.Errorf("with the pull request %s, refusal = %+v", state, refusal)
		}
	}
}

func TestAnUnusablePullRequestIsRefusedWithItsReason(t *testing.T) {
	cases := unusableStacks()
	add := func(name string, change func(f *fakeReader)) {
		f := threeHigh()
		change(f)
		c := cases["an unreadable stack"]
		c.reader = f
		cases[name] = c
	}
	add("an unreadable item", func(f *fakeReader) { f.issueErr = errRead })
	add("an item that is a pull request", func(f *fakeReader) { f.issue.PullRequest = true })
	add("unreadable predecessors", func(f *fakeReader) { f.predecessorsErr = errRead })

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			_, refusal := agtkbacklog.DecideStack(context.Background(), tc.reader, stackRepo, 7, 12)
			if refusal == nil || refusal.Reason != tc.reason || refusal.Message == "" {
				t.Fatalf("refusal = %+v, want %s", refusal, tc.reason)
			}
			wantKind := agtkbacklog.Untrusted
			if tc.reason == agtkbacklog.StackUndetermined {
				wantKind = agtkbacklog.Undetermined
			}
			if refusal.Reason.Kind() != wantKind {
				t.Errorf("kind = %s, want %s", refusal.Reason.Kind(), wantKind)
			}
		})
	}
}

// stackCloseReader reads issues from one fake and pull requests from another.
type stackCloseReader struct {
	fakeCloseReader
	*fakeReader
}

func (r stackCloseReader) ReadParent(ctx context.Context, n int) (github.Issue, bool, error) {
	return r.fakeCloseReader.ReadParent(ctx, n)
}

func TestAFeatureClosesWithTheItemOnlyWhenEveryOpenSiblingIsAtOrBelowTheNamedPullRequest(t *testing.T) {
	for name, tc := range map[string]struct {
		siblings []github.Issue
		features []github.Issue
		want     []int
	}{
		"at and below":                  {[]github.Issue{openIn(stackRepo, 1), openIn(stackRepo, 2)}, nil, []int{7, 10, 20}},
		"above":                         {[]github.Issue{openIn(stackRepo, 1), openIn(stackRepo, 3)}, nil, []int{7}},
		"in no pull request":            {[]github.Issue{openIn(stackRepo, 1), openIn(stackRepo, 4)}, nil, []int{7}},
		"in another repository":         {[]github.Issue{openIn("other/gadgets", 1)}, nil, []int{7}},
		"in no repository GitHub named": {[]github.Issue{openIn("", 1)}, nil, []int{7}},
		"a neighbour Feature whose number an item below has": {
			[]github.Issue{openIn(stackRepo, 2)}, []github.Issue{openIn(stackRepo, 1)}, []int{7, 10}},
	} {
		t.Run(name, func(t *testing.T) {
			r := stackCloseReader{fakeReader: threeHigh(), fakeCloseReader: fakeCloseReader{
				parents: map[int]int{7: 10, 10: 20},
				subs: map[int][]github.Issue{
					10: append(tc.siblings, openIn(stackRepo, 7)),
					20: append(tc.features, openIn(stackRepo, 10)),
				},
			}}
			res, err := agtkbacklog.ClosesOnStack(context.Background(), r, stackRepo, 7, 12)
			if err != nil || !slices.Equal(res.Closes, tc.want) {
				t.Errorf("closes = %v, %v, want %v", res.Closes, err, tc.want)
			}
		})
	}
}

// Without a pull request to build on, a sibling's pull request closes nothing
// early.
func TestAnOpenSiblingKeepsTheFeatureOpenWithoutANamedPullRequest(t *testing.T) {
	r := fakeCloseReader{parents: map[int]int{7: 10},
		subs: map[int][]github.Issue{10: {openIn(stackRepo, 1), openIn(stackRepo, 7)}}}
	res, err := agtkbacklog.Closes(context.Background(), r, 7)
	if err != nil || !slices.Equal(res.Closes, []int{7}) {
		t.Errorf("closes = %v, %v, want only the item", res.Closes, err)
	}
}

func TestClosesOnAnUnusablePullRequestIsAnError(t *testing.T) {
	for name, tc := range unusableStacks() {
		t.Run(name, func(t *testing.T) {
			res, err := agtkbacklog.ClosesOnStack(context.Background(), stackCloseReader{fakeReader: tc.reader}, stackRepo, 7, 12)
			if err == nil || !strings.Contains(err.Error(), string(tc.reason)) || len(res.Closes) != 0 {
				t.Errorf("closes = %v, err = %v, want an error naming %s", res.Closes, err, tc.reason)
			}
		})
	}
}
