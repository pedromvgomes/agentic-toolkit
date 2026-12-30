package cli

import (
	"errors"
	"fmt"
	"io/fs"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/pedromvgomes/agentic-toolkit/internal/bump"
	"github.com/pedromvgomes/agentic-toolkit/internal/lockfile"
	"github.com/pedromvgomes/agentic-toolkit/internal/resolver"
	"github.com/pedromvgomes/agentic-toolkit/internal/sourceref"
	"github.com/pedromvgomes/agentic-toolkit/internal/sourcestore"
)

// slowProber answers every lookup from fixed data, counting ListRefs calls per
// URL and delaying each one by delay(url).
type slowProber struct {
	mu    sync.Mutex
	lists map[string]int
	delay func(url string) time.Duration
}

func (p *slowProber) ListRefs(url string) (sourcestore.RemoteRefs, error) {
	p.mu.Lock()
	p.lists[url]++
	p.mu.Unlock()
	if p.delay != nil {
		time.Sleep(p.delay(url))
	}
	if url == "broken" {
		return sourcestore.RemoteRefs{}, errors.New("unreachable")
	}
	return sourcestore.RemoteRefs{Tags: []sourcestore.RemoteRef{
		{Name: "v1.0.0", SHA: "aaa"},
		{Name: "v1.1.0", SHA: "bbb"},
	}}, nil
}

func (p *slowProber) DefaultBranch(string) (string, error) { return "main", nil }
func (p *slowProber) DateTag(string, string) (sourcestore.TagDate, error) {
	return sourcestore.TagDate{}, nil
}

func (p *slowProber) DateTags(_ string, tags []string) (map[string]sourcestore.TagDate, error) {
	out := map[string]sourcestore.TagDate{}
	for _, t := range tags {
		out[t] = sourcestore.TagDate{SHA: "bbb", Committed: time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)}
	}
	return out, nil
}

func (p *slowProber) FindBranchCandidate(string, string, string, time.Time) (sourcestore.BranchCandidate, error) {
	return sourcestore.BranchCandidate{}, nil
}

func (p *slowProber) DateCommit(string, string) (time.Time, error) { return time.Time{}, nil }

func (p *slowProber) Fetch(string, string, string) (fs.FS, error) { return nil, errors.New("unused") }

func newSlowChecker(p *slowProber) *bumpChecker {
	return &bumpChecker{liveProber: newMemoProber(p), now: time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC), cooldown: 24 * time.Hour}
}

func TestPinsSharingAnOriginListItsRefsOnce(t *testing.T) {
	p := &slowProber{lists: map[string]int{}, delay: func(string) time.Duration { return 20 * time.Millisecond }}
	c := newSlowChecker(p)
	var jobs []pinJob
	for i := range 12 {
		jobs = append(jobs, pinJob{row: lockfile.ResolvedSource{URL: "github.com/o/shared", Ref: "v1.0.0", SHA: fmt.Sprintf("%040d", i)}})
	}
	out := c.decideAll(jobs)
	for i, o := range out {
		if o.err != nil {
			t.Fatalf("job %d: %v", i, o.err)
		}
	}
	if n := p.lists["github.com/o/shared"]; n != 1 {
		t.Fatalf("ListRefs called %d times for one origin, want 1", n)
	}
}

func TestDecisionsLandAtTheirJobIndexWhateverTheCompletionOrder(t *testing.T) {
	const n = 20
	var jobs []pinJob
	for i := range n {
		jobs = append(jobs, pinJob{row: lockfile.ResolvedSource{URL: fmt.Sprintf("github.com/o/r%02d", i), Ref: "v1.0.0", SHA: "aaa"}})
	}
	// An erroring job and a job that is already an error sit among the others.
	jobs[3].row.URL = "broken"
	jobs[7].err = errors.New("unresolved")

	// Earlier jobs answer last, so completion order is the reverse of job order.
	slow := &slowProber{lists: map[string]int{}, delay: func(url string) time.Duration {
		var i int
		i, _ = strconv.Atoi(strings.TrimPrefix(url, "github.com/o/r"))
		return time.Duration(n-i) * 3 * time.Millisecond
	}}
	got := newSlowChecker(slow).decideAll(jobs)

	seq := newSlowChecker(&slowProber{lists: map[string]int{}})
	for i, job := range jobs {
		var want pinDecision
		if job.err == nil {
			want.d, want.err = seq.decide(job.row)
		}
		if !reflect.DeepEqual(got[i].d, want.d) || fmt.Sprint(got[i].err) != fmt.Sprint(want.err) {
			t.Fatalf("job %d: concurrent %+v, sequential %+v", i, got[i], want)
		}
	}
	if got[3].err == nil {
		t.Fatal("the unreachable origin's error was lost")
	}
	if got[7].err != nil || !reflect.DeepEqual(got[7].d, pinDecision{}.d) {
		t.Fatal("a job that was already an error was decided")
	}
}

// stallProber blocks ListRefs for one URL until released and counts the calls
// that complete for every other URL.
type stallProber struct {
	slowProber
	stalled string
	release chan struct{}
	done    chan string
}

func (p *stallProber) ListRefs(url string) (sourcestore.RemoteRefs, error) {
	if url == p.stalled {
		<-p.release
	}
	refs, err := p.slowProber.ListRefs(url)
	p.done <- url
	return refs, err
}

func TestAStalledRemoteDoesNotHoldUpTheLivesResolvedBehindIt(t *testing.T) {
	p := &stallProber{
		slowProber: slowProber{lists: map[string]int{}},
		stalled:    "github.com/o/stalled",
		release:    make(chan struct{}),
		done:       make(chan string, 16),
	}
	c := newSlowChecker(&p.slowProber)
	c.liveProber = newMemoProber(p)
	c.liveProber = newMemoProber(p)

	var tasks []func(*bump.Live)
	for _, url := range []string{"github.com/o/stalled", "github.com/o/a", "github.com/o/b", "github.com/o/c"} {
		tasks = append(tasks, func(live *bump.Live) { _, _ = live.Current(bump.Pin{URL: url, Ref: "v1.0.0"}) })
	}
	finished := make(chan struct{})
	go func() {
		c.warmLives(tasks)
		close(finished)
	}()

	for range 3 {
		select {
		case url := <-p.done:
			if url == p.stalled {
				t.Fatal("the stalled remote answered before it was released")
			}
		case <-time.After(5 * time.Second):
			t.Fatal("a later pin was blocked behind the stalled remote")
		}
	}
	select {
	case <-finished:
		t.Fatal("warmLives returned while a remote was still stalled")
	default:
	}
	close(p.release)
	<-finished

	// The shared live resolves from the memoised answers without asking again.
	for _, task := range tasks {
		task(bump.NewLive(c.liveProber, c.now, c.cooldown))
	}
	for url, n := range p.lists {
		if n != 1 {
			t.Errorf("%s listed %d times, want 1", url, n)
		}
	}
}

// gateProvider blocks Provide for one URL until released and records the
// sources it provided.
type gateProvider struct {
	gated   string
	release chan struct{}
	done    chan string
}

func (g *gateProvider) Provide(src sourceref.Source) (fs.FS, resolver.ResolvedRef, error) {
	if src.URL == g.gated {
		<-g.release
	}
	g.done <- src.URL
	return nil, resolver.ResolvedRef{}, nil
}

func TestAStalledFetchDoesNotHoldUpOtherRepositoriesBehindTheFrozenProvider(t *testing.T) {
	g := &gateProvider{gated: "github.com/o/stalled", release: make(chan struct{}), done: make(chan string, 8)}
	sp := &serialProvider{p: g}

	var wg sync.WaitGroup
	for _, url := range []string{"github.com/o/stalled", "github.com/o/a", "github.com/o/b"} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _, _ = sp.Provide(sourceref.Source{URL: url, Ref: "v1.0.0"})
		}()
	}
	for range 2 {
		select {
		case url := <-g.done:
			if url == g.gated {
				t.Fatal("the stalled fetch finished before it was released")
			}
		case <-time.After(5 * time.Second):
			t.Fatal("a fetch of another repository was blocked behind the stalled one")
		}
	}
	close(g.release)
	wg.Wait()
}

// overlapProvider counts the Provide calls in flight per repository and
// records the highest count seen. Each call holds for a short while so
// overlapping calls are observed.
type overlapProvider struct {
	mu      sync.Mutex
	active  map[string]int
	peak    map[string]int
	total   int
	totalHi int
}

func (o *overlapProvider) Provide(src sourceref.Source) (fs.FS, resolver.ResolvedRef, error) {
	repo := src.URL
	if i := strings.Index(repo, ".git/"); i >= 0 {
		repo = repo[:i+len(".git")]
	}
	o.mu.Lock()
	o.active[repo]++
	o.total++
	o.peak[repo] = max(o.peak[repo], o.active[repo])
	o.totalHi = max(o.totalHi, o.total)
	o.mu.Unlock()
	time.Sleep(20 * time.Millisecond)
	o.mu.Lock()
	o.active[repo]--
	o.total--
	o.mu.Unlock()
	return nil, resolver.ResolvedRef{}, nil
}

func provideAll(sp *serialProvider, urls []string) {
	var wg sync.WaitGroup
	for _, url := range urls {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _, _ = sp.Provide(sourceref.Source{URL: url, Ref: "v1.0.0"})
		}()
	}
	wg.Wait()
}

func TestProvideCallsForOneRepositoryNeverOverlap(t *testing.T) {
	o := &overlapProvider{active: map[string]int{}, peak: map[string]int{}}
	sp := &serialProvider{p: o}
	urls := []string{}
	for range 4 {
		urls = append(urls,
			"github.com/o/r.git",
			"github.com/o/r.git/skills/a",
			"github.com/o/r.git/agents/b",
			"git@github.com:o/r.git/skills/c",
		)
	}
	// The scp-form URLs name a different repository string than the https
	// ones; each repository on its own must stay serial.
	provideAll(sp, urls)
	for repo, peak := range o.peak {
		if peak != 1 {
			t.Errorf("%s: %d provide calls overlapped", repo, peak)
		}
	}
	if len(o.peak) != 2 {
		t.Errorf("repositories keyed = %v, want the https and scp forms apart", o.peak)
	}
}

func TestProvideCallsForDifferentRepositoriesOverlap(t *testing.T) {
	o := &overlapProvider{active: map[string]int{}, peak: map[string]int{}}
	sp := &serialProvider{p: o}
	provideAll(sp, []string{"github.com/o/a.git", "github.com/o/b.git", "github.com/o/c.git"})
	if o.totalHi < 2 {
		t.Errorf("provide calls for different repositories ran one at a time (peak %d)", o.totalHi)
	}
}

// flakyProber fails the first ListRefs of each URL and answers the rest.
type flakyProber struct {
	slowProber
}

func (p *flakyProber) ListRefs(url string) (sourcestore.RemoteRefs, error) {
	p.mu.Lock()
	first := p.lists[url] == 0
	p.mu.Unlock()
	refs, err := p.slowProber.ListRefs(url)
	if first {
		return sourcestore.RemoteRefs{}, errors.New("transient")
	}
	return refs, err
}

func TestAFailedLookupIsRetriedAndASuccessfulOneIsKept(t *testing.T) {
	p := &flakyProber{slowProber{lists: map[string]int{}}}
	c := newSlowChecker(&p.slowProber)
	c.liveProber = newMemoProber(p)
	job := func() pinJob {
		return pinJob{row: lockfile.ResolvedSource{URL: "github.com/o/shared", Ref: "v1.0.0", SHA: strings.Repeat("a", 40)}}
	}
	first := c.decideAll([]pinJob{job()})
	if first[0].err == nil {
		t.Fatal("the first lookup should have failed")
	}
	second := c.decideAll([]pinJob{job()})
	if second[0].err != nil {
		t.Fatalf("the second job inherited the first lookup's failure: %v", second[0].err)
	}
	third := c.decideAll([]pinJob{job()})
	if third[0].err != nil {
		t.Fatalf("third job: %v", third[0].err)
	}
	if n := p.lists["github.com/o/shared"]; n != 2 {
		t.Fatalf("ListRefs called %d times, want 2 (one failure, one retained success)", n)
	}
}

// fetchProber detects overlapping Fetch calls and counts them.
type fetchProber struct {
	slowProber
	active, overlaps, fetches int
}

func (p *fetchProber) Fetch(string, string, string) (fs.FS, error) {
	p.mu.Lock()
	p.active++
	p.fetches++
	if p.active > 1 {
		p.overlaps++
	}
	p.mu.Unlock()
	time.Sleep(20 * time.Millisecond)
	p.mu.Lock()
	p.active--
	p.mu.Unlock()
	return nil, nil
}

func TestTwoRefsAtOneCommitShareOneFetchOfTheRepository(t *testing.T) {
	inner := &fetchProber{}
	m := newMemoProber(inner)
	var wg sync.WaitGroup
	for _, ref := range []string{"v1.2.0", "main"} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := m.Fetch("repo", ref, "abc"); err != nil {
				t.Errorf("Fetch(%s): %v", ref, err)
			}
		}()
	}
	wg.Wait()
	if inner.overlaps != 0 {
		t.Errorf("fetches of one repository and commit overlapped %d times", inner.overlaps)
	}
	if inner.fetches != 1 {
		t.Errorf("inner Fetch ran %d times, want 1", inner.fetches)
	}
}

// datingProber counts DateTags calls per URL and serves a skill from Fetch.
type datingProber struct {
	slowProber
	dated map[string]int
}

func (p *datingProber) DateTags(url string, tags []string) (map[string]sourcestore.TagDate, error) {
	p.mu.Lock()
	p.dated[url]++
	p.mu.Unlock()
	return p.slowProber.DateTags(url, tags)
}

func (p *datingProber) Fetch(string, string, string) (fs.FS, error) {
	return fstest.MapFS{".agentic-toolkit/catalog/skills/foo/SKILL.md": {Data: []byte("---\nname: foo\ndescription: foo\n---\nbody\n")}}, nil
}

func TestACatalogPinIsListedAndDatedOnceAcrossDiscoveryAndDecision(t *testing.T) {
	const url = "github.com/o/unlocked.git"
	p := &datingProber{slowProber: slowProber{lists: map[string]int{}}, dated: map[string]int{}}
	c := newSlowChecker(&p.slowProber)
	c.liveProber = newMemoProber(p)
	c.live = bump.NewLive(c.liveProber, c.now, c.cooldown)
	c.hashes = bump.NewHashCache()
	fsys := fstest.MapFS{
		".agentic-toolkit/catalog/skills/local/SKILL.md": {Data: []byte("---\nname: local\ndescription: mine\n---\nbody\n")},
		".agentic-toolkit/catalog/stacks/pub.yaml":       {Data: []byte("root: .agentic-toolkit/catalog\nskills:\n  - " + url + "/.agentic-toolkit/catalog/skills/foo@v1.0.0\n")},
	}
	lock := &lockfile.Lockfile{}
	jobs, _, _, err := c.catalogJobs(fsys, ".agentic-toolkit/catalog", lock)
	if err != nil {
		t.Fatal(err)
	}
	if len(jobs) != 1 || jobs[0].row.URL != url {
		t.Fatalf("jobs = %+v, want the one unlocked pin %s", jobs, url)
	}
	for i, o := range c.decideAll(jobs) {
		if o.err != nil {
			t.Fatalf("job %d: %v", i, o.err)
		}
	}
	if n := p.lists[url]; n != 1 {
		t.Errorf("ListRefs called %d times for the pin, want 1", n)
	}
	if n := p.dated[url]; n != 1 {
		t.Errorf("DateTags called %d times for the pin, want 1", n)
	}
}
