package tests

import (
	"context"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/pedromvgomes/agentic-toolkit/internal/backlog"
	"github.com/pedromvgomes/agentic-toolkit/internal/githubapp"
)

const stackRepo = "acme/widgets"

func openIn(repo string, n int) githubapp.Issue {
	return githubapp.Issue{Number: n, State: "open", Repository: repo}
}

func stacked(number int, state, head string) githubapp.StackedPullRequest {
	p := githubapp.StackedPullRequest{Number: number, State: state, HeadRef: head}
	if state == "merged" {
		p.State, p.Merged = "closed", true
	}
	return p
}

// stackOf puts pull requests into stack 9, which lands on main, from the
// bottom up. Each one's own base is the branch below it.
func stackOf(prs ...githubapp.StackedPullRequest) *fakeReader {
	f := &fakeReader{pulls: map[int]githubapp.PullRequest{}}
	base := "main"
	for _, p := range prs {
		f.pulls[p.Number] = githubapp.PullRequest{Number: p.Number, State: p.State, Merged: p.Merged,
			HeadRef: p.HeadRef, BaseRef: base, StackNumber: 9, StackBaseRef: "main"}
		base = p.HeadRef
	}
	f.stacks = map[int]githubapp.Stack{9: {Number: 9, BaseRef: "main", Open: true, PullRequests: prs}}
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
	return &fakeReader{pulls: map[int]githubapp.PullRequest{
		11: {Number: 11, State: "open", HeadRef: "feat/backlog-1-one", BaseRef: "main"}}}
}

func blockedBy(f *fakeReader, predecessors ...githubapp.Issue) *fakeReader {
	f.predecessors = map[int][]githubapp.Issue{7: predecessors}
	return f
}

func TestAnItemMayBuildOnAPullRequestThatHoldsItsPredecessors(t *testing.T) {
	own := func(n int) githubapp.Issue { return openIn(stackRepo, n) }
	mergedAlone := alone()
	mergedAlone.pulls[11] = githubapp.PullRequest{Number: 11, State: "closed", Merged: true, HeadRef: "feat/backlog-1-one", BaseRef: "main"}

	for name, tc := range map[string]struct {
		reader  *fakeReader
		stackOn int
		want    backlog.StackDecision
	}{
		"a pull request in no stack": {blockedBy(alone(), own(1)), 11,
			backlog.StackDecision{StackOnState: "open", Base: "feat/backlog-1-one", LandsOn: "main", Above: []int{}}},
		"a merged pull request in no stack": {blockedBy(mergedAlone, own(1)), 11,
			backlog.StackDecision{StackOnState: "merged", Base: "main", LandsOn: "main", Above: []int{}}},
		"the bottom of a stack": {blockedBy(threeHigh(), own(1)), 11,
			backlog.StackDecision{StackOnState: "open", Base: "feat/backlog-1-one", LandsOn: "main", Stack: 9, Above: []int{12, 13}}},
		"the middle of a stack": {blockedBy(threeHigh(), own(1), own(2)), 12,
			backlog.StackDecision{StackOnState: "open", Base: "feat/backlog-2-two", LandsOn: "main", Stack: 9, Above: []int{13}}},
		"the top of a stack": {blockedBy(threeHigh(), own(1), own(2), own(3)), 13,
			backlog.StackDecision{StackOnState: "open", Base: "feat/backlog-3-three", LandsOn: "main", Stack: 9, Above: []int{}}},
		"a merged one whose own base is the lower branch": {blockedBy(stackOf(
			stacked(11, "merged", "feat/backlog-1-one"), stacked(12, "merged", "feat/backlog-2-two")), own(1), own(2)), 12,
			backlog.StackDecision{StackOnState: "merged", Base: "main", LandsOn: "main", Stack: 9, Above: []int{}}},
		"an open one above a merged one": {blockedBy(stackOf(
			stacked(11, "merged", "feat/backlog-1-one"), stacked(12, "open", "feat/backlog-2-two")), own(1), own(2)), 12,
			backlog.StackDecision{StackOnState: "open", Base: "feat/backlog-2-two", LandsOn: "main", Stack: 9, Above: []int{}}},
		"a predecessor closed as completed": {blockedBy(alone(),
			githubapp.Issue{Number: 5, State: "closed", StateReason: "completed", Repository: "other/gadgets"}), 11,
			backlog.StackDecision{StackOnState: "open", Base: "feat/backlog-1-one", LandsOn: "main", Above: []int{}}},
		"a repository spelled in another case": {blockedBy(alone(), openIn("Acme/Widgets", 1)), 11,
			backlog.StackDecision{StackOnState: "open", Base: "feat/backlog-1-one", LandsOn: "main", Above: []int{}}},
		"no predecessors": {alone(), 11,
			backlog.StackDecision{StackOnState: "open", Base: "feat/backlog-1-one", LandsOn: "main", Above: []int{}}},
	} {
		t.Run(name, func(t *testing.T) {
			tc.want.Number, tc.want.StackOn = 7, tc.stackOn
			got, refusal := backlog.DecideStack(context.Background(), tc.reader, stackRepo, 7, tc.stackOn)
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
			githubapp.Issue{Number: 5, State: "closed", StateReason: "not_planned", Repository: stackRepo}), 11, []int{5}},
		"with its pull request closed without merging": {blockedBy(stackOf(
			stacked(11, "closed", "feat/backlog-1-one"), stacked(12, "open", "feat/backlog-2-two")), one), 12, []int{1}},
		"still open below a merged one, whose base lacks it": {blockedBy(stackOf(
			stacked(11, "open", "feat/backlog-1-one"), stacked(12, "merged", "feat/backlog-2-two")), one), 12, []int{1}},
		"the item itself": {blockedBy(onBranch("feat/backlog-7-seven"), openIn(stackRepo, 7)), 11, []int{7}},
	} {
		t.Run(name, func(t *testing.T) {
			_, refusal := backlog.DecideStack(context.Background(), tc.reader, stackRepo, 7, tc.stackOn)
			if refusal == nil || refusal.Reason != backlog.StackPredecessorMissing || !slices.Equal(refusal.Predecessors, tc.missing) {
				t.Errorf("refusal = %+v, want %s naming %v", refusal, backlog.StackPredecessorMissing, tc.missing)
			}
		})
	}
}

// The session runs what it builds on, so a suspected injection anywhere in that
// work refuses the item, and one outside it does not.
func TestAnItemMayNotBuildOnASuspectedInjection(t *testing.T) {
	const one, two, three = "feat/backlog-1-one", "feat/backlog-2-two", "feat/backlog-3-three"
	mergedBelow := func() *fakeReader { return stackOf(stacked(11, "merged", one), stacked(12, "open", two)) }
	merged := func() *fakeReader { return stackOf(stacked(11, "merged", one), stacked(12, "merged", two)) }
	inNoStack := alone()
	inNoStack.pulls[12] = inNoStack.pulls[11]
	for name, tc := range map[string]struct {
		reader     *fakeReader
		injected   []string
		unreadable string
		reason     backlog.StackReason
		pulls      []int
		reads      []string
	}{
		"on the named one":            {threeHigh(), []string{two}, "", backlog.StackInjection, []int{12}, []string{one, two}},
		"on one below":                {threeHigh(), []string{one}, "", backlog.StackInjection, []int{11}, []string{one, two}},
		"on both":                     {threeHigh(), []string{one, two}, "", backlog.StackInjection, []int{11, 12}, []string{one, two}},
		"on one in no stack":          {inNoStack, []string{one}, "", backlog.StackInjection, []int{12}, []string{one}},
		"on one above":                {threeHigh(), []string{three}, "", "", nil, []string{one, two}},
		"on a merged one below":       {mergedBelow(), []string{one}, "", "", nil, []string{two}},
		"on the named one, merged":    {merged(), []string{one, two}, "", "", nil, nil},
		"on none":                     {threeHigh(), nil, "", "", nil, []string{one, two}},
		"in a review nobody can read": {threeHigh(), nil, one, backlog.StackUndetermined, nil, []string{one}},
	} {
		t.Run(name, func(t *testing.T) {
			tc.reader.injected, tc.reader.reviewErr = map[string]bool{}, map[string]error{}
			for _, branch := range tc.injected {
				tc.reader.injected[branch] = true
			}
			if tc.unreadable != "" {
				tc.reader.reviewErr[tc.unreadable] = errRead
			}
			_, refusal := backlog.DecideStack(context.Background(), tc.reader, stackRepo, 7, 12)
			if refusal == nil {
				refusal = &backlog.StackRefusal{}
			}
			if refusal.Reason != tc.reason || !slices.Equal(refusal.PullRequests, tc.pulls) {
				t.Errorf("refusal = %+v, want %q naming %v", refusal, tc.reason, tc.pulls)
			}
			for _, n := range tc.pulls {
				if !strings.Contains(refusal.Message, fmt.Sprintf("%s#%d", stackRepo, n)) {
					t.Errorf("the message does not name #%d: %s", n, refusal.Message)
				}
			}
			if !slices.Equal(tc.reader.reviewReads, tc.reads) {
				t.Errorf("read the reviews of %v, want %v", tc.reader.reviewReads, tc.reads)
			}
		})
	}
	if kind := backlog.StackInjection.Kind(); kind != backlog.Untrusted {
		t.Errorf("kind = %s, want %s", kind, backlog.Untrusted)
	}
}

// unusableStacks are the readers whose pull request #12 nothing can build on,
// each with the reason.
func unusableStacks() map[string]struct {
	reader *fakeReader
	reason backlog.StackReason
} {
	type unusable = struct {
		reader *fakeReader
		reason backlog.StackReason
	}
	with := func(change func(f *fakeReader, pr *githubapp.PullRequest)) *fakeReader {
		f := threeHigh()
		pr := f.pulls[12]
		change(f, &pr)
		f.pulls[12] = pr
		return f
	}
	return map[string]unusable{
		"a fork": {with(func(_ *fakeReader, pr *githubapp.PullRequest) { pr.Fork = true }), backlog.StackFork},
		"a merged fork": {with(func(_ *fakeReader, pr *githubapp.PullRequest) {
			pr.Fork, pr.State, pr.Merged = true, "closed", true
		}), backlog.StackFork},
		"closed without merging": {with(func(_ *fakeReader, pr *githubapp.PullRequest) { pr.State = "closed" }), backlog.StackClosed},
		"a stack with no number": {with(func(_ *fakeReader, pr *githubapp.PullRequest) { pr.StackNumber = 0 }), backlog.StackUndetermined},
		"a stack that does not list it": {with(func(f *fakeReader, _ *githubapp.PullRequest) {
			f.stacks[9] = githubapp.Stack{Number: 9, BaseRef: "main", PullRequests: []githubapp.StackedPullRequest{
				stacked(11, "open", "feat/backlog-1-one")}}
		}), backlog.StackUndetermined},
		"an unreadable pull request": {with(func(f *fakeReader, _ *githubapp.PullRequest) { f.pullErr = errRead }), backlog.StackUndetermined},
		"an unreadable stack":        {with(func(f *fakeReader, _ *githubapp.PullRequest) { f.stackErr = errRead }), backlog.StackUndetermined},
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
			_, refusal := backlog.DecideStack(context.Background(), tc.reader, stackRepo, 7, 12)
			if refusal == nil || refusal.Reason != tc.reason || refusal.Message == "" {
				t.Fatalf("refusal = %+v, want %s", refusal, tc.reason)
			}
			wantKind := backlog.Untrusted
			if tc.reason == backlog.StackUndetermined {
				wantKind = backlog.Undetermined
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

func (r stackCloseReader) ReadParent(ctx context.Context, n int) (githubapp.Issue, bool, error) {
	return r.fakeCloseReader.ReadParent(ctx, n)
}

func TestAFeatureClosesWithTheItemOnlyWhenEveryOpenSiblingIsAtOrBelowTheNamedPullRequest(t *testing.T) {
	for name, tc := range map[string]struct {
		siblings []githubapp.Issue
		features []githubapp.Issue
		want     []int
	}{
		"at and below":                  {[]githubapp.Issue{openIn(stackRepo, 1), openIn(stackRepo, 2)}, nil, []int{7, 10, 20}},
		"above":                         {[]githubapp.Issue{openIn(stackRepo, 1), openIn(stackRepo, 3)}, nil, []int{7}},
		"in no pull request":            {[]githubapp.Issue{openIn(stackRepo, 1), openIn(stackRepo, 4)}, nil, []int{7}},
		"in another repository":         {[]githubapp.Issue{openIn("other/gadgets", 1)}, nil, []int{7}},
		"in no repository GitHub named": {[]githubapp.Issue{openIn("", 1)}, nil, []int{7}},
		"a neighbour Feature whose number an item below has": {
			[]githubapp.Issue{openIn(stackRepo, 2)}, []githubapp.Issue{openIn(stackRepo, 1)}, []int{7, 10}},
	} {
		t.Run(name, func(t *testing.T) {
			r := stackCloseReader{fakeReader: threeHigh(), fakeCloseReader: fakeCloseReader{
				parents: map[int]int{7: 10, 10: 20},
				subs: map[int][]githubapp.Issue{
					10: append(tc.siblings, openIn(stackRepo, 7)),
					20: append(tc.features, openIn(stackRepo, 10)),
				},
			}}
			res, err := backlog.ClosesOnStack(context.Background(), r, stackRepo, 7, 12)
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
		subs: map[int][]githubapp.Issue{10: {openIn(stackRepo, 1), openIn(stackRepo, 7)}}}
	res, err := backlog.Closes(context.Background(), r, 7)
	if err != nil || !slices.Equal(res.Closes, []int{7}) {
		t.Errorf("closes = %v, %v, want only the item", res.Closes, err)
	}
}

func TestClosesOnAnUnusablePullRequestIsAnError(t *testing.T) {
	for name, tc := range unusableStacks() {
		t.Run(name, func(t *testing.T) {
			res, err := backlog.ClosesOnStack(context.Background(), stackCloseReader{fakeReader: tc.reader}, stackRepo, 7, 12)
			if err == nil || !strings.Contains(err.Error(), string(tc.reason)) || len(res.Closes) != 0 {
				t.Errorf("closes = %v, err = %v, want an error naming %s", res.Closes, err, tc.reason)
			}
		})
	}
}
