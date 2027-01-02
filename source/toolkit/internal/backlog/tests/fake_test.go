package tests

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"go.pedromvgomes.dev/agentic-toolkit/backlog"
	"go.pedromvgomes.dev/agentic-toolkit/github"

	agtkbacklog "github.com/pedromvgomes/agentic-toolkit/internal/backlog"
)

// The token client is what stack and closes read through.
var (
	_ agtkbacklog.StackReader      = (*github.ReadClient)(nil)
	_ agtkbacklog.StackCloseReader = (*github.ReadClient)(nil)
)

// fakeReader answers the reads of issues, predecessors, pull requests and
// stacks from fields.
type fakeReader struct {
	issue    github.Issue
	issueErr error

	predecessors    map[int][]github.Issue
	predecessorsErr error

	pulls    map[int]github.PullRequest
	pullErr  error
	stacks   map[int]github.Stack
	stackErr error
}

func (f *fakeReader) ReadIssue(_ context.Context, number int) (github.Issue, error) {
	if f.issueErr != nil {
		return github.Issue{}, f.issueErr
	}
	out := f.issue
	out.Number = number
	return out, nil
}

func (f *fakeReader) ReadPredecessors(_ context.Context, number int) ([]github.Issue, error) {
	return f.predecessors[number], f.predecessorsErr
}

func (f *fakeReader) ReadPullRequest(_ context.Context, number int) (github.PullRequest, error) {
	return f.pulls[number], f.pullErr
}

func (f *fakeReader) ReadStack(_ context.Context, number int) (github.Stack, error) {
	return f.stacks[number], f.stackErr
}

// errRead stands for any read GitHub did not answer.
var errRead = errors.New("connection reset")

// fakeRetireStore holds a repository's labels and the open items carrying
// each, keyed by the label's exact spelling, refuses the calls named in its
// error maps, and records every call in calls, in order.
type fakeRetireStore struct {
	existing []backlog.Label
	items    map[string][]agtkbacklog.LabelledItem

	labelsErr error
	itemsErr  map[string]error
	addErr    map[int]error
	deleteErr map[string]error

	calls []string
	added []labelAdd
}

// labelAdd is one label applied to one item.
type labelAdd struct {
	number int
	label  string
}

var _ agtkbacklog.RetireStore = (*fakeRetireStore)(nil)

func (f *fakeRetireStore) ReadLabels(context.Context) ([]backlog.Label, error) {
	f.calls = append(f.calls, "read labels")
	if f.labelsErr != nil {
		return nil, f.labelsErr
	}
	return append([]backlog.Label(nil), f.existing...), nil
}

func (f *fakeRetireStore) ReadLabelledItems(_ context.Context, label string) ([]agtkbacklog.LabelledItem, error) {
	f.calls = append(f.calls, "read items "+label)
	if err := f.itemsErr[label]; err != nil {
		return nil, err
	}
	return append([]agtkbacklog.LabelledItem(nil), f.items[label]...), nil
}

func (f *fakeRetireStore) AddLabel(_ context.Context, number int, label string) error {
	f.calls = append(f.calls, fmt.Sprintf("add %s to #%d", label, number))
	if err := f.addErr[number]; err != nil {
		return err
	}
	f.added = append(f.added, labelAdd{number, label})
	return nil
}

func (f *fakeRetireStore) DeleteLabel(_ context.Context, name string) error {
	f.calls = append(f.calls, "delete "+name)
	if err := f.deleteErr[name]; err != nil {
		return err
	}
	f.existing = slices.DeleteFunc(f.existing, func(l backlog.Label) bool { return l.Name == name })
	delete(f.items, name)
	return nil
}

// deletes returns the names of the labels a delete was asked for, in order.
func (f *fakeRetireStore) deletes() []string {
	var out []string
	for _, call := range f.calls {
		if name, ok := strings.CutPrefix(call, "delete "); ok {
			out = append(out, name)
		}
	}
	return out
}
