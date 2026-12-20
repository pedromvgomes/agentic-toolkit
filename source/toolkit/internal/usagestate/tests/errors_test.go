//go:build unix

package tests

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/pedromvgomes/agentic-toolkit/internal/usagerow"
	"github.com/pedromvgomes/agentic-toolkit/internal/usagestate"
)

// writeFile writes content to path, failing the test when it cannot.
func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

// assertFileHolds fails unless path is a regular file holding exactly want.
func assertFileHolds(t *testing.T, path, want string) {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil || string(raw) != want {
		t.Errorf("%s = %q, %v; want %q left untouched", path, raw, err, want)
	}
}

// assertAbsent fails unless nothing exists at path.
func assertAbsent(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("%s exists (%v), want nothing written there", path, err)
	}
}

// assertNoLeftovers fails when dir holds a temporary or quarantined file.
func assertNoLeftovers(t *testing.T, dir string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("read %s: %v", dir, err)
	}
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".tmp") || strings.Contains(e.Name(), ".corrupt-") {
			t.Errorf("%s left behind in %s", e.Name(), dir)
		}
	}
}

// writeBatchDoc writes doc, serialised, as the Outbox file name.
func writeBatchDoc(t *testing.T, stateDir, name string, doc map[string]any) string {
	t.Helper()
	raw, err := json.Marshal(doc)
	if err != nil {
		t.Fatalf("marshal batch: %v", err)
	}
	path := filepath.Join(stateDir, "outbox", name)
	writeFile(t, path, string(raw))
	return path
}

func TestDirFallsBackToTheHomeDirectoryWithoutXDGStateHome(t *testing.T) {
	home := t.TempDir()
	t.Setenv("XDG_STATE_HOME", "")
	t.Setenv("HOME", home)

	got, err := usagestate.Dir()
	if err != nil {
		t.Fatalf("Dir: %v", err)
	}
	if want := filepath.Join(home, ".local", "state", "agentic-toolkit", "usage"); got != want {
		t.Errorf("Dir = %q, want %q", got, want)
	}
	assertAbsent(t, filepath.Join(home, ".local"))
}

func TestDirFailsWhenNeitherXDGStateHomeNorHomeIsSet(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", "")
	t.Setenv("HOME", "")

	if got, err := usagestate.Dir(); err == nil {
		t.Errorf("Dir = %q, want an error locating the home directory", got)
	}
}

func TestOpenFailsWhenTheStateDirectoryCannotBeADirectory(t *testing.T) {
	file := filepath.Join(t.TempDir(), "file")
	writeFile(t, file, "keep")

	for _, dir := range []string{file, filepath.Join(file, "state")} {
		if _, err := usagestate.Open(dir, testBound); err == nil {
			t.Errorf("Open(%s) under a regular file returned no error", dir)
		}
	}
	assertFileHolds(t, file, "keep")
}

func TestEveryOperationFailsWhenTheStateDirectoryIsReplacedByAFile(t *testing.T) {
	s, stateDir := newStore(t)
	if err := os.RemoveAll(stateDir); err != nil {
		t.Fatalf("remove: %v", err)
	}
	writeFile(t, stateDir, "keep")

	if _, err := s.Stage(rows("req_1")); err == nil {
		t.Error("Stage returned no error")
	}
	if _, err := s.Pending(); err == nil {
		t.Error("Pending returned no error")
	}
	if err := s.Ack(usagestate.Batch{Number: 1, ID: "x"}); err == nil {
		t.Error("Ack returned no error")
	}
	if _, err := s.Stats(); err == nil {
		t.Error("Stats returned no error")
	}
	assertFileHolds(t, stateDir, "keep")
}

func TestStageFailsWithoutWaitingWhenTheLockFileIsADirectory(t *testing.T) {
	s, stateDir := newStore(t)
	if err := os.Mkdir(filepath.Join(stateDir, "usage.lock"), 0o700); err != nil {
		t.Fatalf("mkdir: %v", err)
	}

	_, err := s.Stage(rows("req_1"))
	if err == nil || errors.Is(err, usagestate.ErrBusy) {
		t.Fatalf("Stage error = %v, want a failure to open the lock, not ErrBusy", err)
	}
	assertAbsent(t, filepath.Join(stateDir, "outbox"))
}

func TestOperationsReadingTheOutboxFailWhenItIsARegularFile(t *testing.T) {
	s, stateDir := newStore(t)
	outbox := filepath.Join(stateDir, "outbox")
	writeFile(t, outbox, "keep")

	if res, err := s.Stage(rows("req_1")); err == nil || res.Batch != 0 {
		t.Errorf("Stage = %+v, %v; want an error and no batch", res, err)
	}
	if _, err := s.Pending(); err == nil {
		t.Error("Pending returned no error")
	}
	if _, err := s.Stats(); err == nil {
		t.Error("Stats returned no error")
	}
	assertFileHolds(t, outbox, "keep")
}

func TestStageStagesNothingWhenTheOutboxCannotBeCreated(t *testing.T) {
	s, stateDir := newStore(t)
	// A dangling symlink in the Outbox's place blocks creating it, and is
	// refused as an Outbox to read.
	outbox := filepath.Join(stateDir, "outbox")
	if err := os.Symlink(filepath.Join(stateDir, "nowhere"), outbox); err != nil {
		t.Fatalf("symlink: %v", err)
	}

	if bs, err := s.Pending(); err == nil {
		t.Errorf("Pending = %+v and no error through a symlinked Outbox", bs)
	}
	res, err := s.Stage(rows("req_1"))
	if err == nil || res.Batch != 0 || res.Staged != 0 {
		t.Fatalf("Stage = %+v, %v; want an error and nothing staged", res, err)
	}
	assertAbsent(t, filepath.Join(stateDir, "nowhere"))
	assertNoLeftovers(t, stateDir)
}

func TestStageRejectsARowThatCannotBeSerialisedAndWritesNothing(t *testing.T) {
	s, stateDir := newStore(t)
	bad := row("req_bad")
	// encoding/json refuses a time outside years 0-9999.
	bad.Timestamp = time.Date(10000, 1, 1, 0, 0, 0, 0, time.UTC)

	res, err := s.Stage([]usagerow.Row{row("req_1"), bad})
	if err == nil || res.Batch != 0 || res.Staged != 0 {
		t.Fatalf("Stage = %+v, %v; want an error and nothing staged", res, err)
	}
	assertAbsent(t, filepath.Join(stateDir, "outbox"))
}

func TestDirectoryNamedLikeABatchIsIgnoredByPendingAndRefusedByAck(t *testing.T) {
	s, stateDir := newStore(t)
	dir := filepath.Join(stateDir, "outbox", "00000005.json")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatalf("mkdir: %v", err)
	}

	if bs := mustPending(t, s); len(bs) != 0 {
		t.Errorf("Pending = %+v, want the directory left out", bs)
	}
	if err := s.Ack(usagestate.Batch{Number: 5, ID: "x"}); err == nil {
		t.Error("Ack of a batch whose file is a directory returned no error")
	}
	if fi, err := os.Stat(dir); err != nil || !fi.IsDir() {
		t.Errorf("the directory was disturbed: %v", err)
	}
	if st := mustStats(t, s); len(st.Quarantined) != 0 {
		t.Errorf("Stats.Quarantined = %v, want nothing moved aside", st.Quarantined)
	}
}

func TestBatchFileNamesThatAreNotBatchNumbersAreIgnoredAndKept(t *testing.T) {
	s, stateDir := newStore(t)
	mustStage(t, s, rows("req_1"))

	// A non-digit, and a number past the range of an int.
	strays := []string{"12a.json", "99999999999999999999999.json"}
	for i, name := range strays {
		writeBatchFile(t, stateDir, name, "stray"+name, "req_stray"+string(rune('a'+i)))
	}

	if got := pendingIDs(t, mustPending(t, s)); !reflect.DeepEqual(got, []string{"req_1"}) {
		t.Errorf("pending beside stray files = %v, want only req_1", got)
	}
	if res := mustStage(t, s, rows("req_2")); res.Batch != 2 {
		t.Errorf("new batch number = %d, want 2: stray names carry no number", res.Batch)
	}
	if st := mustStats(t, s); len(st.Quarantined) != 0 {
		t.Errorf("Stats.Quarantined = %v, want nothing moved aside", st.Quarantined)
	}
	for _, name := range strays {
		if _, err := os.Stat(filepath.Join(stateDir, "outbox", name)); err != nil {
			t.Errorf("stray file %s was not left in place: %v", name, err)
		}
	}
}

func TestMalformedBatchIsQuarantinedByPendingAndStats(t *testing.T) {
	malformed := map[string]map[string]any{
		"another version": {
			"version": 3,
			"id":      "abc",
			"rows":    []usagerow.Row{row("req_1")},
		},
		"no id": {
			"version": 2,
			"rows":    []usagerow.Row{row("req_1")},
		},
		"rows that are not a list": {
			"version": 2,
			"id":      "abc",
			"rows":    "req_1",
		},
	}
	reads := map[string]func(*usagestate.Store) (int, error){
		"Pending": func(s *usagestate.Store) (int, error) {
			bs, err := s.Pending()
			return len(bs), err
		},
		"Stats": func(s *usagestate.Store) (int, error) {
			st, err := s.Stats()
			return st.PendingBatches, err
		},
	}
	for docName, doc := range malformed {
		for readName, read := range reads {
			t.Run(docName+"/"+readName, func(t *testing.T) {
				s, stateDir := newStore(t)
				path := writeBatchDoc(t, stateDir, "00000001.json", doc)

				n, err := read(s)
				if err != nil || n != 0 {
					t.Fatalf("%s = %d batches, %v; want none and no error", readName, n, err)
				}
				assertAbsent(t, path)
				st := mustStats(t, s)
				if len(st.Quarantined) != 1 || !strings.HasPrefix(st.Quarantined[0], path+".corrupt-") {
					t.Errorf("Stats.Quarantined = %v, want the malformed batch", st.Quarantined)
				}
			})
		}
	}
}

func TestStatsOfAFreshStateDirectoryIsEmpty(t *testing.T) {
	s, _ := newStore(t)
	if st := mustStats(t, s); !reflect.DeepEqual(st, usagestate.Stats{}) {
		t.Errorf("Stats = %+v, want all zero", st)
	}
}

// pathMax is the longest path, terminating NUL included, the kernel accepts,
// or 0 when this platform's limit is not known here.
func pathMax() int {
	switch runtime.GOOS {
	case "linux":
		return 4096
	case "darwin", "freebsd", "netbsd", "openbsd", "dragonfly":
		return 1024
	}
	return 0
}

// dirForFileAtPathMax returns a directory, created, in which a file named name
// has a path the kernel accepts and the same path plus a quarantine suffix
// does not. It skips the test when the platform's limit is unknown.
func dirForFileAtPathMax(t *testing.T, name string) string {
	t.Helper()
	limit := pathMax()
	if limit == 0 {
		t.Skipf("path length limit unknown on %s", runtime.GOOS)
	}
	// Leaves room for the NUL and a few bytes of margin; the quarantine
	// suffix ".corrupt-<unix nanos>" is far longer than that margin.
	target := limit - 8 - len(string(filepath.Separator)+name)
	dir := t.TempDir()
	for remaining := target - len(dir); remaining > 0; {
		n := min(200, remaining-1)
		if remaining-(n+1) == 1 {
			n--
		}
		dir += string(filepath.Separator) + strings.Repeat("d", n)
		remaining -= n + 1
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Skipf("cannot build a path near the limit: %v", err)
	}
	return dir
}

func TestABatchThatCannotBeMovedAsideFailsPendingAndStaysPut(t *testing.T) {
	stateDir := dirForFileAtPathMax(t, filepath.Join("outbox", "00000001.json"))
	s, err := usagestate.Open(stateDir, testBound)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	batch := filepath.Join(stateDir, "outbox", "00000001.json")
	writeFile(t, batch, "garbage")

	if bs, err := s.Pending(); err == nil {
		t.Errorf("Pending = %+v, want an error", bs)
	}
	assertFileHolds(t, batch, "garbage")
	assertNoLeftovers(t, filepath.Join(stateDir, "outbox"))
}
