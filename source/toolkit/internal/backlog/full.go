package backlog

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"go.pedromvgomes.dev/agentic-toolkit/backlog"
)

// ErrLabelNotFound is what a RetireStore's DeleteLabel returns, or wraps,
// when the repository has no label of that name. Retire counts it as deleted:
// a label somebody else removed first is gone all the same.
var ErrLabelNotFound = errors.New("the label does not exist")

// LabelledItem is one open issue or pull request carrying a label.
type LabelledItem struct {
	Number int    `json:"number"`
	Title  string `json:"title"`
	// PullRequest reports that the number is a pull request.
	PullRequest bool `json:"pull_request"`
}

// RetireReader reads one repository's labels and the open items carrying one
// of them.
type RetireReader interface {
	// ReadLabels returns every label the repository defines, or an error.
	ReadLabels(ctx context.Context) ([]backlog.Label, error)
	// ReadLabelledItems returns every open issue and pull request carrying
	// label, or an error. A short list is never returned as a whole one.
	ReadLabelledItems(ctx context.Context, label string) ([]LabelledItem, error)
}

// RetireStore is what Retire acts through: the reads, adding one label to one
// item, and deleting a label. It has no method that removes a label from an
// item, so a retired label leaves an item only when the label is deleted.
type RetireStore interface {
	RetireReader
	// AddLabel applies label to the item numbered number, keeping the labels
	// it already carries.
	AddLabel(ctx context.Context, number int, label string) error
	// DeleteLabel deletes the label named name from the repository, and with
	// it every item's use of it. It returns ErrLabelNotFound when there is no
	// such label.
	DeleteLabel(ctx context.Context, name string) error
}

// RetiredLabel is a label the toolkit no longer writes. A repository that still
// carries it can delete it, or move its issues to ReplacedBy.
type RetiredLabel struct {
	Name string `json:"name"`
	// ReplacedBy is the canonical label that takes over its meaning, or nil
	// when none does.
	ReplacedBy *string `json:"replaced_by"`
}

var (
	inProgress = backlog.LabelInProgress

	// retired is the set of retired labels, in the order it is printed.
	retired = []RetiredLabel{
		{Name: "agtk:running", ReplacedBy: &inProgress},
	}
)

// Retired returns the retired labels. The slice is a copy, so a caller that
// changes it changes nothing anyone else reads.
func Retired() []RetiredLabel {
	out := make([]RetiredLabel, len(retired))
	for i, r := range retired {
		out[i] = r
		if r.ReplacedBy != nil {
			name := *r.ReplacedBy
			out[i].ReplacedBy = &name
		}
	}
	return out
}

// Retirement is one retired label the repository has, and what retiring it
// changes.
type Retirement struct {
	// Name is the label's name as the repository spells it.
	Name string `json:"name"`
	// ReplacedBy is the canonical label each item is given before Name is
	// deleted, and nil when none is.
	ReplacedBy *string `json:"replaced_by"`
	// Items are the open issues and pull requests carrying the label.
	Items []LabelledItem `json:"items"`
}

// Plan returns, for each label of retired the repository has, the change
// Retire makes to it, in retired's order. It reads and writes nothing else.
//
// A retired label the repository does not have is skipped. A name matches
// case-insensitively, an exact match winning, and the items are read by the
// repository's spelling. Any failed read fails the whole plan.
func Plan(ctx context.Context, reader RetireReader, retired []RetiredLabel) ([]Retirement, error) {
	if err := checkRetired(retired); err != nil {
		return nil, err
	}
	existing, err := reader.ReadLabels(ctx)
	if err != nil {
		return nil, fmt.Errorf("reading the repository's labels: %w", err)
	}
	var plan []Retirement
	for _, r := range retired {
		have, found := findLabel(existing, r.Name)
		if !found {
			continue
		}
		items, err := reader.ReadLabelledItems(ctx, have.Name)
		if err != nil {
			return nil, fmt.Errorf("reading the open items labelled %s: %w", have.Name, err)
		}
		plan = append(plan, Retirement{Name: have.Name, ReplacedBy: replacementOf(r), Items: items})
	}
	return plan, nil
}

// CarryOver is the items a retired label's replacement was added to.
type CarryOver struct {
	// Label is the retired label, as the repository spells it.
	Label      string `json:"label"`
	ReplacedBy string `json:"replaced_by"`
	Items      []int  `json:"items"`
}

// RetireFailure is one retired label Retire left in place.
type RetireFailure struct {
	// Label is the retired label, as the repository spells it.
	Label string
	// Items are the numbers of the items its replacement could not be added
	// to, and empty when the failure was a read or the delete.
	Items []int
	Err   error
}

// RetireResult is what Retire changed and what it could not.
type RetireResult struct {
	CarriedOver []CarryOver
	// Deleted are the retired labels deleted, as the repository spelled them.
	Deleted []string
	Failed  []RetireFailure
}

// Retire carries each label of retired the repository has over to its
// replacement, and deletes it.
//
// It reads the repository's labels and, for each retired label it has, the
// open items carrying it at the time Retire runs, not when a Plan was made, so
// an item labelled since is carried over too. It adds the replacement to every
// one of them, then deletes the retired label only when every add succeeded. A
// retired label with no replacement is deleted without reading or editing any
// item. Names match as Plan matches them, and every call uses the repository's
// spelling.
//
// A failed read of the labels changes nothing. A failed read of a label's
// items, a failed add, or a failed delete leaves that retired label in place,
// is recorded, and Retire goes on to the next one. A delete answered with
// ErrLabelNotFound counts as deleted. The result lists everything changed,
// beside the error naming each failure.
//
// Only a label named in retired is deleted, and only a canonical label other
// than agtk:queued is added: a retired list naming a canonical label, a
// non-canonical replacement or agtk:queued is refused before anything is
// read.
func Retire(ctx context.Context, store RetireStore, retired []RetiredLabel) (RetireResult, error) {
	if err := checkRetired(retired); err != nil {
		return RetireResult{}, err
	}
	existing, err := store.ReadLabels(ctx)
	if err != nil {
		return RetireResult{}, fmt.Errorf("reading the repository's labels: %w", err)
	}
	var res RetireResult
	for _, r := range retired {
		have, found := findLabel(existing, r.Name)
		if !found {
			continue
		}
		name := have.Name
		if replacement := replacementOf(r); replacement != nil {
			carried, failure := carryOver(ctx, store, name, *replacement)
			if len(carried.Items) > 0 {
				res.CarriedOver = append(res.CarriedOver, carried)
			}
			if failure != nil {
				res.Failed = append(res.Failed, *failure)
				continue
			}
		}
		if err := store.DeleteLabel(ctx, name); err != nil && !errors.Is(err, ErrLabelNotFound) {
			res.Failed = append(res.Failed, RetireFailure{Label: name, Err: fmt.Errorf("deleting it: %w", err)})
			continue
		}
		res.Deleted = append(res.Deleted, name)
	}
	if len(res.Failed) == 0 {
		return res, nil
	}
	errs := make([]error, 0, len(res.Failed))
	for _, f := range res.Failed {
		errs = append(errs, fmt.Errorf("label %s: %w", f.Label, f.Err))
	}
	return res, fmt.Errorf("%d retired labels were left in place: %w", len(res.Failed), errors.Join(errs...))
}

// carryOver adds replacement to every open item carrying name. It returns the
// items it added it to, and a failure when the read or any add failed.
func carryOver(ctx context.Context, store RetireStore, name, replacement string) (CarryOver, *RetireFailure) {
	carried := CarryOver{Label: name, ReplacedBy: replacement}
	items, err := store.ReadLabelledItems(ctx, name)
	if err != nil {
		return carried, &RetireFailure{Label: name, Err: fmt.Errorf("reading the open items carrying it: %w", err)}
	}
	var failed []int
	var errs []error
	for _, item := range items {
		if err := store.AddLabel(ctx, item.Number, replacement); err != nil {
			failed = append(failed, item.Number)
			errs = append(errs, fmt.Errorf("adding %s to #%d: %w", replacement, item.Number, err))
			continue
		}
		carried.Items = append(carried.Items, item.Number)
	}
	if len(failed) == 0 {
		return carried, nil
	}
	return carried, &RetireFailure{Label: name, Items: failed, Err: errors.Join(errs...)}
}

// checkRetired refuses a retired list that would have Retire delete a
// canonical label, add a label outside the canonical set, or name
// agtk:queued, which only a person applies and the trust check judges.
func checkRetired(retired []RetiredLabel) error {
	for i, r := range retired {
		if strings.TrimSpace(r.Name) == "" {
			return errors.New("a retired label has no name")
		}
		if _, canonical := findLabel(backlog.Labels(), r.Name); canonical {
			return fmt.Errorf("%s is a canonical label and is never retired", r.Name)
		}
		for _, earlier := range retired[:i] {
			if strings.EqualFold(earlier.Name, r.Name) {
				return fmt.Errorf("%s is retired twice", r.Name)
			}
		}
		if r.ReplacedBy == nil {
			continue
		}
		if strings.EqualFold(*r.ReplacedBy, backlog.LabelQueued) {
			return fmt.Errorf("%s cannot be replaced by %s: agtk never applies it", r.Name, backlog.LabelQueued)
		}
		if _, canonical := findLabel(backlog.Labels(), *r.ReplacedBy); !canonical {
			return fmt.Errorf("%s is replaced by %s, which is not a canonical label", r.Name, *r.ReplacedBy)
		}
	}
	return nil
}

// replacementOf returns r's replacement spelled as the canonical set spells
// it, and nil when r has none. It is called only on a list checkRetired
// accepted, so a replacement is always canonical.
func replacementOf(r RetiredLabel) *string {
	if r.ReplacedBy == nil {
		return nil
	}
	want, _ := findLabel(backlog.Labels(), *r.ReplacedBy)
	name := want.Name
	return &name
}
