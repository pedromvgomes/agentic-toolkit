//go:build unix

package tests

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/pedromvgomes/agentic-toolkit/internal/usagestate"
)

func mustReport(t *testing.T, dir string, now time.Time) usagestate.Report {
	t.Helper()
	rep, err := usagestate.ReadReport(dir, now)
	if err != nil {
		t.Fatalf("ReadReport: %v", err)
	}
	return rep
}

// tree maps every path under dir to its content, "" for a directory.
func tree(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			out[path] = ""
			return nil
		}
		raw, err := os.ReadFile(path)
		out[path] = string(raw)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestAReportOfAMissingDirectoryIsEmptyAndLeavesItMissing(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "state")
	if rep := mustReport(t, dir, t0); !reflect.DeepEqual(rep, usagestate.Report{}) {
		t.Fatalf("report = %+v, want empty", rep)
	}
	if _, err := os.Lstat(dir); !os.IsNotExist(err) {
		t.Fatalf("Lstat = %v, want the directory still missing", err)
	}
}

func TestAReportAgreesWithStats(t *testing.T) {
	s, dir := newStore(t)
	mustStage(t, s, rows(idRange(0, 3)...))
	mustStage(t, s, rows(idRange(3, 5)...))
	if err := s.AddCounters(usagestate.Counters{IgnoredEvents: 3, LostRows: 1}); err != nil {
		t.Fatal(err)
	}
	if err := s.RecordFlush(t0); err != nil {
		t.Fatal(err)
	}
	if err := s.RecordFailure(t0.Add(time.Minute), "no route"); err != nil {
		t.Fatal(err)
	}

	rep := mustReport(t, dir, t0)
	st := mustStats(t, s)
	got := usagestate.Stats{PendingBatches: rep.PendingBatches, PendingRows: rep.PendingRows, PendingBytes: rep.PendingBytes, Counters: rep.Counters}
	if !reflect.DeepEqual(got, st) {
		t.Errorf("report = %+v, want %+v", got, st)
	}
	want := usagestate.FlushState{LastFlush: t0, LastFailure: t0.Add(time.Minute), FailureReason: "no route"}
	if rep.Flush != want {
		t.Errorf("flush = %+v, want %+v", rep.Flush, want)
	}
	if len(rep.Unreadable) != 0 {
		t.Errorf("unreadable = %v", rep.Unreadable)
	}
}

func TestAReportCountsPendingRowsByDestination(t *testing.T) {
	s, dir := newStore(t)
	mustStage(t, s.WithDestination("a"), rows(idRange(0, 3)...))
	mustStage(t, s.WithDestination("b"), rows(idRange(3, 5)...))
	mustStage(t, s.WithDestination("a"), rows(idRange(5, 6)...))
	got := mustReport(t, dir, t0).PendingByDestination
	if want := map[string]int{"a": 4, "b": 2}; !reflect.DeepEqual(got, want) {
		t.Errorf("pending by destination = %v, want %v", got, want)
	}
}

func TestAReportListsSessionsOfEveryDestinationButNotIdleOnes(t *testing.T) {
	s, dir := newStore(t)
	for id, put := range map[string]struct {
		dest string
		age  time.Duration
	}{
		"fresh": {"a", time.Hour},
		"other": {"b", usagestate.SessionIdle - time.Second},
		"idle":  {"a", usagestate.SessionIdle},
	} {
		if err := s.WithDestination(put.dest).PutSession(id, usagestate.Session{LastSeen: t0.Add(-put.age)}); err != nil {
			t.Fatal(err)
		}
	}
	before := tree(t, dir)
	rep := mustReport(t, dir, t0)
	if len(rep.Sessions) != 2 || rep.Sessions["fresh"].Destination != "a" || rep.Sessions["other"].Destination != "b" {
		t.Errorf("sessions = %+v, want fresh and other", rep.Sessions)
	}
	if !reflect.DeepEqual(tree(t, dir), before) {
		t.Error("the report changed the state directory")
	}
}

func TestAReportDoesNotWaitForTheStateLock(t *testing.T) {
	s, dir := newStore(t)
	mustStage(t, s, rows("req_1"))
	f, err := os.OpenFile(filepath.Join(dir, "usage.lock"), os.O_RDWR, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	if rep := mustReport(t, dir, t0); rep.PendingRows != 1 {
		t.Errorf("pending rows = %d, want 1", rep.PendingRows)
	}
	if took := time.Since(start); took >= time.Second {
		t.Errorf("ReadReport took %s behind a held lock", took)
	}
}

func TestAReportNamesCorruptFilesAndLeavesThemInPlace(t *testing.T) {
	s, dir := newStore(t)
	mustStage(t, s, rows("req_1"))
	bad := []string{
		filepath.Join(dir, "counters.json"),
		filepath.Join(dir, "flush.json"),
		filepath.Join(dir, "sessions.json"),
		filepath.Join(dir, "outbox", "00000002.json"),
	}
	for _, path := range bad {
		if err := os.WriteFile(path, []byte("{nope"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	before := tree(t, dir)
	rep := mustReport(t, dir, t0)
	if !reflect.DeepEqual(rep.Unreadable, bad) {
		t.Errorf("unreadable = %v, want %v", rep.Unreadable, bad)
	}
	if rep.PendingBatches != 1 || rep.PendingRows != 1 {
		t.Errorf("report = %+v, want the whole batch still counted", rep)
	}
	if !reflect.DeepEqual(tree(t, dir), before) {
		t.Error("the report changed the state directory")
	}
}

func TestAReportOfAnUnreadableDirectoryIsAnError(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root reads any directory")
	}
	_, dir := newStore(t)
	if err := os.Chmod(dir, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
	if _, err := usagestate.ReadReport(dir, t0); err == nil {
		t.Fatal("ReadReport succeeded")
	}
}

func TestAReportOfAStateDirectoryThatIsAFileIsAnError(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state")
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := usagestate.ReadReport(path, t0); err == nil {
		t.Fatal("ReadReport succeeded")
	}
}

func TestAReportOfAPathThatCannotBeStattedIsAnError(t *testing.T) {
	file := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := usagestate.ReadReport(filepath.Join(file, "state"), t0); !errors.Is(err, syscall.ENOTDIR) {
		t.Fatalf("ReadReport = %v, want ENOTDIR", err)
	}
}

func TestAReportRefusesAnOutboxOthersCanWrite(t *testing.T) {
	s, dir := newStore(t)
	mustStage(t, s, rows("req_1"))
	if err := os.Chmod(filepath.Join(dir, "outbox"), 0o770); err != nil {
		t.Fatal(err)
	}
	if rep, err := usagestate.ReadReport(dir, t0); err == nil {
		t.Fatalf("ReadReport = %+v, want an error", rep)
	}
}

func TestASessionFileWithNoTableIsAnEmptyOneThatTakesSessions(t *testing.T) {
	s, dir := newStore(t)
	if err := os.WriteFile(filepath.Join(dir, "sessions.json"), []byte(`{"version":1}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if rep := mustReport(t, dir, t0); len(rep.Sessions) != 0 || len(rep.Unreadable) != 0 {
		t.Fatalf("report = %+v, want no sessions and nothing unreadable", rep)
	}
	if err := s.PutSession("sess-1", usagestate.Session{LastSeen: t0}); err != nil {
		t.Fatal(err)
	}
	if rep := mustReport(t, dir, t0); len(rep.Sessions) != 1 {
		t.Errorf("sessions = %+v, want sess-1", rep.Sessions)
	}
}

func TestAReportNamesFilesMovedAside(t *testing.T) {
	s, dir := newStore(t)
	mustStage(t, s, rows("req_1"))
	batch := filepath.Join(dir, "outbox", "00000001.json")
	if err := os.WriteFile(batch, []byte("{nope"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Pending(); err != nil {
		t.Fatal(err)
	}
	before := tree(t, dir)
	rep := mustReport(t, dir, t0)
	if len(rep.Quarantined) != 1 || !strings.HasPrefix(rep.Quarantined[0], batch+".corrupt-") {
		t.Errorf("quarantined = %v, want %s moved aside", rep.Quarantined, batch)
	}
	if len(rep.Unreadable) != 0 {
		t.Errorf("unreadable = %v, want none", rep.Unreadable)
	}
	if !reflect.DeepEqual(tree(t, dir), before) {
		t.Error("the report changed the state directory")
	}
}
