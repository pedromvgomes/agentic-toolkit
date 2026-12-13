package tests

import (
	"strings"
	"testing"

	"github.com/pedromvgomes/agentic-toolkit/internal/lockfile"
	"github.com/pedromvgomes/agentic-toolkit/internal/resolver"
)

// A lockfile pins one commit per (URL, Ref): a plan holding one at two
// commits is refused rather than written as two rows a reader would collapse.
func TestLockfileRefusesOneRefAtTwoCommits(t *testing.T) {
	plan := &resolver.Plan{Sources: []resolver.PlannedSource{
		{URL: "github.com/foo/bar.git", Ref: "main", SHA: "aaaa"},
		{URL: "github.com/foo/bar.git", Ref: "main", SHA: "bbbb"},
	}}
	lock, err := plan.Lockfile()
	if err == nil {
		t.Fatalf("Lockfile = %+v, want a refusal", lock)
	}
	for _, want := range []string{"github.com/foo/bar.git@main", "aaaa", "bbbb"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not name %q", err, want)
		}
	}
}

// A live source is never pinned, so the entry's pin of the same ref at
// another commit is the only row written.
func TestLockfileLeavesOutLiveSources(t *testing.T) {
	plan := &resolver.Plan{Sources: []resolver.PlannedSource{
		{URL: "github.com/foo/bar.git", Ref: "main", SHA: "aaaa", Live: true},
		{URL: "github.com/foo/bar.git", Ref: "main", SHA: "bbbb"},
		{URL: "github.com/foo/baz.git", Ref: "v1", SHA: "cccc", Live: true},
	}}
	lock, err := plan.Lockfile()
	if err != nil {
		t.Fatalf("Lockfile: %v", err)
	}
	want := []lockfile.ResolvedSource{{URL: "github.com/foo/bar.git", Ref: "main", SHA: "bbbb"}}
	if len(lock.Sources) != 1 || lock.Sources[0] != want[0] {
		t.Errorf("Sources = %+v, want %+v", lock.Sources, want)
	}
}

// One (URL, Ref) at one commit is a single row however many sources the plan
// records for it.
func TestLockfileWritesOneRowForARefSeenTwiceAtTheSameCommit(t *testing.T) {
	plan := &resolver.Plan{Sources: []resolver.PlannedSource{
		{URL: "github.com/foo/bar.git", Ref: "main", SHA: "aaaa", Kind: resolver.SourceStack},
		{URL: "github.com/foo/bar.git", Ref: "main", SHA: "aaaa", Kind: resolver.SourceDefinition},
	}}
	lock, err := plan.Lockfile()
	if err != nil {
		t.Fatalf("Lockfile: %v", err)
	}
	want := lockfile.ResolvedSource{URL: "github.com/foo/bar.git", Ref: "main", SHA: "aaaa"}
	if len(lock.Sources) != 1 || lock.Sources[0] != want {
		t.Errorf("Sources = %+v, want exactly %+v", lock.Sources, want)
	}
}
