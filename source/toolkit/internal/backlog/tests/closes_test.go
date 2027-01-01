package tests

import (
	"context"
	"slices"
	"testing"

	"go.pedromvgomes.dev/agentic-toolkit/github"

	agtkbacklog "github.com/pedromvgomes/agentic-toolkit/internal/backlog"
)

type fakeCloseReader struct {
	parents map[int]int
	subs    map[int][]github.Issue
}

func (f fakeCloseReader) ReadParent(_ context.Context, n int) (github.Issue, bool, error) {
	p, ok := f.parents[n]
	return github.Issue{Number: p}, ok, nil
}

func (f fakeCloseReader) ReadSubIssues(_ context.Context, n int) ([]github.Issue, error) {
	return f.subs[n], nil
}

func issueState(n int, state string) github.Issue { return github.Issue{Number: n, State: state} }

func TestAnItemWithNoFeatureClosesOnlyItself(t *testing.T) {
	res, err := agtkbacklog.Closes(context.Background(), fakeCloseReader{}, 5)
	if err != nil || !slices.Equal(res.Closes, []int{5}) {
		t.Errorf("res = %+v err = %v", res, err)
	}
}

func TestTheLastOpenSliceClosesItsFeatureAndALastFeatureItsInitiative(t *testing.T) {
	r := fakeCloseReader{
		parents: map[int]int{5: 10, 10: 20},
		subs: map[int][]github.Issue{
			10: {issueState(4, "closed"), issueState(5, "open")},
			20: {issueState(10, "open"), issueState(11, "closed")},
		},
	}
	res, err := agtkbacklog.Closes(context.Background(), r, 5)
	if err != nil || !slices.Equal(res.Closes, []int{5, 10, 20}) {
		t.Errorf("res = %+v err = %v", res, err)
	}
}

func TestAnOpenSiblingStopsTheFeatureFromClosing(t *testing.T) {
	r := fakeCloseReader{
		parents: map[int]int{5: 10},
		subs:    map[int][]github.Issue{10: {issueState(5, "open"), issueState(6, "open")}},
	}
	res, err := agtkbacklog.Closes(context.Background(), r, 5)
	if err != nil || !slices.Equal(res.Closes, []int{5}) {
		t.Errorf("res = %+v err = %v", res, err)
	}
}

func TestAnOpenNeighbourFeatureStopsTheInitiativeFromClosing(t *testing.T) {
	r := fakeCloseReader{
		parents: map[int]int{5: 10, 10: 20},
		subs: map[int][]github.Issue{
			10: {issueState(5, "open")},
			20: {issueState(10, "open"), issueState(12, "open")},
		},
	}
	res, err := agtkbacklog.Closes(context.Background(), r, 5)
	if err != nil || !slices.Equal(res.Closes, []int{5, 10}) {
		t.Errorf("res = %+v err = %v", res, err)
	}
}
