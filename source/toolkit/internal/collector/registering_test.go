package collector

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pedromvgomes/agentic-toolkit/internal/usageidentity"
)

// ask has the Server answer a POST in the background and returns where its
// status arrives.
func (r *childRig) ask(path, body string) <-chan int {
	code := make(chan int, 1)
	go func() {
		req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1"+path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		r.s.http.Handler.ServeHTTP(rec, req)
		code <- rec.Code
	}()
	return code
}

func wantAnswer(t *testing.T, answer <-chan int, code int) {
	t.Helper()
	select {
	case got := <-answer:
		if got != code {
			t.Errorf("answered %d, want %d", got, code)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("not answered")
	}
}

// overtaken waits until another request has done what it can while a
// registration or an export is part way through: either done holds, or the
// request has to wait for the one under way.
func (r *childRig) overtaken(t *testing.T, done func() bool) {
	t.Helper()
	eventually(t, "the other request to overtake or to wait", func() bool {
		if r.s.registering.TryRLock() {
			r.s.registering.RUnlock()
			return done()
		}
		return true
	})
}

// pauseRegistration stops the first registration of "c" once the session table
// has it and before its child starts, where startChild reads the clock. It
// returns when the registration is there; resume lets it go on.
func (r *childRig) pauseRegistration(t *testing.T, body string) (answer <-chan int, resume func()) {
	t.Helper()
	paused, resumed := make(chan struct{}), make(chan struct{})
	resume = sync.OnceFunc(func() { close(resumed) })
	t.Cleanup(resume)
	var stopped atomic.Bool
	now := r.s.now
	r.s.now = func() time.Time {
		if _, ok, _ := r.store.GetSession("c"); ok && stopped.CompareAndSwap(false, true) {
			close(paused)
			<-resumed
		}
		return now()
	}
	answer = r.ask("/v1/sessions", body)
	select {
	case <-paused:
	case <-time.After(5 * time.Second):
		t.Fatal("the registration did not reach the session table")
	}
	return answer, resume
}

func TestAnExportDuringAFirstRegistrationIsHeldAndStamped(t *testing.T) {
	r := newChildRig(t, rigOpts{})
	want(t, postLogs(t, r.base, typed("p1", 1), activated("p1", "review", 2)), 200)
	r.at(5)
	registered, resume := r.pauseRegistration(t, childBody("c", "s"))
	exported := r.ask("/v1/logs", string(logsJSON(api("r1", "c"))))
	r.overtaken(t, func() bool { return len(exported) == 1 })
	resume()
	wantAnswer(t, registered, 204)
	wantAnswer(t, exported, 200)
	if got := r.wire.requests(); len(got) != 0 {
		t.Errorf("sent %q before the child settled", got)
	}
	r.timers.fire()
	r.wantParents(t, map[string][2]string{"r1": {"p1", "review"}})
}

func TestAnExportReadUnderAnEarlierRegistrationIsNotStampedAsOfALaterOne(t *testing.T) {
	r := newChildRig(t, rigOpts{})
	want(t, postLogs(t, r.base, typed("p1", 1), typed("p2", 7)), 200)
	r.at(5)
	r.child(t, "c")
	r.timers.fire()
	r.at(8)
	// The export has read the session and waits to record what it says.
	r.s.labels.mu.Lock()
	release := sync.OnceFunc(r.s.labels.mu.Unlock)
	t.Cleanup(release)
	exported := r.ask("/v1/logs", string(logsJSON(api("r1", "c"))))
	eventually(t, "the export to read the session", func() bool {
		sess, _, err := r.store.GetSession("c")
		return err == nil && sess.LastSeen.Equal(second(8))
	})
	r.at(9)
	registered := r.ask("/v1/sessions", childBody("c", "s"))
	r.overtaken(t, func() bool {
		r.timers.mu.Lock()
		defer r.timers.mu.Unlock()
		return len(r.timers.fs) == 2
	})
	release()
	wantAnswer(t, exported, 200)
	wantAnswer(t, registered, 204)
	r.timers.fire()
	r.wantParents(t, map[string][2]string{"r1": {"p1", ""}})
}

func TestOverlappingRegistrationsLeaveTheTableAndTheChildAgreeing(t *testing.T) {
	r := newChildRig(t, rigOpts{})
	r.register(t, "s2")
	other := typed("p2", 1)
	other.sessionID = "s2"
	want(t, postLogs(t, r.base, typed("p1", 1), other), 200)
	r.at(5)
	first, resume := r.pauseRegistration(t, childBody("c", "s"))
	second := r.ask("/v1/sessions", childBody("c", "s2"))
	r.overtaken(t, func() bool { return len(second) == 1 })
	resume()
	wantAnswer(t, first, 204)
	wantAnswer(t, second, 204)
	sess, _, err := r.store.GetSession("c")
	if err != nil {
		t.Fatal(err)
	}
	r.s.children.mu.Lock()
	child := r.s.children.sessions["c"].parentID
	r.s.children.mu.Unlock()
	if sess.ParentSessionID != "s2" || child != "s2" {
		t.Errorf("the table names parent %q and the child %q, want the later registration's in both", sess.ParentSessionID, child)
	}
	want(t, postLogs(t, r.base, api("r1", "c")), 200)
	r.timers.fire()
	r.wantParents(t, map[string][2]string{"r1": {"p2", ""}})
}

func TestNoRequestWaitsForAnothersSendOrIdentityLookup(t *testing.T) {
	var r *childRig
	free := func(during string) {
		if !r.s.registering.TryLock() {
			t.Errorf("registering is held during %s", during)
			return
		}
		r.s.registering.Unlock()
	}
	r = newChildRig(t, rigOpts{answer: func(ctx context.Context, ids []string) (int, string, error) {
		free("a send")
		return acceptAll(ctx, ids)
	}})
	r.s.resolve = func(context.Context, string, usageidentity.LookupEnv) usageidentity.Identity {
		free("an identity lookup")
		return usageidentity.Identity{}
	}
	r.register(t, "c")
	want(t, postLogs(t, r.base, api("r1", "c")), 200)
	r.wantParents(t, map[string][2]string{"r1": {}})
}
