//go:build unix

package tests

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/pedromvgomes/agentic-toolkit/internal/usagestate"
)

var t0 = time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)

func TestCountersAccumulateAndSurviveReopening(t *testing.T) {
	s, dir := newStore(t)
	if err := s.AddCounters(usagestate.Counters{UnregisteredDrops: 1, OverflowDrops: 2, IgnoredEvents: 3, RejectedRows: 4, LostRows: 5}); err != nil {
		t.Fatal(err)
	}
	if err := s.AddCounters(usagestate.Counters{IgnoredEvents: 10}); err != nil {
		t.Fatal(err)
	}
	re, err := usagestate.Open(dir, testBound)
	if err != nil {
		t.Fatal(err)
	}
	st, err := re.Stats()
	if err != nil {
		t.Fatal(err)
	}
	want := usagestate.Counters{UnregisteredDrops: 1, OverflowDrops: 2, IgnoredEvents: 13, RejectedRows: 4, LostRows: 5}
	if st.Counters != want {
		t.Fatalf("counters = %+v, want %+v", st.Counters, want)
	}
}

func TestConcurrentCounterIncrementsAreNotLost(t *testing.T) {
	s, _ := newStore(t)
	const n = 20
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := s.AddCounters(usagestate.Counters{OverflowDrops: 1, LostRows: 2}); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	st, err := s.Stats()
	if err != nil {
		t.Fatal(err)
	}
	if st.Counters.OverflowDrops != n || st.Counters.LostRows != 2*n {
		t.Fatalf("counters = %+v, want %d and %d", st.Counters, n, 2*n)
	}
}

func TestACorruptCountersFileIsMovedAsideAndCountingRestarts(t *testing.T) {
	s, dir := newStore(t)
	if err := os.WriteFile(filepath.Join(dir, "counters.json"), []byte("{nope"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := s.AddCounters(usagestate.Counters{IgnoredEvents: 1}); err != nil {
		t.Fatal(err)
	}
	st, err := s.Stats()
	if err != nil {
		t.Fatal(err)
	}
	if st.Counters.IgnoredEvents != 1 || len(st.Quarantined) != 1 {
		t.Fatalf("stats = %+v, want one ignored event and one quarantined file", st)
	}
}

func TestAHeldRowStagingTouchesNoCounter(t *testing.T) {
	s, dir := newStoreBound(t, 0)
	if _, err := s.Stage(rows("a")); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "counters.json")); !os.IsNotExist(err) {
		t.Fatalf("a bound-0 Stage wrote counters.json: %v", err)
	}
}

func TestRegisteringASessionAgainReplacesItAndItSurvivesReopening(t *testing.T) {
	s, dir := newStore(t)
	first := usagestate.Session{Project: "p1", Repo: "o/r", MonitoringEnvironment: "LOCAL", ParentSessionID: "par", LastSeen: t0}
	second := usagestate.Session{Project: "p2", Repo: "o/r2", MonitoringEnvironment: "CLOUD", LastSeen: t0.Add(time.Minute)}
	if err := s.PutSession("s1", first); err != nil {
		t.Fatal(err)
	}
	got, ok, err := s.GetSession("s1")
	if err != nil || !ok || !got.LastSeen.Equal(first.LastSeen) || got.Project != "p1" || got.ParentSessionID != "par" {
		t.Fatalf("GetSession = %+v, %v, %v", got, ok, err)
	}
	if err := s.PutSession("s1", second); err != nil {
		t.Fatal(err)
	}
	re, err := usagestate.Open(dir, testBound)
	if err != nil {
		t.Fatal(err)
	}
	got, ok, err = re.GetSession("s1")
	if err != nil || !ok {
		t.Fatalf("GetSession after reopen = %v, %v", ok, err)
	}
	if got.Project != "p2" || got.Repo != "o/r2" || got.MonitoringEnvironment != "CLOUD" || got.ParentSessionID != "par" || !got.LastSeen.Equal(second.LastSeen) {
		t.Fatalf("session = %+v, want the second registration", got)
	}
	if _, ok, _ := re.GetSession("other"); ok {
		t.Fatal("an unregistered id was found")
	}
}

func TestRegisteringASessionAgainKeepsItsParentUnlessItNamesOne(t *testing.T) {
	s, _ := newStore(t)
	a, b := s.WithDestination("sha256:aa"), s.WithDestination("sha256:bb")
	for _, tc := range []struct {
		name   string
		again  *usagestate.Store
		parent string
		idle   time.Duration
		want   string
	}{
		{name: "none named", again: a, want: "par"},
		{name: "another named", again: a, parent: "new", want: "new"},
		{name: "another destination", again: b, want: ""},
		{name: "idle past the limit", again: a, idle: 2 * usagestate.SessionIdle, want: "par"},
	} {
		if err := a.PutSession(tc.name, usagestate.Session{ParentSessionID: "par", LastSeen: t0}); err != nil {
			t.Fatal(err)
		}
		if err := tc.again.PutSession(tc.name, usagestate.Session{ParentSessionID: tc.parent, LastSeen: t0.Add(tc.idle)}); err != nil {
			t.Fatal(err)
		}
		if got, ok, err := s.GetSession(tc.name); err != nil || !ok || got.ParentSessionID != tc.want {
			t.Errorf("%s: parent %q (%v, %v), want %q", tc.name, got.ParentSessionID, ok, err, tc.want)
		}
	}
}

func TestACutShortRegistrationKeepsTheStoredIdentityOfItsDestinationAndDirectory(t *testing.T) {
	s, _ := newStore(t)
	a, b := s.WithDestination("sha256:aa"), s.WithDestination("sha256:bb")
	for _, tc := range []struct {
		name               string
		first, again       *usagestate.Store
		firstDir, againDir string
		named              bool
		project, repo      string
		parent             string
	}{
		{name: "same directory", first: a, again: a, firstDir: "d1", againDir: "d1", project: "stored", repo: "o/r", parent: "par"},
		{name: "named Project", first: a, again: a, firstDir: "d1", againDir: "d1", named: true, project: "dir", repo: "o/r", parent: "par"},
		{name: "another directory", first: a, again: a, firstDir: "d1", againDir: "d2", project: "dir", parent: "par"},
		{name: "entry without a digest", first: a, again: a, againDir: "d1", project: "dir", parent: "par"},
		{name: "neither with a digest", first: a, again: a, project: "dir", parent: "par"},
		{name: "another destination", first: a, again: b, firstDir: "d1", againDir: "d1", project: "dir"},
		{name: "no entry", again: a, project: "dir"},
		{name: "no entry, no destination", again: s, project: "dir"},
	} {
		if tc.first != nil {
			stored := usagestate.Session{Project: "stored", Repo: "o/r", ParentSessionID: "par", LastSeen: t0, CwdDigest: tc.firstDir}
			if err := tc.first.PutSession(tc.name, stored); err != nil {
				t.Fatal(err)
			}
		}
		if err := tc.again.PutSessionCutShort(tc.name, usagestate.Session{Project: "dir", LastSeen: t0, CwdDigest: tc.againDir}, tc.named); err != nil {
			t.Fatal(err)
		}
		got, ok, err := s.GetSession(tc.name)
		if err != nil || !ok || got.Project != tc.project || got.Repo != tc.repo || got.ParentSessionID != tc.parent || got.CwdDigest != tc.againDir {
			t.Errorf("%s: session %+v (%v, %v), want Project %q, repo %q, parent %q, digest %q", tc.name, got, ok, err, tc.project, tc.repo, tc.parent, tc.againDir)
		}
	}
}

func TestTouchSessionSetsLastSeenOfARegisteredSessionOnly(t *testing.T) {
	s, _ := newStore(t)
	if ok, err := s.TouchSession("none", t0); err != nil || ok {
		t.Fatalf("TouchSession(unregistered) = %v, %v", ok, err)
	}
	if err := s.PutSession("s1", usagestate.Session{Project: "p", LastSeen: t0}); err != nil {
		t.Fatal(err)
	}
	later := t0.Add(5 * time.Hour)
	if ok, err := s.TouchSession("s1", later); err != nil || !ok {
		t.Fatalf("TouchSession = %v, %v", ok, err)
	}
	got, _, _ := s.GetSession("s1")
	if !got.LastSeen.Equal(later) || got.Project != "p" {
		t.Fatalf("session = %+v", got)
	}
}

func TestSeeSessionsRefreshesRegisteredSessionsAndRemovesExpiredOnes(t *testing.T) {
	s, dir := newStore(t)
	now := t0.Add(48 * time.Hour)
	for id, seen := range map[string]time.Time{
		"a":         now.Add(-time.Hour),
		"b":         now.Add(-2 * time.Hour),
		"justUnder": now.Add(-usagestate.SessionIdle + time.Nanosecond),
		"boundary":  now.Add(-usagestate.SessionIdle),
		"untouched": now.Add(-time.Hour),
	} {
		if err := s.PutSession(id, usagestate.Session{Project: id, LastSeen: seen}); err != nil {
			t.Fatal(err)
		}
	}
	got, err := s.SeeSessions([]string{"a", "b", "justUnder", "boundary", "none"}, now)
	if err != nil || len(got) != 3 {
		t.Fatalf("SeeSessions = %+v, %v, want a, b and justUnder", got, err)
	}
	for _, id := range []string{"a", "b", "justUnder"} {
		if got[id].Project != id || !got[id].LastSeen.Equal(now) {
			t.Errorf("result %q = %+v", id, got[id])
		}
		if stored, ok, _ := s.GetSession(id); !ok || !stored.LastSeen.Equal(now) {
			t.Errorf("stored %q = %+v, %v", id, stored, ok)
		}
	}
	if _, ok, _ := s.GetSession("boundary"); ok {
		t.Error("a session idle exactly SessionIdle was kept")
	}
	if stored, ok, _ := s.GetSession("untouched"); !ok || !stored.LastSeen.Equal(now.Add(-time.Hour)) {
		t.Errorf("a session not asked for changed: %+v, %v", stored, ok)
	}

	path := filepath.Join(dir, "sessions.json")
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := s.SeeSessions([]string{"none", "boundary"}, now.Add(time.Hour)); err != nil || len(got) != 0 {
		t.Fatalf("SeeSessions(no match) = %+v, %v", got, err)
	}
	after, err := os.ReadFile(path)
	if err != nil || string(before) != string(after) {
		t.Fatalf("a call matching nothing rewrote the file: %v", err)
	}
}

func TestASessionIsSeenOnlyThroughTheDestinationItWasRegisteredFor(t *testing.T) {
	s, _ := newStore(t)
	a, b := s.WithDestination("sha256:aa"), s.WithDestination("sha256:bb")
	put := func(s *usagestate.Store, id string, seen time.Time) {
		t.Helper()
		if err := s.PutSession(id, usagestate.Session{Project: "p", LastSeen: seen}); err != nil {
			t.Fatal(err)
		}
	}
	sees := func(s *usagestate.Store, id string, now time.Time) bool {
		t.Helper()
		got, err := s.SeeSessions([]string{id}, now)
		if err != nil {
			t.Fatal(err)
		}
		_, ok := got[id]
		return ok
	}
	put(a, "s1", t0)
	put(s, "unbound", t0)
	put(a, "expired", t0.Add(-usagestate.SessionIdle))
	now := t0.Add(time.Hour)

	for _, id := range []string{"s1", "unbound", "expired"} {
		if sees(b, id, now) {
			t.Errorf("a Store bound to another destination saw %q", id)
		}
	}
	if got, _, _ := s.GetSession("s1"); !got.LastSeen.Equal(t0) {
		t.Errorf("another destination's lookup set the last-seen time to %v", got.LastSeen)
	}
	if _, ok, _ := s.GetSession("expired"); ok {
		t.Error("an expired session of another destination was kept")
	}
	if !sees(a, "s1", now) {
		t.Error("the Store the session was registered through did not see it")
	}
	if !sees(s, "s1", now) {
		t.Error("a Store with no destination did not see the session")
	}

	put(b, "s1", now)
	if !sees(b, "s1", now) || sees(a, "s1", now) {
		t.Error("registering again did not move the session to the new destination")
	}
}

func TestEvictSessionsRemovesEntriesIdleAtLeastTwentyFourHours(t *testing.T) {
	s, _ := newStore(t)
	now := t0.Add(48 * time.Hour)
	for id, seen := range map[string]time.Time{
		"fresh":     now.Add(-time.Hour),
		"justUnder": now.Add(-usagestate.SessionIdle + time.Nanosecond),
		"boundary":  now.Add(-usagestate.SessionIdle),
		"old":       now.Add(-30 * time.Hour),
	} {
		if err := s.PutSession(id, usagestate.Session{LastSeen: seen}); err != nil {
			t.Fatal(err)
		}
	}
	n, err := s.EvictSessions(now)
	if err != nil || n != 2 {
		t.Fatalf("EvictSessions = %d, %v, want 2", n, err)
	}
	for id, want := range map[string]bool{"fresh": true, "justUnder": true, "boundary": false, "old": false} {
		if _, ok, _ := s.GetSession(id); ok != want {
			t.Errorf("session %q present = %v, want %v", id, ok, want)
		}
	}
}

func TestConcurrentRegistrationsAreNotLost(t *testing.T) {
	s, _ := newStore(t)
	const n = 20
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			id := string(rune('a' + i))
			if err := s.PutSession(id, usagestate.Session{Project: id, LastSeen: t0}); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	for i := 0; i < n; i++ {
		id := string(rune('a' + i))
		if got, ok, _ := s.GetSession(id); !ok || got.Project != id {
			t.Errorf("session %q lost: %+v, %v", id, got, ok)
		}
	}
}

func TestReadingTheSessionTableWritesNothing(t *testing.T) {
	s, dir := newStore(t)
	path := filepath.Join(dir, "sessions.json")
	if _, ok, err := s.GetSession("none"); err != nil || ok {
		t.Fatalf("GetSession = %v, %v", ok, err)
	}
	if n, err := s.EvictSessions(t0); err != nil || n != 0 {
		t.Fatalf("EvictSessions = %d, %v", n, err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("a read of an empty table wrote sessions.json: %v", err)
	}

	if err := s.PutSession("s1", usagestate.Session{Project: "p", LastSeen: t0}); err != nil {
		t.Fatal(err)
	}
	before, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok, err := s.GetSession("s1"); err != nil || !ok {
		t.Fatalf("GetSession = %v, %v", ok, err)
	}
	if n, err := s.EvictSessions(t0.Add(time.Hour)); err != nil || n != 0 {
		t.Fatalf("EvictSessions = %d, %v", n, err)
	}
	after, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	// Every write replaces the file by rename, so a write changes its identity.
	if !os.SameFile(before, after) {
		t.Error("a read that changed nothing replaced sessions.json")
	}
}

// failReleaseDuring runs op with a FIFO at stateDir/name, which holds op
// inside its read of that file with the lock taken, closes the lock's
// descriptor so that releasing it fails, then lets op go on and returns its
// error. The descriptor is closed only once op is waiting on the FIFO: closing
// it earlier can fail op inside acquiring the lock, which never reaches the FIFO.
func failReleaseDuring(t *testing.T, stateDir, name string, op func() error) error {
	t.Helper()
	fifo := filepath.Join(stateDir, name)
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Fatalf("mkfifo: %v", err)
	}
	done := make(chan error, 1)
	go func() { done <- op() }()
	// A non-blocking write open succeeds only once a reader has the FIFO open.
	var w *os.File
	deadline := time.Now().Add(10 * time.Second)
	for w == nil {
		f, err := os.OpenFile(fifo, os.O_WRONLY|syscall.O_NONBLOCK, 0)
		if err == nil {
			w = f
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the operation never reached the FIFO: %v", err)
		}
		time.Sleep(time.Millisecond)
	}
	if !closeLockDescriptor(stateDir) {
		t.Error("the lock descriptor was not found")
	}
	_ = w.Close()
	return <-done
}

func TestAddCountersReturnsTheErrorOfReleasingTheLock(t *testing.T) {
	s, dir := newStore(t)
	err := failReleaseDuring(t, dir, "counters.json", func() error {
		return s.AddCounters(usagestate.Counters{IgnoredEvents: 1})
	})
	if err == nil || !strings.Contains(err.Error(), "release lock") {
		t.Errorf("AddCounters = %v, want the release lock error", err)
	}
}

func TestPutSessionReturnsTheErrorOfReleasingTheLock(t *testing.T) {
	s, dir := newStore(t)
	err := failReleaseDuring(t, dir, "sessions.json", func() error {
		return s.PutSession("s1", usagestate.Session{LastSeen: t0})
	})
	if err == nil || !strings.Contains(err.Error(), "release lock") {
		t.Errorf("PutSession = %v, want the release lock error", err)
	}
}

func TestACorruptCountersFileThatCannotBeMovedAsideFailsTheRead(t *testing.T) {
	s, dir := newStore(t)
	writeFile(t, filepath.Join(dir, "counters.json"), "{nope")
	readOnlyState(t, dir)

	if _, err := s.Stats(); err == nil || !strings.Contains(err.Error(), "quarantine") {
		t.Errorf("Stats = %v, want the quarantine error", err)
	}
	if err := s.AddCounters(usagestate.Counters{IgnoredEvents: 1}); err == nil || !strings.Contains(err.Error(), "quarantine") {
		t.Errorf("AddCounters = %v, want the quarantine error", err)
	}
}

func TestCountersAndSessionsFailWithoutTheUsageLock(t *testing.T) {
	s, dir := newStore(t)
	breakUsageLock(t, dir)
	if err := s.AddCounters(usagestate.Counters{IgnoredEvents: 1}); err == nil {
		t.Error("AddCounters returned no error")
	}
	if err := s.PutSession("s1", usagestate.Session{LastSeen: t0}); err == nil {
		t.Error("PutSession returned no error")
	}
	assertAbsent(t, filepath.Join(dir, "counters.json"))
	assertAbsent(t, filepath.Join(dir, "sessions.json"))
}

func TestAnUnreadableSessionTableThatCannotBeMovedAsideFailsTheUpdate(t *testing.T) {
	for _, tc := range []struct {
		name  string
		spoil func(t *testing.T, path string)
	}{
		{"corrupt", func(t *testing.T, path string) { writeFile(t, path, "{nope") }},
		{"not a file", occupy},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, dir := newStore(t)
			tc.spoil(t, filepath.Join(dir, "sessions.json"))
			readOnlyState(t, dir)
			if err := s.PutSession("s1", usagestate.Session{LastSeen: t0}); err == nil || !strings.Contains(err.Error(), "quarantine") {
				t.Errorf("PutSession = %v, want the quarantine error", err)
			}
		})
	}
}

func TestAnUnreadableSessionTableIsMovedAsideAndTheUpdateStillApplies(t *testing.T) {
	for _, tc := range []struct {
		name  string
		spoil func(t *testing.T, path string)
	}{
		{"corrupt", func(t *testing.T, path string) { writeFile(t, path, "{nope") }},
		{"another version", func(t *testing.T, path string) { writeFile(t, path, `{"version": 999, "sessions": {}}`) }},
		{"not a file", occupy},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, dir := newStore(t)
			tc.spoil(t, filepath.Join(dir, "sessions.json"))
			if err := s.PutSession("s1", usagestate.Session{Project: "p", LastSeen: t0}); err != nil {
				t.Fatalf("PutSession = %v", err)
			}
			got, ok, err := s.GetSession("s1")
			if err != nil || !ok || got.Project != "p" {
				t.Fatalf("GetSession = %+v, %v, %v", got, ok, err)
			}
			if st := mustStats(t, s); len(st.Quarantined) != 1 {
				t.Fatalf("quarantined = %v, want the old table moved aside", st.Quarantined)
			}
		})
	}
}

func TestASessionWhoseTimeCannotBeWrittenIsRefusedAndTheTableKept(t *testing.T) {
	s, dir := newStore(t)
	if err := s.PutSession("s1", usagestate.Session{Project: "p", LastSeen: t0}); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "sessions.json")
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	far := time.Date(10000, 1, 1, 0, 0, 0, 0, time.UTC)
	if err := s.PutSession("s2", usagestate.Session{LastSeen: far}); err == nil || !strings.Contains(err.Error(), "marshal sessions") {
		t.Errorf("PutSession = %v, want the marshal error", err)
	}
	assertFileHolds(t, path, string(before))
}

func TestAnsweringAGoneBatchFailsWhenTheOutboxCannotBeRead(t *testing.T) {
	s, dir := newStore(t)
	mustStage(t, s, rows("m1"))
	b := mustPending(t, s)[0]
	if err := s.Ack(b); err != nil {
		t.Fatal(err)
	}
	// A group-writable Outbox is refused when it is read, while a batch file
	// absent from it still reads as gone.
	outbox := filepath.Join(dir, "outbox")
	if err := os.Chmod(outbox, 0o777); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(outbox, 0o700) })
	if gone, err := s.AckRejected(b, nil); err == nil || gone != 0 {
		t.Errorf("AckRejected = %d, %v; want an error", gone, err)
	}
}

func TestLastEventIsSetByTelemetryAloneAndSurvivesRegisteringAgain(t *testing.T) {
	s, _ := newStore(t)
	a, b := s.WithDestination("sha256:a"), s.WithDestination("sha256:b")
	register := func(st *usagestate.Store, source string) {
		t.Helper()
		if err := st.PutSession("s1", usagestate.Session{LastSeen: t0, Source: source}); err != nil {
			t.Fatal(err)
		}
	}
	want := func(event time.Time, source string) {
		t.Helper()
		got, ok, err := s.GetSession("s1")
		if err != nil || !ok || !got.LastEvent.Equal(event) || got.Source != source {
			t.Errorf("GetSession = %+v, %v, %v, want last event %v and source %q", got, ok, err, event, source)
		}
	}
	register(a, "CLAUDE")
	if _, err := a.SeeSessions([]string{"s1"}, t0.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	want(time.Time{}, "CLAUDE")
	event := t0.Add(2 * time.Minute)
	if _, err := a.SeeTelemetry([]string{"s1"}, event); err != nil {
		t.Fatal(err)
	}
	want(event, "CLAUDE")
	register(a, "")
	want(event, "CLAUDE")
	register(b, "")
	want(event, "CLAUDE")
	register(b, "SHELL")
	want(event, "SHELL")
}

func TestASessionTableWithoutLastEventOrSourceIsRead(t *testing.T) {
	dir := t.TempDir()
	doc := `{"version": 1, "sessions": {"s1": {"project": "p", "repo": "o/r", "monitoring_environment": "LOCAL", "last_seen": "2026-01-02T03:04:05Z"}}}`
	if err := os.WriteFile(filepath.Join(dir, "sessions.json"), []byte(doc), 0o600); err != nil {
		t.Fatal(err)
	}
	s, err := usagestate.Open(dir, testBound)
	if err != nil {
		t.Fatal(err)
	}
	got, ok, err := s.GetSession("s1")
	if err != nil || !ok || got.Project != "p" || !got.LastEvent.IsZero() || got.Source != "" {
		t.Errorf("GetSession = %+v, %v, %v", got, ok, err)
	}
}
