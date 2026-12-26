package tests

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/pedromvgomes/agentic-toolkit/internal/backlog"
	"github.com/pedromvgomes/agentic-toolkit/internal/githubapp"
)

// The token client is what the command layer hands this package, so it has
// to satisfy Reader.
var _ backlog.Reader = (*githubapp.ReadClient)(nil)

// The same client is what closes reads through.
var _ backlog.StackCloseReader = (*githubapp.ReadClient)(nil)

// fakeReader answers every read from fields, and records what was read.
type fakeReader struct {
	issue    githubapp.Issue
	issueErr error

	trust    githubapp.IssueTrust
	trustErr error

	// labelEvents is what REST answers, apart from trust.LabelEvents, which
	// is what GraphQL does.
	labelEvents    []githubapp.LabelEvent
	labelEventsErr error

	perms   map[string]githubapp.Permission
	permErr map[string]error

	labelled    map[string][]githubapp.Issue
	labelledErr error

	predecessors    map[int][]githubapp.Issue
	predecessorsErr error
	parents         map[int]githubapp.Issue
	parentErr       error

	pulls    map[int]githubapp.PullRequest
	pullErr  error
	stacks   map[int]githubapp.Stack
	stackErr error
	// injected are the branches whose review holds a standing injection, and
	// reviewErr the ones whose review cannot be read.
	injected    map[string]bool
	reviewErr   map[string]error
	reviewReads []string

	permReads     []string
	trustReads    int
	eventReads    int
	labelledReads []string
	issueReads    []int
	parentReads   []int
}

func (f *fakeReader) ReadIssue(_ context.Context, number int) (githubapp.Issue, error) {
	f.issueReads = append(f.issueReads, number)
	if f.issueErr != nil {
		return githubapp.Issue{}, f.issueErr
	}
	out := f.issue
	out.Number = number
	return out, nil
}

func (f *fakeReader) ReadPermission(_ context.Context, login string) (githubapp.Permission, error) {
	f.permReads = append(f.permReads, login)
	if err := f.permErr[login]; err != nil {
		return githubapp.Permission{}, err
	}
	if perm, ok := f.perms[login]; ok {
		return perm, nil
	}
	return githubapp.Permission{Permission: "none", RoleName: "none"}, nil
}

func (f *fakeReader) ReadIssueTrust(_ context.Context, number int) (githubapp.IssueTrust, error) {
	f.trustReads++
	if f.trustErr != nil {
		return githubapp.IssueTrust{}, f.trustErr
	}
	out := f.trust
	out.Number = number
	return out, nil
}

func (f *fakeReader) ReadLabelEvents(context.Context, int) ([]githubapp.LabelEvent, error) {
	f.eventReads++
	return f.labelEvents, f.labelEventsErr
}

func (f *fakeReader) ReadLabelledIssues(_ context.Context, label string) ([]githubapp.Issue, error) {
	f.labelledReads = append(f.labelledReads, label)
	if f.labelledErr != nil {
		return nil, f.labelledErr
	}
	return f.labelled[label], nil
}

func (f *fakeReader) ReadPredecessors(_ context.Context, number int) ([]githubapp.Issue, error) {
	return f.predecessors[number], f.predecessorsErr
}

func (f *fakeReader) ReadPullRequest(_ context.Context, number int) (githubapp.PullRequest, error) {
	return f.pulls[number], f.pullErr
}

func (f *fakeReader) ReadStack(_ context.Context, number int) (githubapp.Stack, error) {
	return f.stacks[number], f.stackErr
}

func (f *fakeReader) HasStandingInjection(_ context.Context, branch string) (bool, error) {
	f.reviewReads = append(f.reviewReads, branch)
	return f.injected[branch], f.reviewErr[branch]
}

func (f *fakeReader) ReadParentOfVisibleIssue(_ context.Context, number int) (githubapp.Issue, bool, error) {
	f.parentReads = append(f.parentReads, number)
	if f.parentErr != nil {
		return githubapp.Issue{}, false, f.parentErr
	}
	parent, ok := f.parents[number]
	return parent, ok, nil
}

// errRead stands for any read GitHub did not answer.
var errRead = errors.New("connection reset")

var (
	created = time.Date(2026, 11, 1, 9, 0, 0, 0, time.UTC)
	edited  = created.Add(time.Hour)
	queued  = created.Add(2 * time.Hour)
)

func user(login string) *githubapp.Actor { return &githubapp.Actor{Login: login, Type: "User"} }

func bot(slug string) *githubapp.Actor { return &githubapp.Actor{Login: slug, Type: "Bot"} }

var (
	writePerm    = githubapp.Permission{Permission: "write", RoleName: "write"}
	maintainPerm = githubapp.Permission{Permission: "write", RoleName: "maintain"}
	adminPerm    = githubapp.Permission{Permission: "admin", RoleName: "admin"}
	triagePerm   = githubapp.Permission{Permission: "read", RoleName: "triage"}
)

// trustedBody carries the bytes a hash is most easily wrong about: a CRLF,
// trailing whitespace and a multibyte character.
const trustedBody = "## Goal\r\nShip it — carefully.  \n"

// trustedItem is an open, queued issue that alice wrote, bob edited before
// alice queued it, with both holding write access.
func trustedItem() *fakeReader {
	return &fakeReader{
		issue: githubapp.Issue{Title: "Do the work", State: "open", Author: "alice",
			Labels: []string{"enhancement", backlog.LabelQueued}},
		trust: githubapp.IssueTrust{
			Body:   trustedBody,
			Author: user("alice"),
			Edits: []githubapp.BodyEdit{
				{Editor: user("alice"), EditedAt: created},
				{Editor: user("bob"), EditedAt: edited},
			},
			LabelEvents: []githubapp.LabelEvent{
				{Label: "enhancement", Added: true, Actor: user("carol"), CreatedAt: created},
				{Label: backlog.LabelQueued, Added: true, Actor: user("alice"), CreatedAt: queued},
			},
		},
		perms: map[string]githubapp.Permission{"alice": adminPerm, "bob": maintainPerm},
	}
}

// fakeRetireStore holds a repository's labels and the open items carrying
// each, keyed by the label's exact spelling, refuses the calls named in its
// error maps, and records every call in calls, in order.
type fakeRetireStore struct {
	existing []backlog.Label
	items    map[string][]backlog.LabelledItem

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

var _ backlog.RetireStore = (*fakeRetireStore)(nil)

func (f *fakeRetireStore) ReadLabels(context.Context) ([]backlog.Label, error) {
	f.calls = append(f.calls, "read labels")
	if f.labelsErr != nil {
		return nil, f.labelsErr
	}
	return append([]backlog.Label(nil), f.existing...), nil
}

func (f *fakeRetireStore) ReadLabelledItems(_ context.Context, label string) ([]backlog.LabelledItem, error) {
	f.calls = append(f.calls, "read items "+label)
	if err := f.itemsErr[label]; err != nil {
		return nil, err
	}
	return append([]backlog.LabelledItem(nil), f.items[label]...), nil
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
