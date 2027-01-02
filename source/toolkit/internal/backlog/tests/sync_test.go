package tests

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"go.pedromvgomes.dev/agentic-toolkit/backlog"

	agtkbacklog "github.com/pedromvgomes/agentic-toolkit/internal/backlog"
)

// fakeLabelStore answers the read from fields, refuses the writes named in
// createErr and updateErr, and records every write.
type fakeLabelStore struct {
	existing []backlog.Label
	readErr  error

	createErr map[string]error
	updateErr map[string]error

	reads   int
	created []backlog.Label
	updated []labelUpdate
}

type labelUpdate struct {
	current string
	label   backlog.Label
}

func (f *fakeLabelStore) ReadLabels(context.Context) ([]backlog.Label, error) {
	f.reads++
	if f.readErr != nil {
		return nil, f.readErr
	}
	return append([]backlog.Label(nil), f.existing...), nil
}

func (f *fakeLabelStore) CreateLabel(_ context.Context, label backlog.Label) error {
	if err := f.createErr[label.Name]; err != nil {
		return err
	}
	f.created = append(f.created, label)
	return nil
}

func (f *fakeLabelStore) UpdateLabel(_ context.Context, current string, label backlog.Label) error {
	if err := f.updateErr[current]; err != nil {
		return err
	}
	f.updated = append(f.updated, labelUpdate{current, label})
	return nil
}

func (f *fakeLabelStore) writes() int { return len(f.created) + len(f.updated) }

// canonical returns the canonical label named name.
func canonical(t *testing.T, name string) backlog.Label {
	t.Helper()
	for _, l := range backlog.Labels() {
		if l.Name == name {
			return l
		}
	}
	t.Fatalf("%s is not a canonical label", name)
	return backlog.Label{}
}

// matching is a store already holding every canonical label, with edit
// applied to each before it is stored.
func matching(edit func(*backlog.Label)) *fakeLabelStore {
	existing := backlog.Labels()
	for i := range existing {
		if edit != nil {
			edit(&existing[i])
		}
	}
	return &fakeLabelStore{existing: existing}
}

// without drops the label named name from the store.
func (f *fakeLabelStore) without(name string) *fakeLabelStore {
	f.existing = slices.DeleteFunc(f.existing, func(l backlog.Label) bool { return l.Name == name })
	return f
}

// with rewrites the stored label named name.
func (f *fakeLabelStore) with(name string, edit func(*backlog.Label)) *fakeLabelStore {
	for i := range f.existing {
		if f.existing[i].Name == name {
			edit(&f.existing[i])
		}
	}
	return f
}

func TestAMatchingLabelSetCostsOneReadAndNoWrite(t *testing.T) {
	store := matching(nil)
	res, err := agtkbacklog.Sync(context.Background(), store)
	if err != nil {
		t.Fatal(err)
	}
	if store.reads != 1 || store.writes() != 0 {
		t.Errorf("reads = %d, writes = %d; want 1 and 0", store.reads, store.writes())
	}
	if len(res.Created)+len(res.Updated)+len(res.Failed) != 0 {
		t.Errorf("result = %+v, want empty", res)
	}
}

func TestAMissingLabelIsCreated(t *testing.T) {
	store := matching(nil).without(backlog.LabelInProgress)
	res, err := agtkbacklog.Sync(context.Background(), store)
	if err != nil {
		t.Fatal(err)
	}
	want := canonical(t, backlog.LabelInProgress)
	if !slices.Equal(store.created, []backlog.Label{want}) || len(store.updated) != 0 {
		t.Errorf("created = %+v, updated = %+v; want only %+v created", store.created, store.updated, want)
	}
	if !slices.Equal(res.Created, []string{backlog.LabelInProgress}) {
		t.Errorf("Created = %v", res.Created)
	}
}

func TestEveryLabelIsCreatedOnARepositoryWithNone(t *testing.T) {
	store := &fakeLabelStore{}
	if _, err := agtkbacklog.Sync(context.Background(), store); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(store.created, backlog.Labels()) {
		t.Errorf("created = %+v, want the canonical set", store.created)
	}
}

func TestADifferingColourIsUpdatedWhateverFormItIsWrittenIn(t *testing.T) {
	for _, colour := range []string{"ededed", "EDEDED", "#ededed", "#EDEDED"} {
		t.Run(colour, func(t *testing.T) {
			store := matching(nil).with(backlog.LabelQueued, func(l *backlog.Label) { l.Color = colour })
			res, err := agtkbacklog.Sync(context.Background(), store)
			if err != nil {
				t.Fatal(err)
			}
			want := []labelUpdate{{backlog.LabelQueued, canonical(t, backlog.LabelQueued)}}
			if !slices.Equal(store.updated, want) || len(store.created) != 0 {
				t.Errorf("updated = %+v, created = %+v; want %+v", store.updated, store.created, want)
			}
			if !slices.Equal(res.Updated, []string{backlog.LabelQueued}) {
				t.Errorf("Updated = %v", res.Updated)
			}
		})
	}
}

func TestAnEqualColourInAnotherCaseOrWithAHashIsNotWritten(t *testing.T) {
	for name, edit := range map[string]func(string) string{
		"upper case": strings.ToUpper,
		"hash":       func(c string) string { return "#" + c },
		"both":       func(c string) string { return "#" + strings.ToUpper(c) },
	} {
		t.Run(name, func(t *testing.T) {
			store := matching(func(l *backlog.Label) { l.Color = edit(l.Color) })
			if _, err := agtkbacklog.Sync(context.Background(), store); err != nil {
				t.Fatal(err)
			}
			if store.writes() != 0 {
				t.Errorf("created = %+v, updated = %+v; want no write", store.created, store.updated)
			}
		})
	}
}

func TestADescriptionOnlyDifferenceIsUpdated(t *testing.T) {
	for _, desc := range []string{"Something else", "", canonical(t, backlog.LabelFailed).Description + " "} {
		store := matching(nil).with(backlog.LabelFailed, func(l *backlog.Label) { l.Description = desc })
		if _, err := agtkbacklog.Sync(context.Background(), store); err != nil {
			t.Fatal(err)
		}
		want := []labelUpdate{{backlog.LabelFailed, canonical(t, backlog.LabelFailed)}}
		if !slices.Equal(store.updated, want) {
			t.Errorf("description %q: updated = %+v, want %+v", desc, store.updated, want)
		}
	}
}

func TestANameDifferingOnlyInCaseIsRenamed(t *testing.T) {
	store := matching(nil).with(backlog.LabelNeedsHuman, func(l *backlog.Label) { l.Name = "AGTK:Needs-Human" })
	res, err := agtkbacklog.Sync(context.Background(), store)
	if err != nil {
		t.Fatal(err)
	}
	want := []labelUpdate{{"AGTK:Needs-Human", canonical(t, backlog.LabelNeedsHuman)}}
	if !slices.Equal(store.updated, want) || len(store.created) != 0 {
		t.Errorf("updated = %+v, created = %+v; want %+v", store.updated, store.created, want)
	}
	if !slices.Equal(res.Updated, []string{backlog.LabelNeedsHuman}) {
		t.Errorf("Updated = %v", res.Updated)
	}
}

func TestLabelsOutsideTheCanonicalSetAreLeftAlone(t *testing.T) {
	store := matching(nil)
	store.existing = append(store.existing,
		backlog.Label{Name: "bug", Color: "d73a4a", Description: "Something isn't working"},
		backlog.Label{Name: "agtk:running", Color: "000000", Description: "retired"},
		backlog.Label{Name: "agtk:from-a-newer-release", Color: "ffffff"},
	)
	if _, err := agtkbacklog.Sync(context.Background(), store); err != nil {
		t.Fatal(err)
	}
	if store.writes() != 0 {
		t.Errorf("created = %+v, updated = %+v; want no write", store.created, store.updated)
	}
}

func TestACreateRefusedAsExistingIsRetriedAsAnUpdate(t *testing.T) {
	store := matching(nil).without(backlog.LabelInReview)
	store.createErr = map[string]error{backlog.LabelInReview: fmt.Errorf("422: %w", agtkbacklog.ErrLabelExists)}
	res, err := agtkbacklog.Sync(context.Background(), store)
	if err != nil {
		t.Fatal(err)
	}
	want := []labelUpdate{{backlog.LabelInReview, canonical(t, backlog.LabelInReview)}}
	if !slices.Equal(store.updated, want) {
		t.Errorf("updated = %+v, want %+v", store.updated, want)
	}
	if !slices.Equal(res.Updated, []string{backlog.LabelInReview}) || len(res.Created) != 0 {
		t.Errorf("result = %+v, want %s updated", res, backlog.LabelInReview)
	}
}

func TestAFailedCreateThenAFailedUpdateReportsBothErrors(t *testing.T) {
	updateErr := errors.New("update refused")
	store := matching(nil).without(backlog.LabelInReview)
	store.createErr = map[string]error{backlog.LabelInReview: agtkbacklog.ErrLabelExists}
	store.updateErr = map[string]error{backlog.LabelInReview: updateErr}
	res, err := agtkbacklog.Sync(context.Background(), store)
	if err == nil {
		t.Fatal("Sync succeeded with a label unwritten")
	}
	if len(res.Failed) != 1 || res.Failed[0].Name != backlog.LabelInReview {
		t.Fatalf("Failed = %+v, want %s alone", res.Failed, backlog.LabelInReview)
	}
	if len(res.Updated) != 0 || len(res.Created) != 0 {
		t.Errorf("result = %+v, want the label neither created nor updated", res)
	}
	for _, e := range []error{res.Failed[0].Err, err} {
		if !errors.Is(e, agtkbacklog.ErrLabelExists) || !errors.Is(e, updateErr) {
			t.Errorf("%v does not carry both the create's and the update's error", e)
		}
	}
}

func TestACreateRefusedForAnotherReasonIsFailedAndNotCountedAsUpdated(t *testing.T) {
	createErr := errors.New("create refused")
	store := matching(nil).without(backlog.LabelInReview)
	store.createErr = map[string]error{backlog.LabelInReview: createErr}
	res, err := agtkbacklog.Sync(context.Background(), store)
	if !errors.Is(err, createErr) {
		t.Fatalf("err = %v, want the create's error", err)
	}
	if len(res.Updated) != 0 || len(res.Created) != 0 {
		t.Errorf("result = %+v, want the label neither created nor updated", res)
	}
	if len(res.Failed) != 1 || res.Failed[0].Name != backlog.LabelInReview {
		t.Errorf("Failed = %+v, want %s alone", res.Failed, backlog.LabelInReview)
	}
	if store.writes() != 0 {
		t.Errorf("%d writes, want none", store.writes())
	}
}

func TestEveryFailureIsReportedAndTheRestAreStillWritten(t *testing.T) {
	createErr := errors.New("create refused")
	updateErr := errors.New("update refused")
	store := matching(nil).
		without(backlog.LabelStub).
		without(backlog.LabelBlocked).
		with(backlog.LabelQueued, func(l *backlog.Label) { l.Color = "000000" }).
		with(backlog.LabelFeature, func(l *backlog.Label) { l.Description = "old" })
	store.createErr = map[string]error{backlog.LabelStub: createErr}
	store.updateErr = map[string]error{backlog.LabelQueued: updateErr}

	res, err := agtkbacklog.Sync(context.Background(), store)
	if err == nil {
		t.Fatal("Sync succeeded with two labels unwritten")
	}
	if !errors.Is(err, createErr) || !errors.Is(err, updateErr) {
		t.Errorf("error %v does not carry both failures", err)
	}
	var failed []string
	for _, f := range res.Failed {
		failed = append(failed, f.Name)
	}
	if !slices.Equal(failed, []string{backlog.LabelStub, backlog.LabelQueued}) {
		t.Errorf("Failed = %v", failed)
	}
	if !slices.Equal(res.Created, []string{backlog.LabelBlocked}) {
		t.Errorf("Created = %v, want %s", res.Created, backlog.LabelBlocked)
	}
	if !slices.Equal(res.Updated, []string{backlog.LabelFeature}) {
		t.Errorf("Updated = %v, want %s", res.Updated, backlog.LabelFeature)
	}
	if store.reads != 1 {
		t.Errorf("reads = %d, want 1", store.reads)
	}
}

func TestAFailedReadWritesNothing(t *testing.T) {
	readErr := errors.New("read refused")
	store := &fakeLabelStore{readErr: readErr}
	res, err := agtkbacklog.Sync(context.Background(), store)
	if !errors.Is(err, readErr) {
		t.Fatalf("err = %v, want the read's", err)
	}
	if store.writes() != 0 {
		t.Errorf("created = %+v, updated = %+v; want no write", store.created, store.updated)
	}
	if len(res.Created)+len(res.Updated)+len(res.Failed) != 0 {
		t.Errorf("result = %+v, want empty", res)
	}
}
