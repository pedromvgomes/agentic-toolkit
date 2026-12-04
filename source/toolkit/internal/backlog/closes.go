package backlog

import (
	"context"
	"fmt"
	"slices"

	"github.com/pedromvgomes/agentic-toolkit/internal/githubapp"
)

// CloseReader is what Closes reads through.
type CloseReader interface {
	ReadParent(ctx context.Context, number int) (githubapp.Issue, bool, error)
	ReadSubIssues(ctx context.Context, number int) ([]githubapp.Issue, error)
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
	res := ClosesResult{Number: number, Closes: []int{number}}
	feature, ok, err := reader.ReadParent(ctx, number)
	if err != nil {
		return ClosesResult{}, fmt.Errorf("reading the Feature of #%d: %w", number, err)
	}
	if !ok {
		return res, nil
	}
	res.Feature = &feature.Number
	last, err := onlyOpenChild(ctx, reader, feature.Number, number)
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
	last, err = onlyOpenChild(ctx, reader, initiative.Number, feature.Number)
	if err != nil {
		return ClosesResult{}, err
	}
	if last {
		res.Closes = append(res.Closes, initiative.Number)
	}
	return res, nil
}

// onlyOpenChild reports that child is the only open sub-issue of parent.
func onlyOpenChild(ctx context.Context, reader CloseReader, parent, child int) (bool, error) {
	subs, err := reader.ReadSubIssues(ctx, parent)
	if err != nil {
		return false, fmt.Errorf("reading the sub-issues of #%d: %w", parent, err)
	}
	var open []int
	for _, sub := range subs {
		if sub.State == "open" {
			open = append(open, sub.Number)
		}
	}
	return slices.Equal(open, []int{child}), nil
}
