package backlog

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"go.pedromvgomes.dev/agentic-toolkit/github"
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

// IssueReader reads one issue. A *github.ReadClient satisfies it.
type IssueReader interface {
	ReadIssue(ctx context.Context, number int) (github.Issue, error)
}

// IssueLabeller labels and unlabels one issue. A *github.LabelClient satisfies
// it, and refuses LabelQueued.
type IssueLabeller interface {
	AddLabelToIssue(ctx context.Context, number int, label string) error
	RemoveLabelFromIssue(ctx context.Context, number int, label string) error
}

// NewStateStore returns the StateStore that reads through reader and writes
// through writer, both bound to one repository.
func NewStateStore(reader IssueReader, writer IssueLabeller) StateStore {
	return issueLabelStore{reader: reader, writer: writer}
}

type issueLabelStore struct {
	reader IssueReader
	writer IssueLabeller
}

func (s issueLabelStore) ReadItemLabels(ctx context.Context, number int) ([]string, error) {
	issue, err := s.reader.ReadIssue(ctx, number)
	if err != nil {
		return nil, err
	}
	return issue.Labels, nil
}

func (s issueLabelStore) AddLabel(ctx context.Context, number int, label string) error {
	return s.writer.AddLabelToIssue(ctx, number, label)
}

func (s issueLabelStore) RemoveLabel(ctx context.Context, number int, label string) error {
	return s.writer.RemoveLabelFromIssue(ctx, number, label)
}

// StateNone is the target that adds no state label: every label a session's
// work holds is removed and none is added.
const StateNone = "none"

// stateTargets are the labels a session moves an item to.
var stateTargets = []string{LabelInProgress, LabelBuilt, LabelInReview, LabelFailed, LabelNeedsHuman, LabelNeedsInfo}

// sessionLabels are the labels that mean a session holds the item or the item
// waits to be dispatched, and so are taken off when the item moves on. They
// are removed in this order, so agtk:queued, which keeps the Factory from
// dispatching the item again, goes first.
var sessionLabels = []string{LabelQueued, LabelInProgress, LabelInReview}

// supersededAtPickup are the labels a session starting work also takes off:
// each names why the item was waiting, and it no longer is. A move to a stop
// label takes agtk:built off too.
var supersededAtPickup = []string{LabelBlocked, LabelBuilt, LabelFailed, LabelNeedsHuman}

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
	// NoStateLabel reports that the target could not be added and the item
	// carries no other state label. A detailed item in that shape reads as
	// ready to queue, so a person has to label it.
	NoStateLabel bool `json:"no_state_label"`
}

// ValidState reports whether to is a target SetState accepts.
func ValidState(to string) bool {
	return to == StateNone || slices.Contains(stateTargets, to)
}

// SetState moves item number of repo, which store is bound to, to the state to: it removes each of agtk:queued,
// agtk:in-progress and agtk:in-review the item carries, except to itself, and
// adds to when the item does not carry it. A pickup, to agtk:in-progress, also
// removes agtk:blocked, agtk:built, agtk:failed and agtk:needs-human. A move to
// agtk:in-review or to a stop label, agtk:failed, agtk:needs-human or
// agtk:needs-info, also removes agtk:built, since neither a stopped item nor
// one in review waits to open a pull request. No other move takes any of these
// off. StateNone removes only the three session labels.
//
// agtk:queued is never a target. The trust check judges who queued an item by
// who applied that label (ADR 0028), so no state change may apply it.
//
// agtk:queued comes off first, because an item left queued while a session
// works on it is dispatched again. The target goes on next, and when it cannot
// the item keeps the other labels it carries: a detailed item with no state
// label reads as ready to queue. Any other failed write is recorded and the
// next still attempted. The result lists what was written beside the error
// naming every failure.
func SetState(ctx context.Context, store StateStore, repo string, number int, to string) (StateResult, error) {
	res := StateResult{Number: number, To: to, Added: []string{}, Removed: []string{}, Failed: []StateFailure{}}
	if strings.EqualFold(to, LabelQueued) {
		return res, errors.New("agtk never applies agtk:queued: who queued an item is what the trust check judges")
	}
	if !ValidState(to) {
		return res, fmt.Errorf("%q is not a state: want one of %s, or %s", to, strings.Join(stateTargets, ", "), StateNone)
	}
	if err := checkItem(repo, number); err != nil {
		return res, err
	}
	carried, err := store.ReadItemLabels(ctx, number)
	if err != nil {
		return res, fmt.Errorf("reading the labels of #%d: %w", number, err)
	}
	wasQueued := slices.Contains(carried, LabelQueued)

	remove := func(label string) {
		if label == to || !slices.Contains(carried, label) {
			return
		}
		if err := store.RemoveLabel(ctx, number, label); err != nil {
			res.Failed = append(res.Failed, StateFailure{Label: label, Op: "remove", Error: err.Error()})
			return
		}
		res.Removed = append(res.Removed, label)
	}

	remove(LabelQueued)
	inState := to == StateNone || slices.Contains(carried, to)
	if !inState {
		if err := store.AddLabel(ctx, number, to); err != nil {
			res.Failed = append(res.Failed, StateFailure{Label: to, Op: "add", Error: err.Error()})
		} else {
			res.Added = append(res.Added, to)
			inState = true
		}
	}
	if inState {
		for _, label := range sessionLabels[1:] {
			remove(label)
		}
		if to == LabelInReview || to == LabelFailed || to == LabelNeedsHuman || to == LabelNeedsInfo {
			remove(LabelBuilt)
		}
		if to == LabelInProgress {
			for _, label := range supersededAtPickup {
				remove(label)
			}
		}
	}

	res.StillQueued = wasQueued && !slices.Contains(res.Removed, LabelQueued)
	res.NoStateLabel = !inState && !slices.ContainsFunc(stateLabels, func(label string) bool {
		return label != LabelQueued && slices.Contains(carried, label)
	})
	if len(res.Failed) == 0 {
		return res, nil
	}
	var parts []string
	for _, f := range res.Failed {
		parts = append(parts, fmt.Sprintf("%s %s: %s", f.Op, f.Label, f.Error))
	}
	return res, fmt.Errorf("could not write every label of #%d: %s", number, strings.Join(parts, "; "))
}
