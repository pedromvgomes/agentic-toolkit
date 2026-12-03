package backlog

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

// ErrLabelExists is what a LabelStore's CreateLabel returns, or wraps, when
// the repository already has a label of that name.
var ErrLabelExists = errors.New("the label already exists")

// LabelStore reads and writes one repository's labels. It has no method that
// deletes a label or touches an issue, so Sync can do neither.
type LabelStore interface {
	// ReadLabels returns every label the repository defines, or an error.
	// A short list reads as labels to create.
	ReadLabels(ctx context.Context) ([]Label, error)
	// CreateLabel creates label, returning ErrLabelExists when its name is
	// taken.
	CreateLabel(ctx context.Context, label Label) error
	// UpdateLabel rewrites the label named current to label, name included.
	UpdateLabel(ctx context.Context, current string, label Label) error
}

// LabelFailure is one canonical label Sync could not write.
type LabelFailure struct {
	Name string
	Err  error
}

// SyncResult names the canonical labels Sync created, updated, and failed to
// write.
type SyncResult struct {
	Created []string
	Updated []string
	Failed  []LabelFailure
}

// Sync makes the repository's labels carry every canonical label, with the
// canonical name, colour and description.
//
// It reads the labels once and writes only the canonical labels that are
// missing or differ, so a repository that already matches costs one read. A
// name matches case-insensitively, and a label whose name differs only in case
// is renamed. A colour matches case-insensitively and with or without a
// leading '#'; a description matches only exactly. Every label outside the
// canonical set, an unknown agtk: label included, is left as it is, and
// nothing is deleted.
//
// A failed read writes nothing. A failed write is recorded and Sync goes on to
// the next label, so one refusal does not leave the rest unwritten; the result
// lists what was written beside the error that names every failure.
func Sync(ctx context.Context, store LabelStore) (SyncResult, error) {
	existing, err := store.ReadLabels(ctx)
	if err != nil {
		return SyncResult{}, fmt.Errorf("reading the repository's labels: %w", err)
	}
	var res SyncResult
	for _, want := range labels {
		have, found := findLabel(existing, want.Name)
		switch {
		case !found:
			updated, err := createLabel(ctx, store, want)
			switch {
			case err != nil:
				res.Failed = append(res.Failed, LabelFailure{Name: want.Name, Err: err})
			case updated:
				res.Updated = append(res.Updated, want.Name)
			default:
				res.Created = append(res.Created, want.Name)
			}
		case !sameLabel(have, want):
			if err := store.UpdateLabel(ctx, have.Name, want); err != nil {
				res.Failed = append(res.Failed, LabelFailure{Name: want.Name, Err: fmt.Errorf("updating %s: %w", have.Name, err)})
			} else {
				res.Updated = append(res.Updated, want.Name)
			}
		}
	}
	if len(res.Failed) == 0 {
		return res, nil
	}
	errs := make([]error, 0, len(res.Failed))
	for _, f := range res.Failed {
		errs = append(errs, fmt.Errorf("label %s: %w", f.Name, f.Err))
	}
	return res, fmt.Errorf("%d of %d canonical labels were not written: %w", len(res.Failed), len(labels), errors.Join(errs...))
}

// createLabel creates want, and reports whether it updated an existing label
// instead. A create refused because the name is taken means the read missed a
// label that exists, so it is retried once as an update of that label by its
// canonical name; when the update fails too, both errors are returned.
func createLabel(ctx context.Context, store LabelStore, want Label) (updated bool, err error) {
	createErr := store.CreateLabel(ctx, want)
	if createErr == nil {
		return updated, nil
	}
	createErr = fmt.Errorf("creating it: %w", createErr)
	if !errors.Is(createErr, ErrLabelExists) {
		return updated, createErr
	}
	if err := store.UpdateLabel(ctx, want.Name, want); err != nil {
		return updated, errors.Join(createErr, fmt.Errorf("updating it after the create found it existing: %w", err))
	}
	return true, nil
}

// findLabel returns the label in existing named name, ignoring case. An exact
// match wins over one that differs only in case.
func findLabel(existing []Label, name string) (Label, bool) {
	var fold *Label
	for i := range existing {
		if existing[i].Name == name {
			return existing[i], true
		}
		if fold == nil && strings.EqualFold(existing[i].Name, name) {
			fold = &existing[i]
		}
	}
	if fold != nil {
		return *fold, true
	}
	return Label{}, false
}

// sameLabel reports whether have already carries want's name, colour and
// description.
func sameLabel(have, want Label) bool {
	return have.Name == want.Name &&
		strings.EqualFold(strings.TrimPrefix(have.Color, "#"), strings.TrimPrefix(want.Color, "#")) &&
		have.Description == want.Description
}
