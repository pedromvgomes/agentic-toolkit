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

const (
	running = "agtk:running"
	// obsolete is a retired label with no replacement.
	obsolete = "agtk:obsolete"
)

func name(s string) *string { return &s }

// retiredRunning is agtk:running retired in favour of agtk:in-progress, as
// the binary's own list has it.
func retiredRunning() []agtkbacklog.RetiredLabel {
	return []agtkbacklog.RetiredLabel{{Name: running, ReplacedBy: name(backlog.LabelInProgress)}}
}

// repoWith is a repository holding every canonical label and the labels
// extra, each carrying the items items gives it.
func repoWith(items map[string][]agtkbacklog.LabelledItem, extra ...string) *fakeRetireStore {
	existing := backlog.Labels()
	for _, l := range extra {
		existing = append(existing, backlog.Label{Name: l, Color: "ededed"})
	}
	return &fakeRetireStore{existing: existing, items: items}
}

func item(number int) agtkbacklog.LabelledItem {
	return agtkbacklog.LabelledItem{Number: number, Title: fmt.Sprintf("item %d", number)}
}

func numbers(items []agtkbacklog.LabelledItem) []int {
	var out []int
	for _, it := range items {
		out = append(out, it.Number)
	}
	return out
}

func TestPlanNamesEachRetiredLabelItsReplacementAndTheItemsCarryingIt(t *testing.T) {
	pr := agtkbacklog.LabelledItem{Number: 9, Title: "a pull request", PullRequest: true}
	store := repoWith(map[string][]agtkbacklog.LabelledItem{running: {item(4), pr}}, running)
	plan, err := agtkbacklog.Plan(context.Background(), store, agtkbacklog.Retired())
	if err != nil {
		t.Fatal(err)
	}
	if len(plan) != 1 {
		t.Fatalf("plan = %+v, want one retirement", plan)
	}
	got := plan[0]
	if got.Name != running || got.ReplacedBy == nil || *got.ReplacedBy != backlog.LabelInProgress {
		t.Errorf("retirement = %+v, want %s replaced by %s", got, running, backlog.LabelInProgress)
	}
	if !slices.Equal(got.Items, []agtkbacklog.LabelledItem{item(4), pr}) {
		t.Errorf("items = %+v, want #4 and pull request #9", got.Items)
	}
	if len(store.added) != 0 || len(store.deletes()) != 0 {
		t.Errorf("Plan wrote: %v", store.calls)
	}
}

func TestAnItemLabelledAfterThePlanIsStillCarriedOver(t *testing.T) {
	store := repoWith(map[string][]agtkbacklog.LabelledItem{running: {item(1)}}, running)
	plan, err := agtkbacklog.Plan(context.Background(), store, retiredRunning())
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(numbers(plan[0].Items), []int{1}) {
		t.Fatalf("planned items = %v, want [1]", numbers(plan[0].Items))
	}
	store.items[running] = append(store.items[running], item(2))

	res, err := agtkbacklog.Retire(context.Background(), store, retiredRunning())
	if err != nil {
		t.Fatal(err)
	}
	want := []labelAdd{{1, backlog.LabelInProgress}, {2, backlog.LabelInProgress}}
	if !slices.Equal(store.added, want) {
		t.Errorf("added = %v, want %v", store.added, want)
	}
	if len(res.CarriedOver) != 1 || !slices.Equal(res.CarriedOver[0].Items, []int{1, 2}) {
		t.Errorf("carried over = %+v, want #1 and #2", res.CarriedOver)
	}
	if !slices.Equal(res.Deleted, []string{running}) {
		t.Errorf("deleted = %v, want [%s]", res.Deleted, running)
	}
}

func TestTheReplacementIsAddedToEveryItemBeforeTheRetiredLabelIsDeleted(t *testing.T) {
	store := repoWith(map[string][]agtkbacklog.LabelledItem{running: {item(3), item(5), item(8)}}, running)
	if _, err := agtkbacklog.Retire(context.Background(), store, retiredRunning()); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"read labels",
		"read items " + running,
		"add agtk:in-progress to #3",
		"add agtk:in-progress to #5",
		"add agtk:in-progress to #8",
		"delete " + running,
	}
	if !slices.Equal(store.calls, want) {
		t.Errorf("calls = %q\nwant    %q", store.calls, want)
	}
}

func TestADeleteAnsweredNotFoundCountsAsDeleted(t *testing.T) {
	store := repoWith(map[string][]agtkbacklog.LabelledItem{running: {item(1)}}, running)
	store.deleteErr = map[string]error{running: fmt.Errorf("%w: 404", agtkbacklog.ErrLabelNotFound)}
	res, err := agtkbacklog.Retire(context.Background(), store, retiredRunning())
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(res.Deleted, []string{running}) || len(res.Failed) != 0 {
		t.Errorf("result = %+v, want %s deleted and nothing failed", res, running)
	}
}

func TestAFailedDeleteLeavesTheLabelReportedAsFailed(t *testing.T) {
	store := repoWith(nil, running)
	store.deleteErr = map[string]error{running: errRead}
	res, err := agtkbacklog.Retire(context.Background(), store, retiredRunning())
	if !errors.Is(err, errRead) {
		t.Fatalf("err = %v, want the delete's failure", err)
	}
	if len(res.Deleted) != 0 || len(res.Failed) != 1 || res.Failed[0].Label != running {
		t.Errorf("result = %+v, want %s failed and nothing deleted", res, running)
	}
}

func TestNoDeleteWhenAnAddFailsAndTheNextRetiredLabelStillProceeds(t *testing.T) {
	store := repoWith(map[string][]agtkbacklog.LabelledItem{
		running:  {item(1), item(2), item(3)},
		obsolete: {item(7)},
	}, running, obsolete)
	store.addErr = map[int]error{2: errRead}
	retired := append(retiredRunning(), agtkbacklog.RetiredLabel{Name: obsolete})

	res, err := agtkbacklog.Retire(context.Background(), store, retired)
	if !errors.Is(err, errRead) {
		t.Fatalf("err = %v, want the add's failure", err)
	}
	if slices.Contains(store.deletes(), running) {
		t.Errorf("%s was deleted with #2 not carried over: %v", running, store.calls)
	}
	if len(res.Failed) != 1 || res.Failed[0].Label != running || !slices.Equal(res.Failed[0].Items, []int{2}) {
		t.Errorf("failed = %+v, want %s failing on #2", res.Failed, running)
	}
	if len(res.CarriedOver) != 1 || !slices.Equal(res.CarriedOver[0].Items, []int{1, 3}) {
		t.Errorf("carried over = %+v, want #1 and #3 recorded beside the failure", res.CarriedOver)
	}
	if !slices.Equal(res.Deleted, []string{obsolete}) {
		t.Errorf("deleted = %v, want [%s]", res.Deleted, obsolete)
	}
}

func TestAFailedItemReadDeletesNothingAndTheNextRetiredLabelStillProceeds(t *testing.T) {
	store := repoWith(nil, running, obsolete)
	store.itemsErr = map[string]error{running: errRead}
	retired := append(retiredRunning(), agtkbacklog.RetiredLabel{Name: obsolete})

	res, err := agtkbacklog.Retire(context.Background(), store, retired)
	if !errors.Is(err, errRead) {
		t.Fatalf("err = %v, want the read's failure", err)
	}
	if !slices.Equal(store.deletes(), []string{obsolete}) {
		t.Errorf("deletes = %v, want only %s", store.deletes(), obsolete)
	}
	if len(res.Failed) != 1 || res.Failed[0].Label != running {
		t.Errorf("failed = %+v, want %s", res.Failed, running)
	}
}

func TestAFailedLabelReadChangesNothing(t *testing.T) {
	store := repoWith(nil, running)
	store.labelsErr = errRead
	if _, err := agtkbacklog.Plan(context.Background(), store, retiredRunning()); !errors.Is(err, errRead) {
		t.Errorf("Plan err = %v, want the read's failure", err)
	}
	res, err := agtkbacklog.Retire(context.Background(), store, retiredRunning())
	if !errors.Is(err, errRead) {
		t.Errorf("Retire err = %v, want the read's failure", err)
	}
	if len(store.calls) != 2 || len(res.Deleted)+len(res.CarriedOver)+len(res.Failed) != 0 {
		t.Errorf("calls = %v, result = %+v; want only the two label reads", store.calls, res)
	}
}

func TestARetiredLabelWithNoReplacementIsDeletedWithNoItemEdits(t *testing.T) {
	store := repoWith(map[string][]agtkbacklog.LabelledItem{obsolete: {item(4)}}, obsolete)
	retired := []agtkbacklog.RetiredLabel{{Name: obsolete}}

	plan, err := agtkbacklog.Plan(context.Background(), store, retired)
	if err != nil {
		t.Fatal(err)
	}
	if len(plan) != 1 || plan[0].ReplacedBy != nil || !slices.Equal(numbers(plan[0].Items), []int{4}) {
		t.Errorf("plan = %+v, want %s with no replacement, carried by #4", plan, obsolete)
	}

	store.calls = nil
	res, err := agtkbacklog.Retire(context.Background(), store, retired)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"read labels", "delete " + obsolete}; !slices.Equal(store.calls, want) {
		t.Errorf("calls = %q, want %q", store.calls, want)
	}
	if len(res.CarriedOver) != 0 || !slices.Equal(res.Deleted, []string{obsolete}) {
		t.Errorf("result = %+v, want %s deleted and nothing carried over", res, obsolete)
	}
}

// A retired label with a replacement but no open item carrying it is deleted
// and carries nothing over, so the result lists no carry-over for it.
func TestARetiredLabelNoItemCarriesIsDeletedWithNoCarryOver(t *testing.T) {
	store := repoWith(nil, running)
	res, err := agtkbacklog.Retire(context.Background(), store, retiredRunning())
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"read labels", "read items " + running, "delete " + running}; !slices.Equal(store.calls, want) {
		t.Errorf("calls = %q, want %q", store.calls, want)
	}
	if res.CarriedOver != nil {
		t.Errorf("carried over = %+v, want none", res.CarriedOver)
	}
	if !slices.Equal(res.Deleted, []string{running}) || len(res.Failed) != 0 {
		t.Errorf("result = %+v, want %s deleted and nothing failed", res, running)
	}
}

func TestARetiredLabelTheRepositoryLacksIsSkipped(t *testing.T) {
	store := repoWith(nil)
	plan, err := agtkbacklog.Plan(context.Background(), store, retiredRunning())
	if err != nil {
		t.Fatal(err)
	}
	if len(plan) != 0 {
		t.Errorf("plan = %+v, want none", plan)
	}
	res, err := agtkbacklog.Retire(context.Background(), store, retiredRunning())
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"read labels", "read labels"}; !slices.Equal(store.calls, want) {
		t.Errorf("calls = %q, want %q", store.calls, want)
	}
	if len(res.Deleted)+len(res.CarriedOver)+len(res.Failed) != 0 {
		t.Errorf("result = %+v, want empty", res)
	}
}

func TestARetiredLabelMatchesInAnyCaseAndIsActedOnByTheRepositorysSpelling(t *testing.T) {
	const spelled = "AGTK:Running"
	store := repoWith(map[string][]agtkbacklog.LabelledItem{spelled: {item(6)}}, spelled)

	plan, err := agtkbacklog.Plan(context.Background(), store, retiredRunning())
	if err != nil {
		t.Fatal(err)
	}
	if len(plan) != 1 || plan[0].Name != spelled || !slices.Equal(numbers(plan[0].Items), []int{6}) {
		t.Errorf("plan = %+v, want %s carried by #6", plan, spelled)
	}

	res, err := agtkbacklog.Retire(context.Background(), store, retiredRunning())
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(store.deletes(), []string{spelled}) || !slices.Equal(res.Deleted, []string{spelled}) {
		t.Errorf("deletes = %v, deleted = %v; want %s", store.deletes(), res.Deleted, spelled)
	}
	if !slices.Equal(store.added, []labelAdd{{6, backlog.LabelInProgress}}) {
		t.Errorf("added = %v, want %s on #6", store.added, backlog.LabelInProgress)
	}
}

func TestAReplacementIsAddedAsTheCanonicalSetSpellsIt(t *testing.T) {
	store := repoWith(map[string][]agtkbacklog.LabelledItem{running: {item(1)}}, running)
	retired := []agtkbacklog.RetiredLabel{{Name: running, ReplacedBy: name("AGTK:IN-PROGRESS")}}
	if _, err := agtkbacklog.Retire(context.Background(), store, retired); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(store.added, []labelAdd{{1, backlog.LabelInProgress}}) {
		t.Errorf("added = %v, want %s", store.added, backlog.LabelInProgress)
	}
}

func TestAnAgtkLabelNeitherCanonicalNorRetiredIsNeverTouched(t *testing.T) {
	const unknown = "agtk:from-a-newer-release"
	store := repoWith(map[string][]agtkbacklog.LabelledItem{
		running: {item(1)},
		unknown: {item(2)},
	}, running, unknown)
	if _, err := agtkbacklog.Plan(context.Background(), store, retiredRunning()); err != nil {
		t.Fatal(err)
	}
	if _, err := agtkbacklog.Retire(context.Background(), store, retiredRunning()); err != nil {
		t.Fatal(err)
	}
	for _, call := range store.calls {
		if strings.Contains(call, unknown) || strings.HasSuffix(call, "#2") {
			t.Errorf("%s was touched: %q", unknown, call)
		}
	}
}

func TestNoCallEverNamesTheQueuedLabel(t *testing.T) {
	store := repoWith(map[string][]agtkbacklog.LabelledItem{
		running:              {item(1)},
		backlog.LabelQueued:  {item(1), item(2)},
		backlog.LabelBlocked: {item(3)},
	}, running, obsolete)
	retired := append(retiredRunning(), agtkbacklog.RetiredLabel{Name: obsolete})
	if _, err := agtkbacklog.Plan(context.Background(), store, retired); err != nil {
		t.Fatal(err)
	}
	if _, err := agtkbacklog.Retire(context.Background(), store, retired); err != nil {
		t.Fatal(err)
	}
	for _, call := range store.calls {
		if strings.Contains(strings.ToLower(call), backlog.LabelQueued) {
			t.Errorf("a call names %s: %q", backlog.LabelQueued, call)
		}
	}
}

func TestARetiredListThatWouldWriteOrDeleteACanonicalLabelIsRefusedBeforeAnyCall(t *testing.T) {
	cases := map[string][]agtkbacklog.RetiredLabel{
		"replaced by queued":        {{Name: running, ReplacedBy: name("AGTK:Queued")}},
		"queued retired":            {{Name: backlog.LabelQueued}},
		"a canonical label retired": {{Name: "Agtk:In-Progress"}},
		"a non-canonical replacement": {
			{Name: running, ReplacedBy: name("agtk:from-a-newer-release")},
		},
		"retired twice": {{Name: running}, {Name: "AGTK:RUNNING"}},
		"no name":       {{Name: " "}},
	}
	for what, retired := range cases {
		t.Run(what, func(t *testing.T) {
			store := repoWith(map[string][]agtkbacklog.LabelledItem{running: {item(1)}}, running)
			if _, err := agtkbacklog.Plan(context.Background(), store, retired); err == nil {
				t.Error("Plan accepted the list")
			}
			if _, err := agtkbacklog.Retire(context.Background(), store, retired); err == nil {
				t.Error("Retire accepted the list")
			}
			if len(store.calls) != 0 {
				t.Errorf("calls = %q, want none", store.calls)
			}
		})
	}
}

// Diff is what --full prints before it writes, so it has to name exactly
// what Sync then writes, in the same order.
func TestDiffNamesExactlyWhatSyncWrites(t *testing.T) {
	cases := map[string]*fakeLabelStore{
		"matching": matching(nil),
		"empty":    {},
		"mixed": matching(nil).
			without(backlog.LabelInProgress).
			with(backlog.LabelQueued, func(l *backlog.Label) { l.Color = "000000" }).
			with(backlog.LabelStub, func(l *backlog.Label) { l.Name = "AGTK:Stub" }).
			with(backlog.LabelFailed, func(l *backlog.Label) { l.Description = "" }),
	}
	for what, store := range cases {
		t.Run(what, func(t *testing.T) {
			diff := agtkbacklog.Diff(store.existing)
			if _, err := agtkbacklog.Sync(context.Background(), store); err != nil {
				t.Fatal(err)
			}
			var wantCreated []backlog.Label
			var wantUpdated []labelUpdate
			for _, change := range diff {
				if change.Current == "" {
					wantCreated = append(wantCreated, change.Label)
				} else {
					wantUpdated = append(wantUpdated, labelUpdate{change.Current, change.Label})
				}
			}
			if !slices.Equal(store.created, wantCreated) {
				t.Errorf("created = %v, Diff said %v", store.created, wantCreated)
			}
			if !slices.Equal(store.updated, wantUpdated) {
				t.Errorf("updated = %v, Diff said %v", store.updated, wantUpdated)
			}
		})
	}
}

func TestDiffOfAMatchingRepositoryIsEmpty(t *testing.T) {
	if diff := agtkbacklog.Diff(backlog.Labels()); len(diff) != 0 {
		t.Errorf("diff = %+v, want none", diff)
	}
}
