package tests

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/pedromvgomes/agentic-toolkit/internal/bump"
	"github.com/pedromvgomes/agentic-toolkit/internal/gitfixture"
	"github.com/pedromvgomes/agentic-toolkit/internal/lockfile"
	"github.com/pedromvgomes/agentic-toolkit/internal/sourceref"
	"github.com/pedromvgomes/agentic-toolkit/internal/sourcestore"
)

// baseSide is the provider of a comparison's locked side: no Move, so any
// source no lock row covers resolves live.
func baseSide(t *testing.T) (*bump.Provider, *bump.Live) {
	t.Helper()
	cache := sourcestore.NewCache(t.TempDir())
	lock := &lockfile.Lockfile{Version: lockfile.Version}
	live := bump.NewLive(sourcestore.NewProber(cache), compareNow, 7*24*time.Hour)
	return bump.NewProvider(sourcestore.NewFrozenProvider(cache, lock), lock, live, nil), live
}

func TestARowlessBranchResolvesToItsHeadWithTheHeadsOwnAge(t *testing.T) {
	r := gitfixture.New(t)
	head := r.Commit(ago(3), "head", map[string]string{"a": "1"})
	r.Branch("main", head)
	p, _ := baseSide(t)

	_, rr, err := p.Provide(sourceref.Source{URL: r.URL(), Ref: "main"})
	if err != nil || rr.Ref != "main" || rr.SHA != head {
		t.Fatalf("branch = %+v, %v; want main at %s", rr, err, head)
	}
	reached := p.Reached()
	if len(reached) != 1 {
		t.Fatalf("Reached = %+v, want the one branch", reached)
	}
	got := reached[0]
	if !got.Branch || got.Status != bump.ReachWaiting || !got.Date.Equal(ago(3)) || !got.EligibleAt.Equal(ago(3).Add(7*24*time.Hour)) {
		t.Errorf("reached = %+v, want a branch head waiting until a cooldown after %s", got, ago(3))
	}
}

func TestARowlessSourceWithoutARefResolvesToTheDefaultBranch(t *testing.T) {
	r := gitfixture.New(t)
	head := r.Commit(ago(30), "head", map[string]string{"a": "1"})
	r.Branch("main", head)
	p, _ := baseSide(t)

	_, rr, err := p.Provide(sourceref.Source{URL: r.URL()})
	if err != nil || rr.SHA != head {
		t.Fatalf("ref-less = %+v, %v; want the default branch head %s", rr, err, head)
	}
	if rr.Ref == "" {
		t.Error("the resolved ref is empty, want the default branch's name")
	}
	reached := p.Reached()
	if len(reached) != 1 || reached[0].Status != bump.ReachEligible || reached[0].Ref != rr.Ref {
		t.Errorf("Reached = %+v, want the default branch eligible", reached)
	}
}

func TestARefNeitherATagNorABranchIsRefusedByName(t *testing.T) {
	r := gitfixture.New(t)
	r.Tag("v1.0.0", r.Commit(ago(30), "c", map[string]string{"a": "1"}))
	p, _ := baseSide(t)

	_, _, err := p.Provide(sourceref.Source{URL: r.URL(), Ref: "nope"})
	if err == nil || !strings.Contains(err.Error(), `advertises no tag or branch "nope"`) {
		t.Errorf("error = %v, want one naming the unadvertised ref", err)
	}
}

func TestAWaitingMoveRefusesARowlessSourceItHasNotAlreadyResolved(t *testing.T) {
	moved := newPinned(t, map[string]string{"a": "1"}, map[string]string{"a": "2"})
	other := newPinned(t, map[string]string{"b": "1"}, map[string]string{"b": "2"})
	cache := sourcestore.NewCache(t.TempDir())
	lock := &lockfile.Lockfile{Version: lockfile.Version, Sources: []lockfile.ResolvedSource{moved.row(), other.row()}}
	live := bump.NewLive(sourcestore.NewProber(cache), compareNow, 7*24*time.Hour)
	src := sourceref.Source{URL: other.repo.URL(), Ref: "v1.1.0"}

	// The base side resolves the source first, so a waiting candidate may reuse it.
	base := bump.NewProvider(sourcestore.NewFrozenProvider(cache, lock), lock, live, nil)
	if _, _, err := base.Provide(src); err != nil {
		t.Fatalf("base side: %v", err)
	}
	m := moved.move()
	m.Waiting = true
	cand := bump.NewProvider(sourcestore.NewFrozenProvider(cache, lock), lock, live, &m)
	if _, _, err := cand.Provide(src); err != nil {
		t.Errorf("a waiting candidate was refused a source already resolved live: %v", err)
	}
	lockedSrc := sourceref.Source{URL: other.repo.URL(), Ref: "v1.0.0"}
	if _, _, err := cand.Provide(lockedSrc); err != nil {
		t.Errorf("a locked source was refused under a waiting move: %v", err)
	}
	unseen := sourceref.Source{URL: other.repo.URL(), Ref: "v9.9.9"}
	_, _, err := cand.Provide(unseen)
	var unfetched *bump.UnfetchedError
	if !errors.As(err, &unfetched) {
		t.Errorf("a waiting candidate resolved a source nothing had resolved: %v", err)
	}
}

func TestARowlessQualifiedRefResolvesAsTheRefItNames(t *testing.T) {
	r := gitfixture.New(t)
	tagged := r.Commit(ago(30), "tagged", map[string]string{"a": "1"})
	r.Tag("v1.0.0", tagged)
	head := r.Commit(ago(20), "head", map[string]string{"a": "2"})
	r.Branch("v1.0.0", head)
	_, live := baseSide(t)

	for ref, want := range map[string]string{
		"refs/tags/v1.0.0":  tagged,
		"tags/v1.0.0":       tagged,
		"v1.0.0":            tagged,
		"refs/heads/v1.0.0": head,
		"heads/v1.0.0":      head,
	} {
		row, err := live.Current(bump.Pin{URL: r.URL(), Ref: ref})
		if err != nil || row.SHA != want || row.Ref != ref {
			t.Errorf("Current(%s) = %+v, %v; want %s under the ref as written", ref, row, err, want)
		}
	}
}
