package backlog

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
)

// StateStore reads and writes one repository's issue labels. It has no method
// that comments, edits a body or touches a repository label, so SetState can
// do none of them.
type StateStore interface {
	// ReadItemLabels returns the labels the numbered issue carries.
	ReadItemLabels(ctx context.Context, number int) ([]string, error)
	// AddLabel applies label to the issue. It refuses LabelQueued.
	AddLabel(ctx context.Context, number int, label string) error
	// RemoveLabel takes label off the issue; a label it does not carry is not
	// an error.
	RemoveLabel(ctx context.Context, number int, label string) error
}

// StateNone is the target that leaves the item with no state label: every
// label a session's work holds is removed and none is added.
const StateNone = "none"

// stateTargets are the labels a session moves an item to.
var stateTargets = []string{LabelInProgress, LabelInReview, LabelFailed, LabelNeedsHuman, LabelNeedsInfo}

// sessionLabels are the labels that mean a session holds the item or the item
// waits to be dispatched, and so are taken off when the item moves on. They
// are removed in this order, so agtk:queued, which keeps the Factory from
// dispatching the item again, goes first.
var sessionLabels = []string{LabelQueued, LabelInProgress, LabelInReview}

// StateFailure is one label write SetState could not make.
type StateFailure struct {
	Label string `json:"label"`
	// Op is "add" or "remove".
	Op    string `json:"op"`
	Error string `json:"error"`
}

// StateResult says what SetState did to one item.
type StateResult struct {
	Number  int            `json:"number"`
	To      string         `json:"to"`
	Added   []string       `json:"added"`
	Removed []string       `json:"removed"`
	Failed  []StateFailure `json:"failed"`
	// StillQueued reports that the item carried agtk:queued and still does:
	// the Factory dispatches it again until a person takes the label off.
	StillQueued bool `json:"still_queued"`
	// NoStateLabel reports that the item ends carrying no session label and
	// none was added, so it waits for a person.
	NoStateLabel bool `json:"no_state_label"`
}

// ValidState reports whether to is a target SetState accepts.
func ValidState(to string) bool {
	return to == StateNone || slices.Contains(stateTargets, to)
}

// SetState moves one item to the state to: it removes each of agtk:queued,
// agtk:in-progress and agtk:in-review the item carries, except to itself, and
// adds to when the item does not carry it. StateNone only removes.
//
// agtk:queued is never a target. The trust check judges who queued an item by
// who applied that label (ADR 0028), so no state change may apply it.
//
// Removals come first, one call each, because an item left queued while a
// session works on it is dispatched again; a failed write is recorded and the
// next is still attempted, so one refusal does not leave the rest undone. The
// result lists what was written beside the error naming every failure.
func SetState(ctx context.Context, store StateStore, number int, to string) (StateResult, error) {
	res := StateResult{Number: number, To: to, Added: []string{}, Removed: []string{}, Failed: []StateFailure{}}
	if strings.EqualFold(to, LabelQueued) {
		return res, errors.New("agtk never applies agtk:queued: who queued an item is what the trust check judges")
	}
	if !ValidState(to) {
		return res, fmt.Errorf("%q is not a state: want one of %s, or %s", to, strings.Join(stateTargets, ", "), StateNone)
	}
	carried, err := store.ReadItemLabels(ctx, number)
	if err != nil {
		return res, fmt.Errorf("reading the labels of #%d: %w", number, err)
	}
	wasQueued := slices.Contains(carried, LabelQueued)

	for _, label := range sessionLabels {
		if label == to || !slices.Contains(carried, label) {
			continue
		}
		if err := store.RemoveLabel(ctx, number, label); err != nil {
			res.Failed = append(res.Failed, StateFailure{Label: label, Op: "remove", Error: err.Error()})
			continue
		}
		res.Removed = append(res.Removed, label)
	}
	if to != StateNone && !slices.Contains(carried, to) {
		if err := store.AddLabel(ctx, number, to); err != nil {
			res.Failed = append(res.Failed, StateFailure{Label: to, Op: "add", Error: err.Error()})
		} else {
			res.Added = append(res.Added, to)
		}
	}

	res.StillQueued = wasQueued && !slices.Contains(res.Removed, LabelQueued)
	res.NoStateLabel = to != StateNone && !slices.Contains(carried, to) && len(res.Added) == 0
	if len(res.Failed) == 0 {
		return res, nil
	}
	var parts []string
	for _, f := range res.Failed {
		parts = append(parts, fmt.Sprintf("%s %s: %s", f.Op, f.Label, f.Error))
	}
	return res, fmt.Errorf("could not write every label of #%d: %s", number, strings.Join(parts, "; "))
}
