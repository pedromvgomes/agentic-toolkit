// Package backlog holds what agtk does with a repository's backlog beside the
// rules it shares with the Factory's server, which are the library's backlog
// package.
//
// Sync creates and updates the canonical labels through a LabelStore, and
// Retire, which a person runs, adds each retired label's replacement to the
// open items carrying it and deletes the retired label through a RetireStore
// (ADR 0034). Closes names the issues an item's pull request closes, and
// DecideStack decides whether an item may build on another item's pull request
// (ADR 0069). Nothing here posts to an issue, edits its body or applies
// agtk:queued.
package backlog

import (
	"context"
	"fmt"
	"slices"

	"go.pedromvgomes.dev/agentic-toolkit/github"
)

// CloseReader is what Closes reads through.
type CloseReader interface {
	ReadParent(ctx context.Context, number int) (github.Issue, bool, error)
	ReadSubIssues(ctx context.Context, number int) ([]github.Issue, error)
}

// StackCloseReader is what ClosesOnStack reads through.
type StackCloseReader interface {
	CloseReader
	PullReader
}

// ClosesResult names the issues a pull request for one item closes when it
// merges: the item, its Feature when the item is the Feature's last open
// slice, and that Feature's Initiative when the Feature is the Initiative's
// last open one.
type ClosesResult struct {
	Number     int   `json:"number"`
	Feature    *int  `json:"feature"`
	Initiative *int  `json:"initiative"`
	Closes     []int `json:"closes"`
}

// Closes works out which issues the item's pull request closes. A stub still
// waiting is an open sub-issue, so the slice before it is never the last, and
// a Feature whose neighbour is still open is never the last. An item with no
// Feature closes only itself, and a Feature with no Initiative closes only
// itself.
func Closes(ctx context.Context, reader CloseReader, number int) (ClosesResult, error) {
	return closes(ctx, reader, number, stackPlace{})
}

// ClosesOnStack is Closes for an item whose pull request goes on top of pull
// request stackOn of repo. A sibling whose own pull request is at or below
// stackOn lands no later than the item, so it does not keep the Feature open.
func ClosesOnStack(ctx context.Context, reader StackCloseReader, repo string, number, stackOn int) (ClosesResult, error) {
	at, refusal := readStackPlace(ctx, reader, repo, stackOn)
	if refusal != nil {
		return ClosesResult{}, fmt.Errorf("%s: %s", refusal.Reason, refusal.Message)
	}
	return closes(ctx, reader, number, at)
}

// closes is Closes with the siblings below holds landing with the item. The
// zero stackPlace holds none.
func closes(ctx context.Context, reader CloseReader, number int, below stackPlace) (ClosesResult, error) {
	res := ClosesResult{Number: number, Closes: []int{number}}
	feature, ok, err := reader.ReadParent(ctx, number)
	if err != nil {
		return ClosesResult{}, fmt.Errorf("reading the Feature of #%d: %w", number, err)
	}
	if !ok {
		return res, nil
	}
	res.Feature = &feature.Number
	last, err := onlyOpenChild(ctx, reader, feature.Number, number, below)
	if err != nil {
		return ClosesResult{}, err
	}
	if !last {
		return res, nil
	}
	res.Closes = append(res.Closes, feature.Number)

	initiative, ok, err := reader.ReadParent(ctx, feature.Number)
	if err != nil {
		return ClosesResult{}, fmt.Errorf("reading the Initiative of #%d: %w", feature.Number, err)
	}
	if !ok {
		return res, nil
	}
	res.Initiative = &initiative.Number
	last, err = onlyOpenChild(ctx, reader, initiative.Number, feature.Number, stackPlace{})
	if err != nil {
		return ClosesResult{}, err
	}
	if last {
		res.Closes = append(res.Closes, initiative.Number)
	}
	return res, nil
}

// onlyOpenChild reports that child is the only open sub-issue of parent, apart
// from the ones below holds.
func onlyOpenChild(ctx context.Context, reader CloseReader, parent, child int, below stackPlace) (bool, error) {
	subs, err := reader.ReadSubIssues(ctx, parent)
	if err != nil {
		return false, fmt.Errorf("reading the sub-issues of #%d: %w", parent, err)
	}
	var open []int
	for _, sub := range subs {
		if sub.State == "open" && (sub.Number == child || !below.holds(sub)) {
			open = append(open, sub.Number)
		}
	}
	return slices.Equal(open, []int{child}), nil
}
