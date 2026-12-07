package cli

import (
	"errors"
	"fmt"
	"io/fs"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/pedromvgomes/agentic-toolkit/internal/bump"
	"github.com/pedromvgomes/agentic-toolkit/internal/lockfile"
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

func (p *slowProber) Fetch(string, string, string) (fs.FS, error) { return nil, errors.New("unused") }

func newSlowChecker(p *slowProber) *bumpChecker {
	return &bumpChecker{prober: p, now: time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC), cooldown: 24 * time.Hour}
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
		fmt.Sscanf(url, "github.com/o/r%d", &i)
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
	c.prober = p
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
