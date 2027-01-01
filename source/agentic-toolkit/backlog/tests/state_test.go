package tests

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"go.pedromvgomes.dev/agentic-toolkit/backlog"
	"go.pedromvgomes.dev/agentic-toolkit/github"
)

type fakeStateStore struct {
	labels    []string
	readErr   error
	addErr    map[string]error
	removeErr map[string]error
	calls     []string
}

func (f *fakeStateStore) ReadItemLabels(context.Context, int) ([]string, error) {
	return f.labels, f.readErr
}

func (f *fakeStateStore) AddLabel(_ context.Context, _ int, label string) error {
	f.calls = append(f.calls, "add "+label)
	return f.addErr[label]
}

func (f *fakeStateStore) RemoveLabel(_ context.Context, _ int, label string) error {
	f.calls = append(f.calls, "remove "+label)
	return f.removeErr[label]
}

func TestAPickupSwapsQueuedForInProgress(t *testing.T) {
	store := &fakeStateStore{labels: []string{backlog.LabelBacklogItem, backlog.LabelQueued}}
	res, err := backlog.SetState(context.Background(), store, repo, 7, backlog.LabelInProgress)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"remove agtk:queued", "add agtk:in-progress"}; !slices.Equal(store.calls, want) {
		t.Errorf("calls = %v, want %v: queued comes off first", store.calls, want)
	}
	if res.StillQueued || res.NoStateLabel {
		t.Errorf("result = %+v, want a clean swap", res)
	}
}

func TestAStopRemovesEverySessionLabelTheItemCarriesInOrder(t *testing.T) {
	store := &fakeStateStore{labels: []string{backlog.LabelInReview, backlog.LabelQueued, backlog.LabelInProgress}}
	if _, err := backlog.SetState(context.Background(), store, repo, 7, backlog.LabelNeedsHuman); err != nil {
		t.Fatal(err)
	}
	want := []string{"remove agtk:queued", "add agtk:needs-human", "remove agtk:in-progress", "remove agtk:in-review"}
	if !slices.Equal(store.calls, want) {
		t.Errorf("calls = %v, want %v", store.calls, want)
	}
}

func TestAStateTheItemAlreadyCarriesIsNeitherRemovedNorAdded(t *testing.T) {
	store := &fakeStateStore{labels: []string{backlog.LabelInProgress}}
	res, err := backlog.SetState(context.Background(), store, repo, 7, backlog.LabelInProgress)
	if err != nil {
		t.Fatal(err)
	}
	if len(store.calls) != 0 || res.NoStateLabel {
		t.Errorf("calls = %v result = %+v, want nothing written", store.calls, res)
	}
}

func TestNoneRemovesAndAddsNothingMore(t *testing.T) {
	store := &fakeStateStore{labels: []string{backlog.LabelInProgress}}
	res, err := backlog.SetState(context.Background(), store, repo, 7, backlog.StateNone)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"remove agtk:in-progress"}; !slices.Equal(store.calls, want) || res.NoStateLabel {
		t.Errorf("calls = %v result = %+v", store.calls, res)
	}
}

func TestQueuedIsNeverATargetInAnyCase(t *testing.T) {
	for _, to := range []string{backlog.LabelQueued, "AGTK:QUEUED"} {
		store := &fakeStateStore{labels: []string{backlog.LabelFailed}}
		if _, err := backlog.SetState(context.Background(), store, repo, 7, to); err == nil {
			t.Errorf("%q was accepted as a target", to)
		}
		if len(store.calls) != 0 {
			t.Errorf("%q wrote %v before refusing", to, store.calls)
		}
	}
}

func TestATargetOutsideTheStateSetIsRefusedBeforeAnyRead(t *testing.T) {
	store := &fakeStateStore{readErr: errors.New("must not be read")}
	_, err := backlog.SetState(context.Background(), store, repo, 7, "agtk:feature")
	if err == nil || strings.Contains(err.Error(), "must not be read") {
		t.Errorf("err = %v, want a refusal of the target", err)
	}
}

func TestAFailedLabelReadWritesNoState(t *testing.T) {
	store := &fakeStateStore{readErr: errRead}
	res, err := backlog.SetState(context.Background(), store, repo, 7, backlog.LabelInProgress)
	if !errors.Is(err, errRead) || len(store.calls) != 0 || res.StillQueued || res.NoStateLabel {
		t.Errorf("result = %+v err = %v calls = %v, want the read failure and nothing written", res, err, store.calls)
	}
}

func TestAFailedRemovalOfQueuedIsReportedLoudlyAndTheRestStillRuns(t *testing.T) {
	store := &fakeStateStore{
		labels:    []string{backlog.LabelQueued, backlog.LabelInProgress},
		removeErr: map[string]error{backlog.LabelQueued: errors.New("forbidden")},
	}
	res, err := backlog.SetState(context.Background(), store, repo, 7, backlog.LabelFailed)
	if err == nil || !strings.Contains(err.Error(), "forbidden") {
		t.Fatalf("err = %v, want the failure named", err)
	}
	if !res.StillQueued {
		t.Error("an item that still carries agtk:queued is not flagged")
	}
	if !slices.Contains(res.Removed, backlog.LabelInProgress) || !slices.Contains(res.Added, backlog.LabelFailed) {
		t.Errorf("result = %+v, want the other writes made", res)
	}
}

func TestAnItemLeftWithNoStateLabelIsFlagged(t *testing.T) {
	store := &fakeStateStore{
		labels: []string{backlog.LabelQueued},
		addErr: map[string]error{backlog.LabelInProgress: errors.New("label does not exist")},
	}
	res, err := backlog.SetState(context.Background(), store, repo, 7, backlog.LabelInProgress)
	if err == nil || !res.NoStateLabel || res.StillQueued {
		t.Errorf("result = %+v err = %v, want no state label and queued removed", res, err)
	}
}

// A detailed item with no state label reads as ready to queue, so a stop whose
// label cannot be written leaves the item in progress.
func TestAStopWhoseLabelCannotBeAddedLeavesTheItemInProgress(t *testing.T) {
	store := &fakeStateStore{
		labels: []string{backlog.LabelQueued, backlog.LabelInProgress},
		addErr: map[string]error{backlog.LabelNeedsHuman: errors.New("forbidden")},
	}
	res, err := backlog.SetState(context.Background(), store, repo, 7, backlog.LabelNeedsHuman)
	if err == nil {
		t.Fatal("a failed add was not reported")
	}
	if want := []string{"remove agtk:queued", "add agtk:needs-human"}; !slices.Equal(store.calls, want) {
		t.Errorf("calls = %v, want %v: agtk:in-progress stays", store.calls, want)
	}
	if res.NoStateLabel || res.StillQueued {
		t.Errorf("result = %+v, want an item still carrying agtk:in-progress", res)
	}
}

func TestAPickupTakesOffTheLabelsSayingWhyTheItemWaited(t *testing.T) {
	for _, old := range []string{backlog.LabelBlocked, backlog.LabelBuilt, backlog.LabelFailed, backlog.LabelNeedsHuman} {
		store := &fakeStateStore{labels: []string{old, backlog.LabelQueued}}
		if _, err := backlog.SetState(context.Background(), store, repo, 7, backlog.LabelInProgress); err != nil {
			t.Fatal(err)
		}
		if want := []string{"remove agtk:queued", "add agtk:in-progress", "remove " + old}; !slices.Equal(store.calls, want) {
			t.Errorf("calls = %v, want %v", store.calls, want)
		}
	}
}

func TestOnlyAPickupTakesOffTheLabelsSayingWhyTheItemWaited(t *testing.T) {
	store := &fakeStateStore{labels: []string{backlog.LabelBlocked, backlog.LabelInProgress}}
	if _, err := backlog.SetState(context.Background(), store, repo, 7, backlog.LabelInReview); err != nil {
		t.Fatal(err)
	}
	if want := []string{"add agtk:in-review", "remove agtk:in-progress"}; !slices.Equal(store.calls, want) {
		t.Errorf("calls = %v, want %v", store.calls, want)
	}
}

// agtk:built says no session holds the item, so moving to it releases the
// session's label, and removing the session labels alone leaves it on.
func TestABuiltItemIsReleasedByItsSessionAndKeepsTheLabelThroughNone(t *testing.T) {
	store := &fakeStateStore{labels: []string{backlog.LabelInProgress}}
	if _, err := backlog.SetState(context.Background(), store, repo, 7, backlog.LabelBuilt); err != nil {
		t.Fatal(err)
	}
	if want := []string{"add agtk:built", "remove agtk:in-progress"}; !slices.Equal(store.calls, want) {
		t.Errorf("calls = %v, want %v", store.calls, want)
	}
	store = &fakeStateStore{labels: []string{backlog.LabelBuilt}}
	if _, err := backlog.SetState(context.Background(), store, repo, 7, backlog.StateNone); err != nil {
		t.Fatal(err)
	}
	if len(store.calls) != 0 {
		t.Errorf("calls = %v, want agtk:built left on", store.calls)
	}
}

// A built item queued again can stop before its pickup, or reach its pull
// request after a pickup that could not take the label off. Neither then waits
// to open a pull request.
func TestAStopAndAReviewTakeOffTheBuiltLabel(t *testing.T) {
	for _, to := range []string{backlog.LabelInReview, backlog.LabelFailed, backlog.LabelNeedsHuman, backlog.LabelNeedsInfo} {
		store := &fakeStateStore{labels: []string{backlog.LabelQueued, backlog.LabelBuilt}}
		if _, err := backlog.SetState(context.Background(), store, repo, 7, to); err != nil {
			t.Fatal(err)
		}
		if want := []string{"remove agtk:queued", "add " + to, "remove agtk:built"}; !slices.Equal(store.calls, want) {
			t.Errorf("calls = %v, want %v", store.calls, want)
		}
	}
}

func TestAMalformedItemMovesToNoState(t *testing.T) {
	for _, tc := range []struct {
		repo   string
		number int
	}{{"octo", 7}, {repo, 0}} {
		store := &fakeStateStore{labels: []string{backlog.LabelQueued}, readErr: errors.New("must not be read")}
		_, err := backlog.SetState(context.Background(), store, tc.repo, tc.number, backlog.LabelFailed)
		if err == nil || strings.Contains(err.Error(), "must not be read") || len(store.calls) != 0 {
			t.Errorf("%s#%d: err = %v calls = %v, want a refusal before any read", tc.repo, tc.number, err, store.calls)
		}
	}
}

// fakeLabeller records the label writes it is asked for.
type fakeLabeller struct{ calls []string }

func (f *fakeLabeller) AddLabelToIssue(_ context.Context, number int, label string) error {
	f.calls = append(f.calls, fmt.Sprintf("add %s to #%d", label, number))
	return nil
}

func (f *fakeLabeller) RemoveLabelFromIssue(_ context.Context, number int, label string) error {
	f.calls = append(f.calls, fmt.Sprintf("remove %s from #%d", label, number))
	return nil
}

// The token clients are what a caller builds the store from.
var _ = backlog.NewStateStore((*github.ReadClient)(nil), (*github.LabelClient)(nil))

func TestTheStateStoreReadsTheIssueAndWritesItsLabels(t *testing.T) {
	writer := &fakeLabeller{}
	store := backlog.NewStateStore(trustedItem(), writer)
	if _, err := backlog.SetState(context.Background(), store, repo, 7, backlog.LabelInProgress); err != nil {
		t.Fatal(err)
	}
	if want := []string{"remove agtk:queued from #7", "add agtk:in-progress to #7"}; !slices.Equal(writer.calls, want) {
		t.Errorf("calls = %v, want %v", writer.calls, want)
	}
	unreadable := backlog.NewStateStore(&fakeReader{issueErr: errRead}, writer)
	if _, err := unreadable.ReadItemLabels(context.Background(), 7); !errors.Is(err, errRead) {
		t.Errorf("err = %v, want the read failure", err)
	}
}
