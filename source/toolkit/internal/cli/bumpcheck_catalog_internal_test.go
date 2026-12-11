package cli

import (
	"errors"
	"fmt"
	"io/fs"
	"slices"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/pedromvgomes/agentic-toolkit/internal/bump"
	"github.com/pedromvgomes/agentic-toolkit/internal/lockfile"
	"github.com/pedromvgomes/agentic-toolkit/internal/sourcestore"
)

func TestFoldedComparisonsListTheirOriginsSorted(t *testing.T) {
	var cmps []*bump.Comparison
	var want []string
	for i := range 4 {
		var origins []string
		for j := range 3 {
			o := fmt.Sprintf(".agentic-toolkit/catalog/stacks/s%02d.yaml", i*3+j)
			origins = append(origins, o)
			want = append(want, o)
		}
		cmps = append(cmps, &bump.Comparison{Origins: origins})
	}
	slices.Reverse(cmps)
	got := foldComparisons(cmps).Origins
	if !slices.Equal(got, want) {
		t.Errorf("origins = %v, want them sorted: %v", got, want)
	}
}

func TestRootCauseIsTheInnermostMessage(t *testing.T) {
	inner := errors.New("boom")
	if got := rootCause(fmt.Errorf("a: %w", fmt.Errorf("b: %w", inner))); got != "boom" {
		t.Errorf("rootCause = %q, want the innermost message", got)
	}
	if got := rootCause(inner); got != "boom" {
		t.Errorf("rootCause of an unwrapped error = %q", got)
	}
}

func TestUnreportedFailuresDropsOnlyAFailureWithThePinsCauseAndURL(t *testing.T) {
	pins := []failedPin{{url: "github.com/o/r.git", cause: "no such tag github.com/o/r.git"}}
	same := fmt.Errorf("stack x: %w", errors.New("no such tag github.com/o/r.git"))
	other := fmt.Errorf("stack y: %w", errors.New("no such tag github.com/o/other.git"))
	if rest := unreportedFailures(same, pins); len(rest) != 0 {
		t.Errorf("the pin's own failure was kept: %v", rest)
	}
	if rest := unreportedFailures(other, pins); len(rest) != 1 {
		t.Errorf("a failure with another cause was dropped: %v", rest)
	}
	if rest := unreportedFailures(errors.Join(same, other), pins); len(rest) != 1 || rest[0] != other {
		t.Errorf("rest = %v, want only the other failure", rest)
	}
}

func TestCatalogSidesHoldTheirLockRowsSortedAndOncePerUrlAndRef(t *testing.T) {
	c := &bumpChecker{}
	lock := &lockfile.Lockfile{Version: lockfile.Version, Sources: []lockfile.ResolvedSource{
		{URL: "github.com/o/z.git", Ref: "v1", SHA: "z"},
		{URL: "github.com/o/a.git", Ref: "v1", SHA: "a1"},
	}}
	cs := newCatalogState([]*scannedRoot{{name: ".agentic-toolkit/catalog/stacks/a.yaml"}}, lock)
	for i := range 8 {
		cs.pin(lockfile.ResolvedSource{URL: fmt.Sprintf("github.com/o/p%d.git", i), Ref: "v1", SHA: "p"}, 0)
	}
	// The same url and ref as a lock row, and the same url at another ref.
	cs.pin(lockfile.ResolvedSource{URL: "github.com/o/a.git", Ref: "v1", SHA: "a2"}, 0)
	cs.pin(lockfile.ResolvedSource{URL: "github.com/o/a.git", Ref: "v2", SHA: "a3"}, 0)

	sides, lockedSides := c.catalogSides(cs, lock)
	got := sides[0].lock.Sources
	if !slices.IsSortedFunc(got, func(a, b lockfile.ResolvedSource) int {
		return slices.Compare([]string{a.URL, a.Ref}, []string{b.URL, b.Ref})
	}) {
		t.Errorf("rows are not sorted: %v", got)
	}
	if len(got) != 2+8+1 {
		t.Errorf("%d rows, want the lock's two, the eight pins and the second ref of a.git: %v", len(got), got)
	}
	var a1, a2 int
	for _, r := range got {
		if r.URL == "github.com/o/a.git" && r.Ref == "v1" {
			a1++
		}
		if r.URL == "github.com/o/a.git" && r.Ref == "v2" {
			a2++
		}
	}
	if a1 != 1 || a2 != 1 {
		t.Errorf("a.git@v1 held %d times and a.git@v2 %d times, want once each", a1, a2)
	}
	for _, r := range lockedSides[0].lock.Sources {
		if r.URL == "github.com/o/a.git" && r.Ref == "v2" {
			t.Errorf("the locked side holds a second row for a locked url: %v", r)
		}
	}
}

// barrierProber lists refs only once two lookups are in flight at the same
// time, or after a timeout, and records the most that were.
type barrierProber struct {
	slowProber
	mu       sync.Mutex
	inflight int
	peak     int
	cond     chan struct{}
}

func (p *barrierProber) ListRefs(url string) (sourcestore.RemoteRefs, error) {
	p.mu.Lock()
	p.inflight++
	p.peak = max(p.peak, p.inflight)
	if p.inflight == 2 {
		close(p.cond)
	}
	p.mu.Unlock()
	select {
	case <-p.cond:
	case <-time.After(3 * time.Second):
	}
	p.mu.Lock()
	p.inflight--
	p.mu.Unlock()
	return p.slowProber.ListRefs(url)
}

func (p *barrierProber) Fetch(string, string, string) (fs.FS, error) {
	return fstest.MapFS{".agentic-toolkit/catalog/skills/foo/SKILL.md": {Data: []byte("---\nname: foo\ndescription: foo\n---\nbody\n")}}, nil
}

func TestCatalogJobsProbesTheRemotesOfSeveralPinsAtOnce(t *testing.T) {
	p := &barrierProber{slowProber: slowProber{lists: map[string]int{}}, cond: make(chan struct{})}
	c := newSlowChecker(&p.slowProber)
	c.liveProber = newMemoProber(p)
	c.live = bump.NewLive(c.liveProber, c.now, c.cooldown)
	c.hashes = bump.NewHashCache()
	fsys := fstest.MapFS{
		".agentic-toolkit/catalog/skills/local/SKILL.md": {Data: []byte("---\nname: local\ndescription: mine\n---\nbody\n")},
		".agentic-toolkit/catalog/stacks/pub.yaml": {Data: []byte("root: .agentic-toolkit/catalog\nskills:\n" +
			"  - github.com/o/one.git/.agentic-toolkit/catalog/skills/foo@v1.0.0\n" +
			"  - github.com/o/two.git/.agentic-toolkit/catalog/skills/foo@v1.0.0\n")},
	}
	if _, _, _, err := c.catalogJobs(fsys, ".agentic-toolkit/catalog", &lockfile.Lockfile{}); err != nil {
		t.Fatal(err)
	}
	if p.peak < 2 {
		t.Errorf("at most %d remote was probed at a time, want the remotes probed concurrently", p.peak)
	}
}

func TestCompareFailsWhenThereAreNoSides(t *testing.T) {
	if _, _, err := (&bumpChecker{}).compare(nil, bump.Move{}); err == nil {
		t.Error("a comparison against no root succeeded")
	}
}

func TestFoldedComparisonsListEachChildOnce(t *testing.T) {
	child := bump.Child{URL: "github.com/o/c.git", Ref: "v1"}
	a := &bump.Comparison{Reached: true, Changed: true, Children: []bump.Child{child}}
	b := &bump.Comparison{Reached: true, Changed: true, Children: []bump.Child{child, {URL: "github.com/o/d.git", Ref: "v1"}}}
	got := foldComparisons([]*bump.Comparison{a, b}).Children
	if len(got) != 2 {
		t.Errorf("children = %v, want the shared child once and the other", got)
	}
}

func TestCatalogStateCreditsAnyRootThatReachesALockedRow(t *testing.T) {
	const url = "github.com/o/r.git"
	lock := &lockfile.Lockfile{Sources: []lockfile.ResolvedSource{{URL: url, Ref: "v1.0.0", SHA: "aaa"}}}
	roots := []*scannedRoot{{name: ".agentic-toolkit/catalog/stacks/a.yaml", reached: []lockfile.ResolvedSource{{URL: url, Ref: "v1.0.0", SHA: "aaa"}, {URL: url, Ref: "v2.0.0", SHA: "bbb"}}}}
	cs := newCatalogState(roots, lock)
	cs.collectRootPins()
	if !cs.lockedRoots[pinID(url, "v1.0.0")][0] {
		t.Error("the root reaching a locked row is not credited with it")
	}
	if _, ok := cs.pins[pinID(url, "v1.0.0")]; ok {
		t.Error("a locked row is listed as a pin")
	}
	if p := cs.pins[pinID(url, "v2.0.0")]; p == nil || !p.roots[0] {
		t.Error("an unlocked source the root reaches is not listed as its pin")
	}
}

func TestCatalogStateSortsAScannedPinIntoALockedRowOrAPin(t *testing.T) {
	const url = "github.com/o/r.git"
	c := newSlowChecker(&slowProber{lists: map[string]int{}})
	c.live = bump.NewLive(c.liveProber, c.now, c.cooldown)
	lock := &lockfile.Lockfile{Sources: []lockfile.ResolvedSource{{URL: url, Ref: "v1.0.0", SHA: "aaa"}}}
	cs := newCatalogState([]*scannedRoot{{name: ".agentic-toolkit/catalog/stacks/a.yaml"}}, lock)
	cs.collectScannedPins(c.live, []bump.Pin{
		{URL: url, Ref: "v1.0.0", Origins: []string{".agentic-toolkit/catalog/stacks/a.yaml", ".agentic-toolkit/catalog/stacks/unscanned.yaml"}},
		{URL: "github.com/o/other.git", Ref: "v1.0.0", Origins: []string{".agentic-toolkit/catalog/stacks/a.yaml", ".agentic-toolkit/catalog/stacks/unscanned.yaml"}},
	})
	if !cs.lockedRoots[pinID(url, "v1.0.0")][0] {
		t.Error("a scanned pin that is a locked row does not credit the root")
	}
	if p := cs.pins[pinID("github.com/o/other.git", "v1.0.0")]; p == nil || !p.roots[0] || len(p.roots) != 1 {
		t.Errorf("pin = %+v, want the one unlocked pin reached by the scanned root only", p)
	}
}
