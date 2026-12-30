package collector

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/pedromvgomes/agentic-toolkit/internal/usageidentity"
	"github.com/pedromvgomes/agentic-toolkit/internal/usagerow"
	"github.com/pedromvgomes/agentic-toolkit/internal/usagestate"
)

// second is n seconds after 09:00, the clock rec's events run on.
func second(n int) time.Time { return time.Date(2026, 12, 20, 9, 0, n, 0, time.UTC) }

// manualTimers collects the timers a Server starts and runs them only when
// told to.
type manualTimers struct {
	mu     sync.Mutex
	fs     []func()
	delays []time.Duration
}

func (m *manualTimers) after(d time.Duration, f func()) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.fs = append(m.fs, f)
	m.delays = append(m.delays, d)
}

// fire runs every timer started so far, those already run included.
func (m *manualTimers) fire() {
	m.mu.Lock()
	fs := append([]func(){}, m.fs...)
	m.mu.Unlock()
	for _, f := range fs {
		f()
	}
}

// childRig is a rig whose clock and timers the test moves. Session "s" is the
// parent, registered at second 0.
type childRig struct {
	*rig
	timers *manualTimers
	clock  atomic.Pointer[time.Time]
}

func (r *childRig) at(n int) {
	now := second(n)
	r.clock.Store(&now)
}

func newChildRig(t *testing.T, o rigOpts) *childRig {
	t.Helper()
	r := &childRig{rig: newUnservedRig(t, o), timers: &manualTimers{}}
	r.at(0)
	r.s.now = func() time.Time { return *r.clock.Load() }
	r.s.after = r.timers.after
	r.serve(t)
	r.register(t, "s")
	return r
}

// child registers id as a child of "s" that awaits it.
func (r *childRig) child(t *testing.T, id string) {
	t.Helper()
	want(t, register(t, r.base, childBody(id, "s")), 204)
}

func childBody(id, parent string) string {
	return `{"session_id":"` + id + `","parent_session_id":"` + parent + `","await_parent":true,"monitoring_environment":"LOCAL"}`
}

// parents maps the request id of every row sent to its parent_prompt_id and
// parent_skill, "" for null.
func (r *childRig) parents() map[string][2]string {
	got := map[string][2]string{}
	for _, row := range r.wire.rows() {
		id, _ := row["request_id"].(string)
		prompt, _ := row["parent_prompt_id"].(string)
		skill, _ := row["parent_skill"].(string)
		got[id] = [2]string{prompt, skill}
	}
	return got
}

func (r *childRig) wantParents(t *testing.T, wanted map[string][2]string) {
	t.Helper()
	eventually(t, "every row to be sent", func() bool { return len(r.parents()) >= len(wanted) })
	if got := r.parents(); !maps.Equal(got, wanted) {
		t.Errorf("rows (parent prompt, parent skill) = %v, want %v", got, wanted)
	}
	for id, n := range r.wire.sent() {
		if n != 1 {
			t.Errorf("%s sent %d times", id, n)
		}
	}
}

func (r *childRig) wantLost(t *testing.T, n int64) {
	t.Helper()
	if c := r.counters(t); c != (usagestate.Counters{LostRows: n}) {
		t.Errorf("counters %+v, want %d lost rows alone", c, n)
	}
}

func TestAChildsRowsCarryTheParentsWorkAtItsRegistration(t *testing.T) {
	review := []event{typed("p1", 1), activated("p1", "review", 2), called("p1", "t1", 3)}
	plain := []event{typed("p1", 1), called("p1", "t1", 3)}
	nested := []event{typed("p2", 10), activated("p2", "nested", 11)}
	bySubagent := []event{typed("p1", 1), activated("p1", "review", 2), called("p1", "t0", 3, "agent_id", "ag"),
		activated("p1", "nested", 4), called("p1", "t1", 5, "agent_id", "ag")}
	ownSkill := []event{typed("p1", 1), activated("p1", "review", 2),
		rec("skill_activated", "p1", 4, "skill.name", "own", "agent_id", "ag"), called("p1", "t1", 5, "agent_id", "ag")}
	for _, tc := range []struct {
		name string
		// before is exported before the child registers at second 20, and late
		// after the child's own row.
		before, late []event
		wakeUp       bool
		want         [2]string
	}{
		{"events that arrive after the child's rows", nil, review, false, [2]string{"p1", "review"}},
		{"a skill activated after the registration", review, []event{activated("p1", "other", 21)}, false, [2]string{"p1", "review"}},
		{"a prompt opened after the registration", review, []event{typed("p2", 21)}, false, [2]string{"p1", "review"}},
		{"a prompt with no skill", []event{typed("p1", 1)}, nil, false, [2]string{"p1", ""}},
		{"a parent nothing is known of", nil, nil, false, [2]string{}},
		{"a parent in a wake-up", review, []event{typed("p2", 10)}, true, [2]string{"p1", "review"}},
		{"a skill activated in a wake-up", review, nested, true, [2]string{"p1", "nested"}},
		{"a skill activated in a wake-up of work without one", plain, nested, true, [2]string{"p1", "nested"}},
		{"a wake-up of a subagent's call after the main agent's next skill", bySubagent, []event{typed("p2", 10)}, true, [2]string{"p1", "review"}},
		{"a wake-up of a call by a subagent with its own skill", ownSkill, []event{typed("p2", 10)}, true, [2]string{"p1", "own"}},
	} {
		for _, bound := range []int64{0, 1 << 20} {
			t.Run(fmt.Sprintf("%s, bound %d", tc.name, bound), func(t *testing.T) {
				r := newChildRig(t, rigOpts{bound: bound})
				want(t, postLogs(t, r.base, tc.before...), 200)
				if tc.wakeUp {
					want(t, wakeUp(t, r.base, "s", "p2", "t1"), 204)
				}
				r.at(20)
				r.child(t, "c")
				want(t, postLogs(t, r.base, api("early", "c")), 200)
				want(t, postLogs(t, r.base, tc.late...), 200)
				if got, n := r.wire.requests(), r.pending(t); len(got) != 0 || n != 0 {
					t.Fatalf("a waiting child's rows left: sent %q, %d pending", got, n)
				}
				r.at(30)
				r.timers.fire()
				want(t, postLogs(t, r.base, api("after", "c")), 200)
				r.wantParents(t, map[string][2]string{"early": tc.want, "after": tc.want})
				r.wantLost(t, 0)
			})
		}
	}
}

func TestAChildThatDoesNotAwaitItsParentIsNeitherHeldNorStamped(t *testing.T) {
	for name, body := range map[string]string{
		"without await_parent": `{"session_id":"c","parent_session_id":"s","monitoring_environment":"LOCAL"}`,
		"without a parent":     `{"session_id":"c","await_parent":true,"monitoring_environment":"LOCAL"}`,
	} {
		t.Run(name, func(t *testing.T) {
			r := newChildRig(t, rigOpts{})
			want(t, postLogs(t, r.base, typed("p1", 0), activated("p1", "review", 0)), 200)
			want(t, register(t, r.base, body), 204)
			want(t, postLogs(t, r.base, api("r1", "c")), 200)
			r.wantParents(t, map[string][2]string{"r1": {}})
		})
	}
}

func TestAChildStartsWhenItsRegistrationIsReceived(t *testing.T) {
	r := newChildRig(t, rigOpts{})
	want(t, postLogs(t, r.base, typed("p1", 1), activated("p1", "review", 2), activated("p1", "other", 7)), 200)
	r.at(5)
	// Resolving the identity takes three seconds.
	r.s.resolve = func(context.Context, string, usageidentity.LookupEnv) usageidentity.Identity {
		r.at(8)
		return usageidentity.Identity{}
	}
	r.child(t, "c")
	if d := r.timers.delays; len(d) != 1 || d[0] != 7*time.Second {
		t.Errorf("timers %v, want one of the 7s left of ten", d)
	}
	want(t, postLogs(t, r.base, api("r1", "c")), 200)
	r.timers.fire()
	r.wantParents(t, map[string][2]string{"r1": {"p1", "review"}})
}

// The Collector receives the registration of a later run of a panel after the
// parent has moved on. The run counts to what the parent was doing when the
// panel started, and is otherwise timed from its registration.
func TestAChildCarriesTheParentsWorkAtItsStartedAt(t *testing.T) {
	for _, tc := range []struct {
		name      string
		startedAt time.Time
		want      [2]string
	}{
		{"in the first prompt", second(5), [2]string{"p1", "review"}},
		{"when the registration is received", second(20), [2]string{"p2", "other"}},
		{"in the future", second(21), [2]string{"p2", "other"}},
		{"before any prompt known of", second(0).Add(-2 * usagestate.SessionIdle), [2]string{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newChildRig(t, rigOpts{})
			want(t, postLogs(t, r.base, typed("p1", 1), activated("p1", "review", 2), typed("p2", 10), activated("p2", "other", 11)), 200)
			r.at(20)
			body := strings.TrimSuffix(childBody("c", "s"), "}") + `,"started_at":"` + tc.startedAt.Format(time.RFC3339Nano) + `"}`
			want(t, register(t, r.base, body), 204)
			if d := r.timers.delays; len(d) != 1 || d[0] != settleAfter {
				t.Errorf("timers %v, want one of %v", d, settleAfter)
			}
			want(t, postLogs(t, r.base, api("held", "c")), 200)
			r.timers.fire()
			// Another registration sweeps idle children.
			r.register(t, "s2")
			want(t, postLogs(t, r.base, api("after", "c")), 200)
			r.wantParents(t, map[string][2]string{"held": tc.want, "after": tc.want})
		})
	}
}

func TestTheDefaultChildTimerFires(t *testing.T) {
	r := newUnservedRig(t, rigOpts{})
	fired := make(chan struct{})
	r.s.after(0, func() { close(fired) })
	select {
	case <-fired:
	case <-time.After(5 * time.Second):
		t.Error("the timer did not fire")
	}
}

func TestRegisteringAChildAgainSettlesTheEarlierRegistrationAtOnce(t *testing.T) {
	for _, await := range []bool{true, false} {
		t.Run(fmt.Sprintf("await_parent %v, or another parent named without it", await), func(t *testing.T) {
			entered, release := make(chan struct{}), make(chan struct{})
			var once sync.Once
			r := newChildRig(t, rigOpts{timeout: 5 * time.Second, answer: func(ctx context.Context, ids []string) (int, string, error) {
				if ids[0] == "old" {
					close(entered)
					<-release
				}
				return acceptAll(ctx, ids)
			}})
			free := func() { once.Do(func() { close(release) }) }
			t.Cleanup(free)
			want(t, postLogs(t, r.base, typed("p1", 1), activated("p1", "review", 2), typed("p2", 7)), 200)
			r.at(5)
			r.child(t, "c")
			want(t, postLogs(t, r.base, api("old", "c")), 200)
			r.at(8)
			// The answer does not wait for the send, which is blocked.
			parent := "s2"
			if await {
				parent = "s"
			}
			want(t, register(t, r.base, fmt.Sprintf(`{"session_id":"c","parent_session_id":%q,"await_parent":%v,"monitoring_environment":"GHA"}`, parent, await)), 204)
			<-entered
			want(t, postLogs(t, r.base, api("new", "c")), 200)
			free()
			r.timers.fire()
			second := [2]string{}
			if await {
				second = [2]string{"p2", ""}
			}
			r.wantParents(t, map[string][2]string{"old": {"p1", "review"}, "new": second})
			for _, row := range r.wire.rows() {
				if env := map[any]string{"old": "LOCAL", "new": "GHA"}[row["request_id"]]; row["monitoring_environment"] != env {
					t.Errorf("%v sent with %v, want %s", row["request_id"], row["monitoring_environment"], env)
				}
			}
		})
	}
}

func TestAChildsOwnHookDoesNotUndoItsRegistration(t *testing.T) {
	for name, fields := range map[string]string{
		"no parent":              ``,
		"no parent to wait for":  `"await_parent":true,`,
		"the parent it inherits": `"parent_session_id":"s",`,
	} {
		hook := `{"session_id":"c",` + fields + `"monitoring_environment":"GHA"}`
		newRig := func(t *testing.T) *childRig {
			r := newChildRig(t, rigOpts{})
			want(t, postLogs(t, r.base, typed("p1", 1), activated("p1", "review", 2), typed("p2", 7)), 200)
			r.at(5)
			r.child(t, "c")
			return r
		}
		t.Run(name+", waiting", func(t *testing.T) {
			r := newRig(t)
			want(t, postLogs(t, r.base, api("before", "c")), 200)
			r.at(8)
			want(t, register(t, r.base, hook), 204)
			want(t, postLogs(t, r.base, api("after", "c")), 200)
			if got, n := r.wire.requests(), len(r.timers.delays); len(got) != 0 || n != 1 {
				t.Errorf("sent %q with %d timers started, want the rows held on the first timer", got, n)
			}
			r.timers.fire()
			r.wantParents(t, map[string][2]string{"before": {"p1", "review"}, "after": {"p1", "review"}})
		})
		t.Run(name+", settled and idle", func(t *testing.T) {
			r := newRig(t)
			r.timers.fire()
			r.at(5 + int(usagestate.SessionIdle/time.Second))
			want(t, register(t, r.base, hook), 204)
			want(t, postLogs(t, r.base, api("after", "c")), 200)
			r.wantParents(t, map[string][2]string{"after": {"p1", "review"}})
		})
	}
}

func TestARegistrationThatIsNotStoredLeavesTheChildAsItWas(t *testing.T) {
	r := newChildRig(t, rigOpts{})
	want(t, postLogs(t, r.base, typed("p1", 1), activated("p1", "review", 2), typed("p2", 7)), 200)
	r.at(5)
	r.child(t, "c")
	want(t, postLogs(t, r.base, api("r1", "c")), 200)
	r.at(8)
	breakUsageLock(t, r.dir)
	want(t, register(t, r.base, childBody("c", "s")), 500)
	want(t, register(t, r.base, childBody("fresh", "s")), 500)
	if err := os.Remove(filepath.Join(r.dir, "usage.lock")); err != nil {
		t.Fatal(err)
	}
	if n := len(r.timers.delays); n != 1 {
		t.Errorf("%d timers started, want the stored child's alone", n)
	}
	r.timers.fire()
	r.wantParents(t, map[string][2]string{"r1": {"p1", "review"}})
}

func TestARowMappedUnderAnotherParentIsNotStamped(t *testing.T) {
	r := newChildRig(t, rigOpts{})
	r.child(t, "c")
	row := testRows(t, "r1")[0]
	row.SessionID, row.ParentSessionID = "c", optional("another")
	if got := r.s.children.place([]usagerow.Row{row}, nil, second(0)); len(got) != 1 || got[0].ParentPromptID != nil {
		t.Errorf("place = %+v, want the row back unstamped", got)
	}
}

func TestSettledRowsThatAreNotForwardedAreCountedLostOnce(t *testing.T) {
	for _, tc := range []struct {
		name  string
		bound int64
		// fault makes the forward at settling fail.
		fault func(*testing.T, *childRig)
		lost  int64
	}{
		{"an Outbox that cannot be read", 1 << 20, func(t *testing.T, r *childRig) { breakOutbox(t, r.dir) }, 2},
		{"a send that fails", 0, func(_ *testing.T, r *childRig) { r.wire.answer = status(500) }, 2},
		{"an error after the rows were staged", 1 << 20, func(t *testing.T, r *childRig) {
			st, err := usagestate.OpenWith(r.dir, 1<<20, usagestate.Hooks{AfterBatchWrite: func() error { return errors.New("full") }})
			if err != nil {
				t.Fatal(err)
			}
			r.s.store = st.WithDestination(r.s.dest)
		}, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Nothing else may use the store or the wire as the fault is set.
			r := &childRig{rig: newUnservedRig(t, rigOpts{bound: tc.bound}), timers: &manualTimers{}}
			r.s.after = r.timers.after
			direct(t, r.s, "/v1/sessions", childBody("c", "s"), 204)
			direct(t, r.s, "/v1/logs", string(logsJSON(api("r1", "c"), api("r2", "c"), api("r1", "c"))), 200)
			tc.fault(t, r)
			r.timers.fire()
			r.timers.fire()
			if tc.name == "an Outbox that cannot be read" {
				if err := os.Remove(filepath.Join(r.dir, "outbox")); err != nil {
					t.Fatal(err)
				}
			}
			r.wantLost(t, tc.lost)
			if err := r.s.Shutdown(context.Background()); err != nil {
				t.Fatal(err)
			}
			r.wantLost(t, tc.lost)
		})
	}
}

func TestAFailedStageOfSettledRowsCountsEachRowOnce(t *testing.T) {
	probe := newUnservedRig(t, rigOpts{bound: 1 << 20})
	stage(t, probe, "old")
	st, err := probe.store.Stats()
	if err != nil {
		t.Fatal(err)
	}
	one := st.PendingBytes

	r := newUnservedRig(t, rigOpts{bound: 2*one + one/2})
	stage(t, r, "old")
	stage(t, r, "dup")
	// A directory in the place of the next batch's file fails its write.
	blocked := filepath.Join(r.dir, "outbox", "00000003.json")
	if err := os.Mkdir(blocked, 0o700); err != nil {
		t.Fatal(err)
	}
	rows := testRows(t, "dup", "big", "new")
	rows[1].Model = strings.Repeat("m", int(3*one))
	began := time.Now()
	r.s.forwardSettled(&settlement{rows: rows})
	if took := time.Since(began); took < 2*settlePause {
		t.Errorf("gave up after %v, want two pauses of %v", took, settlePause)
	}
	if n := rejections(t, r); n != 3 {
		t.Errorf("%d attempts, want 3", n)
	}
	// dup is pending still, big was rejected as too large, and old, which was
	// to make room for new, was not displaced.
	if c := r.counters(t); c != (usagestate.Counters{OverflowDrops: 1, LostRows: 1}) {
		t.Errorf("counters %+v, want big an overflow drop and new lost", c)
	}
	if n := r.pending(t); n != 2 {
		t.Errorf("%d rows pending, want old and dup", n)
	}
}

// failingSettlement returns a rig whose Stage fails to write a batch until
// unblock is called, and a settlement of a row too large for the Outbox and one
// that fits. Each attempt to stage it logs one rejection.
func failingSettlement(t *testing.T) (r *rig, b *settlement, unblock func()) {
	t.Helper()
	r = newUnservedRig(t, rigOpts{bound: 2 << 10})
	blocked := filepath.Join(r.dir, "outbox", "00000001.json")
	if err := os.MkdirAll(blocked, 0o700); err != nil {
		t.Fatal(err)
	}
	b = &settlement{rows: testRows(t, "big", "new")}
	b.rows[0].Model = strings.Repeat("m", 3<<10)
	r.s.children.underway[b] = struct{}{}
	return r, b, func() {
		if err := os.Remove(blocked); err != nil {
			t.Error(err)
		}
	}
}

// rejections counts the lines of r's rejected.log.
func rejections(t *testing.T, r *rig) int {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(r.dir, "rejected.log"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	return bytes.Count(raw, []byte("\n"))
}

// wantOnlyBigLost checks that new was staged and big alone was let go.
func wantOnlyBigLost(t *testing.T, r *rig) {
	t.Helper()
	if c := r.counters(t); c != (usagestate.Counters{OverflowDrops: 1}) {
		t.Errorf("counters %+v, want big an overflow drop and nothing lost", c)
	}
	if n := r.pending(t); n != 1 {
		t.Errorf("%d rows pending, want new", n)
	}
}

func TestSettledRowsAreStagedByALaterAttempt(t *testing.T) {
	r, b, unblock := failingSettlement(t)
	ended := make(chan struct{})
	go func() {
		defer close(ended)
		r.s.forwardSettled(b)
	}()
	eventually(t, "the first attempt", func() bool { return rejections(t, r) == 1 })
	unblock()
	<-ended
	wantOnlyBigLost(t, r)
}

func TestAStageThatLeavesNoRowToStageIsNotRepeated(t *testing.T) {
	for name, tc := range map[string]struct {
		rows    int
		pending int
		stage   error
	}{
		"every row is too large":              {1, 0, nil},
		"an error after the batch is written": {2, 1, errors.New("full")},
	} {
		t.Run(name, func(t *testing.T) {
			r, b, unblock := failingSettlement(t)
			unblock()
			st, err := usagestate.OpenWith(r.dir, 2<<10, usagestate.Hooks{AfterBatchWrite: func() error { return tc.stage }})
			if err != nil {
				t.Fatal(err)
			}
			r.s.store = st.WithDestination(r.s.dest)
			b.rows = b.rows[:tc.rows]
			r.s.forwardSettled(b)
			if n := rejections(t, r); n != 1 {
				t.Errorf("%d attempts, want 1", n)
			}
			if c := r.counters(t); c != (usagestate.Counters{OverflowDrops: 1}) {
				t.Errorf("counters %+v, want big an overflow drop", c)
			}
			if n := r.pending(t); n != tc.pending {
				t.Errorf("%d rows pending, want %d", n, tc.pending)
			}
		})
	}
}

func TestSettledRowsGetOneMoreAttemptWhenTheContextEndsDuringAPause(t *testing.T) {
	for name, works := range map[string]bool{"it works": true, "it fails": false} {
		t.Run(name, func(t *testing.T) {
			r, b, unblock := failingSettlement(t)
			r.s.settlePause = time.Hour
			ended := make(chan struct{})
			go func() {
				defer close(ended)
				r.s.forwardSettled(b)
			}()
			eventually(t, "the first attempt", func() bool { return rejections(t, r) == 1 })
			// The settlement is still under way, so abandoning it counts its rows.
			r.s.abandon()
			if c := r.counters(t); c != (usagestate.Counters{LostRows: 2}) {
				t.Errorf("counters %+v while the settlement pauses, want 2 lost", c)
			}
			if works {
				unblock()
			}
			r.s.stopSettling()
			select {
			case <-ended:
			case <-time.After(5 * time.Second):
				t.Fatal("the pause did not end with the context")
			}
			if n := rejections(t, r); n != 2 {
				t.Errorf("%d attempts, want 2", n)
			}
			if works {
				wantOnlyBigLost(t, r)
			} else if c := r.counters(t); c != (usagestate.Counters{OverflowDrops: 1, LostRows: 1}) {
				t.Errorf("counters %+v, want big an overflow drop and new lost", c)
			}
		})
	}
}

func TestSettledRowsGetOneAttemptOnceTheContextHasEnded(t *testing.T) {
	r, b, _ := failingSettlement(t)
	r.s.stopSettling()
	r.s.forwardSettled(b)
	if n := rejections(t, r); n != 1 {
		t.Errorf("%d attempts, want 1", n)
	}
	if c := r.counters(t); c != (usagestate.Counters{OverflowDrops: 1, LostRows: 1}) {
		t.Errorf("counters %+v, want big an overflow drop and new lost", c)
	}
}

// stage puts a batch of the row id alone in r's Outbox.
func stage(t *testing.T, r *rig, id string) {
	t.Helper()
	if res, err := r.s.store.Stage(testRows(t, id)); err != nil || res.Staged != 1 {
		t.Fatalf("Stage = %+v, %v", res, err)
	}
}

func TestAbandonCountsNoSettlementThatHasEnded(t *testing.T) {
	r := newChildRig(t, rigOpts{})
	r.child(t, "c")
	want(t, postLogs(t, r.base, api("r1", "c")), 200)
	r.timers.fire()
	r.wantParents(t, map[string][2]string{"r1": {}})
	r.s.abandon()
	r.wantLost(t, 0)
}

// direct has s's handler answer a POST without a listener.
func direct(t *testing.T, s *Server, path, body string, code int) {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1"+path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	s.http.Handler.ServeHTTP(rec, req)
	if rec.Code != code {
		t.Fatalf("%s answered %d, want %d", path, rec.Code, code)
	}
}

func TestShutdownForwardsEveryWaitingChildInOneCall(t *testing.T) {
	r := newChildRig(t, rigOpts{})
	want(t, postLogs(t, r.base, typed("p1", 0), activated("p1", "review", 0)), 200)
	for _, id := range []string{"c1", "c2"} {
		r.child(t, id)
		want(t, postLogs(t, r.base, api("r-"+id, id)), 200)
	}
	var wg sync.WaitGroup
	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := r.s.Shutdown(context.Background()); err != nil {
				t.Errorf("Shutdown = %v", err)
			}
			if n := len(r.wire.requests()); n != 1 {
				t.Errorf("%d requests when Shutdown returned, want one", n)
			}
		}()
	}
	wg.Wait()
	r.timers.fire()
	r.wantParents(t, map[string][2]string{"r-c1": {"p1", "review"}, "r-c2": {"p1", "review"}})
	r.wantLost(t, 0)
}

func TestShutdownLeavesAChildsRowsInTheOutbox(t *testing.T) {
	r := newChildRig(t, rigOpts{bound: 1 << 20})
	release := r.holdDelivery(t)
	defer release()
	r.child(t, "c")
	want(t, postLogs(t, r.base, api("r1", "c")), 200)
	if err := r.s.Shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}
	if n := r.pending(t); n != 1 {
		t.Errorf("%d rows pending, want the child's", n)
	}
	r.wantLost(t, 0)
}

func TestShutdownForwardsARowARequestInFlightAdds(t *testing.T) {
	r := newChildRig(t, rigOpts{timeout: 5 * time.Second})
	r.child(t, "c")
	want(t, postLogs(t, r.base, api("r1", "c")), 200)

	body := logsJSON(api("r2", "c"))
	pr, pw := io.Pipe()
	answered := make(chan int, 1)
	go func() {
		resp, err := http.Post(r.base+"/v1/logs", "application/json", pr)
		if err != nil {
			answered <- 0
			return
		}
		resp.Body.Close()
		answered <- resp.StatusCode
	}()
	if _, err := pw.Write(body[:10]); err != nil {
		t.Fatal(err)
	}
	// The connection is active, not new, once the server has read its header.
	time.Sleep(50 * time.Millisecond)
	shut := make(chan error, 1)
	go func() { shut <- r.s.Shutdown(context.Background()) }()
	eventually(t, "the listener to close", func() bool {
		resp, err := http.Get(r.base + "/v1/identity")
		if err == nil {
			resp.Body.Close()
		}
		return err != nil
	})
	if got := r.wire.requests(); len(got) != 0 {
		t.Errorf("sent %q before the request in flight ended", got)
	}
	if _, err := pw.Write(body[10:]); err != nil {
		t.Fatal(err)
	}
	_ = pw.Close()
	if code := <-answered; code != 200 {
		t.Errorf("the request in flight was answered %d", code)
	}
	if err := <-shut; err != nil {
		t.Fatal(err)
	}
	r.wantParents(t, map[string][2]string{"r1": {}, "r2": {}})
	if n := len(r.wire.requests()); n != 1 {
		t.Errorf("%d requests, want one", n)
	}
}

func TestShutdownWaitsForAChildATimerIsSettling(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	r := newChildRig(t, rigOpts{timeout: 5 * time.Second, answer: func(ctx context.Context, ids []string) (int, string, error) {
		if ids[0] == "r1" {
			close(entered)
			<-release
		}
		return acceptAll(ctx, ids)
	}})
	r.child(t, "c1")
	want(t, postLogs(t, r.base, api("r1", "c1")), 200)
	go r.timers.fire()
	<-entered
	r.child(t, "c2")
	want(t, postLogs(t, r.base, api("r2", "c2")), 200)
	shut := make(chan error, 1)
	go func() { shut <- r.s.Shutdown(context.Background()) }()
	select {
	case err := <-shut:
		t.Errorf("Shutdown returned with a settling send in flight: %v", err)
	case <-time.After(50 * time.Millisecond):
	}
	if n := len(r.wire.requests()); n != 1 {
		t.Errorf("%d requests with a settling send in flight, want that one", n)
	}
	close(release)
	if err := <-shut; err != nil {
		t.Fatal(err)
	}
	r.wantParents(t, map[string][2]string{"r1": {}, "r2": {}})
	r.wantLost(t, 0)
}

// TestConcurrentChildRowsAreForwardedExactlyOnce meets requests, timers and
// registrations of the same children with a Shutdown.
func TestConcurrentChildRowsAreForwardedExactlyOnce(t *testing.T) {
	const workers = 4
	for _, bound := range []int64{0, 1 << 20} {
		t.Run(fmt.Sprint("bound ", bound), func(t *testing.T) {
			r := newChildRig(t, rigOpts{bound: bound, timeout: 10 * time.Second})
			var (
				wg   sync.WaitGroup
				mu   sync.Mutex
				held = map[string]bool{}
			)
			started := make(chan struct{}, workers)
			for w := range workers {
				r.child(t, fmt.Sprintf("c%d", w))
				wg.Add(1)
				go func() {
					defer wg.Done()
					id := fmt.Sprintf("c%d", w)
					for n := 0; ; n++ {
						if n == 3 {
							started <- struct{}{}
						}
						if n%4 == 3 {
							resp, err := http.Post(r.base+"/v1/sessions", "application/json", strings.NewReader(childBody(id, "s")))
							if err != nil {
								return
							}
							resp.Body.Close()
						}
						rid := fmt.Sprintf("%s-%d", id, n)
						resp, err := http.Post(r.base+"/v1/logs", "application/json", bytes.NewReader(logsJSON(api(rid, id))))
						if err != nil {
							return
						}
						resp.Body.Close()
						if resp.StatusCode != 200 {
							t.Errorf("%s answered %d", rid, resp.StatusCode)
						}
						mu.Lock()
						held[rid] = true
						mu.Unlock()
					}
				}()
			}
			stop := make(chan struct{})
			fired := make(chan struct{})
			go func() {
				defer close(fired)
				for {
					select {
					case <-stop:
						return
					default:
						r.timers.fire()
					}
				}
			}()
			for range workers {
				<-started
			}
			if err := r.s.Shutdown(context.Background()); err != nil {
				t.Fatal(err)
			}
			wg.Wait()
			close(stop)
			<-fired
			got := r.wire.sent()
			if bound > 0 {
				// What Shutdown left in the Outbox was not sent, or its send was
				// cancelled before an answer.
				batches, err := r.store.Pending()
				if err != nil {
					t.Fatal(err)
				}
				staged := map[string]int{}
				for _, b := range batches {
					for _, row := range b.Rows {
						staged[row.RequestID]++
					}
				}
				for id, n := range staged {
					if n != 1 {
						t.Errorf("%s pending %d times", id, n)
					}
					got[id] = 1
				}
			}
			for id := range held {
				if got[id] != 1 {
					t.Errorf("%s was answered 200 and forwarded %d times", id, got[id])
				}
			}
			for id, n := range got {
				if n != 1 {
					t.Errorf("%s forwarded %d times", id, n)
				}
			}
			r.wantLost(t, 0)
		})
	}
}

func TestShutdownCountsChildRowsLostWhenItsContextEndsDuringASend(t *testing.T) {
	for _, tc := range []struct {
		name string
		// deaf is a send that does not end when it is cancelled.
		deaf bool
		// lost is the count once every send has ended.
		lost int64
	}{{"a send that ends when cancelled", false, 3}, {"a send that does not and is accepted", true, 2}} {
		t.Run(tc.name, func(t *testing.T) {
			entered, release := make(chan struct{}), make(chan struct{})
			var once sync.Once
			r := newChildRig(t, rigOpts{timeout: time.Minute, answer: func(ctx context.Context, ids []string) (int, string, error) {
				once.Do(func() { close(entered) })
				if tc.deaf {
					<-release
					return acceptAll(ctx, ids)
				}
				<-ctx.Done()
				return 0, "", ctx.Err()
			}})
			if tc.deaf {
				r.s.abandonAfter = 10 * time.Millisecond
			}
			r.child(t, "c1")
			want(t, postLogs(t, r.base, api("r1", "c1")), 200)
			fired := make(chan struct{})
			go func() { r.timers.fire(); close(fired) }()
			<-entered
			r.child(t, "c2")
			want(t, postLogs(t, r.base, api("r2", "c2"), api("r3", "c2"), api("r2", "c2")), 200)

			ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
			defer cancel()
			began := time.Now()
			if err := r.s.Shutdown(ctx); !errors.Is(err, context.DeadlineExceeded) {
				t.Errorf("Shutdown = %v, want %v", err, context.DeadlineExceeded)
			}
			if took := time.Since(began); took > 2*time.Second {
				t.Errorf("Shutdown took %v past a 50ms context", took)
			}
			r.wantLost(t, 3)
			close(release)
			<-fired
			<-r.s.children.done
			r.wantLost(t, tc.lost)
			// A send Shutdown cut off is no failure of the endpoint.
			if st, _ := r.store.FlushState(); !st.LastFailure.IsZero() || (!tc.deaf && !st.LastFlush.IsZero()) {
				t.Errorf("flush state %+v", st)
			}
			if got := r.wire.sent(); !maps.Equal(got, map[string]int{"r1": 1}) {
				t.Errorf("sent %v, want r1 alone", got)
			}
		})
	}
}

func TestShutdownWhoseContextHasEndedLosesOnlyTheChildRowsTheOutboxDoesNotTake(t *testing.T) {
	for _, tc := range []struct {
		name    string
		bound   int64
		broken  bool
		pending int
		lost    int64
	}{
		{"an Outbox that holds rows", 1 << 20, false, 1, 0},
		{"an Outbox that holds nothing", 0, false, 0, 1},
		{"an Outbox that cannot be written", 1 << 20, true, 0, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newChildRig(t, rigOpts{bound: tc.bound})
			// The flush loop would send a staged row before it is stopped.
			r.holdDelivery(t)
			r.child(t, "c")
			want(t, postLogs(t, r.base, api("r1", "c")), 200)
			if tc.broken {
				breakOutbox(t, r.dir)
			}
			ctx, cancel := context.WithCancel(context.Background())
			cancel()
			for range 2 {
				if err := r.s.Shutdown(ctx); !errors.Is(err, context.Canceled) {
					t.Errorf("Shutdown = %v, want %v", err, context.Canceled)
				}
			}
			if tc.broken {
				if err := os.Remove(filepath.Join(r.dir, "outbox")); err != nil {
					t.Fatal(err)
				}
			}
			r.wantLost(t, tc.lost)
			if got, n := r.wire.requests(), r.pending(t); len(got) != 0 || n != tc.pending {
				t.Errorf("sent %q, %d pending, want nothing sent and %d pending", got, n, tc.pending)
			}
		})
	}
}

// lateDone is an ended context whose Done answers only once ready is closed.
type lateDone struct {
	context.Context
	ready <-chan struct{}
}

func (c lateDone) Done() <-chan struct{} {
	<-c.ready
	return c.Context.Done()
}

func TestSettlingUnderAContextThatHasEndedSendsNothing(t *testing.T) {
	r := newChildRig(t, rigOpts{})
	r.child(t, "c")
	want(t, postLogs(t, r.base, api("r1", "c")), 200)
	ended, cancel := context.WithCancel(context.Background())
	cancel()
	// The settlement ends before settleAll can see that Done is closed.
	if err := r.s.settleAll(lateDone{ended, r.s.children.done}); !errors.Is(err, context.Canceled) {
		t.Errorf("settleAll = %v, want %v", err, context.Canceled)
	}
	if got := r.wire.requests(); len(got) != 0 {
		t.Errorf("sent %q, want nothing", got)
	}
	r.wantLost(t, 1)
}

func TestAnAbandonedChildRowThatIsStagedAfterAllIsNotCountedLost(t *testing.T) {
	r := newChildRig(t, rigOpts{bound: 1 << 20})
	r.s.abandonAfter = 10 * time.Millisecond
	r.holdDelivery(t)
	r.child(t, "c")
	want(t, postLogs(t, r.base, api("r1", "c")), 200)
	// Another process holds the usage lock, so the Stage waits.
	f, err := os.OpenFile(filepath.Join(r.dir, "usage.lock"), os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	shut := make(chan error, 1)
	go func() { shut <- r.s.Shutdown(ctx) }()
	eventually(t, "the settlement to be abandoned", func() bool {
		c := r.s.children
		c.mu.Lock()
		defer c.mu.Unlock()
		return c.closed && len(c.underway) == 0
	})
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	if err := <-shut; !errors.Is(err, context.Canceled) {
		t.Errorf("Shutdown = %v, want %v", err, context.Canceled)
	}
	<-r.s.children.done
	r.wantLost(t, 0)
	if n := r.pending(t); n != 1 {
		t.Errorf("%d pending, want 1", n)
	}
}

func TestAChildRowThatArrivesAfterShutdownIsStampedAndForwarded(t *testing.T) {
	r := newChildRig(t, rigOpts{})
	want(t, postLogs(t, r.base, typed("p1", 0), activated("p1", "review", 0)), 200)
	r.child(t, "c1")
	if err := r.s.Shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}
	// A handler can outlive a Shutdown whose context ended.
	direct(t, r.s, "/v1/logs", string(logsJSON(api("r1", "c1"))), 200)
	direct(t, r.s, "/v1/sessions", childBody("c2", "s"), 204)
	direct(t, r.s, "/v1/logs", string(logsJSON(api("r2", "c2"))), 200)
	r.wantParents(t, map[string][2]string{"r1": {"p1", "review"}, "r2": {"p1", "review"}})
}

func TestASecondServerOnTheDirectoryLeavesARunningChildUnstamped(t *testing.T) {
	first := newChildRig(t, rigOpts{})
	want(t, postLogs(t, first.base, typed("p1", 0), activated("p1", "review", 0)), 200)
	first.child(t, "c")
	if err := first.s.Shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}
	r := newChildRig(t, rigOpts{dir: first.dir})
	want(t, postLogs(t, r.base, api("r1", "c")), 200)
	r.wantParents(t, map[string][2]string{"r1": {}})
	if row := r.wire.rows()[0]; row["parent_session_id"] != "s" {
		t.Errorf("parent_session_id = %v, want s", row["parent_session_id"])
	}
}

func TestIdleChildrenAreSweptOnceSettled(t *testing.T) {
	r := newChildRig(t, rigOpts{})
	for _, id := range []string{"idle", "active"} {
		r.child(t, id)
	}
	r.timers.fire()
	r.child(t, "waiting")
	halfDay := int(usagestate.SessionIdle / time.Second / 2)
	r.at(halfDay)
	e := typed("p1", 1)
	e.sessionID = "active"
	want(t, postLogs(t, r.base, e), 200)
	r.at(2 * halfDay)
	r.register(t, "other")
	r.s.children.mu.Lock()
	defer r.s.children.mu.Unlock()
	if m := r.s.children.sessions; len(m) != 2 || m["active"] == nil || m["waiting"] == nil {
		t.Errorf("children kept %v, want active and waiting", m)
	}
}

func TestIdleChildrenAreSweptOnATick(t *testing.T) {
	r := newChildRig(t, rigOpts{interval: 5 * time.Millisecond})
	r.child(t, "c")
	r.timers.fire()
	r.at(int(usagestate.SessionIdle / time.Second))
	eventually(t, "the idle child to be dropped", func() bool {
		c := r.s.children
		c.mu.Lock()
		defer c.mu.Unlock()
		return len(c.sessions) == 0
	})
}
